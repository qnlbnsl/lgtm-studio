#!/usr/bin/env bash
# This suite checks item X10-2 of sprint 10 without a real stack, unit or client: the update of
# the client in `deploy/stack-service.sh update`, the removal of the nightly backup timer of an
# earlier version (2026-12-01), and the installer's `--agent-env` and `--agent-limit`. It runs copies of the two
# scripts in a scratch folder, with stand-ins for systemctl, loginctl, docker, curl and go first
# on the search path, so that no command reaches the user's service manager, Docker or a stack.
set -u -o pipefail
export LC_ALL=C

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
    stop) rm -f -- "$FAKE_STATE/active-${!#}" ;;
esac
exit 0
FAKE
    cat >"$work/bin/loginctl" <<'FAKE' || return 1
#!/usr/bin/env bash
printf 'loginctl %s\n' "$*" >>"$FAKE_LOG"
[[ ${1:-} == show-user ]] && printf 'yes\n'
exit 0
FAKE
    cat >"$work/bin/docker" <<'FAKE' || return 1
#!/usr/bin/env bash
args=" $* "
case $args in
    *' port web 8080 '*) printf '127.0.0.1:18790\n' ;;
    *' port web 8443 '*) printf '127.0.0.1:18791\n' ;;
    *' image inspect '*) printf 'sha256:0\n' ;;
    *' tar -czf '*) printf 'archive\n' ;;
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

# The installed client's unit names its state folder, and its identity names the server's address.
# The stand-in for docker publishes the stack's plain port at 127.0.0.1:18790.
installed_client_unit() {
    local address=${1:-http://127.0.0.1:18790}
    mkdir -p -- "$units" "$case_dir/client" &&
        printf '[Service]\nEnvironment=LGTM_RUNNER_STATE_DIR=%s\n' "$case_dir/client" \
            >"$units/lgtm-runner.service" &&
        jq -n --arg address "$address" '{version: 1, address: $address, machineId: "m"}' \
            >"$case_dir/client/identity.json"
}

# The line number of the first log line that matches the pattern.
log_line() {
    grep -n -m 1 -E -- "$1" "$FAKE_LOG" | cut -d: -f1
}

update_updates_the_client_after_the_stack() {
    installed_stack && installed_client_unit && stack update || return 1
    local start installer
    start=$(log_line '^systemctl start lgtm-s10-proof\.service$')
    installer=$(log_line '^installer  project=lgtm-s10-proof$')
    [[ -n $start && -n $installer ]] && ((start < installer)) &&
        [[ $(grep -c '^installer' "$FAKE_LOG") == 1 ]] || return 1
    # The command says that it updates the client and that the agents keep running (item s1-surv-X1).
    grep -Fq 'updating the client of this computer' <<<"$output" &&
        grep -Eiq 'agents keep running' <<<"$output" && ! grep -Eiq 'resume|ends every agent' <<<"$output"
}

update_leaves_a_managed_client_to_its_server() {
    installed_stack && installed_client_unit || return 1
    local bin=$case_dir/client/lgtm-runner unit=$units/lgtm-runner.service
    cp /bin/true "$bin" &&
        printf 'Environment=LGTM_MANAGED_RUNNER=%s\nExecStart=%s run --wait-for-join\n' "$bin" "$bin" >>"$unit" &&
        touch "$FAKE_STATE/active-lgtm-runner.service" && stack update || return 1
    grep -q 'server manages this client' <<<"$output" &&
        ! grep -Eq '^installer|^systemctl (restart|stop|start) lgtm-runner' "$FAKE_LOG" || return 1
    # A stale marker on a different executable does not enable server management.
    sed -i 's|^ExecStart=.*|ExecStart=/other/client run --wait-for-join|' "$unit" &&
        stack update && grep -q '^installer' "$FAKE_LOG"
}

update_no_client_leaves_the_client() {
    installed_stack && installed_client_unit && stack update --no-client || return 1
    ! grep -q '^installer' "$FAKE_LOG" && grep -q '^systemctl start lgtm-s10-proof\.service$' "$FAKE_LOG" &&
        installed_stack && installed_client_unit && stack update --no-client --no-backup || return 1
    ! grep -q '^installer' "$FAKE_LOG" && [[ ! -d $stack_dir/backups ]] &&
        installed_stack && installed_client_unit && stack update --no-backup --no-client || return 1
    ! grep -q '^installer' "$FAKE_LOG" && ! stack update --no-client --no-client && ! stack update --client
}

update_without_an_installed_client_skips_it() {
    installed_stack && stack update || return 1
    ! grep -q '^installer' "$FAKE_LOG" || return 1
    # A client that joined another stack on this computer is left as it is.
    installed_stack && installed_client_unit http://127.0.0.1:8790 && stack update || return 1
    ! grep -q '^installer' "$FAKE_LOG" && grep -Fq 'left the client out' <<<"$output"
}

update_reports_a_failed_client_update() {
    installed_stack && installed_client_unit || return 1
    FAKE_INSTALLER_STATUS=1 stack update && return 1
    grep -q '^systemctl start lgtm-s10-proof\.service$' "$FAKE_LOG" && grep -q '^installer' "$FAKE_LOG" &&
        grep -q 'stack-service.sh client' <<<"$output"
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
# the real installer, copied beside the client's unit template.
installer() {
    output=$(bash "$work/installer/deploy/install-runner.sh" "$@" 2>&1)
}

joined_client() {
    fresh || return 1
    client_state=$HOME/.local/state/lgtm-runner
    mkdir -p -- "$client_state" && printf '{}\n' >"$client_state/identity.json" &&
        printf '{"version":1,"repositories_folder":"~/repos"}\n' >"$client_state/settings.json" || return 1
    # The pinned Actions runner is already installed, so the installer reuses it and downloads
    # nothing. deploy/test/installer.sh and deploy/test/install-act.sh check the download.
    mkdir -p -- "$HOME/.local/bin" &&
        printf '#!/bin/sh\necho "act version 0.2.82"\n' >"$HOME/.local/bin/lgtm-act" &&
        chmod 0755 -- "$HOME/.local/bin/lgtm-act"
}

installer_writes_agent_environment_and_limit() {
    joined_client || return 1
    SSH_AUTH_SOCK=/run/user/1000/ssh-agent.socket GIT_AUTHOR_NAME='Builder of tests' \
        installer --agent-env SSH_AUTH_SOCK --agent-limit 8 --agent-env GIT_AUTHOR_NAME || return 1
    jq -e '. == {version: 1, repositories_folder: "~/repos", agent_limit: 8,
        agent_environment: {SSH_AUTH_SOCK: "/run/user/1000/ssh-agent.socket",
            GIT_AUTHOR_NAME: "Builder of tests"}}' "$client_state/settings.json" >/dev/null || return 1
    # A run without the options keeps both, a limit alone changes only the limit, and a later name
    # is added beside the earlier ones.
    installer || return 1
    installer --agent-limit 8192 || return 1
    jq -e '.agent_limit == 8192 and (.agent_environment | keys == ["GIT_AUTHOR_NAME", "SSH_AUTH_SOCK"])' \
        "$client_state/settings.json" >/dev/null && installer --agent-limit 8 || return 1
    jq -e '.agent_limit == 8 and (.agent_environment | length == 2)' "$client_state/settings.json" >/dev/null &&
        EXTRA_NAME=value installer --agent-env EXTRA_NAME &&
        jq -e '.agent_limit == 8 and .agent_environment.EXTRA_NAME == "value"
            and (.agent_environment | length == 3)' "$client_state/settings.json" >/dev/null
}

# Each refusal names the refused name or option, and the settings stay as they were.
installer_refuses_names_and_limits() {
    joined_client || return 1
    local before name
    before=$(cat "$client_state/settings.json")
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
    [[ $(cat "$client_state/settings.json") == "$before" ]]
}

installer_refuses_more_than_32_pairs() {
    joined_client || return 1
    jq '.agent_environment = ([range(31)] | map({key: "NAME_\(.)", value: "v"}) | from_entries)' \
        "$client_state/settings.json" >"$work/settings" && mv -- "$work/settings" "$client_state/settings.json" ||
        return 1
    ONE=1 installer --agent-env ONE || return 1
    TWO=2 installer --agent-env TWO && return 1
    jq -e '.agent_environment | length == 32 and has("ONE") and (has("TWO") | not)' \
        "$client_state/settings.json" >/dev/null
}

setup() {
    write_fakes || return 1
    # The stack's copy runs the fake installer beside it.
    cp -- "$root/deploy/stack-service.sh" "$root/deploy/web-address.sh" "$root/deploy/lgtm-stack.service" "$work/repo/deploy/" &&
        mv -- "$work/repo/deploy/install-runner.sh.fake" "$work/repo/deploy/install-runner.sh" || return 1
    mkdir -p -- "$work/installer/deploy" &&
        cp -- "$root/deploy/install-runner.sh" "$root/deploy/lgtm-runner.service" "$root/deploy/act.sha256" \
            "$work/installer/deploy/"
}

if ! setup; then
    printf 'FAIL [setup] The scratch copies could not be made.\n' >&2
    printf '0 passed, 1 failed\n'
    exit 1
fi
check update_updates_the_client_after_the_stack
check update_leaves_a_managed_client_to_its_server
check update_no_client_leaves_the_client
check update_without_an_installed_client_skips_it
check update_reports_a_failed_client_update
check install_writes_no_backup_timer
check update_removes_an_installed_backup_timer
check installer_writes_agent_environment_and_limit
check installer_refuses_names_and_limits
check installer_refuses_more_than_32_pairs
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
