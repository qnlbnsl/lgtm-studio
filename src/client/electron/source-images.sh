# Checkout only. The staged app omits the source build and download paths.
select_source_revision() {
    # These paths are outside both Docker build contexts. Keep the existing stack
    # tag across desktop-only merges, including when the merge itself changed no inputs.
    stack_commit=$(git -C .. rev-list --first-parent -1 HEAD -- . \
        ':(exclude)src/client/electron' ':(exclude)src/client/packaging' ':(exclude)deploy/test' ':(exclude)docs')
    revision=$(git rev-parse --short=12 "${stack_commit:-HEAD}")
    export LGTM_IMAGE_TAG="desktop-$revision"
    export LGTM_BUILD_REVISION="$LGTM_IMAGE_TAG"
}

prepare_source_images() {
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
    # The interface belongs to the desktop. It is built into the profile once for each revision.
    if [[ ! -s $data/web/index.html || $(cat "$data/web.revision" 2>/dev/null) != "$LGTM_IMAGE_TAG" ]]; then
        phase 'building the interface'
        rm -rf -- "$data/web.new"
        bash ../src/client/packaging/interface.sh "$data/web.new"
        rm -rf -- "$data/web"
        mv -- "$data/web.new" "$data/web"
        printf '%s\n' "$LGTM_IMAGE_TAG" > "$data/web.revision"
    fi
    set --
    for service in server web editor review-browser; do
        tag=$LGTM_IMAGE_TAG
        if [[ $service == editor ]]; then tag=$LGTM_DESKTOP_EDITOR_TAG; fi
        # A cached server image without the runner files is built again.
        if [[ $service == editor && -n $editor_changes ]] ||
            { [[ $service == server ]] && ! docker image inspect --format '{{json .Config.Env}}' "lgtm-server:$tag" 2>/dev/null |
                    grep -F '"LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner"' >/dev/null; } || ! docker image inspect "lgtm-$service:$tag" >/dev/null 2>&1; then
            set -- "$@" "$service"
        fi
    done
    if (( $# )); then
        phase 'building missing Studio images'
        compose -f compose.build.yaml --progress plain build "$@"
    fi
}
