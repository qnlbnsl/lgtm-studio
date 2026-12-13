#!/usr/bin/env bash
# Use a stand-in Docker CLI. Archive inspection and checksumming run on real tar bytes.
set -euo pipefail
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
export fixture PATH=$fixture/tools:$PATH
mkdir -p "$fixture"/{tools,scripts/release,src/client/windows-worker,payload/linux-amd64,payload/client-downloads}
cp "$(dirname "$0")/worker.sh" "$fixture/scripts/release/"
cd "$fixture"
printf 'FROM scratch\n' >src/client/windows-worker/Dockerfile
client=payload/linux-amd64/lgtm-client
printf '#!/bin/sh\ntest "$1" = version && echo 1.2.3\n' >"$client"
chmod 0755 "$client"
echo 'server revision' >payload/client-downloads/lgtm-client-linux-amd64
cat >tools/docker <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
case "$1" in
    build)
        [[ $2 == --platform=linux/amd64 && $3 == -f && $4 -ef src/client/windows-worker/Dockerfile ]]
        [[ $5 == -t && $6 == lgtm-windows-worker:v1.2.3 ]]
        [[ $(ls -A "$7") == lgtm-client-linux-amd64 ]]
        cmp "$7/lgtm-client-linux-amd64" payload/linux-amd64/lgtm-client
        mkdir -p image/{usr/local/bin,etc}
        cp -p "$7/lgtm-client-linux-amd64" image/usr/local/bin/lgtm-client
        printf '%s\n' '[automount]' 'enabled=false' 'mountFsTab=false' '[interop]' 'enabled=false' \
            'appendWindowsPath=false' '[user]' 'default=lgtm' >image/etc/wsl.conf
        ;;
    image) if [[ $fault == arch ]]; then echo linux/arm64; else echo linux/amd64; fi ;;
    run)
        [[ $* == *'--network none'* && $* == *'--user lgtm'* && $* == *'--bind-fd'* && ${!#} == 1.2.3 ]]
        [[ $fault != missing-tools ]]
        ;;
    create) touch container; echo test-container ;;
    export)
        [[ $2 == --output && $4 == test-container && -f container ]]
        owner=0
        case "$fault" in
            export) exit 1 ;;
            truncated) echo bad >"$3"; exit 0 ;;
            client) echo changed >>image/usr/local/bin/lgtm-client ;;
            mode) chmod 0777 image/usr/local/bin/lgtm-client ;;
            owner) owner=1000 ;;
            interop) sed -i 's/appendWindowsPath=false/appendWindowsPath=true/' image/etc/wsl.conf ;;
            account) sed -i 's/default=lgtm/default=root/' image/etc/wsl.conf ;;
        esac
        tar --owner="$owner" --group=0 -C image -cf "$3" usr etc
        ;;
    rm) [[ $3 == test-container ]]; rm container ;;
    *) exit 2 ;;
esac
DOCKER
chmod +x tools/docker
for fault in none version arch missing-tools export truncated client mode owner interop account; do
    export fault
    version=v1.2.3
    if [[ $fault == version ]]; then version=v1.2.4; fi
    if bash scripts/release/worker.sh "$version" payload "$fault" >log 2>&1; then
        [[ $fault == none ]] || { echo "Unexpected success: $fault" >&2; exit 1; }
        (cd none && sha256sum --strict --check rootfs.tar.sha256)
        tar -xOf none/rootfs.tar usr/local/bin/lgtm-client | cmp - "$client"
    else
        [[ $fault != none && ! -e $fault ]] || { cat log >&2; exit 1; }
    fi
    [[ ! -e container && -z $(find . -name '.worker.*' -print -quit) ]]
    echo "PASS $fault"
done
