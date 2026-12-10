#!/usr/bin/env bash
# This check proves that the stack can name a folder of workflow files (design of 2026-12-01 on
# teams, tasks and the build loop, choice 11). It needs the Docker command line with Compose, and
# no Docker daemon: Compose renders the model, and a stand-in docker command takes the one
# container run of stack-prepare.sh. It starts no container.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
work=$(mktemp -d) || exit 1
state=$work/state
passed=0
failed=0

cleanup() { rm -rf -- "$work"; }
trap cleanup EXIT

check() {
    if "$1"; then
        printf 'PASS [%s]\n' "$1"
        ((passed += 1))
    else
        printf 'FAIL [%s]\n' "$1"
        ((failed += 1))
    fi
}

# The server's settings name the folder, and the folder of the state directory is bound read-write
# at that path, so that a save of the service's workflow override from the website reaches it.
server_names_the_folder() {
    local model
    model=$(LGTM_STACK_STATE_DIR=$state COMPOSE_ENV_FILES=/dev/null \
        docker compose -f "$root/deploy/compose.yaml" -p lgtm-workflows-check config --format json) ||
        return 1
    jq -e --arg source "$state/workflows" '
        .services.server
        | .environment.LGTM_WORKFLOWS_FOLDER == "/etc/lgtm/workflows"
        and ([.volumes[] | select(.target == "/etc/lgtm/workflows")] == [{
            type: "bind", source: $source, target: "/etc/lgtm/workflows",
            bind: {create_host_path: false}}])
    ' <<<"$model" >/dev/null
}

stand_in_docker() {
    mkdir -p -- "$work/bin" || return 1
    # macOS chmod treats every argument after the mode as a file name.
    cat >"$work/bin/chmod" <<'SH'
#!/bin/sh
mode=$1
shift
for file do
    [ "$file" != -- ] || { echo 'chmod: --: No such file or directory' >&2; exit 1; }
done
exec /bin/chmod "$mode" "$@"
SH
    chmod +x "$work/bin/chmod" || return 1
    printf '#!/bin/sh\nexit 0\n' >"$work/bin/docker" && chmod +x "$work/bin/docker"
}

prepare_db() {
    PATH=$work/bin:$PATH LGTM_STACK_STATE_DIR=$state COMPOSE_FILE='' \
        LGTM_STACK_COMPOSE_SNAPSHOT='' "$root/deploy/stack-prepare.sh" prepare-db
}

# The preparation makes the folder as the owner of the state directory, writable by its group. A
# later preparation keeps the owner's files and makes the folder writable by the group again.
preparation_makes_the_folder() {
    stand_in_docker && prepare_db || return 1
    [[ -d $state/workflows && ! -L $state/workflows ]] &&
        [[ $(stat -c '%u %a' "$state/workflows") == "$(id -u) 775" ]] || return 1
    printf '{}\n' >"$state/workflows/build-loop.json" && chmod 0700 "$state/workflows" &&
        prepare_db && [[ -f $state/workflows/build-loop.json ]] &&
        [[ $(stat -c '%a' "$state/workflows") == 775 ]]
}

# The prepare container gives the folder to the owner of the state directory and the group of the
# server's user 10001, and refuses a link. The stand-in docker command does not run the container,
# so this runs the script's own function as root of a user namespace, where group 10001 exists.
container_gives_the_folder_to_the_server() {
    local functions box
    functions=$(sed -n -e '/^fail() {/,/^}/p' -e '/^prepare_workflows_group() {/,/^}/p' \
        "$root/deploy/stack-prepare.sh")
    box=$work/container && mkdir -p -- "$box/state" || return 1
    # shellcheck disable=SC2016
    unshare --map-root-user --map-auto sh -euc "$functions"'
        umask 077
        prepare_workflows_group "$1"
        [ "$(stat -c "%u:%g %a" "$1/workflows")" = "0:10001 775" ]
        rmdir -- "$1/workflows" && ln -s -- /tmp "$1/workflows"
        ! (prepare_workflows_group "$1") 2>/dev/null
        [ "$(stat -c %g /tmp)" != 10001 ]
    ' prepare "$box/state"
}

# A link in place of the folder is refused, as a link in place of the state directory is.
preparation_refuses_a_link() {
    rm -rf -- "$state/workflows" && mkdir -p -- "$work/elsewhere" &&
        ln -s -- "$work/elsewhere" "$state/workflows" || return 1
    ! prepare_db 2>/dev/null
}

command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1 ||
    { printf 'Docker Compose is missing.\n'; exit 2; }
command -v jq >/dev/null 2>&1 || { printf 'jq is missing.\n'; exit 2; }

check server_names_the_folder
check preparation_makes_the_folder
check preparation_refuses_a_link
if unshare --map-root-user --map-auto true 2>/dev/null; then
    check container_gives_the_folder_to_the_server
else
    printf 'SKIP [container_gives_the_folder_to_the_server]: no user namespace with subordinate IDs\n'
fi
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
