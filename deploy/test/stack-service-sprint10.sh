#!/usr/bin/env bash
# This suite checks item X10-2 of sprint 10 without a real stack, unit or runner: the update of
# the runner in `deploy/stack-service.sh update`, the removal of the nightly backup timer of an
# earlier version (2026-12-01), and the installer's `--agent-env` and `--agent-limit`. It runs copies of the two
# scripts in a scratch folder, with stand-ins for systemctl, loginctl, docker, curl and go first
# on the search path. Only configuration rendering uses the real Compose client.
set -u -o pipefail
export LC_ALL=C
umask 077

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
work=$(mktemp -d) || exit 1
passed=0
failed=0
output=''

cleanup() {
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

check() {
    local name=$1
    if "$name"; then
        printf 'PASS [%s]\n' "$name"
        ((passed += 1))
    else
        printf 'FAIL [%s]\n' "$name"
        [[ -z $output ]] || printf '%s\n' "$output" | sed 's/^/    /'
        ((failed += 1))
    fi
}

# The stand-ins write every call into $FAKE_LOG.
write_fakes() {
    mkdir -p -- "$work/bin" "$work/repo/deploy" || return 1
    cat >"$work/bin/systemctl" <<'FAKE' || return 1
#!/usr/bin/env bash
[[ ${1:-} == --user ]] && shift
printf 'systemctl %s\n' "$*" >>"$FAKE_LOG"
case ${1:-} in
    show-environment) exit 0 ;;
    is-active)
        for unit; do [[ $unit == -* || $unit == is-active ]] && continue; [[ -e $FAKE_STATE/active-$unit ]] || exit 3; done
        [[ ${2:-} == --quiet ]] || printf 'active\n'
        exit 0 ;;
    start | restart) touch -- "$FAKE_STATE/active-${!#}" ;;
    show) if [[ -s $FAKE_STATE/active-${!#} ]]; then cat -- "$FAKE_STATE/active-${!#}"
        elif [[ -e $FAKE_STATE/active-${!#} ]]; then printf 'active\n'; else printf 'inactive\n'; fi ;;
    stop) [[ -e $FAKE_STATE/active-${!#} ]] || exit 0
        rm -f -- "$FAKE_STATE/active-${!#}"
        if [[ -f $FAKE_STATE/stop-runner-during-update ]]; then
            rm -f -- "$FAKE_STATE/active-lgtm-runner.service"
        fi
        [[ ! -f $FAKE_STATE/old-network ]] || exit 1 ;;
esac
exit 0
FAKE
    cat >"$work/bin/loginctl" <<'FAKE' || return 1
#!/usr/bin/env bash
printf 'loginctl %s\n' "$*" >>"$FAKE_LOG"
[[ ${1:-} == show-user ]] && printf 'yes\n'
exit 0
FAKE
    printf '#!/bin/sh\necho "[]"\n' >"$work/bin/ip" && chmod 0755 "$work/bin/ip" || return 1
    cat >"$work/bin/docker" <<'FAKE' || return 1
#!/usr/bin/env bash
args=" $* "
case $args in
    *' config --format json '*) exec "$TEST_COMPOSE" "$@" ;;
    *' network ls '*) echo networks >>"$FAKE_LOG"
        [[ -z ${FAIL_INSPECT:-} ]] || exit 1
        if [[ -f $FAKE_STATE/old-network ]]; then echo '0123456789abcdef lgtm-s10-proof_data'; fi ;;
    *' network inspect '*) printf '[{"Subnet":"%s.0/24"}]\n' '10.211.31' ;;
    *' --profile website-port down ') echo down >>"$FAKE_LOG"
        [[ -z ${FAIL_DOWN:-} ]] || exit 1
        rm -f "$FAKE_STATE/old-network" ;;
    *' port web 8080 '*) printf '127.0.0.1:18790\n' ;;
    *' port web 8443 '*) printf '127.0.0.1:18791\n' ;;
    *' image inspect '*) printf 'sha256:0\n' ;;
    *' --entrypoint '*) [[ -z ${FAIL_OFFLINE:-} ]] || exit 1
        printf 'archive\n'; echo offline >>"$FAKE_LOG" ;;
    *' ps '*) ;;
esac
exit 0
FAKE
    cat >"$work/bin/curl" <<'FAKE' || return 1
#!/usr/bin/env bash
cat >/dev/null
printf '{"product":"lgtm-studio","contract":4}\n200'
FAKE
    cat >"$work/bin/go" <<'FAKE' || return 1
#!/usr/bin/env bash
while (($#)); do
    if [[ $1 == -o ]]; then
        printf '#!/bin/sh\necho 0.0.0-test\n' >"$2"
        chmod 0755 "$2"
    fi
    shift
done
FAKE
    cat >"$work/repo/deploy/install-runner.sh.fake" <<'FAKE' || return 1
#!/usr/bin/env bash
printf 'installer %s project=%s\n' "$*" "${COMPOSE_PROJECT_NAME:-}" >>"$FAKE_LOG"
exit "${FAKE_INSTALLER_STATUS:-0}"
FAKE
    chmod 0755 -- "$work/bin/systemctl" "$work/bin/loginctl" "$work/bin/docker" "$work/bin/curl" \
        "$work/bin/go" "$work/repo/deploy/install-runner.sh.fake"
}

# A fresh scratch home for each case. The stack's copy uses the fake installer, and the
# installer's copy is the real one.
fresh() {
    case_dir=$(mktemp -d -- "$work/case.XXXXXX") || return 1
    mkdir -p -- "$case_dir/home" "$case_dir/config" "$case_dir/state" || return 1
    export HOME=$case_dir/home XDG_CONFIG_HOME=$case_dir/config FAKE_STATE=$case_dir/state
    export FAKE_LOG=$case_dir/log LGTM_STACK_NAME=lgtm-s10-proof LGTM_STACK_HOME=$case_dir/stack
    export PATH=$work/bin:/usr/bin:/bin
    unset XDG_STATE_HOME COMPOSE_FILE LGTM_RUNNER_STATE_DIR
    : >"$FAKE_LOG"
    stack_dir=$LGTM_STACK_HOME
    units=$XDG_CONFIG_HOME/systemd/user
}

stack() {
    output=$(bash "$work/repo/deploy/stack-service.sh" "$@" 2>&1)
}

installed_stack() {
    # The state folder stands in for the one that deploy/up.sh makes at the first start.
    fresh && mkdir -p -m 0700 -- "$stack_dir/state" && printf 'LGTM_WEB_PASSWORD=x\n' >"$stack_dir/stack.env" &&
        stack install || return 1
    : >"$FAKE_LOG"
}

# The installed runner's unit names its state folder, and its identity names the server's address.
# The stand-in for docker publishes the stack's plain port at 127.0.0.1:18790. The runner runs.
installed_runner_unit() {
    local address=${1:-http://127.0.0.1:18790}
    mkdir -p -- "$units" "$case_dir/runner" &&
        printf '[Service]\nEnvironment=LGTM_RUNNER_STATE_DIR=%s\n' "$case_dir/runner" \
            >"$units/lgtm-runner.service" &&
        jq -n --arg address "$address" '{version: 1, address: $address, machineId: "m"}' \
            >"$case_dir/runner/identity.json" && touch "$FAKE_STATE/active-lgtm-runner.service"
}

# The unit of a managed runner whose program answers link-revision with the given number.
# Without a number the program refuses the command, as every runner before it does.
managed_runner_unit() {
    local bin=$case_dir/runner/lgtm-runner
    installed_runner_unit && printf 'Environment=LGTM_MANAGED_RUNNER=%s\nExecStart=%s run --wait-for-join\n' \
        "$bin" "$bin" >>"$units/lgtm-runner.service" &&
        printf '#!/bin/sh\n[ "$1" = link-revision ] && [ -n "%s" ] && echo "%s" || exit 2\n' "${1:-}" "${1:-}" >"$bin" &&
        chmod 0755 -- "$bin"
}

# The recovery is a service of its own, so its end cannot take the stack down. It ends with the stack.
install_and_remove_cover_the_recovery_service() {
    installed_stack || return 1
    local unit=$units/lgtm-s10-proof.service recover=$units/lgtm-s10-proof.recover.service
    grep -qx 'Wants=lgtm-s10-proof.recover.service' "$unit" &&
        grep -qx 'PartOf=lgtm-s10-proof.service' "$recover" && grep -qx 'After=lgtm-s10-proof.service' "$recover" &&
        grep -q "^ExecStart=.*/deploy/stack-recover.sh$" "$recover" && ! grep -q '^ExecStop' "$recover" &&
        ! grep -Eq '@LGTM_[A-Z_]+@' "$unit" "$recover" || return 1
    stack remove && [[ ! -e $unit && ! -e $recover ]] || return 1
    # An update of an earlier installation adds it.
    installed_stack && rm -- "$units/lgtm-s10-proof.recover.service" && stack update --no-backup --no-runner &&
        [[ -f $units/lgtm-s10-proof.recover.service ]]
}

# A service that waits for its next automatic start is not active, and it must not start in the
# middle of an offline operation.
offline_operations_cancel_a_pending_start() {
    local command stop offline start archive
    for command in backup restore update remove; do
        installed_stack || return 1
        archive=$case_dir/saved
        mkdir -p -- "$archive" "$case_dir/files/pgdata" && : >"$case_dir/files/pgdata/PG_VERSION" &&
            tar -czf "$archive/postgres.tar.gz" -C "$case_dir/files" . && cp -- "$archive/postgres.tar.gz" "$archive/state.tar.gz" &&
            printf '{"version":1}\n' >"$archive/backup.json" || return 1
        printf 'activating\n' >"$FAKE_STATE/active-lgtm-s10-proof.service"
        case $command in
            restore) stack restore "$archive" ;;
            update) stack update --no-runner ;;
            *) stack "$command" ;;
        esac || return 1
        stop=$(log_line '^systemctl stop lgtm-s10-proof\.service$')
        [[ -n $stop ]] && (($(log_line '^systemctl stop lgtm-s10-proof\.recover\.service$') < stop)) &&
            (($(log_line '^down$') > stop)) || return 1
        [[ $command != remove ]] || continue
        offline=$(log_line '^offline$') start=$(log_line '^systemctl start lgtm-s10-proof\.service$')
        ((stop < offline && offline < start)) || return 1
    done
    # A stack that was stopped before a backup stays stopped.
    installed_stack && rm -f -- "$FAKE_STATE/active-lgtm-s10-proof.service" && stack backup || return 1
    grep -q '^offline$' "$FAKE_LOG" && ! grep -q '^systemctl start ' "$FAKE_LOG"
}

# Docker can be away while the service waits for its next start. The cancelled start comes back then.
# A restore that has begun to change the data never starts the stack.
a_failed_operation_keeps_the_pending_start() {
    local command archive=$work/saved
    mkdir -p -- "$archive" "$work/files/pgdata" && : >"$work/files/pgdata/PG_VERSION" &&
        tar -czf "$archive/postgres.tar.gz" -C "$work/files" . && cp -- "$archive/postgres.tar.gz" "$archive/state.tar.gz" &&
        printf '{"version":1}\n' >"$archive/backup.json" || return 1
    for command in backup "restore $archive" 'update --no-runner'; do
        installed_stack && printf 'activating\n' >"$FAKE_STATE/active-lgtm-s10-proof.service" || return 1
        FAIL_DOWN=1 stack $command && return 1
        (($(log_line '^down$') < $(log_line '^systemctl start lgtm-s10-proof\.service$'))) &&
            ! grep -q '^offline$' "$FAKE_LOG" || return 1
    done
    installed_stack && printf 'activating\n' >"$FAKE_STATE/active-lgtm-s10-proof.service" || return 1
    FAIL_OFFLINE=1 stack restore "$archive" && return 1
    grep -q '^down$' "$FAKE_LOG" && ! grep -q '^systemctl start ' "$FAKE_LOG"
}

# The two services of a stack cannot be the service of another stack with a valid name.
no_stack_shares_a_unit_with_another() {
    installed_stack || return 1
    local other
    for other in lgtm-s10-proof-recover lgtm-s10-proof-backup; do
        printf 'other\n' >"$units/$other.service"
    done
    stack update --no-runner && stack remove || return 1
    [[ $(cat "$units/lgtm-s10-proof-recover.service" "$units/lgtm-s10-proof-backup.service") == $'other\nother' ]] || return 1
    LGTM_STACK_NAME=lgtm-s10-proof.recover stack remove && return 1
    grep -q 'lowercase letters, digits and dashes' <<<"$output"
}

# The line number of the first log line that matches the pattern.
log_line() {
    grep -n -m 1 -E -- "$1" "$FAKE_LOG" | cut -d: -f1
}

service_checks_networks_before_restart_or_update() {
    installed_stack || return 1
    local unit=$units/lgtm-s10-proof.service
    grep -q '^ExecStart=.*/deploy/up.sh --no-build$' "$unit" &&
        grep -q '^ExecStop=.* compose -f .*/deploy/compose.yaml --profile website-port down$' "$unit" || return 1
    FAIL_INSPECT=1 stack install && return 1
    FAIL_INSPECT=1 stack update && return 1
    [[ $(grep -cx networks "$FAKE_LOG") == 2 ]] &&
        ! grep -Eq '^systemctl (restart|stop|start) ' "$FAKE_LOG" || return 1
    : >"$FAKE_LOG"
    stack install && stack update --no-runner || return 1
    local restart stop start
    restart=$(log_line '^systemctl restart ')
    stop=$(log_line '^systemctl stop ')
    start=$(log_line '^systemctl start ')
    ((0 < restart && restart < stop && stop < start)) || return 1

    # An interrupted stop leaves the unit inactive with an old bridge.
    touch "$FAKE_STATE/old-network"
    stack update --no-backup --no-runner && return 1
    : >"$FAKE_LOG"
    stack update --no-backup --no-runner || return 1
    local down
    down=$(log_line '^down$')
    start=$(log_line '^systemctl start ')
    ((0 < down && down < start))
}

update_updates_the_runner_after_the_stack() {
    installed_stack && installed_runner_unit && stack update || return 1
    local start installer
    start=$(log_line '^systemctl start lgtm-s10-proof\.service$')
    installer=$(log_line '^installer  project=lgtm-s10-proof$')
    [[ -n $start && -n $installer ]] && ((start < installer)) &&
        [[ $(grep -c '^installer' "$FAKE_LOG") == 1 ]] || return 1
    # The command says that it updates the runner and that the agents keep running (item s1-surv-X1).
    grep -Fq 'updating the runner of this computer' <<<"$output" &&
        grep -Eiq 'agents keep running' <<<"$output" && ! grep -Eiq 'resume|ends every agent' <<<"$output"
}

update_leaves_a_managed_runner_to_its_server() {
    installed_stack && managed_runner_unit 9 && stack update || return 1
    grep -q 'server manages this runner' <<<"$output" &&
        ! grep -Eq '^installer|^systemctl (restart|stop|start) lgtm-runner' "$FAKE_LOG" || return 1
    # A stale marker on a different executable does not enable server management.
    sed -i 's|^ExecStart=.*|ExecStart=/other/runner run --wait-for-join|' "$units/lgtm-runner.service" &&
        stack update --no-backup && grep -q '^installer' "$FAKE_LOG"
}

# The server may not reach a managed runner of another link revision, so the script updates it.
update_installs_a_managed_runner_of_another_revision() {
    local revision start installer
    for revision in 8 10 ''; do
        installed_stack && managed_runner_unit "$revision" && stack update --no-backup || return 1
        start=$(log_line '^systemctl start lgtm-s10-proof\.service$')
        installer=$(log_line '^installer  project=lgtm-s10-proof$')
        [[ -n $start && -n $installer ]] && ((start < installer)) || return 1
    done
}

# A runner that somebody stopped, or that stopped because its state is unsafe, is not started.
update_leaves_a_stopped_runner() {
    local kind
    for kind in 'managed_runner_unit 8' 'managed_runner_unit 9' installed_runner_unit; do
        installed_stack && $kind && rm -f -- "$FAKE_STATE/active-lgtm-runner.service" &&
            stack update --no-backup || return 1
        ! grep -Eq '^installer|^systemctl (restart|stop|start) lgtm-runner' "$FAKE_LOG" &&
            [[ $(grep -c 'was stopped before the update; the update left it as it is' <<<"$output") == 1 ]] || return 1
    done
    # A runner that systemd starts again after a failure is not stopped.
    installed_stack && managed_runner_unit 8 && printf 'activating\n' >"$FAKE_STATE/active-lgtm-runner.service" &&
        stack update --no-backup && grep -q '^installer' "$FAKE_LOG"
}

update_respects_a_stop_during_the_update() {
    installed_stack && managed_runner_unit 8 && touch "$FAKE_STATE/stop-runner-during-update" &&
        stack update --no-backup || return 1
    ! grep -Eq '^installer|^systemctl (restart|stop|start) lgtm-runner' "$FAKE_LOG" &&
        [[ $(grep -c 'stopped during the update; the update left it as it is' <<<"$output") == 1 ]]
}

update_no_runner_leaves_the_runner() {
    installed_stack && installed_runner_unit && stack update --no-runner || return 1
    ! grep -q '^installer' "$FAKE_LOG" && grep -q '^systemctl start lgtm-s10-proof\.service$' "$FAKE_LOG" &&
        installed_stack && installed_runner_unit && stack update --no-runner --no-backup || return 1
    ! grep -q '^installer' "$FAKE_LOG" && [[ ! -d $stack_dir/backups ]] &&
        installed_stack && installed_runner_unit && stack update --no-backup --no-runner || return 1
    ! grep -q '^installer' "$FAKE_LOG" && ! stack update --no-runner --no-runner && ! stack update --runner
}

update_without_an_installed_runner_skips_it() {
    installed_stack && stack update || return 1
    ! grep -q '^installer' "$FAKE_LOG" || return 1
    # A runner that joined another stack on this computer is left as it is.
    installed_stack && installed_runner_unit http://127.0.0.1:8790 && stack update || return 1
    ! grep -q '^installer' "$FAKE_LOG" && grep -Fq 'left the runner out' <<<"$output"
}

update_reports_a_failed_runner_update() {
    installed_stack && installed_runner_unit || return 1
    FAKE_INSTALLER_STATUS=1 stack update && return 1
    grep -q '^systemctl start lgtm-s10-proof\.service$' "$FAKE_LOG" && grep -q '^installer' "$FAKE_LOG" &&
        grep -q 'stack-service.sh runner' <<<"$output"
}

# An install writes no backup timer, and a backup keeps every earlier backup.
install_writes_no_backup_timer() {
    installed_stack || return 1
    [[ ! -e $units/lgtm-s10-proof-backup.service && ! -e $units/lgtm-s10-proof-backup.timer ]] || return 1
    mkdir -p -- "$stack_dir/backups" || return 1
    local day
    for day in 01 02 03 04 05 06 07 08; do
        mkdir -p -- "$stack_dir/backups/202001${day}T000000Z" || return 1
    done
    stack backup || return 1
    [[ $(find "$stack_dir/backups" -mindepth 1 -maxdepth 1 -type d -name '*T*Z' | wc -l) == 9 ]] &&
        ! grep -q 'backup\.timer' "$FAKE_LOG"
}

# The timer that an earlier version installed is disabled and removed by an update and by a
# removal. An update without one leaves the service manager's timers alone.
update_removes_an_installed_backup_timer() {
    installed_stack && stack update || return 1
    ! grep -q 'backup' <<<"$(grep '^systemctl' "$FAKE_LOG")" || return 1
    local command
    for command in update remove; do
        installed_stack && mkdir -p -- "$units" &&
            printf '[Timer]\n' >"$units/lgtm-s10-proof-backup.timer" &&
            printf '[Service]\n' >"$units/lgtm-s10-proof-backup.service" && stack "$command" || return 1
        [[ ! -e $units/lgtm-s10-proof-backup.service && ! -e $units/lgtm-s10-proof-backup.timer ]] &&
            grep -Eq '^systemctl disable --now lgtm-s10-proof-backup\.timer$' "$FAKE_LOG" || return 1
    done
}

# The installer runs joined, against the stand-ins, with its state in the scratch home. It is
# the real installer, copied beside the runner's unit template.
installer() {
    output=$(bash "$work/installer/deploy/install-runner.sh" "$@" 2>&1)
}

joined_runner() {
    fresh || return 1
    runner_state=$HOME/.local/state/lgtm-runner
    mkdir -p -- "$runner_state" && printf '{}\n' >"$runner_state/identity.json" &&
        printf '{"version":1,"repositories_folder":"~/repos"}\n' >"$runner_state/settings.json" || return 1
    # The pinned Actions runner is already installed, so the installer reuses it and downloads
    # nothing. deploy/test/installer.sh and deploy/test/install-act.sh check the download.
    mkdir -p -- "$HOME/.local/bin" &&
        printf '#!/bin/sh\necho "act version 0.2.82"\n' >"$HOME/.local/bin/lgtm-act" &&
        chmod 0755 -- "$HOME/.local/bin/lgtm-act"
}

installer_writes_agent_environment_and_limit() {
    joined_runner || return 1
    SSH_AUTH_SOCK=/run/user/1000/ssh-agent.socket GIT_AUTHOR_NAME='Builder of tests' \
        installer --agent-env SSH_AUTH_SOCK --agent-limit 8 --agent-env GIT_AUTHOR_NAME || return 1
    jq -e '. == {version: 1, repositories_folder: "~/repos", agent_limit: 8,
        agent_environment: {SSH_AUTH_SOCK: "/run/user/1000/ssh-agent.socket",
            GIT_AUTHOR_NAME: "Builder of tests"}}' "$runner_state/settings.json" >/dev/null || return 1
    # A run without the options keeps both, a limit alone changes only the limit, and a later name
    # is added beside the earlier ones.
    installer || return 1
    installer --agent-limit 8192 || return 1
    jq -e '.agent_limit == 8192 and (.agent_environment | keys == ["GIT_AUTHOR_NAME", "SSH_AUTH_SOCK"])' \
        "$runner_state/settings.json" >/dev/null && installer --agent-limit 8 || return 1
    jq -e '.agent_limit == 8 and (.agent_environment | length == 2)' "$runner_state/settings.json" >/dev/null &&
        EXTRA_NAME=value installer --agent-env EXTRA_NAME &&
        jq -e '.agent_limit == 8 and .agent_environment.EXTRA_NAME == "value"
            and (.agent_environment | length == 3)' "$runner_state/settings.json" >/dev/null
}

# Each refusal names the refused name or option, and the settings stay as they were.
installer_refuses_names_and_limits() {
    joined_runner || return 1
    local before name
    before=$(cat "$runner_state/settings.json")
    for name in ANTHROPIC_API_KEY OPENAI_API_KEY CLAUDE_CONFIG_DIR CODEX_HOME LGTM_TOOLS_SECRET \
        1BAD BAD-NAME; do
        output=$(env "$name=x" bash "$work/installer/deploy/install-runner.sh" --agent-env "$name" 2>&1) &&
            return 1
        grep -Fq -- "$name" <<<"$output" || return 1
    done
    for name in PATH HOME UNSET_IN_THIS_SHELL repo state_dir; do
        installer --agent-env "$name" && return 1
        grep -Fq -- "$name" <<<"$output" || return 1
    done
    LONG=$(head -c 4097 /dev/zero | tr '\0' x) installer --agent-env LONG && return 1
    grep -Fq LONG <<<"$output" || return 1
    local limit
    for limit in 0 8193 10000 abc -1 ''; do
        installer --agent-limit "$limit" && return 1
        grep -Fq -- '--agent-limit' <<<"$output" || return 1
    done
    installer --agent-env && return 1
    installer --remove --agent-limit 4 && return 1
    [[ $(cat "$runner_state/settings.json") == "$before" ]]
}

installer_refuses_more_than_32_pairs() {
    joined_runner || return 1
    jq '.agent_environment = ([range(31)] | map({key: "NAME_\(.)", value: "v"}) | from_entries)' \
        "$runner_state/settings.json" >"$work/settings" && mv -- "$work/settings" "$runner_state/settings.json" ||
        return 1
    ONE=1 installer --agent-env ONE || return 1
    TWO=2 installer --agent-env TWO && return 1
    jq -e '.agent_environment | length == 32 and has("ONE") and (has("TWO") | not)' \
        "$runner_state/settings.json" >/dev/null
}

setup() {
    export TEST_COMPOSE=$(command -v docker)
    write_fakes || return 1
    # The stack's copy runs the fake installer beside it.
    cp -- "$root/deploy/"{stack-service.sh,up.sh,compose.yaml,web-address.sh,lgtm-stack.service,lgtm-stack.recover.service} "$work/repo/deploy/" &&
        mv -- "$work/repo/deploy/install-runner.sh.fake" "$work/repo/deploy/install-runner.sh" || return 1
    mkdir -p -- "$work/repo/src/contracts/linkrevision" &&
        printf 'package linkrevision\n\nconst Current = 9\n' >"$work/repo/src/contracts/linkrevision/revision.go" || return 1
    mkdir -p -- "$work/installer/deploy" &&
        cp -- "$root/deploy/install-runner.sh" "$root/deploy/lgtm-runner.service" "$root/deploy/act.sha256" \
            "$work/installer/deploy/"
}

if ! setup; then
    printf 'FAIL [setup] The scratch copies could not be made.\n' >&2
    printf '0 passed, 1 failed\n'
    exit 1
fi
check service_checks_networks_before_restart_or_update
check install_and_remove_cover_the_recovery_service
check offline_operations_cancel_a_pending_start
check a_failed_operation_keeps_the_pending_start
check no_stack_shares_a_unit_with_another
check update_updates_the_runner_after_the_stack
check update_leaves_a_managed_runner_to_its_server
check update_installs_a_managed_runner_of_another_revision
check update_leaves_a_stopped_runner
check update_respects_a_stop_during_the_update
check update_no_runner_leaves_the_runner
check update_without_an_installed_runner_skips_it
check update_reports_a_failed_runner_update
check install_writes_no_backup_timer
check update_removes_an_installed_backup_timer
check installer_writes_agent_environment_and_limit
check installer_refuses_names_and_limits
check installer_refuses_more_than_32_pairs
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
