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

# Print the free subnets of the Docker daemon's local address pools that private test stacks
# may use: the pools' size, less the blocks that other networks hold, less a reserve of
# LGTM_TEST_STACK_SUBNET_RESERVE blocks, four by default, for other users. The networks of test
# stacks do not count, because the stack slots already bound them. A daemon without its own pools
# uses Docker's defaults: fifteen /16 blocks from 172.17.0.0 to 172.31.0.0, and sixteen /20
# blocks of 192.168.0.0/16.
test_stack_free_subnets() {
    local reserve=${LGTM_TEST_STACK_SUBNET_RESERVE:-4} pools networks second
    [[ $reserve =~ ^[0-9]+$ ]] || return 1
    pools=$(docker info --format '{{range .DefaultAddressPools}}{{.Base}} {{.Size}}{{"\n"}}{{end}}' 2>/dev/null) ||
        return 1
    if [[ -z ${pools//[[:space:]]/} ]]; then
        pools=$(for ((second = 17; second <= 31; second++)); do printf '172.%d.0.0/16 16\n' "$second"; done
            printf '192.168.0.0/16 20\n')
    fi
    networks=$(docker network ls -q 2>/dev/null) && [[ -n $networks ]] &&
        networks=$(docker network inspect --format \
            '{{or (index .Labels "com.docker.compose.project") "-"}}{{range .IPAM.Config}} {{.Subnet}}{{end}}' \
            $networks 2>/dev/null) || return 1
    { sed 's/^/pool /' <<<"$pools"; sed 's/^/net /' <<<"$networks"; } | awk -v reserve="$reserve" '
        function address(text, part) {
            split(text, part, ".")
            return ((part[1] * 256 + part[2]) * 256 + part[3]) * 256 + part[4]
        }
        function test_stack(project) {
            return (project ~ /^lgtm-s2w-[0-9a-f]+$/ && length(project) == 17) ||
                (project ~ /^lgtm-s4-[0-9a-f]+$/ && length(project) == 40)
        }
        $1 == "pool" {
            if ($2 !~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+$/ || $3 !~ /^[0-9]+$/) { bad = 1; next }
            split($2, cidr, "/")
            if ($3 < cidr[2] || $3 > 30) { bad = 1; next }
            pools++
            base[pools] = address(cidr[1]); bits[pools] = cidr[2]; size[pools] = $3
            total += 2 ^ ($3 - cidr[2])
            next
        }
        $1 == "net" && !test_stack($2) {
            for (field = 3; field <= NF; field++) {
                if ($field !~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+$/) continue
                split($field, cidr, "/")
                start = address(cidr[1]); length_ = cidr[2]
                for (pool = 1; pool <= pools; pool++) {
                    common = length_ < bits[pool] ? length_ : bits[pool]
                    if (int(start / 2 ^ (32 - common)) != int(base[pool] / 2 ^ (32 - common))) continue
                    first = int((length_ >= bits[pool] ? start : base[pool]) / 2 ^ (32 - size[pool]))
                    count = length_ >= size[pool] ? 1 : 2 ^ (size[pool] - (length_ > bits[pool] ? length_ : bits[pool]))
                    for (block = 0; block < count; block++) held[pool " " first + block] = 1
                }
            }
        }
        END {
            if (bad || !pools) exit 1
            for (key in held) taken++
            print total - taken - reserve
        }
    '
}

# Hold one stack slot for the life of the calling shell, or fail after a fixed number of seconds
# when no slot is free. Every private stack takes up to four Docker networks, and each network
# takes a subnet from the daemon's local address pools. The slots belong to the Docker daemon,
# not to one gate run, so that gate runs side by side share them. They keep the daemon's test
# stacks at LGTM_TEST_STACK_SLOTS at once, five by default, and at no more than the free
# subnets allow, measured when the claim starts. The slot files lie in
# LGTM_TEST_STACK_SLOT_DIR, by default a folder of this user under /tmp, which every gate run of
# the user shares whatever its TMPDIR. A claim happens only in a gate run, which names its port
# pool in LGTM_TEST_PORT_POOL. The lock belongs to an open descriptor, so it ends with the
# shell and with its last child, even after a kill. A subshell inherits the descriptor, so a
# later claim there keeps the slot. Only a busy slot makes the claim wait: any other error of
# the lock ends the claim at once.
test_claim_stack_slot() {
    local pool=${LGTM_TEST_PORT_POOL:-} wanted=${LGTM_TEST_STACK_SLOTS:-5} wait=${LGTM_TEST_STACK_SLOT_WAIT:-1800}
    local folder=${LGTM_TEST_STACK_SLOT_DIR:-/tmp/lgtm-test-stack-slots-$UID} daemon free slots slot fd status deadline
    local busy=75
    [[ -n $pool ]] || return 0
    [[ -n ${test_stack_slot_fd:-} ]] && return 0
    [[ $pool == /* && -d $pool && -O $pool && ! -L $pool && $wanted =~ ^[1-9][0-9]*$ && $wait =~ ^[0-9]+$ &&
        $folder == /* ]] || return 1
    daemon=$(docker info --format '{{.ID}}' 2>/dev/null) && [[ -n $daemon ]] || {
        printf 'The Docker daemon did not report its identity, so no stack slot can be claimed.\n' >&2
        return 1
    }
    daemon=${daemon//[^A-Za-z0-9-]/_}
    mkdir -p -m 0700 -- "$folder" "$folder/$daemon" 2>/dev/null
    [[ -d $folder && -O $folder && ! -L $folder && -d $folder/$daemon && -O $folder/$daemon &&
        ! -L $folder/$daemon ]] || {
        printf 'The folder of stack slots %s is not a folder of this user.\n' "$folder/$daemon" >&2
        return 1
    }
    slots=$wanted
    if free=$(test_stack_free_subnets) && [[ $free =~ ^-?[0-9]+$ ]]; then
        if ((free < 4)); then
            printf 'The Docker daemon has %d free subnets for test stacks, and a stack needs four.\n' "$free" >&2
            return 1
        fi
        ((free / 4 < slots)) && slots=$((free / 4))
    fi
    deadline=$((SECONDS + wait))
    while :; do
        for ((slot = 0; slot < slots; slot++)); do
            exec {fd}>>"$folder/$daemon/$slot" || return 1
            status=0
            flock --nonblock --conflict-exit-code "$busy" "$fd" || status=$?
            if ((status == 0)); then
                test_stack_slot_fd=$fd
                return 0
            fi
            exec {fd}>&-
            if ((status != busy)); then
                printf 'The stack slot %s could not be locked: flock ended with status %d.\n' \
                    "$folder/$daemon/$slot" "$status" >&2
                return 1
            fi
        done
        if ((SECONDS >= deadline)); then
            printf 'No stack slot of the Docker daemon was free within %d seconds.\n' "$wait" >&2
            return 1
        fi
        sleep 1
    done
}
