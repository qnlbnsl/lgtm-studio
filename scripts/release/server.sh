#!/usr/bin/env bash
# Run on a clean Linux amd64 release worker. Keep the public archive, the desktop
# resources and the smoke test's private state separate throughout the build.
set +x
set -euo pipefail
unset CDPATH
export LC_ALL=C DOCKER_DEFAULT_PLATFORM=linux/amd64
for key in "${!COMPOSE_@}" "${!LGTM_@}"; do unset "$key"; done
export COMPOSE_DISABLE_ENV_FILE=1

fail() { printf 'Server release: %s\n' "$*" >&2; exit 1; }
required() {
    local path
    for path; do
        [[ -f $path && -s $path && ! -L $path ]] || fail "Missing or invalid file $path"
    done
}

[[ $# == 4 && $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ && $2 =~ ^[0-9a-f]{40}$ ]] ||
    fail 'Usage: server.sh vX.Y.Z FULL_REVISION OUTPUT_DIRECTORY ASSETS_DIRECTORY'
version=$1 revision=$2 output=$3 assets=$4
for dir in "$output" "$assets"; do
    [[ $dir == /* && -d $dir && ! -L $dir && -z $(ls -A -- "$dir") ]] ||
        fail 'Provide two absolute, empty output directories.'
done
[[ ! $output -ef $assets ]] || fail 'The output directories must be distinct.'
root=$(cd -- "$(dirname -- "$0")/../.." && pwd -P)
cd "$root"
required deploy/package-server.sh deploy/server-setup.md

work=$(mktemp -d)
artifact=LGTM-Studio-server-linux-amd64.tar.gz
bundle=$work/lgtm-server-$version
static=$work/static
runners=$static/runner-downloads
container=''
cleanup() {
    if [[ -n $container ]]; then docker rm -v "$container" >/dev/null || true; fi
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# deploy owns all build contexts, image pins, packaging and upgrade instructions.
bash deploy/package-server.sh "$version" "$revision" "$work/$artifact"
required "$work/$artifact"
(( $(stat -c %s "$work/$artifact") < 2147483648 )) || fail 'The server download must be smaller than 2 GiB.'
tar -xzf "$work/$artifact" -C "$work"
cd "$bundle"
required VERSION REVISION server-setup.md compose.yaml server.sh images.tar images.txt SHA256SUMS
[[ $(<VERSION) == "$version" && $(<REVISION) == "$revision" ]] || fail 'The archive names another build.'
cmp server-setup.md "$root/deploy/server-setup.md"
sha256sum --strict --check --quiet SHA256SUMS

# A warm builder can hide a missing image. Check the saved tags before loading.
images=(lgtm-{server,web,editor,review-browser,postgres,openbao}:"$version")
tar -xOf images.tar manifest.json | jq -e --args '
    [.[] | .RepoTags[]? | sub("^docker.io/library/"; "")] | sort == ($ARGS.positional | sort)
' "${images[@]}" >/dev/null || fail 'The saved images do not match the release tags.'
docker load --input images.tar
for image in "${images[@]}"; do
    platform=$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$image")
    [[ $platform == linux/amd64 ]] || fail "Unexpected platform for $image ($platform)"
done

# Copy from stopped containers so the desktop receives the same build as Compose.
extract() {
    container=$(docker create --pull never --network none "lgtm-$1:$version")
    shift
    while (( $# )); do
        mkdir "$static/$2"
        docker cp "$container:$1/." "$static/$2"
        shift 2
    done
    docker rm -v "$container" >/dev/null
    container=''
}
mkdir "$static"
extract editor /srv/editor editor /usr/share/lgtm-editor-provenance editor-provenance
extract server /usr/local/share/lgtm-runner runner-downloads
[[ -z $(find "$static" ! -type d ! -type f -print -quit) ]] || fail 'Desktop assets must be regular files.'
required "$static"/editor/index.html "$static"/editor/THIRD-PARTY-NOTICES.md \
    "$static"/editor-provenance/{OpenPencil-LICENSE,source.json,distribution.sha256,font-licences/*-OFL.txt} \
    "$runners"/{install-runner.sh,lgtm-runner.service,dev.lgtmstudio.runner.plist}
cmp "$static/editor-provenance/OpenPencil-LICENSE" "$root/third_party/open-pencil/LICENSE"
# The editor Dockerfile records checksums relative to the build directory.
ln -s "$static/editor" "$work/dist"
(cd "$work" && sha256sum --strict --check --quiet "$static/editor-provenance/distribution.sha256")

for binary in "$runners"/lgtm-{runner,act}-{linux-amd64,linux-arm64,darwin-arm64}; do
    required "$binary"
    kind=$(file -b "$binary")
    case "${binary##*/}:$kind" in
        *-linux-amd64:ELF*'x86-64'*|*-linux-arm64:ELF*'aarch64'*|*-darwin-arm64:Mach-O*'arm64'*) ;;
        *) fail "Wrong binary format for $binary ($kind)" ;;
    esac
done
runner_version=$(docker run --pull never --rm --network none \
    --entrypoint /usr/local/share/lgtm-runner/lgtm-runner-linux-amd64 "lgtm-server:$version" version)
[[ $runner_version == "0.0.0-$revision" ]] || fail 'The Linux runner names another revision.'

# Follow the operator's path in an unpacked copy outside the checkout. Never
# export the generated credentials or include the installation in a download.
smoke() (
    # shellcheck source=deploy/test/web-testlib.sh
    source "$root/deploy/test/web-testlib.sh"
    ports=$(test_display_ports 6)
    first=${ports%-*}
    data=$work/lgtm-data
    ./server.sh init >/dev/null
    required "$data/project" "$data/stack.env"
    web_project=$(<"$data/project")
    [[ $web_project =~ ^lgtm-dedicated-[0-9a-f]{24}$ ]] || fail 'Invalid smoke project name.'
    {
        printf 'LGTM_WEB_PORT=%s\nLGTM_WEB_HTTPS_PORT=%s\n' "$first" "$((first+1))"
        printf 'LGTM_DISPLAY_PORTS=%s-%s\n' "$((first+2))" "$((first+3))"
        printf 'LGTM_DISPLAY_PLAIN_PORTS=%s-%s\n' "$((first+4))" "$((first+5))"
    } >>"$data/stack.env"

    compose() {
        COMPOSE_PROJECT_NAME=$web_project LGTM_STACK_STATE_DIR=$data/state COMPOSE_ENV_FILES=$data/stack.env \
            docker compose -f compose.yaml --profile '*' "$@"
    }
    model=$(compose config --format json)
    web_fixture_owns_model <<<"$model" || fail 'The stack does not isolate its resources.'
    jq -e --args '
        all(.services[]; .build == null and .pull_policy == "never") and
        ([.services[].image] | unique) == ($ARGS.positional | sort)
    ' "${images[@]}" <<<"$model" >/dev/null || fail 'Compose needs only the bundled images.'
    unset model

    cleanup_stack() {
        # The preparer makes some of the bind mounts private to container users.
        compose down -v
        if [[ -d $data/state && ! -L $data/state ]]; then
            docker run --pull never --rm --network none --user 0:0 -v "$data/state:/state" \
                --entrypoint sh "lgtm-postgres:$version" -ec 'find /state -mindepth 1 -delete'
        fi
    }
    trap cleanup_stack EXIT
    ./server.sh start --confirm
    fetch() { curl --noproxy '*' -fsS --max-time 30 "http://127.0.0.1:$first/$1"; }
    fetch healthz
    ! fetch '' >/dev/null 2>&1 || fail 'The server serves a website.'
    fetch install/lgtm-runner.sh >"$work/installer"
    installer_digest=$(sha256sum <"$work/installer")
    fetch "install/${installer_digest%% *}/lgtm-runner.sh" | cmp - "$work/installer"
    for download in "$runners"/lgtm-{act,runner}-{linux-amd64,linux-arm64,darwin-arm64}; do
        digest=$(sha256sum <"$download")
        grep -Fq "${download##*/}=${digest%% *}" "$work/installer" || fail 'A runner download has the wrong checksum.'
    done
    fetch install/lgtm-runner-linux-amd64 | cmp - "$runners/lgtm-runner-linux-amd64"
)
smoke

mv -- "$static"/{editor,editor-provenance,runner-downloads} "$assets/"
cp -- server-setup.md "$output/"
mv -- "$work/$artifact" "$output/"
