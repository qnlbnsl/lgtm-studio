#!/usr/bin/env bash
# Build from a checkout without putting generated content in the source tree.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
source_ref=$(sed -n 's/^        openpencil: //p' deploy/compose.yaml)
docker buildx build --platform linux/amd64 -f deploy/editor.Dockerfile --target worker-archive \
    --build-context "openpencil=$source_ref" \
    --build-context integration=deploy/editor \
    --build-context openpencil_adapter=deploy/openpencil-tools \
    --output "type=local,dest=$work" third_party/open-pencil
jq -n --arg archive "$work/worker.tar.gz" \
    '{Replace:{"src/runner/internal/designsession/worker.tar.gz":$archive}}' >"$work/overlay.json"
CGO_ENABLED=0 go build -tags openpencil -overlay "$work/overlay.json" "$@" ./src/runner/cmd/lgtm-runner
