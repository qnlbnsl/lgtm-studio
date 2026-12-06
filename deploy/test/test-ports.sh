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

# test_port_free reports whether a loopback port can be bound now.
test_port_free() {
    python3 - "$1" <<'PY' 2>/dev/null
import socket
import sys

with socket.socket() as probe:
    probe.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        probe.bind(("127.0.0.1", int(sys.argv[1])))
    except OSError:
        sys.exit(1)
PY
}

# test_display_ports prints a range of display ports, such as 41230-41233, for a private test
# stack's LGTM_DISPLAY_PORTS or LGTM_DISPLAY_PLAIN_PORTS. The everyday stack publishes 8790 to 8849,
# and a test stack that kept those defaults would collide with it and with every other test stack.
# The range lies in the private range of test_fixture_port_range, so it never holds 8787, 8788,
# 8443 or 8790 to 8849.
# Each of its ports can be bound now, and a gate run claims each one. The optional argument is the
# number of ports, 4 by default and at most 20; a test stack opens few frames.
test_display_ports() {
    local count=${1:-4} low high first port attempt free
    [[ $count =~ ^[1-9][0-9]?$ ]] && ((count <= 20)) || return 1
    read -r low high < <(test_fixture_port_range) || return 1
    ((high - low + 1 >= count)) || return 1
    for ((attempt = 0; attempt < 40; attempt++)); do
        first=$((low + (RANDOM * 32768 + RANDOM) % (high - low - count + 2)))
        free=1
        for ((port = first; port < first + count; port++)); do
            case $port in
                8443 | 8787 | 8788 | 879[0-9] | 88[0-4][0-9]) free=0 ;;
            esac
            ((free)) && test_port_free "$port" || { free=0; break; }
        done
        ((free)) || continue
        for ((port = first; port < first + count; port++)); do
            test_claim_port "$port" || { free=0; break; }
        done
        if ((free)); then
            printf '%d-%d\n' "$first" $((first + count - 1))
            return 0
        fi
    done
    return 1
}

# Run one query of the Docker daemon and keep its output in test_query_result. The query runs as
# a background job, so that a signal to the calling shell runs its trap at once, and it ends at
# the deadline of the claim's queries, test_query_deadline. A caller must not run this function
# in a command substitution, whose subshell would hold the trap until the query ends. A trap of the calling shell ends a running query with
# test_cancel_daemon_query. The query stays in the shell's process group, so a signal to the
# group reaches it too.
test_daemon_query() {
    local remaining=$((test_query_deadline - SECONDS)) status=0
    test_query_result=''
    ((remaining > 0)) || return 124
    test_query_out=$(mktemp "${TMPDIR:-/tmp}/lgtm-docker-query.XXXXXXXX") || return 1
    timeout --foreground --kill-after=2 "$remaining" docker "$@" >"$test_query_out" 2>/dev/null &
    test_query_pid=$!
    wait "$test_query_pid" || status=$?
    # A trap that only records a signal interrupts the wait, and the query goes on.
    while ((status > 128)) && kill -0 "$test_query_pid" 2>/dev/null; do
        status=0
        wait "$test_query_pid" || status=$?
    done
    test_query_pid=''
    if ((status == 0)); then test_query_result=$(<"$test_query_out") || status=1; fi
    rm -f -- "$test_query_out"
    test_query_out=''
    return "$status"
}

test_cancel_daemon_query() {
    if [[ -n ${test_query_pid:-} ]]; then
        kill -TERM "$test_query_pid" 2>/dev/null
        wait "$test_query_pid" 2>/dev/null
    fi
    if [[ -n ${test_query_out:-} ]]; then rm -f -- "$test_query_out"; fi
    test_query_pid='' test_query_out=''
}

# Name why a query of the daemon gave no answer.
test_query_failure() {
    if (($1 == 124 || $1 == 137)); then
        printf 'did not answer within the %d seconds of the claim'"'"'s queries' "$test_query_wait"
    else
        printf 'ended with status %d' "$1"
    fi
}

# Print the free subnets of the Docker daemon's local address pools that private test stacks
# may use: the pools' size, less the blocks that networks hold, less a reserve of
# LGTM_TEST_STACK_SUBNET_RESERVE blocks, four by default, for other users. The first argument is
# the number of stack slots that other claims hold now. The networks of test stacks count as
# free up to four blocks for each held slot, because those slots already bound them. Beyond
# that, they belong to stacks that no slot accounts for, such as the leftovers of a killed run,
# and they count as taken. A daemon without its own pools uses Docker's defaults: fifteen /16
# blocks from 172.17.0.0 to 172.31.0.0, and sixteen /20 blocks of 192.168.0.0/16. When the
# capacity cannot be read, the function names the cause and fails. It keeps the number in
# test_free_subnets, for the reason given at test_daemon_query.
test_stack_free_subnets() {
    local held=$1 reserve=${LGTM_TEST_STACK_SUBNET_RESERVE:-4} pools ids networks second attempt status=0
    [[ $reserve =~ ^[0-9]+$ ]] || {
        printf 'LGTM_TEST_STACK_SUBNET_RESERVE is not a number of subnets.\n' >&2
        return 1
    }
    test_free_subnets=''
    test_daemon_query info --format '{{range .DefaultAddressPools}}{{.Base}} {{.Size}}{{"\n"}}{{end}}' || {
        status=$?
        printf 'The Docker daemon %s when asked for its address pools.\n' "$(test_query_failure "$status")" >&2
        return 1
    }
    pools=$test_query_result
    if [[ -z ${pools//[[:space:]]/} ]]; then
        pools=$(for ((second = 17; second <= 31; second++)); do printf '172.%d.0.0/16 16\n' "$second"; done
            printf '192.168.0.0/16 20\n')
    fi
    # A network can be removed between the list and its inspection, and the inspection then
    # fails. A fresh snapshot is taken a few times before the capacity counts as unknown.
    for ((attempt = 1; ; attempt++)); do
        status=0
        test_daemon_query network ls -q || status=$?
        ids=$test_query_result
        if ((status == 0)) && [[ -z ${ids//[[:space:]]/} ]]; then
            networks=''
            break
        fi
        if ((status == 0)); then
            # The identifiers are separate words.
            # shellcheck disable=SC2086
            test_daemon_query network inspect --format \
                '{{or (index .Labels "com.docker.compose.project") "-"}}{{range .IPAM.Config}} {{.Subnet}}{{end}}' \
                $ids || status=$?
            networks=$test_query_result
            ((status == 0)) && break
        fi
        if ((status == 124 || status == 137 || attempt >= 5)); then
            printf 'The networks of the Docker daemon could not be read in %d attempts: the last query %s.\n' \
                "$attempt" "$(test_query_failure "$status")" >&2
            return 1
        fi
        sleep 0.2
    done
    test_free_subnets=$({ sed 's/^/pool /' <<<"$pools"; [[ -z $networks ]] || sed 's/^/net /' <<<"$networks"; } |
        awk -v reserve="$reserve" -v slots="$held" '
        function address(text, part) {
            split(text, part, ".")
            return ((part[1] * 256 + part[2]) * 256 + part[3]) * 256 + part[4]
        }
        function test_stack(project) {
            return (project ~ /^lgtm-s2w-[0-9a-f]+$/ && length(project) == 17) ||
                (project ~ /^lgtm-s4-[0-9a-f]+$/ && length(project) == 40)
        }
        $1 == "pool" {
            if ($2 !~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+$/ || $3 !~ /^[0-9]+$/) { bad = $0; next }
            split($2, cidr, "/")
            if ($3 < cidr[2] || $3 > 30) { bad = $0; next }
            pools++
            base[pools] = address(cidr[1]); bits[pools] = cidr[2]; size[pools] = $3
            total += 2 ^ ($3 - cidr[2])
            next
        }
        $1 == "net" {
            kind = test_stack($2) ? "test" : "other"
            for (field = 3; field <= NF; field++) {
                if ($field !~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+$/) continue
                split($field, cidr, "/")
                start = address(cidr[1]); length_ = cidr[2]
                for (pool = 1; pool <= pools; pool++) {
                    common = length_ < bits[pool] ? length_ : bits[pool]
                    if (int(start / 2 ^ (32 - common)) != int(base[pool] / 2 ^ (32 - common))) continue
                    first = int((length_ >= bits[pool] ? start : base[pool]) / 2 ^ (32 - size[pool]))
                    count = length_ >= size[pool] ? 1 : 2 ^ (size[pool] - (length_ > bits[pool] ? length_ : bits[pool]))
                    for (block = 0; block < count; block++) {
                        key = pool " " first + block
                        if (kind == "other" || !(key in held)) held[key] = kind
                    }
                }
            }
        }
        END {
            if (bad != "") {
                printf "The Docker daemon reported an address pool that this check cannot read: %s\n", substr(bad, 6) > "/dev/stderr"
                exit 1
            }
            if (!pools) {
                print "The Docker daemon reported no address pools." > "/dev/stderr"
                exit 1
            }
            for (key in held) if (held[key] == "test") tests++; else others++
            unaccounted = tests - 4 * slots
            if (unaccounted < 0) unaccounted = 0
            print total - others - unaccounted - reserve
        }
    ')
}

# Count the slot files of a folder that another claim holds now. A free slot is locked for a
# moment and released, so a claim at that moment finds it busy and tries the next one.
test_held_stack_slots() {
    local folder=$1 file fd status held=0
    for file in "$folder"/*; do
        [[ ${file##*/} =~ ^[0-9]+$ && -f $file ]] || continue
        exec {fd}>>"$file" || return 1
        status=0
        flock --nonblock --conflict-exit-code 75 "$fd" || status=$?
        exec {fd}>&-
        case $status in
            0) ;;
            75) held=$((held + 1)) ;;
            *) return 1 ;;
        esac
    done
    printf '%d\n' "$held"
}

# Claim one stack slot under the claim lock. The first call measures the capacity in slots. A
# slot is claimed only while the held slots, whatever their numbers, stay below that capacity, so
# a capacity that fell since an earlier claim is respected. The function returns the busy status
# when every slot of the capacity is held, and names any other failure. It runs in the caller's
# shell and sets the caller's held, free and slots.
test_claim_free_slot() {
    local folder=$1 slot fd status
    held=$(test_held_stack_slots "$folder") || {
        printf 'The stack slots in %s could not be counted.\n' "$folder" >&2
        return 1
    }
    if [[ -z $slots ]]; then
        test_stack_free_subnets "$held" && free=$test_free_subnets && [[ $free =~ ^-?[0-9]+$ ]] || {
            printf 'The free subnets of the Docker daemon are unknown, so no stack slot can be claimed.\n' >&2
            return 1
        }
        if ((free < 4)); then
            printf 'The Docker daemon has %d free subnets for test stacks, and a stack needs four.\n' "$free" >&2
            return 1
        fi
        slots=$wanted
        ((free / 4 < slots)) && slots=$((free / 4))
    fi
    ((held < slots)) || return "$busy"
    # Fewer than held + 1 numbers can be held, so a free number lies at or below held.
    for ((slot = 0; slot <= held; slot++)); do
        exec {fd}>>"$folder/$slot" || return 1
        status=0
        flock --nonblock --conflict-exit-code "$busy" "$fd" || status=$?
        if ((status == 0)); then
            test_stack_slot_fd=$fd
            return 0
        fi
        exec {fd}>&-
        if ((status != busy)); then
            printf 'The stack slot %s could not be locked: flock ended with status %d.\n' \
                "$folder/$slot" "$status" >&2
            return 1
        fi
    done
    return "$busy"
}

# Hold one stack slot for the life of the calling shell, or fail after a fixed number of seconds
# when no slot is free. Every private stack takes up to four Docker networks, and each network
# takes a subnet from the daemon's local address pools. The slots belong to the Docker daemon,
# not to one gate run, so that gate runs side by side share them. They keep the daemon's test
# stacks at LGTM_TEST_STACK_SLOTS at once, five by default, and at no more than the free
# subnets allow, measured under the claim lock when the claim first holds it. One lock covers the
# measurement and each claim, so that two claims at the same moment cannot both count one free
# slot. It is taken without waiting, so that a signal runs the caller's trap at once. A capacity
# that cannot be measured refuses the claim. The queries of the daemon end after
# LGTM_TEST_STACK_QUERY_WAIT seconds in all, sixty by default. The slot files lie in
# LGTM_TEST_STACK_SLOT_DIR, by default a folder of this user under /tmp, which every gate run of
# the user shares whatever its TMPDIR. A claim happens only in a gate run, which names its port
# pool in LGTM_TEST_PORT_POOL. The lock of a slot belongs to an open descriptor, so it ends with
# the shell and with its last child, even after a kill. A subshell inherits the descriptor, so a
# later claim there keeps the slot. Only a busy slot or a busy claim lock makes the claim wait:
# any other error of a lock ends the claim at once.
test_claim_stack_slot() {
    local pool=${LGTM_TEST_PORT_POOL:-} wanted=${LGTM_TEST_STACK_SLOTS:-5} wait=${LGTM_TEST_STACK_SLOT_WAIT:-1800}
    local folder=${LGTM_TEST_STACK_SLOT_DIR:-/tmp/lgtm-test-stack-slots-$UID} daemon free='' held slots='' lock status
    local deadline busy=75 test_query_wait=${LGTM_TEST_STACK_QUERY_WAIT:-60} test_query_deadline
    [[ -n $pool ]] || return 0
    [[ -n ${test_stack_slot_fd:-} ]] && return 0
    [[ $pool == /* && -d $pool && -O $pool && ! -L $pool && $wanted =~ ^[1-9][0-9]*$ && $wait =~ ^[0-9]+$ &&
        $test_query_wait =~ ^[1-9][0-9]*$ && $folder == /* ]] || return 1
    # Both deadlines start before the first query of the daemon.
    deadline=$((SECONDS + wait))
    test_query_deadline=$((SECONDS + test_query_wait))
    test_daemon_query info --format '{{.ID}}' || {
        status=$?
        printf 'The Docker daemon %s when asked for its identity, so no stack slot can be claimed.\n' \
            "$(test_query_failure "$status")" >&2
        return 1
    }
    daemon=$test_query_result
    [[ -n $daemon ]] || {
        printf 'The Docker daemon reported an empty identity, so no stack slot can be claimed.\n' >&2
        return 1
    }
    daemon=${daemon//[^A-Za-z0-9-]/_}
    mkdir -p -m 0700 -- "$folder" "$folder/$daemon" 2>/dev/null
    [[ -d $folder && -O $folder && ! -L $folder && -d $folder/$daemon && -O $folder/$daemon &&
        ! -L $folder/$daemon ]] || {
        printf 'The folder of stack slots %s is not a folder of this user.\n' "$folder/$daemon" >&2
        return 1
    }
    exec {lock}>>"$folder/$daemon/claim" || {
        printf 'The claim lock %s could not be opened.\n' "$folder/$daemon/claim" >&2
        return 1
    }
    while :; do
        status=0
        flock --nonblock --conflict-exit-code "$busy" "$lock" || status=$?
        if ((status == 0)); then
            test_claim_free_slot "$folder/$daemon" || status=$?
            flock --unlock "$lock"
            if ((status == 0)); then
                exec {lock}>&-
                return 0
            fi
        elif ((status != busy)); then
            printf 'The claim lock %s could not be taken: flock ended with status %d.\n' \
                "$folder/$daemon/claim" "$status" >&2
        fi
        if ((status != busy)); then
            exec {lock}>&-
            return 1
        fi
        if ((SECONDS >= deadline)); then
            exec {lock}>&-
            printf 'No stack slot of the Docker daemon was free within %d seconds.\n' "$wait" >&2
            return 1
        fi
        sleep 1
    done
}
