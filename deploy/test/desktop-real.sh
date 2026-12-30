#!/usr/bin/env bash
# Runs src/client/electron/acceptance/real-server.mjs: the real desktop, server and runner in disposable
# containers without a network. An argument names a folder with a built interface, which skips its build.
set +x
set -euo pipefail
umask 077
repository=$(cd "$(dirname "$0")/../.." && pwd -P)
scratch=$(mktemp -d)
name=lgtm-desktop-real-${scratch##*.}
name=${name,,}
postgres=postgres:16.16-alpine@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d

cleanup() {
    local status=$?
    trap - EXIT
    docker rm -f "$name-desktop" "$name-postgres" >/dev/null 2>&1 || true
    docker image rm "$name" >/dev/null 2>&1 || true
    rm -rf -- "$scratch"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

cd "$repository"
resources=$scratch/root/resources
mkdir -p "$resources"/{bin,editor,runner-downloads} "$scratch/image" "$scratch/database"
CGO_ENABLED=0 go build -buildvcs=false -ldflags='-s -w -X main.version=0.0.0' -o "$resources/bin/" ./src/server/cmd/lgtm-server
bash deploy/build-runner.sh -buildvcs=false -ldflags='-s -w -X main.version=0.0.0' -o "$resources/bin/"
CGO_ENABLED=0 go test -c -o "$scratch/root/server.test" ./deploy/test/realserver
if [[ -n ${1-} ]]; then cp -R -- "$1" "$resources/web"; else bash src/client/packaging/interface.sh "$resources/web"; fi
# The check opens neither the editor nor a runner download, so stand-ins fill their places.
echo '<!doctype html><title>editor</title>' > "$resources/editor/index.html"
for platform in darwin-arm64 linux-amd64 linux-arm64; do
    echo stand-in > "$resources/runner-downloads/lgtm-runner-$platform"
    echo stand-in > "$resources/runner-downloads/lgtm-act-$platform"
done
cp deploy/{install-runner.sh,lgtm-runner.service,dev.lgtmstudio.runner.plist} "$resources/runner-downloads/"

version=$(sed -n "s/.*'@playwright\/test': *\([0-9.]*\).*/\1/p" pnpm-workspace.yaml)
docker build --quiet --tag "$name" - >/dev/null <<EOF
FROM mcr.microsoft.com/playwright:v$version-noble
RUN apt-get update -qq && apt-get install -y -qq gnome-keyring libsecret-tools dbus dbus-x11 bubblewrap git >/dev/null && dbus-uuidgen > /etc/machine-id
EOF

openssl rand -hex 32 > "$scratch/database/password"
cp "$scratch/database/password" "$scratch/root/database.password"
docker run --detach --name "$name-postgres" --network none --user "$(id -u):$(id -g)" \
    --env POSTGRES_USER=lgtm_test --env POSTGRES_DB=lgtm_store_test --env POSTGRES_PASSWORD_FILE=/run/check/password \
    --volume "$scratch/database:/run/check:ro" --tmpfs "/var/lib/postgresql/data:uid=$(id -u),gid=$(id -g),mode=0700" "$postgres" -c fsync=off >/dev/null

cat > "$scratch/root/run.sh" <<'EOF'
set -euo pipefail
mkdir -p "$HOME"
echo check | gnome-keyring-daemon --unlock --components=secrets >/dev/null
until (exec 3<>/dev/tcp/127.0.0.1/5432) 2>/dev/null; do sleep 0.2; done
database=$(cat "$STUDIO_CHECK_ROOT/database.password") password=$(openssl rand -hex 16)
address=$STUDIO_CHECK_ROOT/address
mkfifo "$STUDIO_CHECK_ROOT/stop"
LGTM_TEST_POSTGRES="postgresql://lgtm_test:$database@127.0.0.1:5432/lgtm_store_test?sslmode=disable" \
    LGTM_DESKTOP_SERVER_FILE=$address LGTM_DESKTOP_SERVER_PASSWORD=$password \
    "$STUDIO_CHECK_ROOT/server.test" -test.run '^TestDesktopServer$' < "$STUDIO_CHECK_ROOT/stop" > "$STUDIO_CHECK_ROOT/server.log" 2>&1 &
exec 4> "$STUDIO_CHECK_ROOT/stop"
for attempt in {1..150}; do
    if [[ -s $address ]]; then break; fi
    sleep 0.2
done
status=0
STUDIO_CHECK_SERVER=$(cat "$address")/ STUDIO_CHECK_PASSWORD=$password \
    xvfb-run -a node acceptance/real-server.mjs || status=$?
if (( status )); then tail -n 30 "$STUDIO_CHECK_ROOT/server.log" >&2; fi
exit "$status"
EOF
modules=$(readlink -f src/client/electron/node_modules)
docker run --rm --init --name "$name-desktop" --network "container:$name-postgres" --user "$(id -u):$(id -g)" --shm-size 1g \
    --env HOME=/tmp/home --env XDG_CURRENT_DESKTOP=GNOME --env STUDIO_CHECK_ROOT=/check \
    --volume "$repository:$repository:ro" --volume "$modules:$modules:ro" --volume "$scratch/root:/check" \
    --workdir "$repository/src/client/electron" --entrypoint dbus-run-session "$name" -- bash /check/run.sh
echo 'real desktop check passed'
