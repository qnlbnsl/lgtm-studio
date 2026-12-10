#!/usr/bin/env bash
# Bootstrap this desktop's own Compose project and enroll its host client.
set +x
set -euo pipefail
umask 077
data=$1
deploy=$2
case "$(uname -s)-$(uname -m)" in
    Linux-x86_64) platform=linux-amd64 ;;
    Linux-aarch64|Linux-arm64) platform=linux-arm64 ;;
    Darwin-arm64) platform=darwin-arm64 ;;
    *) echo 'This desktop has no packaged client for its platform.' >&2; exit 1 ;;
esac
mkdir -p -m 0700 "$data" "$data/bin" "$data/client"
cd "$deploy"
project=$(printf '%s' "$data" | openssl dgst -sha256 -r)
export COMPOSE_PROJECT_NAME="lgtm-desktop-${project:0:12}"
export COMPOSE_DISABLE_ENV_FILE=1 COMPOSE_ENV_FILES='' COMPOSE_PROFILES=''
export LGTM_STACK_STATE_DIR="$data/stack" LGTM_WEB_ADDRESS=127.0.0.1
export LGTM_WEB_PORT=18877 LGTM_WEB_HTTPS_PORT=18878
export LGTM_DISPLAY_PORTS=18890-18909 LGTM_DISPLAY_PLAIN_PORTS=18930-18949
revision=$(git rev-parse --short=12 HEAD)
export LGTM_WEB_PUBLIC_ORIGIN='' LGTM_IMAGE_TAG="desktop-$revision"
export LGTM_BUILD_REVISION="$LGTM_IMAGE_TAG"
# Build for the local engine. The editor alone uses its pinned x86-64 distribution.
unset DOCKER_DEFAULT_PLATFORM
compose() { docker compose -f "$deploy/compose.yaml" -f "$deploy/compose.desktop.yaml" "$@"; }
phase() { printf 'Studio startup: %s\n' "$1" >&2; }

# Publish the password atomically so an interrupted first boot can be retried.
if [[ ! -f "$data/website.password" ]]; then
    openssl rand -hex 32 > "$data/website.password.new"
    mv -f "$data/website.password.new" "$data/website.password"
fi
IFS= read -r LGTM_WEB_PASSWORD < "$data/website.password"
[[ $LGTM_WEB_PASSWORD =~ ^[[:xdigit:]]{64}$ ]]
export LGTM_WEB_PASSWORD
phase 'checking the PostgreSQL image'
compose pull --policy missing postgres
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
if ! docker image inspect "lgtm-server:$LGTM_IMAGE_TAG" "lgtm-editor:$LGTM_IMAGE_TAG" "lgtm-web:$LGTM_IMAGE_TAG" >/dev/null 2>&1; then
    phase 'building the website, server and editor'
    compose --progress plain build server web editor
fi
phase 'waiting for the local services to become healthy'
compose up -d --no-build --wait --wait-timeout 600 web
compose exec -T web cat /data/caddy/pki/authorities/local/root.crt > "$data/website.crt.new"
mv -f "$data/website.crt.new" "$data/website.crt"

phase 'starting the local client'
for binary in lgtm-client lgtm-act; do
    compose cp "server:/usr/local/share/lgtm-client/$binary-$platform" "$data/bin/$binary.new"
    chmod 0700 "$data/bin/$binary.new"
    mv -f "$data/bin/$binary.new" "$data/bin/$binary"
done
if [[ ! -f "$data/client/identity.json" ]]; then
    touch "$data/approve-local"
    compose exec -T server lgtm-server join-token --hosts-server |
        env -u LGTM_WEB_PASSWORD LGTM_CLIENT_STATE_DIR="$data/client" "$data/bin/lgtm-client" join "http://127.0.0.1:$LGTM_WEB_PORT" -
fi
