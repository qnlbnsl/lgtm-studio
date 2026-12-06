#!/usr/bin/env bash
# This suite checks how deploy/stack-service.sh reads the stack's published website address, with
# stand-ins for Compose and the client installer. It starts nothing and changes no real file.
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
for function in local_binding update_client; do
    eval "$(sed -n "/^$function() {\$/,/^}\$/p" "$root/deploy/stack-service.sh")"
done
fail() { printf '%s\n' "$*" >&2; return 1; }
name=lgtm-stack

# The stand-ins: Compose publishes the website at $published, and the installer records its run.
published=''
stack_compose() { [[ $* == 'port web 8080' && -n $published ]] && printf '%s\n' "$published"; }
client_installer() { : >"$work/installed"; }

# A client of this computer, joined at the stack's loopback address as the installer joins it.
export XDG_CONFIG_HOME=$work/config
mkdir -p "$XDG_CONFIG_HOME/systemd/user" "$work/client" || exit 1
printf 'Environment=LGTM_CLIENT_STATE_DIR=%s\n' "$work/client" >"$XDG_CONFIG_HOME/systemd/user/lgtm-client.service"
printf '{"address": "http://127.0.0.1:8790"}\n' >"$work/client/identity.json"

# updated BINDING runs the update with Compose publishing BINDING and reports whether the client
# was updated.
updated() {
    rm -f -- "$work/installed"
    published=$1
    update_client >/dev/null 2>&1 && [[ -e $work/installed ]]
}

the_loopback_binding_updates_the_client() { updated 127.0.0.1:8790; }
the_network_binding_updates_the_client() { updated 0.0.0.0:8790; }
another_port_leaves_the_client_out() { ! updated 0.0.0.0:8795 && ! updated 127.0.0.1:8795; }
no_binding_leaves_the_client_out() { ! updated ''; }

check the_loopback_binding_updates_the_client
check the_network_binding_updates_the_client
check another_port_leaves_the_client_out
check no_binding_leaves_the_client_out
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
