#!/usr/bin/env bash
# Choose private ports outside the kernel's range for outgoing connections.
test_fixture_port_range() {
    local ephemeral_first=32768 ephemeral_last=60999 low=10000 high=65535
    local range=/proc/sys/net/ipv4/ip_local_port_range
    if [[ -r $range ]]; then
        read -r ephemeral_first ephemeral_last <"$range" || return 1
    fi
    if ((ephemeral_first - low >= high - ephemeral_last)); then
        high=$((ephemeral_first - 1))
    elif ((ephemeral_last >= low)); then
        low=$((ephemeral_last + 1))
    fi
    ((low <= high)) && printf '%d %d\n' "$low" "$high"
}

# Keep each port in the same gate run assigned to just one fixture, even before Docker binds it.
test_claim_port() {
    local port=$1 pool=${LGTM_TEST_PORT_POOL:-}
    [[ -n $pool ]] || return 0
    [[ $pool == /* && -d $pool && -O $pool && ! -L $pool ]] &&
        mkdir -- "$pool/$port" 2>/dev/null
}

# Hold one stack slot of the gate run for the life of the calling shell, or for a fixed number
# of seconds when no slot is free. Every private stack takes up to four Docker networks, and each
# network takes a subnet from Docker's default address pools, which hold 31 subnets on a daemon
# without its own pools. The slots keep a gate run's stacks at LGTM_TEST_STACK_SLOTS at once,
# five by default, so that the run takes at most 20 subnets and leaves the rest to other users.
# The lock belongs to an open descriptor, so it ends with the shell and with its last child,
# even after a kill. A subshell inherits the descriptor, so a later claim there keeps the slot.
test_claim_stack_slot() {
    local pool=${LGTM_TEST_PORT_POOL:-} slots=${LGTM_TEST_STACK_SLOTS:-5} slot fd deadline
    [[ -n $pool ]] || return 0
    [[ -n ${test_stack_slot_fd:-} ]] && return 0
    [[ $pool == /* && -d $pool && -O $pool && ! -L $pool && $slots =~ ^[1-9][0-9]*$ ]] || return 1
    mkdir -p -- "$pool/stack-slots" || return 1
    deadline=$((SECONDS + ${LGTM_TEST_STACK_SLOT_WAIT:-1800}))
    while :; do
        for ((slot = 0; slot < slots; slot++)); do
            exec {fd}>>"$pool/stack-slots/$slot" || return 1
            if flock --nonblock "$fd"; then
                test_stack_slot_fd=$fd
                return 0
            fi
            exec {fd}>&-
        done
        if ((SECONDS >= deadline)); then
            printf 'No stack slot of the gate run was free within %d seconds.\n' \
                "${LGTM_TEST_STACK_SLOT_WAIT:-1800}" >&2
            return 1
        fi
        sleep 1
    done
}
