#!/usr/bin/env bash
# Bootstrap this desktop's own Compose project. The desktop checks the server's contract revision,
# and then runs this script again with "enroll" to enroll its runner on this computer.
set +x
set -euo pipefail
umask 077
data=$1
deploy=$2
case "$(uname -s)-$(uname -m)" in
    Linux-x86_64) platform=linux-amd64 ;;
    Linux-aarch64|Linux-arm64) platform=linux-arm64 ;;
    Darwin-arm64) platform=darwin-arm64 ;;
    *) echo 'This desktop has no packaged runner for its platform.' >&2; exit 1 ;;
esac
launcher=$(cd "$(dirname "$0")" && pwd -P)
cd "$deploy"
project=$(printf '%s' "$data" | openssl dgst -sha256 -r)
export COMPOSE_PROJECT_NAME="lgtm-desktop-${project:0:12}"
export COMPOSE_DISABLE_ENV_FILE=1 COMPOSE_ENV_FILES='' COMPOSE_PROFILES=''
export LGTM_STACK_STATE_DIR="$data/stack" LGTM_WEB_ADDRESS=127.0.0.1
export LGTM_WEB_PORT=18877 LGTM_WEB_HTTPS_PORT=18878
export LGTM_DISPLAY_PORTS=18890-18909 LGTM_DISPLAY_PLAIN_PORTS=18930-18949
# Build for the local engine. The editor alone uses its pinned x86-64 distribution.
unset DOCKER_DEFAULT_PLATFORM
phase() { printf 'Studio startup: %s\n' "$1" >&2; }

export LGTM_WEB_PUBLIC_ORIGIN=''
files=(-f "$deploy/compose.yaml" -f "$deploy/compose.desktop.yaml")
compose() { docker compose "${files[@]}" "$@"; }
prebuilt=false
if [[ ! -f $launcher/source-images.sh || -e compose.prebuilt.yaml || -e desktop.images ]]; then
    prebuilt=true
    phase 'checking the packaged desktop images'
    files+=(-f "$deploy/compose.prebuilt.yaml")
    if [[ ! -f compose.prebuilt.yaml || ! -f desktop.images ]] ||
        ! source ./desktop-images.sh ||
        ! read -r LGTM_IMAGE_TAG LGTM_DESKTOP_EDITOR_TAG < desktop.images ||
        ! installed=$(desktop_images "$LGTM_IMAGE_TAG" "$LGTM_DESKTOP_EDITOR_TAG" "${platform#*-}") ||
        [[ $installed != "$(cat desktop.images)" ]]; then
        echo 'The packaged desktop images are missing or do not match.' >&2
        exit 1
    fi
    export LGTM_IMAGE_TAG LGTM_DESKTOP_EDITOR_TAG
else
    source "$launcher/source-images.sh"
    select_source_revision
fi

mkdir -p -m 0700 "$data" "$data/bin" "$data/runner"
# Publish the password atomically so an interrupted first boot can be retried.
if [[ ! -f "$data/website.password" ]]; then
    openssl rand -hex 32 > "$data/website.password.new"
    mv -f "$data/website.password.new" "$data/website.password"
fi
IFS= read -r LGTM_WEB_PASSWORD < "$data/website.password"
[[ $LGTM_WEB_PASSWORD =~ ^[[:xdigit:]]{64}$ ]]
export LGTM_WEB_PASSWORD
if [[ ${3:-} == enroll ]]; then
    if [[ ! -f "$data/runner/identity.json" ]]; then
        touch "$data/approve-local"
        compose exec -T server lgtm-server join-token --hosts-server |
            env -u LGTM_WEB_PASSWORD LGTM_RUNNER_STATE_DIR="$data/runner" "$data/bin/lgtm-runner" join "http://127.0.0.1:$LGTM_WEB_PORT" -
    fi
    exit
fi
if ! $prebuilt; then
    phase 'checking the PostgreSQL image'
    compose pull --policy missing postgres
fi
phase 'preparing PostgreSQL files'
./stack-prepare.sh prepare-db
phase 'starting the PostgreSQL container'
compose up -d postgres
phase 'connecting to PostgreSQL'
./stack-prepare.sh reconcile-db
phase 'preparing the OpenBao seal'
./stack-prepare.sh seal
phase 'starting OpenBao'
compose up -d openbao
phase 'initializing OpenBao'
compose --profile setup run --rm --no-deps -T openbao-init
if ! $prebuilt; then prepare_source_images; fi
phase 'waiting for the local services to become healthy'
compose up -d --no-build --wait --wait-timeout 600 web
compose exec -T web cat /data/caddy/pki/authorities/local/root.crt > "$data/website.crt.new"
mv -f "$data/website.crt.new" "$data/website.crt"

phase 'starting the local runner'
# Only reuse a complete pair from this server image and host platform.
runner_stamp() {
    local binary digest
    printf '%s\n' "$platform"
    grep -F "lgtm-server:$LGTM_IMAGE_TAG " <<< "$installed" || return 1
    for binary in lgtm-runner lgtm-act; do
        [[ -f $data/bin/$binary && -x $data/bin/$binary && ! -L $data/bin/$binary ]] || return 1
        digest=$(openssl dgst -sha256 -r < "$data/bin/$binary") || return 1
        printf '%s\n' "${digest%% *}"
    done
}

install_runner() (
    # Finish both copies before replacing either existing program.
    temp=$(mktemp -d "$data/bin/install.XXXXXXXX")
    trap 'rm -rf "$temp"' EXIT
    for binary in lgtm-runner lgtm-act; do
        compose cp "server:/usr/local/share/lgtm-runner/$binary-$platform" "$temp/$binary"
        [[ -s $temp/$binary && -f $temp/$binary && ! -L $temp/$binary ]]
        chmod 0700 "$temp/$binary"
    done
    for binary in lgtm-runner lgtm-act; do
        mv -f "$temp/$binary" "$data/bin/$binary"
    done
    if $prebuilt; then
        runner_stamp > "$temp/installed"
        mv -f "$temp/installed" "$data/bin/desktop-installed"
    fi
)
stamp="$data/bin/desktop-installed"
if ! $prebuilt || [[ ! -f $stamp ]] || ! current=$(runner_stamp) || [[ $current != "$(cat "$stamp")" ]]; then
    install_runner
fi
