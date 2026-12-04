#!/usr/bin/env bash
# Start the stack, including the design editor. With --until vault, stop once PostgreSQL and
# the vault are healthy. With --no-build, use the existing images so boot never builds a checkout.
set +x
set -euo pipefail
umask 077

usage() {
    printf '%s\n' 'usage: deploy/up.sh [--until vault] [--no-build]' >&2
    exit 2
}

until_vault=0
no_build=0
while (($#)); do
    case $1 in
        --until) [[ $# -ge 2 && $2 == vault ]] || usage; until_vault=1; shift 2 ;;
        --no-build) no_build=1; shift ;;
        *) usage ;;
    esac
done

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
state=${LGTM_STACK_STATE_DIR:-"$here/.state"}
if [[ $state != /* ]]; then
    printf '%s\n' 'LGTM_STACK_STATE_DIR must be absolute.' >&2
    exit 1
fi

# The vault route uses fixed web port settings for every Compose call. The full route reads the
# resolved Compose model with jq, so a missing jq is named before the settings are read.
if ((until_vault)); then
    export LGTM_WEB_PORT=8787 LGTM_WEB_HTTPS_PORT=8788
elif ! command -v jq >/dev/null 2>&1; then
    printf '%s\n' 'The launcher needs the jq command, which is not installed.' >&2
    exit 1
fi

# With -f, Compose reads deploy/.env and takes the project name from it, whatever folder the
# launcher runs from. A list of files in COMPOSE_FILE replaces -f, so a test's overrides reach
# every call.
compose() {
    if [[ -n $compose_snapshot ]]; then
        docker compose -f "$compose_snapshot" --profile '*' "$@"
    elif [[ -n ${COMPOSE_FILE:-} ]]; then
        docker compose "$@"
    else
        docker compose -f "$here/compose.yaml" "$@"
    fi
}

# The settings can change while the launcher waits for the lock. The launcher
# and stack-prepare.sh share one private copy until the launcher exits.
settings_copy() {
    local -a files
    local file n=0 list=''
    if [[ -n ${COMPOSE_ENV_FILES:-} ]]; then
        IFS=, read -r -a files <<<"$COMPOSE_ENV_FILES"
    else
        case ${COMPOSE_DISABLE_ENV_FILE:-} in
            1|t|T|true|TRUE|True) files=() ;;
            *) files=()
               [[ ! -e $here/.env || -d $here/.env ]] || files+=("$here/.env") ;;
        esac
    fi
    : >"$settings/0" || return 1
    list=$settings/0
    for file in "${files[@]}"; do
        n=$((n + 1))
        cat -- "$file" >"$settings/$n" 2>/dev/null || return 1
        list=$list,$settings/$n
    done
    export COMPOSE_ENV_FILES=$list
}

# With COMPOSE_FILE and no explicit settings list, Compose can read both the
# working folder and project settings. Save the model it resolves with those
# defaults, including setup services for the later profile-specific calls.
preflight() {
    if [[ -n ${COMPOSE_FILE:-} && -z ${COMPOSE_ENV_FILES:-} ]]; then
        state=$(realpath -m -- "$state") || return 1
        export LGTM_STACK_STATE_DIR=$state
        compose --profile setup --profile website-port config >"$settings/compose.yaml" || return 1
        compose_snapshot=$settings/compose.yaml
        : >"$settings/0" || return 1
        export COMPOSE_ENV_FILES=$settings/0
    else
        settings_copy || return 1
    fi
    compose config --quiet || return 1
    if ((!until_vault)); then
        # Compose resolves the port defaults, settings files and shell overrides.
        web_settings=$(compose --profile website-port config --format json | jq -r '
            .services.web as $web
            | ($web.ports // [] | map(select(.host_ip == "127.0.0.1"))) as $ports
            | ([$ports[] | select(.target == 8080) | .published][0]) as $plain
            | [
                ($plain != null and any($ports[]; .target == 8443 and .published == $plain)),
                (.services["website-port"].environment.LGTM_WEBSITE_PUBLISHED_PORT // "")
              ] | @tsv
        ') || return 1
        IFS=$'\t' read -r web_ports_equal website_published_port <<<"$web_settings"
    fi
}

settings=''
compose_snapshot=''
web_ports_equal=false
website_published_port=''
web_root_temp=''
waiting_for_lock=0
cleanup() {
    trap '' HUP INT TERM
    if ((waiting_for_lock)) && [[ -n ${!:-} ]]; then
        kill %+ 2>/dev/null || true
        wait "$!" 2>/dev/null || true
    fi
    if [[ -n $settings ]]; then
        rm -rf -- "$settings"
    fi
    if [[ -n $web_root_temp ]]; then
        rm -f -- "$web_root_temp"
    fi
}

trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
settings=$(mktemp -d)

# Compose's own message for a malformed settings file can print the password, so it is discarded.
if ! preflight >/dev/null 2>&1; then
    printf '%s\n' 'the settings cannot be read; check the quoting in deploy/.env' >&2
    exit 2
fi
if [[ $web_ports_equal == true ]]; then
    printf '%s\n' 'LGTM_WEB_PORT and LGTM_WEB_HTTPS_PORT name the same port.' >&2
    exit 1
fi

mkdir -p -m 0700 -- "$state"
LGTM_STACK_STATE_DIR=$(cd -- "$state" && pwd -P)
export LGTM_STACK_STATE_DIR

# Lock the directory inode so another spelling of the same path shares the lock.
exec {state_lock}<"$LGTM_STACK_STATE_DIR"
# Bash can run a signal trap during wait. The parent keeps the locked descriptor
# open after flock exits.
waiting_for_lock=1
flock --exclusive "$state_lock" &
wait "$!"
waiting_for_lock=0

wait_healthy() {
    local service container health deadline=$((SECONDS + 60))
    for service in "$@"; do
        container=$(compose ps --all --quiet "$service")
        if [[ -z $container ]]; then
            printf 'The %s container is missing.\n' "$service" >&2
            return 1
        fi
        while true; do
            health=$(docker inspect --format '{{.State.Health.Status}}' "$container")
            [[ $health != healthy ]] || break
            if (( SECONDS >= deadline )); then
                printf 'The %s container did not become healthy.\n' "$service" >&2
                return 1
            fi
            sleep 1
        done
    done
}

prepare() {
    LGTM_STACK_COMPOSE_SNAPSHOT=$compose_snapshot "$here/stack-prepare.sh" "$1"
}

prepare_database() {
    prepare prepare-db
    compose up -d postgres
    prepare reconcile-db
    wait_healthy postgres
}

start_vault() {
    compose up -d openbao
    compose --profile setup run --rm --no-deps -T openbao-init
    wait_healthy postgres openbao
}

build_images() {
    compose build server web editor
}

# Without a build, the three local images must already exist on this computer.
check_images() {
    local image
    for image in $(compose config --format json | jq -r '.services.server.image, .services.web.image, .services.editor.image'); do
        if ! docker image inspect "$image" >/dev/null 2>&1; then
            printf 'The image %s is missing; build it before a start with --no-build.\n' "$image" >&2
            return 1
        fi
    done
}

start_editor() {
    if ! compose up -d --wait --wait-timeout 90 --no-deps "${no_build_flags[@]}" editor; then
        compose logs --no-log-prefix --tail 20 editor || true
        compose stop editor || true
        exit 1
    fi
}

# A first start may migrate the database for the server's full budget. A server that exits
# ends the wait at once; its last lines are shown, and it is stopped so that it does not restart.
start_server() {
    if ! compose up -d --wait --wait-timeout 540 --no-deps "${no_build_flags[@]}" server; then
        compose logs --no-log-prefix --tail 20 server || true
        compose stop server || true
        exit 1
    fi
}

# Compose's output names a taken port. The failed web container is removed, so that the next run
# creates it again with its port, and the other services keep running.
start_web() {
    if ! compose up -d --wait --wait-timeout 90 --no-deps "${no_build_flags[@]}" web; then
        compose rm --force --stop web >/dev/null 2>&1 || true
        exit 1
    fi
    copy_web_root
    reconcile_website_mapping
    if [[ -n $website_published_port ]]; then
        if ! LGTM_WEBSITE_PUBLISHED_PORT=$website_published_port compose --profile website-port \
            up -d --wait --wait-timeout 45 --no-deps --no-build website-port; then
            printf '%s\n' 'The separate website listener did not start. The machine listener is still available.' >&2
        fi
    fi
}

# A host interruption can leave the Compose settings file and the saved apply receipt at different points.
# Once the server is healthy, the receipt decides which port comes back at startup.
reconcile_website_mapping() {
    local credential=${LGTM_WEBSITE_ADMIN_FILE:-} mapping
    [[ -n $credential && -f $credential && ! -L $credential && -O $credential &&
        $(stat -c '%a' -- "$credential") == 600 ]] || return 0
    if mapping=$(compose exec -T server /usr/local/bin/lgtm-server website-admin status <"$credential" |
        jq -er 'if .effective_port == .original_port then "" else .effective_port end'); then
        website_published_port=$mapping
        if [[ -z $mapping ]]; then
            compose --profile website-port rm -fs website-port >/dev/null
        fi
    fi
}

copy_web_root() {
    local attempt root=$LGTM_STACK_STATE_DIR/web-root.crt
    if web_root_temp=$(mktemp -- "$LGTM_STACK_STATE_DIR/.web-root.XXXXXXXX" 2>/dev/null); then
        for attempt in 1 2 3 4 5; do
            if compose exec -T web cat /data/caddy/pki/authorities/local/root.crt 2>/dev/null >"$web_root_temp" &&
                [[ -s $web_root_temp ]] && mv -T -- "$web_root_temp" "$root" 2>/dev/null; then
                web_root_temp=''
                return 0
            fi
            if ((attempt < 5)); then
                sleep 1
            fi
        done
    fi
    rm -f -- "$root" 2>/dev/null || true
    printf '%s\n' 'Could not copy the website root certificate.' >&2
    return 1
}

find_address() {
    address=$(compose port web 8080) &&
        https_address=$(compose port web 8443) &&
        [[ -n $address && -n $https_address ]] || return 1
    if [[ -n $website_published_port ]]; then
        local relay
        relay=$(compose --profile website-port port website-port 8080 2>/dev/null) &&
            [[ -n $relay ]] && address=$relay
    fi
    [[ -n $address && -n $https_address ]]
}

phase() {
    local name=$1
    shift
    printf 'phase %s start\n' "$name"
    "$@"
    printf 'phase %s done\n' "$name"
}

phase database prepare_database
phase seal prepare seal
phase vault start_vault
if ((until_vault)); then
    phase ready true
    printf '%s\n' 'postgres and openbao are healthy'
    exit 0
fi
no_build_flags=()
if ((no_build)); then
    no_build_flags=(--no-build --pull never)
    phase images check_images
else
    phase images build_images
fi
phase editor start_editor
phase server start_server
phase web start_web
phase ready find_address
printf '%s\n' 'postgres and openbao are healthy'
printf 'the website over HTTPS is at https://%s/\n' "$https_address"
printf 'the website root certificate is at %s/web-root.crt\n' "$LGTM_STACK_STATE_DIR"
printf 'the website is at http://%s/\n' "$address"
