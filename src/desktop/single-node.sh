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
# These paths are outside both Docker build contexts. Keep the existing stack
# tag across desktop-only merges, including when the merge itself changed no inputs.
stack_commit=$(git -C .. rev-list --first-parent -1 HEAD -- . \
    ':(exclude)src/desktop' ':(exclude)deploy/test' ':(exclude)docs')
revision=$(git rev-parse --short=12 "${stack_commit:-HEAD}")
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
phase 'preparing the OpenPencil editor image'
# The editor is built for linux/amd64 on every desktop. Reuse the verified
# image across Studio revisions that have identical editor build inputs.
editor_inputs=(editor.Dockerfile editor openpencil-tools ../third_party/open-pencil)
editor_key=$({
    git ls-tree HEAD -- "${editor_inputs[@]}"
    sed -n '/^  editor:$/,/^    image:/p' compose.yaml | sed '$d'
} | git hash-object --stdin)
editor_id=sha256:b338bb6e929994a9427ff4f17c4dc16dcd8a06bdc846ac07d14aadf5cba6bc62
editor_changes=$(git status --porcelain --untracked-files=all -- "${editor_inputs[@]}")
export LGTM_DESKTOP_EDITOR_TAG="inputs-$editor_key"
if [[ -z $editor_changes ]]; then
    if [[ $editor_key == 7a5419a1c6a63bdcc429ce89ecadc1e91a4eb345 ]]; then
        if ! docker image inspect "$editor_id" >/dev/null 2>&1; then
            (
                phase 'downloading the prebuilt OpenPencil editor'
                archive=$(mktemp "$data/editor-image.XXXXXXXX")
                trap 'rm -f "$archive"' EXIT
                curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
                    --retry 3 --connect-timeout 20 --output "$archive" \
                    https://github.com/qnlbnsl/lgtm-studio/releases/download/editor-7a5419a1c6a6/editor-linux-amd64.tar.gz
                phase 'verifying and loading the OpenPencil editor'
                digest=$(openssl dgst -sha256 -r < "$archive")
                if [[ ${digest%% *} != a6dd262584464e39f1b75ca49f4ccf85cee500814ea5d70b11ec772273ca64cc ]]; then
                    echo 'The downloaded editor archive failed its checksum check.' >&2
                    exit 1
                fi
                docker image load --input "$archive"
            )
        fi
        docker image tag "$editor_id" "lgtm-editor:$LGTM_DESKTOP_EDITOR_TAG"
    fi
else
    LGTM_DESKTOP_EDITOR_TAG="$LGTM_IMAGE_TAG-dirty"
fi
set --
for service in server web editor; do
    tag=$LGTM_IMAGE_TAG
    if [[ $service == editor ]]; then tag=$LGTM_DESKTOP_EDITOR_TAG; fi
    if [[ $service == editor && -n $editor_changes ]] || ! docker image inspect "lgtm-$service:$tag" >/dev/null 2>&1; then
        set -- "$@" "$service"
    fi
done
if (( $# )); then
    phase 'building missing Studio images'
    compose --progress plain build "$@"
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
