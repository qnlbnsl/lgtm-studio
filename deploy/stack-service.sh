#!/usr/bin/env bash
# Run the stack as an everyday systemd user service on Linux, update it, back up and restore its
# data, and install the runner against it. Every command keeps the PostgreSQL volume and the
# data folder unless the command is a restore, which replaces both with a backup.
set +x
set -euo pipefail
umask 077
export LC_ALL=C

usage() {
    printf '%s\n' \
        'usage: deploy/stack-service.sh install [--lan|--loopback] | update [--lan|--loopback] [--no-backup] [--no-runner] | apply | recover | backup | restore BACKUP | remove | runner [ARGUMENT...]' \
        'The stack listens on loopback by default. Use --lan or LGTM_WEB_ADDRESS=0.0.0.0 to listen on the local network.' \
        'Install and update save the address in stack.env. Use --loopback to restore loopback.' >&2
    exit 2
}

fail() {
    printf '%s\n' "$1" >&2
    exit 1
}

# A path that a unit file can carry without quoting.
safe_path() {
    [[ $1 == /* && $1 =~ ^[a-zA-Z0-9._/+@-]+$ ]]
}

service_path() {
    local entry result='' separator='' remaining=${PATH:-}:
    while [[ -n $remaining ]]; do
        entry=${remaining%%:*}
        remaining=${remaining#*:}
        if [[ $entry =~ ^/[a-zA-Z0-9._/+@-]*$ ]]; then
            result+=$separator$entry
            separator=:
        fi
    done
    printf '%s' "$result"
}

# Every Compose call names this stack's project, image tag, state folder and settings file, and
# ignores the shell's own Compose selections.
stack_compose() {
    env -u COMPOSE_FILE -u COMPOSE_PROFILES -u COMPOSE_DISABLE_ENV_FILE -u LGTM_WEBSITE_ADMIN_DIGEST -u LGTM_WEB_ADDRESS \
        COMPOSE_PROJECT_NAME="$name" LGTM_IMAGE_TAG="$name" \
        LGTM_STACK_STATE_DIR="$state" COMPOSE_ENV_FILES="$settings" \
        docker compose -f "$here/compose.yaml" "$@"
}

# The setup service prepare mounts the PostgreSQL volume and the state folder as root, with no
# network. A backup and a restore read and write both through it, because the files belong to
# the users of the containers.
offline() {
    local program=$1
    shift
    stack_compose --profile setup run --rm --no-deps -T --entrypoint "$program" prepare "$@"
}

unit_state() {
    systemctl --user show --property=ActiveState --value "$1" 2>/dev/null
}

# stop_units ends the recovery and then the stack, also when the stack's service only waits for its
# next automatic start, which would otherwise come in the middle of an offline operation.
# It leaves the state of the stack's service before the stop in unit_before. It also arms the start
# at the exit of this script, so a failure below does not cancel a start for good. A caller that
# must not start the stack again sets resume_unit to 0.
stop_units() {
    unit_before=$(unit_state "$unit")
    [[ ! -e $recover_unit_file ]] || manage_unit stop "$recover_unit"
    [[ ! -e $unit_file ]] || manage_unit stop "$unit"
    case $unit_before in
        active | activating | reloading) resume_unit=1 ;;
    esac
    # systemd runs ExecStop only after a start that succeeded.
    if [[ $unit_before == activating ]]; then
        stack_compose --profile website-port down
    fi
}

manage_unit() {
    systemctl --user "$@" ||
        fail "systemctl --user $1 $unit failed; read journalctl --user -u $unit."
}

need_tools() {
    local tool
    for tool in docker jq flock systemctl; do
        command -v "$tool" >/dev/null 2>&1 || fail "stack-service.sh needs $tool on PATH."
    done
    systemctl --user show-environment >/dev/null 2>&1 ||
        fail 'This computer has no systemd user manager for this user.'
}

lock_home() {
    mkdir -p -m 0700 -- "$home_dir" || fail "The data folder $home_dir could not be created."
    exec {home_lock}<"$home_dir"
    flock --nonblock "$home_lock" || fail "Another stack-service.sh command runs for $name."
}

write_settings() {
    local temp address=${1:-127.0.0.1}
    temp=$(mktemp -- "$settings.XXXXXX") || fail 'A temporary settings file could not be created.'
    cat >"$temp" <<EOF
# The settings of the everyday stack $name. Keep this file private.
# The first three octets of a private network reserved for this stack.
LGTM_STACK_NETWORK_PREFIX=10.253.247

# The password of the website's sign-in. The server refuses to start while it is empty.
LGTM_WEB_PASSWORD=

# The address of the website's ports: 127.0.0.1 for this computer, 0.0.0.0 for every address of the network.
LGTM_WEB_ADDRESS=$address

# The ports of the website over HTTP and over HTTPS, and the display ports.
LGTM_WEB_PORT=$default_port
LGTM_WEB_HTTPS_PORT=$default_https_port
LGTM_DISPLAY_PORTS=$default_display_ports

# The public HTTPS origin of a proxy that the owner runs on this computer, such as
# https://studio.example.net. The proxy forwards to one of the loopback ports. Leave it empty
# if there is no proxy.
LGTM_WEB_PUBLIC_ORIGIN=
EOF
    mv -T -- "$temp" "$settings" || fail 'The settings file could not be written.'
}

check_settings() {
    [[ -f $settings ]] || fail "The settings file $settings is missing; run deploy/stack-service.sh install."
    grep -Eq '^LGTM_WEB_PASSWORD=.+$' "$settings" ||
        fail "Set LGTM_WEB_PASSWORD in $settings with a text editor, then run the command again."
    local origin
    origin=$(sed -n 's/^LGTM_WEB_PUBLIC_ORIGIN=//p' "$settings" | tail -n 1)
    [[ -z $origin || $origin =~ ^https://[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[1-9][0-9]{0,4})?$ ]] ||
        fail "LGTM_WEB_PUBLIC_ORIGIN in $settings must be empty or an HTTPS origin such as https://studio.example.net, in lowercase and without a path."
    # Compose's own message for a malformed settings file can print the password.
    stack_compose config --quiet >/dev/null 2>&1 ||
        fail "The settings cannot be read; check the quoting in $settings."
}

# Check before a build or systemd stop. ExecStart checks again under the
# state lock, including when a previous stop left some bridges behind.
service_network_plan() (
    source "$here/up.sh"
    stack_compose config --format json 2>/dev/null | check_stack_routes
)

set_stack_value() {
    local key=$1 value=$2 temp
    temp=$(mktemp -- "$settings.XXXXXX") || return 1
    if ! sed "/^${key}=/d" "$settings" >"$temp" ||
        ! printf '\n%s=%s\n' "$key" "$value" >>"$temp" ||
        ! mv -T -- "$temp" "$settings"; then
        rm -f -- "$temp"
        return 1
    fi
}

prepare_website_admin() {
    local digest
    if [[ ! -e $website_credential ]]; then
        if ! (set -o noclobber; od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"$website_credential"); then
            fail 'The local website deployment credential could not be created.'
        fi
    fi
    check_website_credential
    digest=$(sha256sum <"$website_credential") || fail 'The website deployment verifier could not be read.'
    set_stack_value LGTM_WEBSITE_ADMIN_DIGEST "${digest%% *}" ||
        fail 'The website deployment verifier could not be stored.'
    if ! grep -q '^LGTM_DISPLAY_PORTS=' "$settings"; then
        set_stack_value LGTM_DISPLAY_PORTS "$default_display_ports" || fail 'The display ports could not be stored.'
    fi
}

check_website_credential() {
    [[ -f $website_credential && ! -L $website_credential && -O $website_credential &&
        $(stat -c '%a' -- "$website_credential") == 600 ]] ||
        fail 'The private website deployment credential is missing or has invalid permissions. Update the stack to provision it.'
    [[ $(wc -c <"$website_credential") == 64 && $(cat -- "$website_credential") =~ ^[0-9a-f]{64}$ ]] ||
        fail 'The local website deployment credential is invalid.'
}

website_admin() {
    stack_compose exec -T server /usr/local/bin/lgtm-server website-admin "$@" <"$website_credential"
}

# Use the original publication for machines and the additional loopback mapping for a moved page.
map_website_port() {
    local port=$1 original=$2 published='' current
    if [[ $port != "$original" ]]; then
        current=$(stack_compose --profile website-port port website-port 8080 2>/dev/null) || current=''
        # A port published on every address (LGTM_WEB_ADDRESS=0.0.0.0) answers on 127.0.0.1 too.
        current=${current/#0.0.0.0:/127.0.0.1:}
        if [[ $current != "127.0.0.1:$port" ]] && ! website_port_free "$port"; then
            return 1
        fi
        LGTM_WEBSITE_PUBLISHED_PORT=$port stack_compose --profile website-port \
            up -d --no-deps --no-build --wait --wait-timeout 45 website-port || return 1
        current=$(stack_compose --profile website-port port website-port 8080) || return 1
        [[ ${current/#0.0.0.0:/127.0.0.1:} == "127.0.0.1:$port" ]] || return 1
        published=$port
    fi
    set_stack_value LGTM_WEBSITE_PUBLISHED_PORT "$published" || return 1
    [[ $(website_http_code "$port" /healthz) == 204 ]]
}

website_port_free() {
    python3 - "$1" <<'PY'
import socket
import sys

with socket.socket() as listener:
    listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        listener.bind(("127.0.0.1", int(sys.argv[1])))
    except OSError:
        sys.exit(1)
PY
}

website_http_code() {
    curl --noproxy '*' --silent --show-error --max-time 5 --output /dev/null --write-out '%{http_code}' \
        "http://127.0.0.1:$1$2"
}

cmd_website() {
    local action=$1 tool before after revision port enabled previous original status state_lock mapped=false
    shift
    (($# == 0)) || usage
    for tool in docker jq flock curl python3; do
        command -v "$tool" >/dev/null 2>&1 || fail "stack-service.sh needs $tool on PATH."
    done
    lock_home
    [[ -d $state ]] || fail 'The stack state folder is missing.'
    exec {state_lock}<"$state"
    flock --nonblock "$state_lock" || fail 'The stack is starting. Run the website command after startup.'
    check_settings
    check_website_credential
    before=$(website_admin status) || fail 'The local website deployment settings could not be read.'
    revision=$(jq -er '.revision' <<<"$before")
    original=$(jq -er '.original_port' <<<"$before")
    previous=$(jq -er '.effective_port' <<<"$before")
    if [[ $action == recover ]]; then
        port=$previous
        enabled=true
    else
        port=$(jq -er '.port' <<<"$before")
        enabled=$(jq -r '.enabled' <<<"$before")
    fi
    [[ $port =~ ^[0-9]{1,5}$ ]] && ((port >= 1024 && port <= 65535)) ||
        fail 'The requested website port is outside 1024 to 65535.'

    if map_website_port "$port" "$original"; then
        mapped=true
    elif [[ $action == recover && $port != "$original" ]] && map_website_port "$original" "$original"; then
        port=$original
        mapped=true
    fi
    if [[ $mapped == false ]] ||
        [[ $(website_http_code "$original" /lgtm.link.v1.LinkService/Open) != 405 ]]; then
        map_website_port "$previous" "$original" ||
            fail 'The listener failed and the previous website mapping could not be restored. Check the gateway and run recover.'
        if [[ $previous == "$original" && $port != "$original" ]]; then
            stack_compose --profile website-port rm -fs website-port >/dev/null
        fi
        if [[ $action == apply ]]; then
            website_admin failed "$revision" "$port" >/dev/null || true
        fi
        fail 'The website listener could not be applied. The previous mapping remains in service.'
    fi

    if ! after=$(website_admin "$action" "$revision" "$port"); then
        # A lost reply can leave the requested mapping committed. Read the effective state before rolling back.
        after=$(website_admin status) || fail 'The website apply outcome is unknown. Run the same command again.'
        if [[ $(jq -r '[.effective_port, .effective_enabled] | @tsv' <<<"$after") != "$port"$'\t'"$enabled" ]]; then
            map_website_port "$previous" "$original" ||
                fail 'The website settings changed and the previous mapping could not be restored.'
            if [[ $previous == "$original" && $port != "$original" ]]; then
                stack_compose --profile website-port rm -fs website-port >/dev/null
            fi
            fail 'The settings changed while the host was applying them. Run the command again.'
        fi
    fi
    if [[ $port == "$original" && $previous != "$original" ]]; then
        stack_compose --profile website-port rm -fs website-port >/dev/null
    fi
    status=503
    [[ $enabled == false ]] || status=200
    [[ $(website_http_code "$port" /) == "$status" &&
        $(website_http_code "$original" /lgtm.link.v1.LinkService/Open) == 405 ]] ||
        fail 'The apply receipt was stored, but the website or machine listener did not answer as expected.'
    printf 'Website enabled: %s. Effective loopback port: %s.\n' "$enabled" "$port"
}

build_images() {
    local revision
    revision=$(git -C "$repo" rev-parse HEAD 2>/dev/null) || revision=${LGTM_BUILD_REVISION:-dev}
    printf 'building lgtm-server:%s, lgtm-web:%s and lgtm-editor:%s plus the review browser from %s\n' "$name" "$name" "$name" "$repo"
    LGTM_BUILD_REVISION=${revision:0:12} stack_compose -f "$here/compose.build.yaml" build server web editor review-browser || fail 'The server, website, editor and review browser images could not be built.'
}

write_unit() {
    local docker temp template target
    docker=$(command -v docker)
    safe_path "$docker" || fail 'The path of docker holds a character that a unit file cannot carry.'
    mkdir -p -- "${unit_file%/*}" || fail 'The systemd user unit folder could not be created.'
    for template in lgtm-stack.recover.service lgtm-stack.service; do
        target=$unit_file
        [[ $template == lgtm-stack.service ]] || target=$recover_unit_file
        temp=$(mktemp -- "$target.XXXXXX") || fail 'A temporary unit file could not be created.'
        sed -e "s|@LGTM_STACK_NAME@|$name|g" \
            -e "s|@LGTM_STACK_STATE_DIR@|$state|g" \
            -e "s|@LGTM_STACK_SETTINGS@|$settings|g" \
            -e "s|@LGTM_STACK_ADMIN_FILE@|$website_credential|g" \
            -e "s|@LGTM_STACK_PATH@|$(service_path)|g" \
            -e "s|@LGTM_STACK_REPO@|$repo|g" \
            -e "s|@LGTM_STACK_DOCKER@|$docker|g" \
            "$here/$template" >"$temp" &&
            chmod 0644 -- "$temp" && mv -T -- "$temp" "$target" ||
            { rm -f -- "$temp"; fail 'The systemd user unit could not be written.'; }
    done
    manage_unit daemon-reload
}

# An earlier version of this script installed a nightly backup timer. It was removed on
# 2026-12-01, so an update or a removal disables and removes the timer of this stack when it
# finds one.
remove_backup_timer() {
    local timer_file=${unit_file%/*}/$backup_timer service_file=${unit_file%/*}/$name-backup.service
    # Without the timer, the service file belongs to another stack that has this name.
    [[ -e $timer_file ]] || return 0
    systemctl --user disable --now "$backup_timer" ||
        fail "systemctl --user disable --now $backup_timer failed."
    rm -f -- "$timer_file" "$service_file" || fail "The backup timer $timer_file could not be removed."
    manage_unit daemon-reload
    printf 'removed the nightly backup timer %s\n' "$backup_timer"
}

start_unit() {
    if ! systemctl --user start "$unit"; then
        fail "$unit did not start; read journalctl --user -u $unit.${1:+ $1}"
    fi
}

check_linger() {
    local user
    user=$(id -un)
    [[ $(loginctl show-user "$user" --property=Linger --value 2>/dev/null) == yes ]] && return 0
    loginctl enable-linger "$user" >/dev/null 2>&1 && return 0
    printf 'loginctl enable-linger %s failed, so the stack starts only after this user logs in.\n' "$user" >&2
    return 1
}

print_addresses() {
    local address https_address relay
    if address=$(stack_compose port web 8080 2>/dev/null) &&
        https_address=$(stack_compose port web 8443 2>/dev/null); then
        if relay=$(stack_compose --profile website-port port website-port 8080 2>/dev/null) && [[ -n $relay ]]; then
            address=$relay
        fi
        print_web_addresses "$address" "$https_address" "$state"
    fi
}

# The containers must be gone before the data is read or replaced.
require_stopped() {
    local running
    running=$(stack_compose --profile website-port ps --quiet --status running 2>/dev/null) ||
        fail 'docker compose could not read the stack; check that this user may run docker.'
    [[ -z $running ]] ||
        fail "Containers of the project $name run outside $unit; stop them with docker compose down first."
}

# Stop the unit for the length of a backup or a restore. The exit trap starts it again.
pause_unit() {
    stop_units
    require_stopped
}

resume() {
    if ((resume_unit)); then
        resume_unit=0
        start_unit
    fi
}

# The volume of a stack whose database runs on another computer holds no current data.
require_own_database() {
    ! grep -Eq '^LGTM_DATABASE_ADDRESS=.+' "$settings" 2>/dev/null ||
        fail "The database of this stack runs on another computer. Back it up there, and use update --no-backup."
}

take_backup() {
    local stamp target
    [[ -d $state ]] || fail "The stack has no state folder at $state; there is nothing to back up."
    docker volume inspect "$volume" >/dev/null 2>&1 ||
        fail "The stack has no PostgreSQL volume $volume; there is nothing to back up."
    mkdir -p -m 0700 -- "$backups" || fail "The backup folder $backups could not be created."
    stamp=$(date -u +%Y%m%dT%H%M%SZ)
    target=$backups/$stamp
    [[ ! -e $target ]] || fail "The backup $target already exists."
    partial=$(mktemp -d -- "$backups/.partial-$stamp.XXXXXX") ||
        fail 'A temporary backup folder could not be created.'
    offline tar -czf - -C /var/lib/postgresql/data . >"$partial/postgres.tar.gz" &&
        offline tar -czf - -C /state . >"$partial/state.tar.gz" ||
        fail 'The data could not be read for the backup.'
    jq -n --arg name "$name" --arg created "$stamp" --arg volume "$volume" \
        --arg commit "$(git -C "$repo" rev-parse HEAD 2>/dev/null || :)" \
        --arg server "$(docker image inspect --format '{{.Id}}' "lgtm-server:$name" 2>/dev/null || :)" \
        --arg web "$(docker image inspect --format '{{.Id}}' "lgtm-web:$name" 2>/dev/null || :)" \
        '{version: 1, name: $name, created: $created, volume: $volume, commit: $commit,
          images: {server: $server, web: $web}}' >"$partial/backup.json" ||
        fail 'The backup record could not be written.'
    mv -T -- "$partial" "$target" || fail 'The backup could not be completed.'
    partial=''
    backup_dir=$target
    printf 'backed up the stack %s to %s\n' "$name" "$target"
}

# local_binding prints a published binding as this computer reaches it: a port published on every
# address (LGTM_WEB_ADDRESS=0.0.0.0) answers on 127.0.0.1, which the installer and up.sh use too.
local_binding() {
    printf '%s' "${1/#0.0.0.0:/127.0.0.1:}"
}

# The runner installer finds this stack through the same project name.
runner_installer() {
    env -u COMPOSE_FILE COMPOSE_PROJECT_NAME="$name" LGTM_IMAGE_TAG="$name" \
        LGTM_STACK_STATE_DIR="$state" COMPOSE_ENV_FILES="$settings" \
        "$here/install-runner.sh" "$@"
}

# A unit that systemd starts again after a failure counts as running.
runner_active() {
    case $(unit_state lgtm-runner.service) in
        active | activating | reloading) return 0 ;;
        *) return 1 ;;
    esac
}

# The runner of this computer is updated after the new server answers, so that a change of the
# link never leaves the machine offline. Only a runner that joined this stack's plain address is
# updated, so that the update of a second stack on the same computer never restarts the runner
# of another. The argument tells whether the runner ran before the update.
update_runner() {
    local runner_unit=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/lgtm-runner.service
    local ran=$1 runner_state joined address managed revision
    if [[ ! -f $runner_unit ]]; then
        printf 'no runner is installed on this computer; the update left the runner out\n'
        return 0
    fi
    runner_state=$(sed -n 's/^Environment=LGTM_RUNNER_STATE_DIR=//p' "$runner_unit" | tail -n 1)
    joined=$(jq -r 'select(type == "object") | .address // empty' "$runner_state/identity.json" 2>/dev/null) ||
        joined=''
    address=$(stack_compose port web 8080 2>/dev/null) && address=http://$(local_binding "$address") || address=''
    if [[ -z $joined || ${joined%/} != "$address" ]]; then
        printf 'the runner of this computer has not joined %s at %s; the update left the runner out\n' \
            "$name" "${address:-its address}"
        return 0
    fi
    # The runner also stops by itself when its saved state is unsafe, so a stopped one is never started here.
    if ((!ran)); then
        printf '%s\n' 'the runner of this computer was stopped before the update; the update left it as it is'
        return 0
    fi
    # A managed runner of the same link revision takes its program from the server when it connects.
    # Running the installer too can restart it a second time while it is reattaching to its agents.
    # A runner of another revision may not get that far, so the installer updates it. An older runner
    # does not know the command link-revision, and then the revisions count as different.
    managed=$(sed -n 's/^Environment=LGTM_MANAGED_RUNNER=//p' "$runner_unit" | tail -n 1)
    if [[ $managed == /* && -f $managed && -x $managed ]] &&
        grep -Fqx -- "ExecStart=$managed run --wait-for-join" "$runner_unit"; then
        revision=$(sed -n 's/^const Current = \([0-9]*\)$/\1/p' "$repo/src/contracts/linkrevision/revision.go")
        if [[ -n $revision && $(timeout 10 "$managed" link-revision 2>/dev/null </dev/null) == "$revision" ]]; then
            printf '%s\n' 'the server manages this runner and updates it when it connects'
            return 0
        fi
    fi
    # The owner may have stopped the runner during the backup or restart.
    if ! runner_active; then
        printf '%s\n' 'the runner of this computer was stopped during the update; the update left it as it is'
        return 0
    fi
    printf '%s\n' 'updating the runner of this computer; its agents keep running'
    runner_installer ||
        fail "The stack $name was updated, and the runner was not. Run deploy/stack-service.sh runner to update it."
}

cleanup() {
    if [[ -n $partial ]]; then rm -rf -- "$partial"; fi
    resume
}

cmd_install() {
    local address=${LGTM_WEB_ADDRESS:-}
    if (($#)); then
        case $1 in
            --lan) address=0.0.0.0 ;;
            --loopback) address=127.0.0.1 ;;
            *) usage ;;
        esac
        shift
    fi
    (($# == 0)) || usage
    need_tools
    lock_home
    if [[ ! -e $settings ]]; then
        write_settings "$address"
        fail "Wrote $settings. Set LGTM_WEB_PASSWORD there with a text editor, then run deploy/stack-service.sh install again."
    fi
    if [[ -n $address ]]; then
        set_web_address "$settings" "$address" || fail 'The website address could not be stored.'
    fi
    check_settings
    service_network_plan >/dev/null
    prepare_website_admin
    build_images
    write_unit
    manage_unit enable "$unit"
    printf 'starting %s\n' "$unit"
    systemctl --user restart "$unit" || fail "$unit did not start; read journalctl --user -u $unit."
    local status=0
    check_linger || status=1
    printf '%s runs as the user service %s; its data is in %s\n' "$name" "$unit" "$home_dir"
    print_addresses
    exit "$status"
}

cmd_update() {
    local backup=1 runner=1 runner_ran=0 option binding='' address
    for option; do
        case $option in
            --lan|--loopback) [[ -z $binding ]] || usage; binding=$option ;;
            --no-backup) ((backup)) || usage; backup=0 ;;
            --no-runner) ((runner)) || usage; runner=0 ;;
            *) usage ;;
        esac
    done
    need_tools
    lock_home
    [[ -f $unit_file ]] || fail "$unit is not installed; run deploy/stack-service.sh install."
    address=${LGTM_WEB_ADDRESS:-}
    case $binding in
        --lan) address=0.0.0.0 ;;
        --loopback) address=127.0.0.1 ;;
    esac
    if [[ -n $address && -f $settings ]]; then
        set_web_address "$settings" "$address" || fail 'The website address could not be stored.'
    fi
    check_settings
    if ((backup)); then require_own_database; fi
    local plan
    plan=$(service_network_plan)
    prepare_website_admin
    # The images are built while the old stack still serves.
    build_images
    if runner_active; then runner_ran=1; fi
    stop_units
    resume_unit=0
    if [[ $unit_before == inactive || $unit_before == failed ]] && [[ $plan == replace ]]; then
        # Retry an interrupted ExecStop before the offline backup.
        stack_compose --profile website-port down
    fi
    require_stopped
    if ((backup)); then
        take_backup
    fi
    remove_backup_timer
    write_unit
    printf 'starting %s\n' "$unit"
    start_unit "${backup_dir:+The data before the update is in $backup_dir.}"
    printf 'updated %s\n' "$name"
    print_addresses
    if ((runner)); then
        update_runner "$runner_ran"
    fi
}

cmd_backup() {
    (($# == 0)) || usage
    need_tools
    lock_home
    require_own_database
    pause_unit
    take_backup
}

cmd_restore() {
    (($# == 1)) || usage
    need_tools
    local source
    source=$(realpath -e -- "$1" 2>/dev/null) || fail "The backup $1 does not exist."
    [[ -f $source/backup.json && -f $source/postgres.tar.gz && -f $source/state.tar.gz ]] ||
        fail "$source holds no complete backup."
    jq -e '.version == 1' "$source/backup.json" >/dev/null 2>&1 ||
        fail "$source holds no backup record that this version reads."
    gzip -t -- "$source/postgres.tar.gz" "$source/state.tar.gz" 2>/dev/null ||
        fail "An archive in $source is damaged."
    tar -tzf "$source/postgres.tar.gz" 2>/dev/null | grep -Fx ./pgdata/PG_VERSION >/dev/null ||
        fail "$source holds no PostgreSQL data folder."
    lock_home
    require_own_database
    pause_unit
    # A restore that fails leaves the stack stopped, so that it never starts on partial data.
    resume_unit=0
    # A restore over a removed installation creates the state folder and the volume again.
    mkdir -p -m 0700 -- "$state" || fail "The state folder $state could not be created."
    offline /bin/sh -ec 'find /var/lib/postgresql/data /state -mindepth 1 -delete' &&
        offline tar -xzpf - -C /var/lib/postgresql/data <"$source/postgres.tar.gz" &&
        offline tar -xzpf - -C /state <"$source/state.tar.gz" ||
        fail "The restore did not finish; the data is incomplete. Run the restore of $source again."
    printf 'restored the stack %s from %s\n' "$name" "$source"
    if [[ -f $unit_file ]]; then
        printf 'starting %s\n' "$unit"
        start_unit
        print_addresses
    fi
}

cmd_remove() {
    (($# == 0)) || usage
    need_tools
    lock_home
    remove_backup_timer
    if [[ -e $unit_file ]]; then
        stop_units
        resume_unit=0
        manage_unit disable "$unit"
        rm -f -- "$unit_file" "$recover_unit_file" || fail "The unit file $unit_file could not be removed."
        manage_unit daemon-reload
    fi
    printf 'removed the user service %s and kept the data in %s and the volume %s\n' \
        "$unit" "$home_dir" "$volume"
}

cmd_runner() {
    [[ -f $settings ]] || fail "The settings file $settings is missing; run deploy/stack-service.sh install."
    runner_installer "$@"
}

(($# >= 1)) || usage
[[ $(id -u) != 0 ]] || fail 'stack-service.sh must run as the user who owns the stack, not as root.'
[[ $(uname -s) == Linux ]] || fail 'stack-service.sh runs the stack on Linux only; on macOS run deploy/install-runner.sh.'

here=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
source "$here/web-address.sh"
repo=${here%/deploy}
safe_path "$repo" || fail 'The checkout path holds a character that a unit file cannot carry.'

# The everyday ports. The old service keeps 8787 and 8788.
default_port=8790
default_https_port=8791
default_display_ports=8810-8829

name=${LGTM_STACK_NAME:-lgtm-stack}
[[ $name =~ ^[a-z0-9][a-z0-9-]{0,39}$ ]] ||
    fail 'LGTM_STACK_NAME holds lowercase letters, digits and dashes, at most 40.'
home_dir=${LGTM_STACK_HOME:-${XDG_STATE_HOME:-$HOME/.local/state}/$name}
safe_path "$home_dir" || fail 'LGTM_STACK_HOME must be an absolute path of plain characters.'
state=$home_dir/state
settings=$home_dir/stack.env
website_credential=$home_dir/website-admin.key
backups=$home_dir/backups
volume=${name}_pgdata
unit=$name.service
backup_timer=$name-backup.timer
unit_file=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/$unit
# The name of a stack holds no dot, so no other stack can have this unit.
recover_unit=$name.recover.service
recover_unit_file=${unit_file%/*}/$recover_unit

partial=''
resume_unit=0
unit_before=''
backup_dir=''
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

command=$1
shift
case $command in
    install) cmd_install "$@" ;;
    update) cmd_update "$@" ;;
    apply | recover) cmd_website "$command" "$@" ;;
    backup) cmd_backup "$@" ;;
    restore) cmd_restore "$@" ;;
    remove) cmd_remove "$@" ;;
    runner) cmd_runner "$@" ;;
    *) usage ;;
esac
