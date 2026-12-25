#!/usr/bin/env bash
# This suite checks how deploy/stack-service.sh reads the stack's published website address, with
# stand-ins for Compose, Docker networks, interface addresses and the runner installer.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d) || exit 1
trap 'rm -rf -- "$work"' EXIT
passed=0
failed=0

check() {
    local name=$1
    if "$name"; then
        printf 'PASS [%s]\n' "$name"
        ((passed += 1))
    else
        printf 'FAIL [%s]\n' "$name"
        ((failed += 1))
    fi
}

# The script's functions under test, without running the script.
source "$root/deploy/web-address.sh"
for function in local_binding update_runner print_addresses; do
    eval "$(sed -n "/^$function() {\$/,/^}\$/p" "$root/deploy/stack-service.sh")"
done
fail() { printf '%s\n' "$*" >&2; return 1; }
name=lgtm-stack

# The stand-ins: Compose publishes the website at $published, and the installer records its run.
published=''
stack_compose() {
    [[ $1 == port && $2 == web && -n $published ]] || return 1
    case $3 in
        8080) printf '%s\n' "$published" ;;
        8443) printf '%s\n' "${published%:*}:8791" ;;
        *) return 1 ;;
    esac
}
runner_installer() { : >"$work/installed"; }
active=1
runner_active() { ((active)); }
docker() {
    case "$*" in
        'network ls --filter driver=bridge --quiet')
            printf '%s\n' aaaaaaaaaaaa bbbbbbbbbbbb cccccccccccc
            ;;
        'network inspect aaaaaaaaaaaa bbbbbbbbbbbb cccccccccccc')
            printf '%s\n' '[
                {"Name":"bridge","Id":"aaaaaaaaaaaa0000","Options":{}},
                {"Name":"default","Id":"bbbbbbbbbbbb0000","Options":{"com.docker.network.bridge.name":""}},
                {"Name":"named","Id":"cccccccccccc0000","Options":{"com.docker.network.bridge.name":"containers"}}
            ]'
            ;;
        *) return 1 ;;
    esac
}
ip() {
    [[ $* == '-o -4 address show' ]] || return 1
    printf '%s\n' '1: lo inet 127.0.0.1/8 scope host lo' \
        '2: eth0 inet 192.0.2.4/24 scope global eth0' \
        '3: eth1 inet 198.51.100.5/24 scope global eth1' \
        '4: eth2 inet 192.0.2.4/24 scope global eth2' \
        '5: docker0 inet 203.0.113.1/24 scope global docker0' \
        '6: br-bbbbbbbbbbbb inet 203.0.113.2/24 scope global br-bbbbbbbbbbbb' \
        '7: containers inet 203.0.113.3/24 scope global containers' \
        '7: containers inet 203.0.113.4/24 scope global secondary containers' \
        '8: br-lan inet 192.0.2.8/24 scope global br-lan'
}

# A runner of this computer, joined at the stack's loopback address as the installer joins it.
export XDG_CONFIG_HOME=$work/config
mkdir -p "$XDG_CONFIG_HOME/systemd/user" "$work/runner" || exit 1
printf 'Environment=LGTM_RUNNER_STATE_DIR=%s\n' "$work/runner" >"$XDG_CONFIG_HOME/systemd/user/lgtm-runner.service"
printf '{"address": "http://127.0.0.1:8790"}\n' >"$work/runner/identity.json"

# updated BINDING runs the update with Compose publishing BINDING and reports whether the runner
# was updated. The runner ran before the update.
updated() {
    rm -f -- "$work/installed"
    published=$1
    update_runner 1 >/dev/null 2>&1 && [[ -e $work/installed ]]
}

the_loopback_binding_updates_the_runner() { updated 127.0.0.1:8790; }
the_network_binding_updates_the_runner() { updated 0.0.0.0:8790; }
another_port_leaves_the_runner_out() { ! updated 0.0.0.0:8795 && ! updated 127.0.0.1:8795; }
no_binding_leaves_the_runner_out() { ! updated ''; }
a_runner_stopped_during_the_update_stays_stopped() {
    local active=0
    ! updated 127.0.0.1:8790
}

# The printed links of the website open in a browser on this computer.
the_printed_links_name_network_addresses_outside_docker_bridges() {
    local out
    published=0.0.0.0:8790 state=$work/state
    out=$(print_addresses 2>&1) || return 1
    [[ $(grep -c '^the server is at ' <<<"$out") == 4 ]] &&
        grep -qx 'the server is at http://127.0.0.1:8790/ and https://127.0.0.1:8791/' <<<"$out" &&
        grep -qx 'the server is at http://192.0.2.4:8790/' <<<"$out" &&
        grep -qx 'the server is at http://198.51.100.5:8790/' <<<"$out" &&
        grep -qx 'the server is at http://192.0.2.8:8790/' <<<"$out"
}

the_printed_links_use_loopback_if_interface_names_are_unavailable() (
    command() {
        [[ $* != '-v ip' ]] || return 1
        builtin command "$@"
    }
    hostname() {
        [[ $* == '-I' ]] || return 1
        printf '%s\n' '192.0.2.4 203.0.113.1'
    }
    local out
    published=0.0.0.0:8790 state=$work/state
    out=$(print_addresses 2>&1) || return 1
    [[ $(grep -c '^the server is at ' <<<"$out") == 1 ]] &&
        grep -qx 'the server is at http://127.0.0.1:8790/ and https://127.0.0.1:8791/' <<<"$out" &&
        grep -q 'The ip command is needed' <<<"$out"
)

check the_loopback_binding_updates_the_runner
check the_network_binding_updates_the_runner
check another_port_leaves_the_runner_out
check no_binding_leaves_the_runner_out
check a_runner_stopped_during_the_update_stays_stopped
check the_printed_links_name_network_addresses_outside_docker_bridges
check the_printed_links_use_loopback_if_interface_names_are_unavailable
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
