#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/bin" "$work/tmp"
cat >"$work/bin/docker" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >>"$TEST_DOCKER_CALLS"
exit 1
SH
chmod +x "$work/bin/docker"
touch "$work/settings.env" "$work/other.env"
mkfifo "$work/settings-pipe"

launch() {
    local status=0
    : >"$work/docker-calls"
    env -i PATH="$work/bin:$PATH" TMPDIR="$work/tmp" TEST_DOCKER_CALLS="$work/docker-calls" \
        LGTM_STACK_STATE_DIR="$work/state" "$@" >"$work/output" 2>&1 || status=$?
    return "$status"
}

refused() {
    local override=$1 status=0
    launch "$@" timeout --kill-after=1 2 "$root/deploy/up.sh" --until vault || status=$?
    if [[ $status != 2 || -s $work/docker-calls || -e $work/state ||
        -n $(find "$work/tmp" -mindepth 1 -print -quit) ]] ||
        ! grep -Fq -- "${override%%=*}" "$work/output" ||
        grep -Fq 'fixture-value' "$work/output"; then
        printf 'The launcher did not reject %s before Compose or state setup.\n' "${override%%=*}" >&2
        return 1
    fi
}

failed=0
refused 'COMPOSE_FILE=fixture-value.yaml' || failed=1
refused "COMPOSE_FILE=$root/deploy/compose.yaml:fixture-value.yaml" || failed=1
refused 'COMPOSE_PROFILES=fixture-value' || failed=1
refused "COMPOSE_ENV_FILES=$work/settings.env,$work/other.env" || failed=1
refused "COMPOSE_ENV_FILES=$work/settings-pipe" || failed=1
printf 'export COMPOSE_PROFILES = fixture-value\n' >"$work/settings.env"
refused 'COMPOSE_PROFILES=' "COMPOSE_ENV_FILES=$work/settings.env" || failed=1
((failed == 0))

: >"$work/settings.env"
status=0
launch "COMPOSE_FILE=$root/deploy/compose.yaml" "COMPOSE_ENV_FILES=$work/settings.env" \
    "$root/deploy/up.sh" --until vault || status=$?
if [[ $status != 2 ]] || ! grep -Fxq "compose -f $root/deploy/compose.yaml config --quiet" "$work/docker-calls"; then
    printf '%s\n' 'The shipped Compose file and one regular settings file must reach Compose.' >&2
    exit 1
fi
printf '%s\n' 'The launcher rejected unsupported overrides and accepted the shipped file with one settings file.'

# Resolve the shipped model with the real Compose client. No daemon operation
# can pass the wrapper, even if the launcher fails to stop at preflight.
real_docker=$(command -v docker)
cat >"$work/bin/docker" <<'SH'
#!/bin/sh
case "$*" in
    'compose -f '*' config '*) exec "$TEST_COMPOSE" "$@" ;;
    'network ls --no-trunc --filter label=com.docker.compose.project=route-test --format '*)
        if [ ! -e "$TEST_DOCKER_CALLS.removed" ]; then
            echo '0123456789abcdef route-test_edge'
            if [ -n "$TEST_DATA_SUBNET" ]; then echo 'fedcba9876543210 route-test_data'; fi
        fi ;;
    'network inspect --format {{json .IPAM.Config}} fedcba9876543210')
        printf '[{"Subnet":"%s"}]\n' "$TEST_DATA_SUBNET" ;;
    'container ls --all --filter network=0123456789abcdef --format {{.Names}} {{.Label "com.docker.compose.project"}}')
        echo 'gateway route-test' ;;
    'container ls --all --filter network=fedcba9876543210 --format {{.Names}} {{.Label "com.docker.compose.project"}}')
        echo 'database route-test'
        case "$TEST_INTERRUPT" in
            foreign) echo 'route-test-outsider other-project' ;;
            unlabelled) echo 'outside-proxy ' ;;
            joined) if grep -qx build "$TEST_DOCKER_CALLS"; then echo 'late-proxy other-project'; fi ;;
            unknown) exit 1 ;;
        esac ;;
    'network inspect --format {{json .IPAM.Config}} 0123456789abcdef')
        [ "$TEST_SUBNET" != unreadable ] || exit 1
        printf '[{"Subnet":"%s"}]\n' "$TEST_SUBNET" ;;
    'compose -f '*' --profile website-port down')
        echo down >>"$TEST_DOCKER_CALLS"
        [ "$TEST_INTERRUPT" != yes ] || exit 1
        [ "$TEST_INTERRUPT" = busy ] || touch "$TEST_DOCKER_CALLS.removed" ;;
    'compose -f '*' up -d postgres')
        echo postgres >>"$TEST_DOCKER_CALLS"
        [ "$TEST_INTERRUPT" != postgres ] || exit 47 ;;
    'compose -f '*' ps --all --quiet '*) echo fixture ;;
    'inspect --format {{.State.Health.Status}} fixture') echo healthy ;;
    'compose -f '*' up -d openbao'|'compose -f '*' --profile setup run --rm --no-deps -T openbao-init') ;;
    'compose -f '*' build server web editor review-browser')
        echo build >>"$TEST_DOCKER_CALLS"
        [ "$TEST_INTERRUPT" != build ] || exit 1 ;;
    'compose -f '*' pull --policy missing postgres openbao')
        echo pull >>"$TEST_DOCKER_CALLS"
        [ "$TEST_INTERRUPT" != pull ] || exit 1 ;;
    'image inspect --format '*)
        echo runner-files >>"$TEST_DOCKER_CALLS"
        [ "$TEST_INTERRUPT" != bare ] || exit 1
        echo '["LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner"]' ;;
    'image inspect '*)
        echo "${3%%:*}" >>"$TEST_DOCKER_CALLS"
        [ "$TEST_INTERRUPT" != "${3%%:*}-image" ] || exit 1 ;;
    'compose -f '*' up -d --wait '*' --no-deps '*) echo "$*" | awk '{ print $NF }' >>"$TEST_DOCKER_CALLS" ;;
    'compose -f '*' exec -T web cat '*) echo fixture ;;
    'compose -f '*' exec -T server '*' website-admin status') exit 1 ;;
    'compose -f '*' port web '*) echo "127.0.0.1:$6" ;;
    *) echo unexpected >>"$TEST_DOCKER_CALLS"; exit 1 ;;
esac
SH
cat >"$work/bin/ip" <<'SH'
#!/bin/sh
[ "$*" = '-j -4 route show table all' ] || exit 1
printf '%s\n' "$TEST_ROUTES"
SH
chmod +x "$work/bin/ip"
source "$root/deploy/up.sh"
export TEST_COMPOSE=$real_docker COMPOSE_PROJECT_NAME=route-test COMPOSE_ENV_FILES=$work/settings.env
export PATH="$work/bin:$PATH" TEST_DOCKER_CALLS=$work/docker-calls
unset LGTM_STACK_NETWORK_PREFIX
network_model() {
    docker compose -f "$root/deploy/compose.yaml" config --format json
}
prefix=$(network_model | jq -er '.networks.edge.ipam.config[0].subnet | split(".")[0:3] | join(".")')
[[ $prefix == 10.253.247 ]]
export TEST_SUBNET=$prefix.0/28
export TEST_ROUTES='[{"dst":"default"},{"dst":"'"$prefix"'.0/28","dev":"br-0123456789ab","protocol":"kernel"},{"dst":"'"$prefix"'.1","dev":"br-0123456789ab","protocol":"kernel"}]'
plan=$(network_model | check_stack_routes)
[[ -z $plan ]]
printf 'LGTM_STACK_NETWORK_PREFIX=10.211.31\nLGTM_WEB_PASSWORD=fixture-value\n' >"$work/settings.env"
network_model | jq -e '[.networks[].ipam.config[0].subnet] | unique | length == 7 and all(.[]; startswith("10.211.31.") and endswith("/28"))' >/dev/null
[[ $(network_model | check_stack_routes) == replace ]]
prefix=10.211.31
for dst in "${prefix%.*}.0.0/16" "$prefix.16/28" "$prefix.25"; do
    status=0
    launch "TEST_COMPOSE=$real_docker" "COMPOSE_ENV_FILES=$work/settings.env" COMPOSE_PROJECT_NAME=route-test \
        "TEST_SUBNET=$TEST_SUBNET" "TEST_ROUTES=[{\"dst\":\"$dst\",\"dev\":\"eth0\",\"protocol\":\"kernel\"}]" \
        "$root/deploy/up.sh" --until vault || status=$?
    [[ $status == 1 && ! -e $work/state && ! -s $work/docker-calls ]]
    grep -q 'overlaps a host route.*LGTM_STACK_NETWORK_PREFIX' "$work/output"
done
printf '%s\n' 'The launcher rejects overlapping routes and accepts its own bridges and a different private range.'

# Keep the real launcher and simulate the project through website startup.
mkdir "$work/deploy"
cp "$root"/deploy/{up.sh,web-address.sh,compose.yaml} "$work/deploy/"
cat >"$work/deploy/stack-prepare.sh" <<'PREPARE'
#!/bin/sh
echo "$1" >>"$TEST_DOCKER_CALLS"
PREPARE
chmod +x "$work/deploy/stack-prepare.sh"
# The data bridge already has its desired subnet. A replacement removes it
# too, so a foreign container there must block a change to the edge bridge.
migrate() {
    local subnet=$1 fault=$2 expected=$3 calls=$4 status=0
    shift 4
    launch "TEST_COMPOSE=$real_docker" "COMPOSE_ENV_FILES=$work/settings.env" COMPOSE_PROJECT_NAME=route-test \
        "TEST_ROUTES=[]" "TEST_SUBNET=$subnet" "TEST_DATA_SUBNET=$prefix.48/28" "TEST_INTERRUPT=$fault" \
        "$work/deploy/up.sh" "$@" || status=$?
    if [[ $status != "$expected" || $(cat "$work/docker-calls") != "$calls" ]] ||
        grep -q fixture-value "$work/output"; then
        printf 'Unexpected %s status %s and calls: %s\n' "$fault" "$status" "$(cat "$work/docker-calls")" >&2
        return 1
    fi
}

# No partial start, settings change or shutdown when replacement is unsafe.
migrate "$TEST_SUBNET" partial 1 '' --until vault --lan
grep -q -- '--until vault' "$work/output"
[[ ! -e $work/state && ! -e $work/deploy/stack.env ]]
migrate "$TEST_SUBNET" foreign 1 '' --no-build
grep -q 'route-test-outsider' "$work/output"
grep -q 'route-test_data' "$work/output"
migrate "$TEST_SUBNET" unlabelled 1 '' --no-build
grep -q 'outside-proxy' "$work/output"
migrate "$TEST_SUBNET" unknown 1 '' --no-build
migrate unreadable no 1 '' --no-build
cp "$work/settings.env" "$work/valid.env"
sed -i '/^LGTM_WEB_PASSWORD=/d' "$work/settings.env"
migrate "$TEST_SUBNET" password 1 '' --no-build
grep -q LGTM_WEB_PASSWORD "$work/output"
cp "$work/valid.env" "$work/settings.env"
printf 'LGTM_DISPLAY_PORTS=8790-8810\n' >>"$work/settings.env"
migrate "$TEST_SUBNET" display 1 '' --no-build
cp "$work/valid.env" "$work/settings.env"
printf 'LGTM_WEB_PUBLIC_ORIGIN=https://studio.example.net/path\n' >>"$work/settings.env"
migrate "$TEST_SUBNET" origin 1 '' --no-build
cp "$work/valid.env" "$work/settings.env"
mkdir -p "$work/state"
install -m 600 /dev/null "$work/state/website-admin.key"
migrate "$TEST_SUBNET" credential 1 '' --no-build
rm -f "$work/state/website-admin.key"

local_images=$'lgtm-server\nlgtm-web\nlgtm-editor\nlgtm-review-browser'
images=$local_images$'\npostgres\nopenbao/openbao\nrunner-files'
migrate "$TEST_SUBNET" lgtm-web-image 1 $'lgtm-server\nlgtm-web' --no-build
grep -q 'is missing' "$work/output"
migrate "$TEST_SUBNET" postgres-image 1 "$local_images"$'\npostgres' --no-build
migrate "$TEST_SUBNET" bare 1 "$images" --no-build
migrate "$TEST_SUBNET" build 1 build
migrate "$TEST_SUBNET" pull 1 $'build\npull'
built=$'build\npull\n'"$images"
migrate "$TEST_SUBNET" joined 1 "$built"
grep -q 'late-proxy' "$work/output"
printf '%s\n' 'Invalid settings, partial starts, foreign containers and image failures preserve the running project.'

database=$'prepare-db\npostgres\nreconcile-db\nseal'
website=$'review-browser\nserver\nweb'
migrate "$prefix.0/28" no 0 "$database" --until vault
migrate "$prefix.0/28" no 0 "$database"$'\n'"$local_images"$'\nrunner-files\n'"$website" --no-build
migrate "$prefix.0/28" no 0 "$database"$'\nbuild\nrunner-files\n'"$website"
migrate "$TEST_SUBNET" yes 1 "$images"$'\ndown' --no-build
migrate "$prefix.0/24" busy 1 "$images"$'\ndown' --no-build
migrate "$TEST_SUBNET" postgres 47 "$images"$'\ndown\nprepare-db\npostgres' --no-build
migrate "$TEST_SUBNET" no 0 "$database"$'\n'"$local_images"$'\nrunner-files\n'"$website" --no-build
grep -qx 'phase ready done' "$work/output"
rm -f "$work/docker-calls.removed"
migrate "$TEST_SUBNET" no 0 "$images"$'\ndown\n'"$database"$'\n'"$website" --no-build
rm -f "$work/docker-calls.removed"
migrate "$TEST_SUBNET" no 0 "$built"$'\ndown\n'"$database"$'\n'"$website"
grep -qx 'phase ready done' "$work/output"
printf '%s\n' 'A changed network is removed before database startup, including after interruption.'
