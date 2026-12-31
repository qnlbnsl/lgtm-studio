#!/usr/bin/env bash
# Start the stack, including the design editor. With --until vault, stop once PostgreSQL and
# the vault are healthy. With --no-build, use the existing images so boot never builds a checkout.

prepare_website_start() {
    # The installed service provisions its own credential alongside the stack settings.
    [[ -z ${LGTM_WEBSITE_ADMIN_FILE:-} ]] || return 0
    export LGTM_WEBSITE_ADMIN_FILE=$LGTM_STACK_STATE_DIR/website-admin.key
    if [[ ! -e $LGTM_WEBSITE_ADMIN_FILE && ! -L $LGTM_WEBSITE_ADMIN_FILE ]]; then
        (
            local temp
            temp=$(mktemp -- "$LGTM_WEBSITE_ADMIN_FILE.XXXXXXXX") || exit 1
            trap 'rm -f -- "$temp"' EXIT
            od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$temp" &&
                mv -T -- "$temp" "$LGTM_WEBSITE_ADMIN_FILE"
        ) || return 1
    fi
    website_start_credential || return 1
    local digest
    digest=$(sha256sum <"$LGTM_WEBSITE_ADMIN_FILE") || return 1
    export LGTM_WEBSITE_ADMIN_DIGEST=${digest%% *}
}

website_start_credential() {
    local credential=${LGTM_WEBSITE_ADMIN_FILE:-}
    [[ -f $credential && ! -L $credential && -O $credential &&
        $(stat -c '%a' -- "$credential") == 600 ]]
}

website_start_admin() {
    compose exec -T server /usr/local/bin/lgtm-server website-admin "$@" <"$LGTM_WEBSITE_ADMIN_FILE"
}

# local_binding prints a published binding as this computer reaches it: a port published on every
# address (LGTM_WEB_ADDRESS=0.0.0.0) answers on 127.0.0.1.
local_binding() {
    printf '%s' "${1/#0.0.0.0:/127.0.0.1:}"
}

start_website_relay() {
    local port=$1
    LGTM_WEBSITE_PUBLISHED_PORT=$port compose --profile website-port \
        up -d --wait --wait-timeout 45 --no-deps --no-build website-port
}

start_effective_website() {
    local port=$1 original=$2
    website_published_port=''
    if [[ $port == "$original" ]]; then
        compose --profile website-port rm -fs website-port >/dev/null
    elif start_website_relay "$port"; then
        website_published_port=$port
    else
        return 1
    fi
}

# Publish the requested mapping before recording it. If the bind or the revision check fails,
# bring back the last mapping that the server recorded, including after a lost reply.
reconcile_website_mapping() {
    local access revision port enabled effective original status
    if ! website_start_credential || ! access=$(website_start_admin status); then
        [[ -z $website_published_port ]] || start_website_relay "$website_published_port"
        return
    fi
    IFS=$'\t' read -r revision port enabled effective original < <(
        jq -r '[.revision, .port, .enabled, .effective_port, .original_port] | @tsv' <<<"$access")
    if [[ $port == "$effective" && $enabled == "$(jq -r '.effective_enabled' <<<"$access")" ]]; then
        start_effective_website "$effective" "$original"
        return
    fi

    if [[ $port == "$original" ]] || { start_website_relay "$port" &&
        [[ $(local_binding "$(compose --profile website-port port website-port 8080)") == "127.0.0.1:$port" ]]; }; then
        status=$(curl --noproxy '*' --silent --show-error --max-time 5 --output /dev/null --write-out '%{http_code}' \
            "http://127.0.0.1:$port/healthz") || status=''
        if [[ $status == 204 ]]; then
            if ! website_start_admin apply "$revision" "$port" >/dev/null; then
                if ! access=$(website_start_admin status); then
                    printf '%s\n' 'The website apply outcome is unknown.' >&2
                    return 1
                fi
                effective=$(jq -r '.effective_port' <<<"$access")
                if [[ $effective != "$port" ]]; then
                    start_effective_website "$effective" "$original"
                    return
                fi
            fi
            if [[ $port == "$original" ]]; then
                start_effective_website "$port" "$original"
            else
                website_published_port=$port
            fi
            return
        fi
    fi
    website_start_admin failed "$revision" "$port" >/dev/null || true
    printf '%s\n' 'The requested website listener failed. Restoring the last effective listener.' >&2
    start_effective_website "$effective" "$original"
}

# Never print the resolved model, which also contains the website password.
check_stack_routes() {
    python3 - "${1:-0}" 3<&0 <<'PYTHON'
import ipaddress
import json
import os
import re
import subprocess
import sys

def read(*command):
    return subprocess.check_output(command, stderr=subprocess.DEVNULL, text=True, timeout=10)

def check_replacement_settings(services):
    # These settings can pass Compose validation but prevent a full restart.
    server = services["server"]["environment"]
    if not 1 <= len((server.get("LGTM_WEB_PASSWORD") or "").encode()) <= 4096:
        sys.exit("LGTM_WEB_PASSWORD is missing or invalid. The network change was not started.")
    web = services["web"]
    origin = web["environment"]["LGTM_WEB_PUBLIC_ORIGIN"]
    if origin:
        match = re.fullmatch(r"https://[a-z0-9]([a-z0-9.-]*[a-z0-9])?(?::([1-9][0-9]{0,4}))?", origin)
        if not match or int(match[2] or 443) > 65535:
            sys.exit("LGTM_WEB_PUBLIC_ORIGIN must be an HTTPS origin without a path.")
    counts = []
    for key in ("LGTM_DISPLAY_PORTS", "LGTM_DISPLAY_PLAIN_PORTS"):
        if not re.fullmatch(r"[0-9]+(-[0-9]+)?", server[key]):
            sys.exit(key + " must be a port or port range.")
        first, _, last = server[key].partition("-")
        count = int(last or first) - int(first) + 1
        if not 1 <= count <= 20 or int(first) < 1 or int(last or first) > 65535:
            sys.exit(key + " must contain between 1 and 20 ports.")
        counts.append(count)
    if counts[1] < counts[0]:
        sys.exit("LGTM_DISPLAY_PLAIN_PORTS must hold at least as many ports as LGTM_DISPLAY_PORTS.")
    ports = [int(port["published"]) for port in web["ports"]]
    if len(ports) != len(set(ports)) or any(not 1 <= port <= 65535 for port in ports):
        sys.exit("The website and display ports must be distinct numbers from 1 to 65535.")

try:
    model = json.load(os.fdopen(3))
    networks = model["networks"]
    names = ("edge", "review", "app", "data", "vault", "display", "outbound")
    subnets = {networks[key]["name"]: ipaddress.IPv4Network(networks[key]["ipam"]["config"][0]["subnet"])
               for key in names}
    pool = next(iter(subnets.values())).supernet(new_prefix=24)
    first, second = pool.network_address.packed[:2]
    if not (first == 10 or first == 172 and 16 <= second <= 31 or (first, second) == (192, 168)):
        sys.exit("LGTM_STACK_NETWORK_PREFIX must give the first three octets of a private network.")
    if len(set(subnets.values())) != len(names) or any(net.prefixlen != 28 or not net.subnet_of(pool) for net in subnets.values()):
        sys.exit("The stack networks must be distinct small subnets of one private range.")
    routes = json.loads(read("ip", "-j", "-4", "route", "show", "table", "all"))
    conflicts = []
    for route in routes:
        dst = route.get("dst", "default")
        if dst == "default":
            continue
        network = ipaddress.IPv4Network(dst)
        if network.prefixlen and network.overlaps(pool):
            conflicts.append((network, route))
    replace = False
    bridges = {}
    existing = {}
    # A Compose restart sees its own connected, local and broadcast routes.
    for line in read("docker", "network", "ls", "--no-trunc", "--filter",
                     "label=com.docker.compose.project=" + model["name"],
                     "--format", "{{.ID}} {{.Name}}").splitlines():
        identifier, name = line.split()
        if name in subnets:
            existing[identifier] = name
            config = json.loads(read("docker", "network", "inspect", "--format",
                                     "{{json .IPAM.Config}}", identifier))
            actual = [ipaddress.ip_network(entry["Subnet"]) for entry in config]
            if not actual:
                raise ValueError()
            bridges["br-" + identifier[:12]] = actual
            if actual != [subnets[name]]:
                replace = True
    for network, route in conflicts:
        own = bridges.get(route.get("dev"))
        if own and route.get("protocol") == "kernel" and any(net.version == 4 and network.subnet_of(net) for net in own):
            continue
        sys.exit("The stack network range overlaps a host route. Change LGTM_STACK_NETWORK_PREFIX in the stack settings before starting Studio.")
    if replace:
        if sys.argv[1] == "1":  # --until vault
            sys.exit("A network change requires a full start. Run deploy/up.sh without --until vault.")
        check_replacement_settings(model["services"])
        # Down removes even bridges whose own range did not change. Check
        # membership by Compose label, never by a container name prefix.
        for identifier, name in existing.items():
            members = read("docker", "container", "ls", "--all", "--filter", "network=" + identifier,
                           "--format", '{{.Names}} {{.Label "com.docker.compose.project"}}')
            for member in members.splitlines():
                container, _, project = member.partition(" ")
                if project != model["name"]:
                    sys.exit(f"Container {container} outside the project is attached to network {name}. Disconnect it before retrying.")
        print("replace")
except (OSError, ValueError, KeyError, IndexError, TypeError, subprocess.SubprocessError):
    sys.exit("Studio could not check the stack network range. Check LGTM_STACK_NETWORK_PREFIX, Docker and the ip command.")
PYTHON
}

# Match the Linux runner's first complete sibling set. The editor and the
# review browser run in Docker, outside the runner's process tree.
workload_cpus() {
    [[ $(uname -s) == Linux ]] && command -v python3 >/dev/null || return 0
    python3 - "$@" <<'PYTHON'
import os
from pathlib import Path
import sys

def expand(value):
    result = set()
    for part in value.strip().split(","):
        start, _, end = part.partition("-")
        result.update(range(int(start), int(end or start) + 1))
    return result

root = Path(sys.argv[1] if len(sys.argv) > 1 else "/sys/devices/system/cpu")
allowed = expand(sys.argv[2]) if len(sys.argv) > 2 else os.sched_getaffinity(0)
for cpu in sorted(allowed):
    try:
        path = root / f"cpu{cpu}/topology/thread_siblings_list"
        core = expand(path.read_text())
    except (ValueError, OSError):
        continue
    if cpu in core and core < allowed:
        print(",".join(map(str, sorted(allowed - core))))
        break
PYTHON
}

if [[ ${BASH_SOURCE[0]} != "$0" ]]; then
    return
fi

set +x
set -euo pipefail
umask 077

usage() {
    printf '%s\n' 'usage: deploy/up.sh [--until vault] [--no-build] [--lan|--loopback]' \
        'The stack listens on loopback by default. Use --lan or LGTM_WEB_ADDRESS=0.0.0.0 to listen on the local network.' \
        'The launcher saves the address in deploy/stack.env or in stack.env in the service data folder. Use --loopback to restore loopback.' >&2
    exit 2
}

until_vault=0
no_build=0
binding=''
while (($#)); do
    case $1 in
        --until) [[ $# -ge 2 && $2 == vault ]] || usage; until_vault=1; shift 2 ;;
        --no-build) no_build=1; shift ;;
        --lan|--loopback) [[ -z $binding ]] || usage; binding=$1; shift ;;
        *) usage ;;
    esac
done

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
source "$here/web-address.sh"
LGTM_WORKLOAD_CPUS=$(workload_cpus)
export LGTM_WORKLOAD_CPUS
case $binding in
    --lan) export LGTM_WEB_ADDRESS=0.0.0.0 ;;
    --loopback) export LGTM_WEB_ADDRESS=127.0.0.1 ;;
esac
reject_override() {
    printf 'The launcher does not support this %s override.\n' "$1" >&2
    exit 2
}

if [[ -n ${COMPOSE_FILE:-} && $COMPOSE_FILE != "$here/compose.yaml" ]]; then
    reject_override COMPOSE_FILE
fi
if [[ -n ${COMPOSE_PROFILES:-} ]]; then
    reject_override COMPOSE_PROFILES
fi

binding_source=$here/stack.env
settings_source=${COMPOSE_ENV_FILES:-}
if [[ -n $settings_source ]]; then
    [[ $settings_source != *,* && -f $settings_source ]] || reject_override COMPOSE_ENV_FILES
    # The installed service selects its own stack.env for all settings.
    if [[ ${settings_source##*/} == stack.env ]]; then
        binding_source=$settings_source
    fi
else
    case ${COMPOSE_DISABLE_ENV_FILE:-} in
        1|t|T|true|TRUE|True) ;;
        *)
            if [[ -e $here/.env || -L $here/.env ]]; then
                settings_source=$here/.env
            elif [[ -e $here/stack.env ]]; then
                settings_source=$here/stack.env
            fi
            ;;
    esac
fi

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

compose() {
    docker compose -f "$here/compose.yaml" "$@"
}

# The launcher and stack-prepare.sh share private copies until the launcher exits.
copy_settings_file() {
    local source=$1 target=$2 override
    if [[ -n $source ]]; then
        [[ -f $source ]] || return 1
        # A file replaced with a pipe after the type check must not block startup.
        dd if="$source" iflag=nonblock status=none >"$target" 2>/dev/null || return 1
    else
        : >"$target" || return 1
    fi
    for override in COMPOSE_FILE COMPOSE_ENV_FILES COMPOSE_PROFILES; do
        if grep -Eq "^[[:blank:]]*(export[[:blank:]]+)?$override[[:blank:]]*([=:]|$)" "$target"; then
            reject_override "$override"
        fi
    done
}

settings_copy() {
    local files=$settings/env
    copy_settings_file "$settings_source" "$files" || return 1
    if [[ $binding_source != "$settings_source" && -e $binding_source ]]; then
        # Compose reads the saved binding after the other standalone settings.
        copy_settings_file "$binding_source" "$settings/binding.env" || return 1
        files+=,$settings/binding.env
    fi
    export COMPOSE_ENV_FILES=$files COMPOSE_PROFILES=''
}

preflight() {
    compose config --quiet || return 1
    if ((!until_vault)); then
        # Compose resolves the port defaults, settings files and shell overrides.
        web_settings=$(compose --profile website-port config --format json | jq -r '
            .services.web as $web
            | ($web.ports // [] | map(select(.host_ip == "127.0.0.1" or .host_ip == "0.0.0.0"))) as $ports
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
if ! settings_copy || ! preflight >/dev/null 2>&1; then
    printf '%s\n' 'the settings cannot be read; check the quoting in deploy/.env' >&2
    exit 2
fi
if [[ $web_ports_equal == true ]]; then
    printf '%s\n' 'LGTM_WEB_PORT and LGTM_WEB_HTTPS_PORT name the same port.' >&2
    exit 1
fi

network_plan() {
    compose config --format json 2>/dev/null | check_stack_routes "$until_vault"
}

# Refuse an invalid range before creating state. A concurrent start may
# change the networks while we wait, so decide under the lock below.
if [[ ! -d $state ]]; then
    network_plan >/dev/null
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
plan=$(network_plan)
if [[ -n ${LGTM_WEB_ADDRESS:-} ]] && ! set_web_address "$binding_source" "$LGTM_WEB_ADDRESS"; then
    printf '%s\n' 'The website address could not be stored.' >&2
    exit 1
fi
if ((!until_vault)) && ! prepare_website_start; then
    printf '%s\n' 'The local website deployment credential could not be prepared.' >&2
    exit 1
fi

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
    "$here/stack-prepare.sh" "$1"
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
    local revision
    revision=$(git -C "$here/.." rev-parse HEAD 2>/dev/null) || revision=${LGTM_BUILD_REVISION:-dev}
    LGTM_BUILD_REVISION=${revision:0:12} compose -f "$here/compose.build.yaml" build server web editor review-browser
}

# An image without the runner files would start a server that offers no installer.
check_server_image() {
    [[ $1 == lgtm-server:* ]] || return 0
    docker image inspect --format '{{json .Config.Env}}' "$1" 2>/dev/null |
        grep -F '"LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner"' >/dev/null && return 0
    printf 'The image %s holds no runner files. Build it with deploy/compose.build.yaml.\n' "$1" >&2
    return 1
}

prepare_images() {
    local image images server_image
    if ((!no_build)); then
        build_images
        if [[ $plan != replace ]]; then
            server_image=$(compose config --format json | jq -er .services.server.image)
            check_server_image "$server_image"
            return
        fi
        # Normally the database and vault fetch missing images on startup.
        # Finish those downloads while the old stack is still serving.
        compose pull --policy missing postgres openbao
    fi
    images=$(compose config --format json | jq -er --arg plan "$plan" '
        .services | .server.image, .web.image, .editor.image, .["review-browser"].image,
        (if $plan == "replace" then .postgres.image, .openbao.image else empty end)')
    while IFS= read -r image; do
        if ! docker image inspect "$image" >/dev/null 2>&1; then
            printf 'The image %s is missing. Run deploy/up.sh without --no-build.\n' "$image" >&2
            return 1
        fi
    done <<<"$images"
    check_server_image "${images%%$'\n'*}"
}

start_editor() {
    if ! compose up -d --wait --wait-timeout 90 --no-deps "${no_build_flags[@]}" editor review-browser; then
        compose logs --no-log-prefix --tail 20 editor review-browser || true
        compose stop editor review-browser || true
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
    if ! reconcile_website_mapping; then
        printf '%s\n' 'The separate website listener did not start. The machine listener is still available.' >&2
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

no_build_flags=()
if ((no_build)); then
    no_build_flags=(--no-build --pull never)
fi
if [[ $plan == replace ]]; then
    if ! website_start_credential || ! grep -qxE '[0-9a-f]{64}' "$LGTM_WEBSITE_ADMIN_FILE" ||
        [[ $(wc -c <"$LGTM_WEBSITE_ADMIN_FILE") != 64 ]]; then
        printf '%s\n' 'The private website deployment credential is missing or invalid.' >&2
        exit 1
    fi
    phase images prepare_images
    # A container may have joined a bridge during the build. Recheck under
    # the lock immediately before the volume-preserving project shutdown.
    current=$(network_plan)
    if [[ $current == replace ]]; then
        compose --profile website-port down
        # Compose can report success even if a network remains busy.
        current=$(network_plan)
        if [[ $current == replace ]]; then
            printf '%s\n' 'An old stack network is still in use. Release its remaining endpoints and retry this command.' >&2
            exit 1
        fi
    fi
fi
phase database prepare_database
phase seal prepare seal
phase vault start_vault
if ((until_vault)); then
    phase ready true
    printf '%s\n' 'postgres and openbao are healthy'
    exit 0
fi
if [[ $plan != replace ]]; then
    phase images prepare_images
fi
phase editor start_editor
phase server start_server
phase web start_web
phase ready find_address
printf '%s\n' 'postgres and openbao are healthy'
print_web_addresses "$address" "$https_address" "$LGTM_STACK_STATE_DIR"
