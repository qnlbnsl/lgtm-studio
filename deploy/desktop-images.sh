# Sourced by staging and by the unpacked desktop, from its deploy directory.
desktop_images() {
    local tag=$1 editor=$2 native=${3:-} refs ref details arch
    local valid='^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$'
    [[ $tag =~ $valid && $editor =~ $valid ]] || return 1
    export LGTM_IMAGE_TAG="$tag" LGTM_DESKTOP_EDITOR_TAG="$editor"
    printf '%s %s\n' "$tag" "$editor"
    refs=$(docker compose -f compose.yaml -f compose.desktop.yaml -f compose.prebuilt.yaml \
        --profile setup config --images | LC_ALL=C sort -u) || return 1
    for ref in "lgtm-server:$tag" "lgtm-web:$tag" "lgtm-review-browser:$tag" "lgtm-editor:$editor"; do
        grep -Fxq "$ref" <<< "$refs" || return 1
    done
    # A server image without the runner files cannot install the local runner.
    docker image inspect --format '{{json .Config.Env}}' "lgtm-server:$tag" 2>/dev/null |
        grep -F '"LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner"' >/dev/null || return 1
    while IFS= read -r ref; do
        details=$(docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$ref") || return 1
        [[ $details =~ ^sha256:[0-9a-f]{64}\ linux/(amd64|arm64)$ ]] || return 1
        arch=${details##*/}
        if [[ $ref == lgtm-editor:* ]]; then
            [[ $arch == amd64 ]] || return 1
        else
            native=${native:-$arch}
            [[ $arch == "$native" ]] || return 1
        fi
        printf '%s %s\n' "$ref" "$details"
    done <<< "$refs"
}
