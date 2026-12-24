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
        echo '0123456789abcdef route-test_edge' ;;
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
export TEST_ROUTES='[{"dst":"default"},{"dst":"'"$prefix"'.0/28","dev":"br-0123456789ab","protocol":"kernel"},{"dst":"'"$prefix"'.1","dev":"br-0123456789ab","protocol":"kernel"}]'
network_model | check_stack_routes
printf 'LGTM_STACK_NETWORK_PREFIX=10.211.31\n' >"$work/settings.env"
network_model | jq -e '[.networks[].ipam.config[0].subnet] | unique | length == 7 and all(.[]; startswith("10.211.31.") and endswith("/28"))' >/dev/null
network_model | check_stack_routes
prefix=10.211.31
for dst in "${prefix%.*}.0.0/16" "$prefix.16/28" "$prefix.25"; do
    status=0
    launch "TEST_COMPOSE=$real_docker" "COMPOSE_ENV_FILES=$work/settings.env" COMPOSE_PROJECT_NAME=route-test \
        "TEST_ROUTES=[{\"dst\":\"$dst\",\"dev\":\"eth0\",\"protocol\":\"kernel\"}]" \
        "$root/deploy/up.sh" --until vault || status=$?
    [[ $status == 1 && ! -e $work/state && ! -s $work/docker-calls ]]
    grep -q 'overlaps a host route.*LGTM_STACK_NETWORK_PREFIX' "$work/output"
done
printf '%s\n' 'The launcher rejects overlapping routes and accepts its own bridges and a different private range.'
