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
