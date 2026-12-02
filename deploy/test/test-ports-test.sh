#!/usr/bin/env bash
# Offline checks of the stack slot claim in test-ports.sh. A stand-in answers the
# Docker queries, and background processes hold slot files the way other claims do.
# Run it with: bash deploy/test/test-ports-test.sh
set +x
set -u -o pipefail
umask 077

test_dir=$(cd -- "${BASH_SOURCE[0]%/*}" && pwd -P) || exit 2
source "$test_dir/stack-testlib.sh" || exit 2
holders=()
trap 'for holder in "${holders[@]}"; do kill "$holder" 2>/dev/null; done; rm -rf -- "$WORK"' EXIT

# The stand-in names one daemon, one address pool from STAND_IN_POOL and no networks.
mkdir -p -- "$WORK/bin" || exit 2
cat >"$WORK/bin/docker" <<'SH' || exit 2
#!/bin/bash
case "$1 $2 ${3:-}" in
    'info --format {{.ID}}') printf '%s\n' test-daemon ;;
    'info --format '*) printf '%s\n' "$STAND_IN_POOL" ;;
    'network ls -q') ;;
    *) exit 1 ;;
esac
SH
chmod 0700 "$WORK/bin/docker" || exit 2

# Hold a lock on a file of the slot folder until the test ends, as another claim would.
hold() {
    local file=$1
    (exec 9>>"$file" && flock 9 && exec sleep 300) &
    holders+=("$!")
    while flock --nonblock "$file" true 2>/dev/null; do sleep 0.05; done
}

# claim_case <name> <pool> <held slot>... runs one claim in its own shell and writes its
# status and the slot that it locked into the case folder.
claim_case() {
    local name=$1 pool=$2 slot
    shift 2
    local case_dir=$WORK/$name
    mkdir -p -- "$case_dir/ports" "$case_dir/slots/test-daemon" || return 1
    for slot in "$@"; do
        case $slot in
            claim) hold "$case_dir/slots/test-daemon/claim" ;;
            *) hold "$case_dir/slots/test-daemon/$slot" ;;
        esac
    done
    (
        source "$test_dir/test-ports.sh" || exit 2
        export PATH="$WORK/bin:$PATH" STAND_IN_POOL=$pool
        export LGTM_TEST_PORT_POOL=$case_dir/ports LGTM_TEST_STACK_SLOT_DIR=$case_dir/slots
        export LGTM_TEST_STACK_SUBNET_RESERVE=0 LGTM_TEST_STACK_SLOT_WAIT=0 LGTM_TEST_STACK_SLOTS=5
        status=0
        test_claim_stack_slot 2>"$case_dir/errors" || status=$?
        printf '%s\n' "$status" >"$case_dir/status"
        # A slot file that this shell locked is busy for any other open of it.
        for file in "$case_dir"/slots/test-daemon/[0-9]*; do
            [[ -e $file ]] || continue
            if ! flock --nonblock "$file" true 2>/dev/null; then
                printf '%s\n' "${file##*/}" >>"$case_dir/locked"
            fi
        done
    )
}

# Issue 1825: an earlier claim holds slot 4, and the capacity has fallen to one slot.
refuse_over_capacity() {
    claim_case fallen '198.51.100.0/24 26' 4 &&
        [[ $(<"$WORK/fallen/status") != 0 ]] &&
        grep -Fxq 'No stack slot of the Docker daemon was free within 0 seconds.' "$WORK/fallen/errors" &&
        [[ $(<"$WORK/fallen/locked") == 4 ]]
}

# With room for two slots, the same held slot leaves one free, and the claim takes slot 0.
claim_below_capacity() {
    claim_case room '198.51.100.0/24 27' 4 &&
        [[ $(<"$WORK/room/status") == 0 ]] &&
        [[ $(sort -n "$WORK/room/locked" | tr '\n' ' ') == '0 4 ' ]]
}

# Another claim holds the claim lock during its measurement, so this claim waits for it.
wait_for_claim_lock() {
    claim_case locked '198.51.100.0/24 27' claim &&
        [[ $(<"$WORK/locked/status") != 0 ]] &&
        grep -Fxq 'No stack slot of the Docker daemon was free within 0 seconds.' "$WORK/locked/errors" &&
        [[ ! -e $WORK/locked/locked ]]
}

ASSERTIONS=(slot-capacity slot-lock)
check slot-capacity 'A claim refuses a slot when the held slots, whatever their numbers, fill the measured capacity.' \
    refuse_over_capacity || :
check slot-capacity 'A claim takes a free slot while the held slots stay below the measured capacity.' \
    claim_below_capacity || :
check slot-lock 'A claim waits while another claim holds the lock around the measurement and the claim.' \
    wait_for_claim_lock || :
finish
