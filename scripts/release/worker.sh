#!/usr/bin/env bash
# Build on the disposable Linux release host. Only the Windows job receives this artifact.
set -euo pipefail
[[ $# == 3 && $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] ||
    { echo 'Usage: worker.sh vX.Y.Z PAYLOAD_DIRECTORY NEW_OUTPUT_DIRECTORY' >&2; exit 2; }
version=$1
client=$2/linux-amd64/lgtm-client
out=$3
recipe=$(dirname "$0")/../../src/client/windows-worker/Dockerfile
[[ -s $recipe && -f $client && ! -L $client && -x $client ]] ||
    { echo 'Missing worker recipe or Linux desktop client.' >&2; exit 1; }
[[ $("$client" version) == "${version#v}" ]] ||
    { echo 'The guest client must match the desktop version.' >&2; exit 1; }
[[ ! -e $out && ! -L $out ]] || { echo 'Worker output already exists.' >&2; exit 1; }

work=$(mktemp -d -- "$(dirname "$out")/.worker.XXXXXXXX")
container=''
cleanup() {
    if [[ -n $container ]]; then docker rm -v "$container" >/dev/null || true; fi
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir "$work/context" "$work/bundle"
# client-downloads carries the server revision stamp, which the Windows guest rejects.
install -m 0755 "$client" "$work/context/lgtm-client-linux-amd64"
image=lgtm-windows-worker:$version
docker build --pull --no-cache --platform=linux/amd64 -f "$recipe" -t "$image" "$work/context"
[[ $(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$image") == linux/amd64 ]] ||
    { echo 'Incorrect worker image architecture.' >&2; exit 1; }

# Check tools as the guest account. The isolation test runs separately on the Linux host.
docker run --pull never --network none --rm --user lgtm --entrypoint /bin/sh "$image" -ec '
    test "$(id -u)" != 0
    test "$(stat -c %u:%a /var/lib/lgtm-worker)" = "$(id -u):700"
    test -s /etc/ssl/certs/ca-certificates.crt
    for tool in git ssh go node npm python3 make gcc pasta; do command -v "$tool" >/dev/null; done
    /usr/bin/bwrap --help | grep -q -- "--bind-fd"
    /usr/bin/bwrap --help | grep -q -- "--ro-bind-fd"
    test "$(/usr/local/bin/lgtm-client version)" = "$1"
' worker "${version#v}"

container=$(docker create --pull never --network none "$image")
[[ -n $container ]]
docker export --output "$work/bundle/rootfs.tar" "$container"
docker rm -v "$container" >/dev/null
container=''

# Inspect the exported filesystem itself without unpacking it onto the host.
python3 - "$work/bundle/rootfs.tar" "$client" <<'PY'
import configparser
import pathlib
import sys
import tarfile

archive, client = map(pathlib.Path, sys.argv[1:])
if not 0 < archive.stat().st_size < 2**31:
    sys.exit("Worker archive is empty or too large for the installer")
with tarfile.open(archive, "r:") as fs:
    binary = fs.getmember("usr/local/bin/lgtm-client")
    if (not binary.isfile() or binary.uid or binary.gid or binary.mode != 0o755
            or binary.size != client.stat().st_size or fs.extractfile(binary).read() != client.read_bytes()):
        sys.exit("The exported worker does not contain the trusted desktop client")
    config = configparser.ConfigParser(interpolation=None)
    config.read_string(fs.extractfile("etc/wsl.conf").read().decode())
    if (config["user"]["default"] != "lgtm" or config["automount"].getboolean("enabled") is not False
            or config["automount"].getboolean("mountFsTab") is not False
            or config["interop"].getboolean("enabled") is not False
            or config["interop"].getboolean("appendWindowsPath") is not False):
        sys.exit("The worker must disable drive mounts and Windows interop")
PY
(cd "$work/bundle" && sha256sum rootfs.tar > rootfs.tar.sha256)
mv -T "$work/bundle" "$out"
