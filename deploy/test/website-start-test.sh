#!/usr/bin/env bash
# Exercise startup reconciliation with a stand-in for the deployment host.
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
source "$root/deploy/up.sh"

fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
umask 077
unset LGTM_WEBSITE_ADMIN_FILE LGTM_WEBSITE_ADMIN_DIGEST
export LGTM_STACK_STATE_DIR=$fixture
compose_snapshot=''
website_published_port=''
prepare_website_start
[[ $LGTM_WEBSITE_ADMIN_FILE == "$fixture/website-admin.key" && $(stat -c '%a' "$LGTM_WEBSITE_ADMIN_FILE") == 600 ]]
[[ $(wc -c <"$LGTM_WEBSITE_ADMIN_FILE") == 64 && $LGTM_WEBSITE_ADMIN_DIGEST =~ ^[0-9a-f]{64}$ ]]
initial_digest=$LGTM_WEBSITE_ADMIN_DIGEST
unset LGTM_WEBSITE_ADMIN_FILE LGTM_WEBSITE_ADMIN_DIGEST
prepare_website_start
[[ $LGTM_WEBSITE_ADMIN_DIGEST == "$initial_digest" ]]

compose() {
    case "${*}" in
        *'website-admin status') cat "$fixture/state" ;;
        *'website-admin apply 7 18001')
            [[ $(cat "$fixture/relay") == 18001 && -f $fixture/probed ]] || return 1
            printf '%s\n' 'apply' >>"$fixture/calls"
            jq '.effective_port = .port | .effective_enabled = .enabled' "$fixture/state" >"$fixture/new"
            mv "$fixture/new" "$fixture/state"
            cat "$fixture/state"
            [[ $scenario != lost-reply ]]
            ;;
        *'website-admin failed 7 18001') printf '%s\n' 'failed' >>"$fixture/calls" ;;
        *'up'*'website-port')
            printf '%s\n' "port $LGTM_WEBSITE_PUBLISHED_PORT" >>"$fixture/calls"
            if [[ $LGTM_WEBSITE_PUBLISHED_PORT == 18001 && $scenario == occupied ]]; then return 1; fi
            printf '%s\n' "$LGTM_WEBSITE_PUBLISHED_PORT" >"$fixture/relay"
            ;;
        *'port website-port 8080') printf '127.0.0.1:%s\n' "$(cat "$fixture/relay")" ;;
        *) printf 'Unexpected Compose call: %s\n' "$*" >&2; return 1 ;;
    esac
}

curl() {
    [[ ${!#} == 'http://127.0.0.1:18001/healthz' && $(cat "$fixture/relay") == 18001 ]] || return 1
    : >"$fixture/probed"
    printf 204
}

for scenario in applied occupied lost-reply; do
    : >"$fixture/calls"
    rm -f -- "$fixture/probed" "$fixture/relay"
    printf '%s\n' '{"revision":7,"port":18001,"enabled":false,"effective_port":18002,"effective_enabled":true,"original_port":18000}' >"$fixture/state"
    reconcile_website_mapping
    if [[ $scenario == occupied ]]; then
        [[ $website_published_port == 18002 && $(cat "$fixture/calls") == $'port 18001\nfailed\nport 18002' ]]
        jq -e '.effective_port == 18002 and .effective_enabled' "$fixture/state" >/dev/null
    else
        [[ $website_published_port == 18001 && $(cat "$fixture/calls") == $'port 18001\napply' ]]
        jq -e '.effective_port == 18001 and (.effective_enabled | not)' "$fixture/state" >/dev/null
    fi
done
printf '%s\n' 'Website startup applied the saved settings, restored an occupied port, and kept a committed receipt after a lost reply.'
