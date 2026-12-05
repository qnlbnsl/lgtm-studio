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
