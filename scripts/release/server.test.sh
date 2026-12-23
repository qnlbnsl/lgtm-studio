#!/usr/bin/env bash
# Exercise the archive and asset gates without a daemon, a network or real credentials.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd -P)
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
export fixture PATH=$fixture/bin:$PATH TMPDIR=$fixture/tmp
export revision=1234567890abcdef1234567890abcdef12345678
export project=lgtm-dedicated-1234567890abcdef12345678
mkdir -p "$fixture"/{bin,tmp,deploy/test,third_party/open-pencil,scripts/release}
cp "$root/scripts/release/server.sh" "$fixture/scripts/release/"
cp "$root/deploy/test/web-testlib.sh" "$fixture/deploy/test/"
cd "$fixture"
echo 'test_display_ports() { echo 12001-12006; }' >deploy/test/test-ports.sh
echo guide >deploy/server-setup.md
echo license >third_party/open-pencil/LICENSE

cat >deploy/package-server.sh <<'PACKAGE'
set -euo pipefail
[[ $1 == v1.2.3 && $2 == "$revision" && $DOCKER_DEFAULT_PLATFORM == linux/amd64 ]]
if [[ $fault == size ]]; then truncate -s 2G "$3"; exit; fi
cp deploy/server-setup.md "$fixture/package/"
cd "$fixture/package"
echo "$1" >VERSION
echo "$2" >REVISION
if [[ $fault == revision ]]; then echo dev >REVISION; fi
printf 'lgtm-%s:v1.2.3\n' server web editor review-browser postgres openbao >images.txt
if [[ $fault == archive ]]; then echo lgtm-missing:v1.2.3 >>images.txt; fi
jq -Rn '[inputs | {RepoTags:[.]}]' <images.txt >manifest.json
tar -cf images.tar manifest.json
echo services >compose.yaml
sha256sum VERSION REVISION images.tar images.txt compose.yaml server.sh server-setup.md >SHA256SUMS
if [[ $fault == checksum ]]; then echo changed >images.txt; fi
tar -czf "$3" --transform="s|^|lgtm-server-$1/|" VERSION REVISION images.tar images.txt compose.yaml server.sh server-setup.md SHA256SUMS
PACKAGE

mkdir package
cat >package/server.sh <<'LAUNCH'
#!/usr/bin/env bash
set -euo pipefail
[[ ${PWD##*/} == lgtm-server-v1.2.3 ]]
case "$*" in
    init)
        mkdir -p ../lgtm-data/state
        echo "$project" >../lgtm-data/project
        echo LGTM_WEB_PASSWORD=fixture >../lgtm-data/stack.env ;;
    'start --confirm')
        grep -qx LGTM_WEB_PORT=12001 ../lgtm-data/stack.env
        echo start >>"$fixture/log"
        [[ $fault != start ]] ;;
    *) exit 2 ;;
esac
LAUNCH
chmod +x package/server.sh

cat >bin/docker <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >>"$fixture/log"
case "$*" in
    'load --input images.tar') ;;
    'image inspect '*)
        if [[ $fault == platform ]]; then echo linux/arm64; else echo linux/amd64; fi ;;
    'run '*lgtm-runner-linux-amd64*' version')
        if [[ $fault == version ]]; then echo dev; else echo "0.0.0-$revision"; fi ;;
    'run '*'/state '*)
        [[ $* == *"$PWD/../lgtm-data/state"* || $* == *"${PWD%/*}/lgtm-data/state"* ]] ;;
    'create --pull never --network none '*) echo "${!#}" ;;
    'cp '*)
        case $2 in
            lgtm-editor:v1.2.3:/srv/editor/.)
                echo editor >"$3/index.html"
                echo notices >"$3/THIRD-PARTY-NOTICES.md" ;;
            lgtm-editor:v1.2.3:/usr/share/lgtm-editor-provenance/.)
                echo license >"$3/OpenPencil-LICENSE"
                echo '{}' >"$3/source.json"
                mkdir "$3/font-licences"
                echo font >"$3/font-licences/test-OFL.txt"
                echo editor | sha256sum | sed 's|  -$|  dist/index.html|' >"$3/distribution.sha256"
                if [[ $fault == editor ]]; then echo changed >"$3/../editor/index.html"; fi ;;
            lgtm-server:v1.2.3:/usr/local/share/lgtm-runner/.)
                if [[ $fault == copy ]]; then exit 9; fi
                for name in install-runner.sh lgtm-runner.service dev.lgtmstudio.runner.plist; do echo test >"$3/$name"; done
                for name in lgtm-runner lgtm-act; do
                    printf '\177ELF\2\1\1\0\0\0\0\0\0\0\0\0\2\0\76\0' >"$3/$name-linux-amd64"
                    printf '\177ELF\2\1\1\0\0\0\0\0\0\0\0\0\2\0\267\0' >"$3/$name-linux-arm64"
                    printf '\xcf\xfa\xed\xfe\x0c\x00\x00\x01\x00\x00\x00\x00\x02\x00\x00\x00' >"$3/$name-darwin-arm64"
                done
                if [[ $fault == download ]]; then : >"$3/lgtm-act-darwin-arm64"; fi
                if [[ $fault == arch ]]; then cp "$3/lgtm-runner-linux-arm64" "$3/lgtm-runner-linux-amd64"; fi ;;
            *) exit 2 ;;
        esac ;;
    'rm -v '*) ;;
    'compose -f compose.yaml --profile * '*)
        [[ $COMPOSE_PROJECT_NAME == "$project" && $COMPOSE_ENV_FILES == "${PWD%/*}/lgtm-data/stack.env" ]]
        if [[ $* == *config* ]]; then
            jq -Rn '{name:env.project, services:[inputs | {image:.,pull_policy:"never",build:(if env.fault=="build" then {} else null end)}]}' <images.txt
        else
            [[ $* == *'down -v' ]]
        fi ;;
    *) exit 2 ;;
esac
DOCKER

cat >bin/curl <<'CURL'
#!/usr/bin/env bash
set -euo pipefail
cd ../static/runner-downloads
case "${!#}" in
    http://127.0.0.1:12001/healthz) ;;
    http://127.0.0.1:12001/) [[ $fault == website ]] || exit 22 ;;
    http://127.0.0.1:12001/install/*lgtm-runner.sh)
        if [[ $fault == installer && ${!#} == */install/*/lgtm-runner.sh ]]; then exit 22; fi
        for file in lgtm-{act,runner}-*-*; do
            digest=$(sha256sum <"$file")
            echo "$file=${digest%% *}"
        done ;;
    http://127.0.0.1:12001/install/lgtm-runner-linux-amd64)
        if [[ $fault == served ]]; then echo bad; else cat lgtm-runner-linux-amd64; fi ;;
    *) exit 2 ;;
esac
CURL
chmod +x bin/{docker,curl}

for fault in none size revision archive checksum platform copy download arch editor version build start installer served website; do
    export fault
    mkdir -p "$fault"/{out,assets}
    : >log
    result=0
    bash scripts/release/server.sh v1.2.3 "$revision" "$PWD/$fault/out" "$PWD/$fault/assets" >run.log 2>&1 || result=$?
    if [[ $fault == none ]]; then
        ((result == 0)) || { cat run.log >&2; exit 1; }
        cmp deploy/server-setup.md none/out/server-setup.md
        tar -tzf none/out/LGTM-Studio-server-linux-amd64.tar.gz | grep -qx 'lgtm-server-v1.2.3/images.tar'
        for file in editor/index.html editor-provenance/source.json runner-downloads/lgtm-runner-linux-amd64; do
            [[ -s none/assets/$file ]]
        done
    else
        ((result != 0)) || { echo "Accepted $fault" >&2; exit 1; }
        [[ -z $(ls -A "$fault/out") && -z $(ls -A "$fault/assets") ]]
    fi
    [[ -z $(ls -A tmp) ]]
    case "$fault" in
        none|start|installer|served|website)
            grep -qx start log
            grep -q 'down -v$' log ;;
        copy) grep -q '^rm -v lgtm-server:' log ;;
    esac
    echo "PASS $fault"
done
