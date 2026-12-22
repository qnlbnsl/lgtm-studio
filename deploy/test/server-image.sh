#!/usr/bin/env bash
# This suite builds both server stages from a tracked snapshot with decoy credentials.
set -u -o pipefail
export LC_ALL=C

source "$(dirname -- "${BASH_SOURCE[0]}")/web-testlib.sh"
golang=golang:1.26.11-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab
distroless=gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
work=$(mktemp -d) || exit 1
project=lgtm-s2w-$(web_fixture_random 8)
build_image=$project:build
server_image=$project:runtime
snapshot=$work/checkout
dockerfile=deploy/server.Dockerfile
server_main=src/server/cmd/lgtm-server/main.go
revision=$(git -C "$web_root" rev-parse HEAD) || exit 1
revision=${revision:0:12}
export BUILDX_CONFIG=$work/buildx
web_passed=0 web_failed=0

cleanup() {
    docker rm -fv "$project-scan" "$project-shell" "$project-password" >/dev/null 2>&1 || true
    for image in "$build_image" "$server_image"; do
        if docker image inspect "$image" >/dev/null 2>&1; then
            docker image rm "$image" >/dev/null 2>&1 || true
        fi
    done
    rm -rf -- "$work"
}
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

server_image_bases_are_pinned() {
    local bases
    bases=$(awk 'toupper($1) == "FROM" { print $2, tolower($3), $4 }' "$web_root/$dockerfile") || return 1
    [[ $bases == "$golang as build"$'\n'"$distroless as runtime" ]]
}

server_image_context_is_allow_listed() {
    local actual
    actual=$(sed -E '/^[[:space:]]*(#|$)/d' "$web_root/$dockerfile.dockerignore") || return 1
    # The client and its installer are built and copied into the image (issue 1661).
    [[ $actual == $'*\n!go.mod\n!go.sum\n!src/server/**\n!src/internal/platform/**\n!src/internal/addonpkg/**\n!src/contracts/schemas/**\n!third_party/lgtm-studio-plugins/**\n!src/contracts/gen/go/**\n!src/contracts/registryhome/**\n!src/contracts/sessionbackup/**\n!src/contracts/clientupdate/**\n!src/contracts/agentcapacity/**\n!src/contracts/commandrole/**\n!src/contracts/browsercommand/**\n!src/contracts/managedfiles/**\n!src/contracts/importdestination/**\n!src/contracts/importpaths/**\n!src/contracts/linkrevision/**\n!src/contracts/webaddress/**\n!src/client/**\n!src/screening/**\n!src/debuglog/**\n!deploy/install-client.sh\n!deploy/lgtm-client.service\n!deploy/dev.lgtmstudio.client.plist\n!deploy/act.sha256\n**/*_test.go\n!third_party/acp_registry/**\n!tools/ui-capture/embed.go\n!tools/ui-capture/studio.mjs\n!tools/ui-capture/lib/capture.js\n!tools/ui-capture/lib/compare-all.mjs\n!tools/ui-capture/lib/compare-local.mjs\n!tools/ui-capture/lib/png.mjs\n!tools/ui-capture/lib/regions.mjs' ]]
}

# The exact allow-list above protects the build from extra inputs. Independently
# verify that every local Go dependency of every shipped binary is included.
server_image_includes_dependencies() (
    cd "$web_root" || exit 1
    export CGO_ENABLED=0 GOMAXPROCS=4
    local platform dir rule prefix included file
    local -a targets
    for platform in linux/amd64 linux/arm64 darwin/arm64; do
        targets=(./src/client/cmd/lgtm-client)
        if [[ $platform == linux/amd64 ]]; then targets+=(./src/server/cmd/lgtm-server); fi
        GOOS=${platform%/*} GOARCH=${platform#*/} go list -buildvcs=false -deps \
            -f '{{if and .Module .Module.Main}}{{.Dir}}{{end}}' "${targets[@]}" >"$work/dependencies" || exit 1
        while IFS= read -r dir; do
            dir=${dir#"$web_root/"}
            included=false
            while IFS= read -r rule; do
                [[ $rule == '!'*'/**' ]] || continue
                prefix=${rule:1:-3}
                if [[ $dir == "$prefix" || $dir == "$prefix/"* ]]; then included=true; break; fi
            done <"$dockerfile.dockerignore"
            # A package may instead be allowed file by file: every non-test Go file of it is listed.
            if [[ $included != true ]]; then
                included=true
                for file in "$dir"/*.go; do
                    [[ $file == *_test.go ]] && continue
                    grep -qxF "!$file" "$dockerfile.dockerignore" || { included=false; break; }
                done
            fi
            if [[ $included != true ]]; then
                printf 'The %s image context excludes %s.\n' "$platform" "$dir" >&2
                exit 1
            fi
        done <"$work/dependencies"
    done
)

build_images() {
    [[ -f $web_root/$dockerfile && -f $web_root/$dockerfile.dockerignore ]] || return 1
    [[ -f $web_root/$server_main ]] && git -C "$web_root" ls-files --error-unmatch "$server_main" >/dev/null 2>&1 ||
        { printf '  The image checks require the tracked server entry point from Server item 9.\n' >&2; return 1; }

    mkdir -p "$snapshot/deploy/.state" || return 1
    (
        cd "$web_root" || exit 1
        git ls-files -z -- . ':(exclude).env' ':(exclude)deploy/.env' ':(exclude)deploy/.state/**' |
            tar -c --ignore-failed-read --no-recursion --null -T - |
            tar -xf - -C "$snapshot"
    ) || return 1
    # The Dockerfile and its ignore file can be new when the builder runs this suite.
    cp -- "$web_root/$dockerfile" "$web_root/$dockerfile.dockerignore" "$snapshot/deploy/" || return 1
    local path marker
    for path in deploy/.env "deploy/.state/sentinel-$(web_fixture_random 8)"; do
        marker=$(web_fixture_random 16) || return 1
        [[ $marker =~ ^[0-9a-f]{32}$ ]] || return 1
        printf '%s\n' "$marker" >>"$work/markers"
        printf '%s\n' "$marker" >"$snapshot/$path"
    done
    docker build --build-arg "LGTM_BUILD_REVISION=$revision" --target build --tag "$build_image" --file "$snapshot/$dockerfile" "$snapshot" >"$work/build.log" 2>&1 &&
        docker build --build-arg "LGTM_BUILD_REVISION=$revision" --tag "$server_image" --file "$snapshot/$dockerfile" "$snapshot" >"$work/runtime.log" 2>&1
}

server_image_leaves_out_state() {
    ((built)) || return 1
    local files layers layer
    local -a statuses
    files=$(docker run --rm --name "$project-scan" --network none -i --entrypoint sh "$build_image" -ec '
        find / -xdev -name "sentinel-*" -print
        test -f "$PWD/go.mod"
        test -x /out/lgtm-server
        status=0
        grep -r -F -f /dev/stdin "$PWD" >/dev/null || status=$?
        test "$status" = 1
    ' <"$work/markers") || return 1
    [[ -z $files ]] || return 1
    docker save -o "$work/image.tar" "$server_image" || return 1
    grep -aFf "$work/markers" "$work/image.tar" >/dev/null
    [[ $? == 1 ]] || return 1

    # The saved image can contain compressed layers.
    layers=$(tar -xOf "$work/image.tar" manifest.json | jq -er '.[0].Layers[]') || return 1
    while IFS= read -r layer; do
        tar -xf "$work/image.tar" -C "$work" "$layer" || return 1
        tar -xOf "$work/$layer" | grep -aFf "$work/markers" >/dev/null
        statuses=("${PIPESTATUS[@]}")
        [[ ${statuses[*]} == '0 1' ]] || return 1
    done <<<"$layers"
}

# The server program, and the client programs and installer files that the server hands out to
# machines without a checkout (issue 1661).
server_image_files=$'usr/local/bin/lgtm-server
usr/local/share/lgtm-client/dev.lgtmstudio.client.plist
usr/local/share/lgtm-client/install-client.sh
usr/local/share/lgtm-client/lgtm-act-darwin-arm64
usr/local/share/lgtm-client/lgtm-act-linux-amd64
usr/local/share/lgtm-client/lgtm-act-linux-arm64
usr/local/share/lgtm-client/lgtm-client-darwin-arm64
usr/local/share/lgtm-client/lgtm-client-linux-amd64
usr/local/share/lgtm-client/lgtm-client-linux-arm64
usr/local/share/lgtm-client/lgtm-client.service'

server_image_adds_only_the_server_program() {
    ((built)) || return 1
    local base_layers runtime_layers added_layers layer entries
    local paths='' archive=$work/runtime-layers.tar
    if ! docker image inspect "$distroless" >/dev/null 2>&1; then
        # The base image is public, so pull it without the host's registry credential helpers.
        mkdir -p "$work/registry" || return 1
        printf '%s\n' '{"auths":{"gcr.io":{}}}' >"$work/registry/config.json"
        local engine
        engine=$(docker info --format '{{.ID}}') || return 1
        [[ $(docker --config "$work/registry" info --format '{{.ID}}') == "$engine" ]] || return 1
        docker --config "$work/registry" pull "$distroless" >/dev/null || return 1
    fi
    base_layers=$(docker image inspect --format '{{json .RootFS.Layers}}' "$distroless") || return 1
    runtime_layers=$(docker image inspect --format '{{json .RootFS.Layers}}' "$server_image") || return 1
    if ! jq -e --argjson base "$base_layers" '
        ($base | length) > 0 and .[0:($base | length)] == $base
    ' <<<"$runtime_layers" >/dev/null; then
        printf '  The runtime image does not start with the pinned base layers.\n' >&2
        return 1
    fi

    docker save -o "$archive" "$server_image" || return 1
    added_layers=$(tar -xOf "$archive" manifest.json |
        jq -r --argjson base "$base_layers" '.[0].Layers[($base | length):][]') || return 1
    while IFS= read -r layer; do
        [[ -n $layer ]] || continue
        tar -xOf "$archive" -- "$layer" >"$work/runtime-layer.tar" || return 1
        # A copy may create parent directories. Every other entry counts, including deletions.
        entries=$(tar -tvf "$work/runtime-layer.tar" --numeric-owner --quoting-style=escape |
            awk '
                $1 ~ /^d/ { next }
                $1 ~ /^-/ && NF == 6 { sub(/^\.\//, "", $6); print $6; next }
                { print "<unexpected archive entry>" }
            ') || return 1
        [[ -z $entries ]] || paths+="$entries"$'\n'
    done <<<"$added_layers"
    if [[ $(sort <<<"${paths%$'\n'}") != "$server_image_files" ]]; then
        printf '  The server program and the files it hands out must be the only files added to the pinned base.\n' >&2
        return 1
    fi
}

server_image_runs_unprivileged() {
    ((built)) && docker image inspect "$server_image" |
        jq -e '.[0].Config |
            .User == "10001:10001" and .Entrypoint == ["/usr/local/bin/lgtm-server"]
            and ((.Cmd // []) == [])
            and (.Env | index("LGTM_CLIENT_DOWNLOADS=/usr/local/share/lgtm-client") != null)' >/dev/null
}

server_image_client_names_its_revision() {
    ((built)) || return 1
    local arch version
    case $(uname -m) in
        x86_64) arch=amd64 ;;
        aarch64) arch=arm64 ;;
        *) return 1 ;;
    esac
    version=$(docker run --rm --network none --entrypoint "/usr/local/share/lgtm-client/lgtm-client-linux-$arch" "$server_image" version) || return 1
    if [[ $version != "0.0.0-$revision" ]]; then
        printf '  The served client reports %s, expected 0.0.0-%s.\n' "$version" "$revision" >&2
        return 1
    fi
}

server_image_has_no_shell() {
    ((built)) || return 1
    local output status=0
    output=$(docker run --rm --name "$project-shell" --network none --entrypoint /bin/sh "$server_image" -c true 2>&1) ||
        status=$?
    [[ $status != 0 && $output == *'/bin/sh'* && $output == *'no such file or directory'* ]]
}

server_image_refuses_without_password() {
    ((built)) || return 1
    local output status=0
    output=$(timeout 10 docker run --rm --name "$project-password" --network none \
        --read-only --cap-drop ALL "$server_image" 2>&1) || status=$?
    ((status != 0 && status < 124)) && [[ $output == *LGTM_WEB_PASSWORD* ]]
}

web_check server_image_bases_are_pinned
web_check server_image_context_is_allow_listed
web_check server_image_includes_dependencies
if [[ ${1:-} == --context-only ]]; then web_finish; exit $?; fi
trap cleanup EXIT
built=0
if build_images; then
    built=1
else
    for log in "$work/build.log" "$work/runtime.log"; do
        [[ ! -f $log ]] || tail -n 12 "$log" >&2
    done
fi
web_check server_image_leaves_out_state
web_check server_image_adds_only_the_server_program
web_check server_image_runs_unprivileged
web_check server_image_client_names_its_revision
web_check server_image_has_no_shell
web_check server_image_refuses_without_password
web_finish
