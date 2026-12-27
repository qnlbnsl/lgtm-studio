#!/usr/bin/env bash
# Operator entry point in the extracted release. Keep data outside versioned files.
set +x
set -euo pipefail
umask 077
unset CDPATH

fail() { printf '%s\n' "$1" >&2; exit 1; }
usage() {
    cat >&2 <<'HELP'
Usage: ./server.sh init | start [--lan] --confirm | stop --confirm
       ./server.sh backup --confirm | restore BACKUP_DIRECTORY --confirm

init creates private settings in ../lgtm-data. It installs nothing.
start loads five images into Docker and creates or updates a dedicated Compose
project with persistent storage. Its containers restart with Docker. The website
and display ports listen on loopback. --lan exposes the website and plain
display ports on every interface, including unencrypted traffic.
stop removes the project's containers and networks and keeps all data.
backup stops the project and saves its databases, settings and keys privately.
restore loads the images and restores a trusted backup into a fresh installation.
HELP
    exit 2
}

action=${1:-}
binding=--loopback
case "$action:$#" in
    init:1) ;;
    start:3) [[ $2 == --lan && $3 == --confirm ]] || usage; binding=--lan ;;
    start:2|stop:2|backup:2) [[ $2 == --confirm ]] || usage ;;
    restore:3) [[ $3 == --confirm ]] || usage; backup=$(realpath -e -- "$2") ;;
    *) usage ;;
esac

cd -- "$(dirname -- "$0")"
here=$(pwd -P)
data=${here%/*}/lgtm-data
[[ $data != *,* ]] || fail 'Choose a parent directory without a comma.'
settings=$data/stack.env
state=$data/state
release="$(<VERSION) $(<REVISION)"
for key in "${!COMPOSE_@}" "${!LGTM_@}"; do unset "$key"; done
unset DOCKER_DEFAULT_PLATFORM

new_data() {
    mkdir -m 700 -- "$data" || fail 'Choose a new parent directory or reuse the existing settings.'
    printf 'lgtm-dedicated-%s\n' "$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')" >"$data/project"
}

if [[ $action == init ]]; then
    new_data
    password=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
    [[ ${#password} == 64 ]] || fail 'Could not create a random website password.'
    printf 'LGTM_WEB_PASSWORD=%s\nLGTM_WEB_PUBLIC_ORIGIN=\n' "$password" >"$settings"
    echo 'Open ../lgtm-data/stack.env privately for the website password. Review ./server.sh before starting.'
    exit 0
fi

for tool in docker jq flock curl python3 ip; do
    command -v "$tool" >/dev/null || fail "Install $tool before continuing. See server-setup.md."
done
[[ $(docker context inspect --format '{{.Endpoints.docker.Host}}') == unix://* ]] ||
    fail 'Choose a local Docker context. This stack uses local bind mounts.'
engine=$(docker version --format '{{.Server.Version}} {{.Server.Os}}/{{.Server.Arch}}') ||
    fail 'Start the local Docker Engine and check your Docker permissions.'
[[ $engine =~ ^([0-9]+)\.[^[:space:]]+\ linux/amd64$ && ${BASH_REMATCH[1]} -ge 28 ]] ||
    fail 'Use a local Docker Engine 28 or later on Linux amd64.'
compose_version=$(docker compose version --short)
[[ $compose_version =~ ^v?([0-9]+)\.([0-9]+) && ( ${BASH_REMATCH[1]} -gt 5 ||
    ( ${BASH_REMATCH[1]} -eq 5 && ${BASH_REMATCH[2]} -ge 5 ) ) ]] || fail 'Use Docker Compose 5.5 or later.'

valid_backup() {
    (cd -- "$1" && [[ $(<release) == "$2" ]] && sha256sum --check --status SHA256SUMS)
}

if [[ $action == restore ]]; then
    valid_backup "$backup" "$release" ||
        fail 'Use a complete backup with the matching server version and revision.'
    new_data
    cp -- "$backup/stack.env" "$settings"
    touch "$data/restoring"
fi

[[ -d $data && -O $data && ! -L $data && $(stat -c %a -- "$data") == 700 ]] ||
    fail 'Run ./server.sh init once. Keep the data directory private with mode 700.'
exec {lock}<"$data"
flock -n "$lock" || fail 'Another operation is in progress.'
[[ $action == restore || ! -e $data/restoring ]] || fail 'Restore did not finish. Keep the partial data offline.'
project=$(<"$data/project")
[[ $project =~ ^lgtm-dedicated-[0-9a-f]{24}$ ]] || fail 'The dedicated project name is missing or invalid.'
export COMPOSE_PROJECT_NAME=$project COMPOSE_ENV_FILES=$settings LGTM_STACK_STATE_DIR=$state
compose() { docker compose -f "$here/compose.yaml" "$@"; }
if [[ $action == stop ]]; then
    # Keep a stop available even when an edit broke the settings file.
    COMPOSE_ENV_FILES=/dev/null compose --profile '*' down
    exit 0
fi

[[ -f $settings && -O $settings && ! -L $settings && $(stat -c %a -- "$settings") == 600 ]] ||
    fail 'Keep stack.env private with mode 600.'
# Never source settings or include their values in errors. Restrict Compose to
# the generated settings and documented ports. Reject arbitrary overrides.
awk '
    /^[[:space:]]*(#|$)/ { next }
    /^LGTM_WEB_PASSWORD=[a-zA-Z0-9._~-]+$/ { passwords++; next }
    /^LGTM_WEB_PUBLIC_ORIGIN=(https:\/\/[a-z0-9.-]+(:[0-9]+)?)?$/ { next }
    /^LGTM_WEB_ADDRESS=(127[.]0[.]0[.]1|0[.]0[.]0[.]0)$/ { next }
    /^LGTM_WEB_(HTTPS_)?PORT=[0-9]+$/ { next }
    /^LGTM_DISPLAY_(PLAIN_)?PORTS=[0-9]+(-[0-9]+)?$/ { next }
    { invalid=1 }
    END { exit invalid || passwords != 1 }
' "$settings" || fail 'Check stack.env against server-setup.md.'
compose --profile '*' config --quiet >/dev/null 2>&1 || fail 'Check the settings in stack.env.'

# Never let Compose silently recreate half of a saved installation.
volume=${project}_pgdata
empty_start=false
if [[ -e $state || -L $state || -e $data/release || $action == backup ]]; then
    [[ -d $state && ! -L $state ]] || fail 'Restore the missing state directory and its matching volume.'
    # On the first attempt up.sh creates the website key before Docker runs
    # prepare. That attempt may be retried if Docker never created the volume.
    if ! docker volume inspect "$volume" >/dev/null 2>&1; then
        [[ ! -e $data/release || ( -f $data/initializing && ! -L $data/initializing ) ]] ||
            fail 'The matching PostgreSQL volume is missing.'
        # An inspect error is not proof of absence. Require a successful listing
        # and an empty state directory apart from the initial website key.
        volumes=$(docker volume ls --format '{{.Name}}') || fail 'Could not verify the PostgreSQL volume.'
        ! grep -Fxq "$volume" <<<"$volumes" || fail 'Could not inspect the existing PostgreSQL volume.'
        other=$(find "$state" -mindepth 1 -maxdepth 1 ! \( -name website-admin.key -type f \) -print -quit) ||
            fail 'Could not verify the initial state directory.'
        [[ -z $other ]] || fail 'The matching PostgreSQL volume is missing.'
        [[ $action == start ]] || fail 'No database was created. Retry start --confirm before making a backup.'
        empty_start=true
    fi
else
    volumes=$(docker volume ls --format '{{.Name}}')
    ! grep -Fxq "$volume" <<<"$volumes" || fail 'The volume exists without its matching state.'
fi

if [[ -f $data/release && $(<"$data/release") != "$release" ]]; then
    previous=$(<"$data/release")
    if [[ $empty_start == true ]]; then
        # Even before the first migration only a strictly newer release may replace this one.
        release_format='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*) [0-9a-f]{40}$'
        [[ $previous =~ $release_format && $release =~ $release_format ]] ||
            fail 'Could not verify the initial release version.'
    else
        [[ $action == start && -f $data/backed-up ]] &&
            valid_backup "$data/backups/$(<"$data/backed-up")" "$previous" ||
            fail 'First run backup --confirm from the current release.'
    fi
    [[ ${previous%% *} != "${release%% *}" ]] &&
        printf '%s\n' "${previous%% *}" "${release%% *}" | sort -V -C || fail 'Refusing to downgrade an existing workspace.'
fi

# Check the whole archive before Docker imports any tag. A different image
# under a release tag may belong to another installation on this host.
check_images() {
    local tag id platform pin actual
    missing=0
    while read -r tag id platform pin; do
        if actual=$(docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$tag" 2>/dev/null); then
            [[ $actual == "$id $platform" ]] || fail "A different image already uses $tag."
        else
            missing=1
        fi
    done <images.txt
}
sha256sum --check --status SHA256SUMS || fail 'The extracted release is incomplete or damaged.'
check_images
if ((missing)); then
    docker image load -i images.tar
    check_images
    ((missing == 0)) || fail 'The release images did not load.'
fi

offline() {
    local command=$1
    shift
    compose --profile setup run --rm --no-deps -T --entrypoint "$command" prepare "$@"
}

record_release() {
    printf '%s\n' "$release" >"$data/next-release"
    mv -T -- "$data/next-release" "$data/release"
}

case $action in
    start)
        rm -f -- "$data/backed-up"
        # A migration can run even if a later health check fails.
        # Keep an early failure retryable on this release even if Docker
        # never created the volume. A completed installation never gets this exception.
        if [[ ! -e $data/release ]]; then
            mkdir -p -m 700 -- "$state"
            touch "$data/initializing"
        fi
        record_release
        ./up.sh --no-build "$binding"
        rm -f -- "$data/initializing"
        ;;
    backup)
        compose --profile '*' down
        mkdir -p -- "$data/backups"
        part=$(mktemp -d -- "$data/backups/.partial.XXXXXXXX")
        trap 'rm -rf -- "$part"' EXIT
        offline tar -czf - -C /var/lib/postgresql/data . >"$part/postgres.tar.gz"
        offline tar -czf - -C /state . >"$part/state.tar.gz"
        tar -tzf "$part/postgres.tar.gz" | grep -Fx ./pgdata/PG_VERSION >/dev/null
        tar -tzf "$part/state.tar.gz" | grep -Fx ./bao/unseal.key >/dev/null
        cp -- "$settings" "$data/release" "$part/"
        (cd "$part" && sha256sum -- * >SHA256SUMS)
        target=$data/backups/$(date -u +%Y%m%dT%H%M%SZ)
        mv -T -- "$part" "$target"
        trap - EXIT
        printf '%s\n' "${target##*/}" >"$data/backed-up"
        printf 'The stack is stopped. Keep this backup private: %s\n' "$target"
        ;;
    restore)
        mkdir -m 700 -- "$state"
        offline tar -xzpf - -C /var/lib/postgresql/data <"$backup/postgres.tar.gz"
        offline /bin/sh -ec '
            owner=$(stat -c %u:%g /state)
            tar -xzpf - -C /state
            chown "$owner" /state /state/website-admin.key
        ' <"$backup/state.tar.gz"
        cp -- "$backup/release" "$data/release"
        rm -- "$data/restoring"
        echo 'The restored workspace is stopped. Keep the original offline before starting this one.'
        ;;
esac
