#!/usr/bin/env bash
# Build on the disposable Linux release host. Only the Windows job receives this artifact.
set -euo pipefail
[[ $# == 3 && $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] ||
    { echo 'Usage: worker.sh vX.Y.Z PAYLOAD_DIRECTORY NEW_OUTPUT_DIRECTORY' >&2; exit 2; }
version=$1
runner=$2/linux-amd64/lgtm-runner
out=$3
recipe=$(dirname "$0")/../../src/runner/windows-worker/Dockerfile
[[ -s $recipe && -f $runner && ! -L $runner && -x $runner ]] ||
    { echo 'Missing worker recipe or Linux desktop runner.' >&2; exit 1; }
[[ $("$runner" version) == "${version#v}" ]] ||
    { echo 'The guest runner must match the desktop version.' >&2; exit 1; }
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
# runner-downloads carries the server revision stamp, which the Windows guest rejects.
install -m 0755 "$runner" "$work/context/lgtm-runner-linux-amd64"
# Use the official Linux runtime selected by the pinned release job.
node=$(node -p 'if (process.platform !== "linux" || process.arch !== "x64") process.exit(1); process.execPath')
install -m 0755 "$node" "$work/context/node"
install -m 0644 "$(dirname "$(dirname "$node")")/LICENSE" "$work/context/Node-LICENSE"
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
    test -s /usr/local/bin/lgtm-ui/Node-LICENSE
    /usr/local/bin/lgtm-ui/node --permission --disallow-code-generation-from-strings -e "
        const z=require(\"node:zlib\");
        if (!z.createZstdCompress || !z.zstdCompressSync || !z.zstdDecompressSync) process.exit(1)
    "
    /usr/bin/bwrap --help | grep -q -- "--bind-fd"
    /usr/bin/bwrap --help | grep -q -- "--ro-bind-fd"
    test "$(/usr/local/bin/lgtm-runner version)" = "$1"
' worker "${version#v}"

container=$(docker create --pull never --network none "$image")
[[ -n $container ]]
docker export --output "$work/bundle/rootfs.tar" "$container"
docker rm -v "$container" >/dev/null
container=''

# Inspect the exported filesystem itself without unpacking it onto the host.
python3 - "$work/bundle/rootfs.tar" "$runner" "$work/context" <<'PY'
import configparser
import hashlib
import pathlib
import sys
import tarfile

archive, runner, context = map(pathlib.Path, sys.argv[1:])
if not 0 < archive.stat().st_size < 2**31:
    sys.exit("Worker archive is empty or too large for the installer")
with tarfile.open(archive, "r:") as fs:
    binary = fs.getmember("usr/local/bin/lgtm-runner")
    if (not binary.isfile() or binary.uid or binary.gid or binary.mode != 0o755
            or binary.size != runner.stat().st_size or fs.extractfile(binary).read() != runner.read_bytes()):
        sys.exit("The exported worker does not contain the trusted desktop runner")
    for name, mode in (("node", 0o755), ("Node-LICENSE", 0o644)):
        entry = fs.getmember("usr/local/bin/lgtm-ui/" + name)
        if not entry.isfile() or entry.uid or entry.gid or entry.mode != mode or not entry.size:
            sys.exit("The drawing runtime is incomplete")
        with (context / name).open("rb") as original, fs.extractfile(entry) as copy:
            if hashlib.file_digest(copy, "sha256").digest() != hashlib.file_digest(original, "sha256").digest():
                sys.exit("The drawing runtime changed during packaging")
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
