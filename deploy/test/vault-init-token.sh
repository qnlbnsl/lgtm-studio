#!/usr/bin/env bash
# Issue 1647: the response of the OpenBao initialization holds the only copy of the root token.
# A run of the initialization job that ends after OpenBao is initialized and before the response is
# published must not lose it: the next run publishes the kept response and finishes the setup.
# A response in another layout is named as such (also issue 1647).
# Run: bash deploy/test/vault-init-token.sh
# Each case uses its own Compose project and state folder from stack-testlib.sh.
source "$(dirname -- "${BASH_SOURCE[0]}")/stack-testlib.sh"

ASSERTIONS=(vault_init_keeps_the_root_token)
V=vault_init_keeps_the_root_token

# The first call of sync in the job comes right after the response is written. A stand-in for it
# on the job's search path stops the job there. In the case killed, the stand-in waits, and the
# test kills the job's container from the host, so that no trap of the job runs. In the case
# failed, the stand-in fails, so that the job's cleanup runs.
stopped_marker='The job reached its first sync.'
stand_in_sync() {
    local mode=$1 file=$WORK/sync-$1
    case $mode in
        killed) printf '%s\n' '#!/bin/sh' "printf '%s\\n' '$stopped_marker' >&2" 'exec sleep 600' >"$file" ;;
        failed) printf '%s\n' '#!/bin/sh' 'exit 1' >"$file" ;;
    esac
    chmod 0755 "$file" && printf '%s\n' "$file"
}

job_container() {
    docker ps -q --filter "label=com.docker.compose.project=$P" \
        --filter label=com.docker.compose.service=openbao-init
}

reached_sync() { grep -Fxq "$stopped_marker" "$WORK/killed.out"; }

# Run the job with the waiting stand-in, and kill its container once it waits.
killed_job() {
    local pid container
    ( cd "$root" && envrun timeout 300 docker compose -f deploy/compose.yaml -p "$P" --profile setup \
        run --rm -T -v "$1:/usr/local/bin/sync:ro" openbao-init ) >"$WORK/killed.out" 2>&1 &
    pid=$!
    if await 120 reached_sync && container=$(job_container) && [[ -n $container ]]; then
        docker kill "$container" >/dev/null 2>&1
    fi
    wait "$pid"
    RC=$?
}

job() {
    OUT=$( cd "$root" && envrun timeout 300 docker compose -f deploy/compose.yaml -p "$P" --profile setup \
        run --rm -T "$@" openbao-init 2>&1 )
    RC=$?
}

vault_up() { up_db && sp_ok seal && dc up -d openbao >/dev/null 2>&1 && await 90 vault_uninitialized; }
admin_listing() { rootsh 'ls -A /s/admin | sort | tr "\n" " "'; }
root_token_opens_the_vault() {
    local tok
    tok=$(root_token) && [[ -n $tok ]] && bao_run "$tok" token lookup
}
credential_signs_in() { SEED='' as_server 'printf %s "$login"' | jq -e '.auth.client_token | length > 0'; }

interrupted_first_run() {
    local mode=$1 stub
    stack_new
    check $V "[$mode] the vault is up and uninitialized" vault_up || return 0
    stub=$(stand_in_sync "$mode") || return 1
    if [[ $mode == killed ]]; then
        killed_job "$stub"
        check $V "[$mode] the job reached the step after the initialization" reached_sync
    else
        job -v "$stub:/usr/local/bin/sync:ro"
    fi
    check $V "[$mode] the interrupted run fails" test "$RC" -ne 0
    check $V "[$mode] OpenBao is initialized by the interrupted run" vault_open
    check $V "[$mode] no response is published by the interrupted run" neg sexists admin/init-response.json
    job
    check $V "[$mode] the next run succeeds" test "$RC" -eq 0
    check $V "[$mode] the response is published with owner 10002:10002 and mode 400" \
        test "$(sstat admin/init-response.json)" = "10002:10002 400"
    check $V "[$mode] the published root token opens the vault" root_token_opens_the_vault
    check $V "[$mode] the published credential signs in" credential_signs_in
    check $V "[$mode] no kept response remains" \
        test "$(admin_listing)" = "init-response.json postgres-admin.password "
}

# A response in another layout, as a changed image might write, is named as such, beside the
# sentence about the incomplete state.
layout_sentence='The saved initialization response does not have the layout that the pinned OpenBao image writes.'
has() { grep -Fq -- "$2" <<<"$1"; }
# The file keeps its owner and mode, because the rewrite happens in place.
add_layout_field() {
    rootsh 'awk '\''{ print } /^  "unseal_shares": 1,$/ { print "  \"unseal_extra\": 1," }'\'' /s/admin/init-response.json >/tmp/r &&
        cat /tmp/r >/s/admin/init-response.json' &&
        [[ $(scat admin/init-response.json | wc -l) -eq 16 ]]
}
other_layout() {
    check $V "[layout] the response gains a field of another layout" add_layout_field
    check $V "[layout] the response keeps owner 10002:10002 and mode 400" \
        test "$(sstat admin/init-response.json)" = "10002:10002 400"
    job
    check $V "[layout] the run with the other layout fails" test "$RC" -ne 0
    check $V "[layout] the diagnostic names the layout" has "$OUT" "$layout_sentence"
    check $V "[layout] the diagnostic still names the incomplete state" \
        has "$OUT" 'vault is initialized but bootstrap state is incomplete'
}

export_fns
interrupted_first_run killed
interrupted_first_run failed
other_layout
finish
