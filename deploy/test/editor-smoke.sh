#!/usr/bin/env bash
# Build a private editor image and exercise its browser integration on an HTTPS frame.
set +x
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
cd "$root"
work=$(mktemp -d /tmp/lgtm-editor-smoke.XXXXXXXX)
project="lgtm-editor-${work##*.}"
project=${project,,}
export LGTM_IMAGE_TAG=$project
export LGTM_STACK_STATE_DIR=$work/state
export COMPOSE_ENV_FILES=$work/empty.env
unset COMPOSE_FILE
touch "$COMPOSE_ENV_FILES"

compose() { docker compose -p "$project" -f deploy/compose.yaml -f "$work/compose.yaml" "$@"; }
cleanup() {
    compose down --remove-orphans >/dev/null 2>&1 || true
    docker image rm "lgtm-editor:$project" >/dev/null 2>&1 || true
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

cat >"$work/compose.yaml" <<'YAML'
services:
  editor:
    networks: [app, edge]
    ports:
      - target: 8080
        host_ip: 127.0.0.1
YAML

compose build editor
compose up -d --wait --wait-timeout 90 --no-build --no-deps editor
editor=$(compose port editor 8080)
openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days 1 -subj /CN=127.0.0.1 \
    -addext subjectAltName=IP:127.0.0.1 -keyout "$work/key.pem" -out "$work/cert.pem" >/dev/null 2>&1
node deploy/test/editor-smoke-browser.mjs "http://$editor" "$work"
