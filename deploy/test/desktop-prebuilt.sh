#!/usr/bin/env bash
# No engine, credentials, checkout metadata, or network required.
set -euo pipefail
cd "$(dirname "$0")/../.."
root=$(mktemp -d "${TMPDIR:-/tmp}/desktop test.XXXXXXXX")
trap 'rm -rf "$root"' EXIT
export HOME="$root" PATH="$root:$PATH" LOG="$root/log"
export DOCKER_HOST="unix://$root/no-engine" DOCKER_CONFIG="$root"
unset DOCKER_CONTEXT
app="$root/Studio app"
data="$root/Existing profile"

cat > "$root/docker" <<'DOCKER'
#!/usr/bin/env bash
set -eu
echo "$*" >> "$LOG"
case "$*" in
    'image inspect --format {{json .Config.Env}} lgtm-server:'*)
        if [[ ${BARE:-} ]]; then echo '["PATH=/usr/bin"]'; else echo '["LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner"]'; fi ;;
    'image inspect --format '*)
        id=1
        case "${!#}" in
            lgtm-server:*) id=${SERVER_ID:-1} ;;
            lgtm-web:*) [[ ! ${MISSING:-} ]] || exit 1 ;;
        esac
        arch=amd64
        case $(uname -m) in arm64|aarch64) arch=arm64 ;; esac
        if [[ ${!#} == lgtm-editor:* ]]; then arch=${EDITOR_ARCH:-amd64}; fi
        printf 'sha256:%064d linux/%s\n' "$id" "$arch" ;;
    *'compose.prebuilt.yaml --profile setup config --images')
        if [[ -n ${COMPOSE_BIN:-} ]]; then
            shift
            exec "$COMPOSE_BIN" "$@"
        fi
        printf '%s\n' "lgtm-server:$LGTM_IMAGE_TAG" "lgtm-web:$LGTM_IMAGE_TAG" \
            "lgtm-review-browser:$LGTM_IMAGE_TAG" "lgtm-editor:$LGTM_DESKTOP_EDITOR_TAG" postgres:fixture openbao/openbao:fixture ;;
    *'compose.prebuilt.yaml '*)
        [[ $LGTM_IMAGE_TAG == release-1 && $LGTM_DESKTOP_EDITOR_TAG == editor-2 ]]
        case "$*" in
            *' exec -T --user 70:70 postgres '*) echo f ;;
            *' exec -T web cat '*) echo certificate ;;
            *' cp server:'*)
                if [[ $* == *lgtm-act-* && -n ${FAIL_COPY:-} ]]; then exit 17; fi
                cat > "${!#}" <<'RUNNER'
#!/bin/sh
test "$1" = join && test -z "${LGTM_WEB_PASSWORD:-}" || exit 1
cat >/dev/null
echo enrolled > "$LGTM_RUNNER_STATE_DIR/identity.json"
RUNNER
                echo "# version ${SERVER_ID:-1}" >> "${!#}" ;;
            *' join-token --hosts-server') echo fixture ;;
            *' up -d postgres'|*' up -d openbao'|*' up -d --no-build --wait --wait-timeout 600 web') ;;
            *' run --rm --no-deps -T prepare _'*|*' run --rm --no-deps -T openbao-init') ;;
            *) exit 90 ;;
        esac ;;
    *) exit 91 ;;
esac
DOCKER
for tool in git curl wget; do
    printf '#!/bin/sh\necho forbidden >> "$LOG"\nexit 92\n' > "$root/$tool"
done
chmod +x "$root"/{docker,git,curl,wget}
mkdir "$root/interface"
echo interface > "$root/interface/index.html"
stage() { bash deploy/stage-desktop.sh "$1" release-1 editor-2 "$root/interface"; }
launch() {
    bash "$1/src/client/electron/single-node.sh" "$data" "$1/deploy" || return
    # The desktop checks the server between the two steps, so the first one never enrolls.
    [[ $(grep -c ' join-token ' "$LOG") == "$([[ -f $data/runner/identity.json ]] && echo 1 || echo 0)" ]] || return 1
    bash "$1/src/client/electron/single-node.sh" "$data" "$1/deploy" enroll
}
reject() {
    if "$@" > "$root/output" 2>&1; then echo "Unexpected success: $*" >&2; exit 1; fi
}
stage "$app"
for module in src/client/electron/*.mjs; do
    if [[ $module == *.test.mjs ]]; then
        [[ ! -e "$app/$module" ]]
    else
        cmp "$module" "$app/$module"
    fi
done
reject stage "$app"
reject bash deploy/stage-desktop.sh "$root/bad" '../invalid' editor-2 "$root/interface"
reject bash deploy/stage-desktop.sh "$root/bare-interface" release-1 editor-2 "$root"
cmp "$root/interface/index.html" "$app/resources/web/index.html"
[[ ! -e "$app/deploy/.state" && ! -e "$app/src/client/electron/local.json" ]]
if [[ -n ${COMPOSE_BIN:-} ]]; then
    (cd "$app/deploy" && "$COMPOSE_BIN" -f compose.yaml -f compose.desktop.yaml \
        -f compose.prebuilt.yaml --profile '*' config --format json) | node -e '
        const services = Object.values(JSON.parse(require("fs").readFileSync(0)).services);
        if (services.length !== 8 || services.some(s => s.build || s.pull_policy !== "never")) process.exit(1);
    '
fi
mv "$app/deploy/desktop.images" "$root/manifest"
reject launch "$app"
mv "$root/manifest" "$app/deploy/desktop.images"
EDITOR_ARCH=arm64 reject launch "$app"
MISSING=yes reject launch "$app"
grep -q 'images are missing' "$root/output"
BARE=yes reject launch "$app"
grep -q 'images are missing' "$root/output"
BARE=yes reject stage "$root/bare"
SERVER_ID=2 reject launch "$app"
[[ ! -e "$data/website.password" && ! -e "$data/stack" ]]
launch "$app"
[[ -f "$data/approve-local" && $(cat "$data/runner/identity.json") == enrolled ]]
cp "$data/website.password" "$root/original"
echo existing > "$data/runner/identity.json"
echo saved > "$data/stack/sentinel"
launch "$app"
[[ $(grep -c ' cp server:' "$LOG") == 2 ]]
echo damage >> "$data/bin/lgtm-act"
launch "$app"
[[ $(grep -c ' cp server:' "$LOG") == 4 ]]
export SERVER_ID=2
stage "$root/upgrade"
FAIL_COPY=yes reject launch "$root/upgrade"
grep -q 'version 1' "$data/bin/lgtm-runner"
launch "$root/upgrade"
for binary in lgtm-runner lgtm-act; do grep -q 'version 2' "$data/bin/$binary"; done
cmp "$root/original" "$data/website.password"
[[ $(cat "$data/runner/identity.json") == existing && $(cat "$data/stack/sentinel") == saved ]]
[[ $(grep -c ' join-token ' "$LOG") == 1 ]]
if grep -Eq 'forbidden| (build|pull|load|tag) ' "$LOG"; then exit 1; fi
echo 'The staged desktop passed offline startup, reuse, repair and upgrade checks.'
