#!/usr/bin/env bash
set +x
set +a
# Hermetic tests of deploy/install-runner.sh on Linux (work item 2 of the plan go-s3-stack-runner).
#
# Stand-ins cover the service managers, runner build, server requests and Actions runner download.
# Each test runs the installer with an empty environment, a home
# folder, a temporary folder and a search path that all sit inside one folder made by mktemp -d. Nothing here
# touches the real home folder, the real user service folder, a real service manager or Docker.
#
# One PASS or FAIL line is printed for each check, then one TAP line for each test, then a count.
# The exit status is nonzero when a check fails.

set -u
set -o pipefail
umask 077
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
installer=${LGTM_INSTALLER_UNDER_TEST:-$root/deploy/install-runner.sh}
template=$root/deploy/lgtm-runner.service
plist_template=$root/deploy/dev.lgtmstudio.runner.plist

WORK=$(mktemp -d) || exit 1
WORK=$(cd -- "$WORK" && pwd -P) || exit 1
cleanup() { rm -rf -- "$WORK"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

PASSED=0
FAILCOUNT=0
TESTNO=0
TESTFAILED=0
TESTNAME=''

# The Docker stand-in generates this same 60-character value.
TOKEN=$(printf '%s' lgtm1_ NOTAREALTOKEN{,,,,} | cut -c1-60)
MARKER=SHIM_SECRET_MARKER_7f3a91
ME=$(id -un)

real_bash=$(command -v bash)
real_jq=$(command -v jq)
real_id=$(command -v id)
real_stat=$(command -v stat)
real_uname=$(command -v uname)
real_python=$(command -v python3)
real_script=$(command -v script)
real_sha256sum=$(command -v sha256sum)
for need in "$real_jq" "$real_id" "$real_uname" "$real_sha256sum" "$(command -v git)" "$(command -v tar)" "$(command -v gzip)"; do
    [[ -n $need ]] || { printf 'FAIL [setup] a tool the tests need is missing\n'; exit 1; }
done

act_fixtures=$WORK/act-fixtures
mkdir "$act_fixtures" || exit 1
cat >"$act_fixtures/act" <<'PROGRAM'
#!/bin/sh
printf '%s\n' 'act version 0.2.82'
PROGRAM
tar -czf "$act_fixtures/act_Linux_x86_64.tar.gz" -C "$act_fixtures" act || exit 1
ln "$act_fixtures/act_Linux_x86_64.tar.gz" "$act_fixtures/act_Darwin_x86_64.tar.gz" || exit 1
act_fixture_digest=$("$real_sha256sum" <"$act_fixtures/act_Linux_x86_64.tar.gz") || exit 1

# ---------------------------------------------------------------------------
# Reporting
# ---------------------------------------------------------------------------

# check <description> <command...> records one expectation of the current test.
check() {
    local description=$1
    shift
    if "$@" >/dev/null 2>&1; then
        PASSED=$((PASSED + 1))
        printf 'PASS [%s] %s\n' "$TESTNAME" "$description"
    else
        FAILCOUNT=$((FAILCOUNT + 1))
        TESTFAILED=1
        printf 'FAIL [%s] %s\n' "$TESTNAME" "$description"
    fi
}

begin() { TESTNAME=$1; TESTNO=$((TESTNO + 1)); TESTFAILED=0; }
end() {
    if ((TESTFAILED)); then
        printf 'not ok %s - %s\n' "$TESTNO" "$TESTNAME"
    else
        printf 'ok %s - %s\n' "$TESTNO" "$TESTNAME"
    fi
}

# ---------------------------------------------------------------------------
# The stand-ins. One script serves every name; it acts by the name it was called by.
# It lives outside the test folders, so that a search for the token never reads it.
# ---------------------------------------------------------------------------

SHIMDIR=$WORK/shim-source
mkdir -p "$SHIMDIR" || exit 1
cat >"$SHIMDIR/shim" <<SHIM
#!$real_bash
# Stand-in for an outside program. Written by the test writer.
name=\${0##*/}
{
    printf '%s' "\$name"
    for a in "\$@"; do printf ' %s' "\$a"; done
    printf '\n'
} >>"\$CALLS_LOG"
REAL_JQ=$real_jq
REAL_ID=$real_id
REAL_STAT=$real_stat
REAL_UNAME=$real_uname
REAL_BASH=$real_bash
REAL_PYTHON=$real_python
REAL_SHA256SUM=$real_sha256sum
ACT_FIXTURES=$act_fixtures
ACT_FIXTURE_DIGEST=${act_fixture_digest%% *}
FIXTURE_PARENT=${WORK%/*}
SHIM
cat >>"$SHIMDIR/shim" <<'SHIM'
home_unit=${HOME:-/nonexistent}/.config/systemd/user/lgtm-runner.service
case $name in
    jq)
        exec "$REAL_JQ" "$@"
        ;;
    plutil)
        # Added for issue 1653: plutil -extract KEYPATH raw -o - FILE reads any layout of an agent file.
        [[ $# == 6 && $1 == -extract && $3 == raw && $4 == -o && $5 == - ]] || exit 64
        exec "$REAL_PYTHON" -I -c '
import plistlib, sys
key, path = sys.argv[1], sys.argv[2]
with open(path, "rb") as handle:
    value = plistlib.load(handle)
for part in key.split("."):
    if not isinstance(value, dict) or part not in value:
        sys.exit(1)
    value = value[part]
if not isinstance(value, str):
    sys.exit(1)
print(value)
' "$2" "$6"
        ;;
    id)
        if [[ ${1:-} == -u && $# -eq 1 ]]; then
            printf '%s\n' "${SHIM_UID:-1000}"
            exit 0
        fi
        exec "$REAL_ID" "$@"
        ;;
    stat)
        path=${!#}
        if [[ $1 == -f || ${2:-} == '%u %a' ]]; then
            if [[ $path == "${SHIM_FOREIGN_FOLDER:-}" ]]; then
                printf '%s\n' '12345 755'
                exit 0
            fi
            # The stand-in for Darwin uses the same modes as the Linux fixture.
            info=$("$REAL_STAT" -c '%u %a' -- "$path") || exit 1
            # The test owns everything below the fixture parent. Model trusted ancestors outside it.
            if [[ $path == / || $FIXTURE_PARENT/ == "$path/"* ]]; then
                info='0 755'
            fi
            printf '%s\n' "$info"
            exit 0
        fi
        exec "$REAL_STAT" "$@"
        ;;
    uname)
        case ${1:-} in
            -s) printf '%s\n' "${SHIM_UNAME:-Linux}" ;;
            -m) printf '%s\n' x86_64 ;;
            *) exec "$REAL_UNAME" "$@" ;;
        esac
        ;;
    sha256sum | shasum)
        if [[ $name == shasum ]]; then
            [[ $# == 2 && $1 == -a && $2 == 256 ]] || exit 64
            shift 2
        fi
        sum=$("$REAL_SHA256SUM" "$@") || exit 1
        # Only the fixture's digest stands in for the published release digest.
        if [[ -z ${SHIM_ACT_WRONG_DIGEST:-} && ${sum%% *} == "$ACT_FIXTURE_DIGEST" ]]; then
            case ${SHIM_UNAME:-Linux} in
                Linux) sum='76645c0bbe4bb69a8f0ba3caefa681b2f4c04babd4679c67861af9a276a3561f  -' ;;
                Darwin) sum='cdfcc8b15c55f936287626e13c8b31fa576257133b6595642cda9b32fa3b17b6  -' ;;
            esac
        fi
        printf '%s\n' "$sum"
        ;;
    curl)
        [[ -z ${SHIM_CURL_FAIL:-} ]] || exit 7
        body=${SHIM_CURL_BODY-'{"product": "lgtm-studio", "contract": 4}'}
        out=''
        fmt=''
        url=''
        while (($#)); do
            case $1 in
                -o | --output) out=$2; shift ;;
                -w | --write-out) fmt=$2; shift ;;
                https://github.com/nektos/act/releases/download/*) url=$1 ;;
            esac
            shift
        done
        case $url in
            https://github.com/nektos/act/releases/download/v0.2.82/act_Linux_x86_64.tar.gz | \
            https://github.com/nektos/act/releases/download/v0.2.82/act_Darwin_x86_64.tar.gz)
                [[ -n $out ]] && cp -- "$ACT_FIXTURES/${url##*/}" "$out"
                exit "$?"
                ;;
            ?*) exit 22 ;;
        esac
        if [[ -n $out ]]; then
            printf '%s' "$body" >"$out"
        else
            printf '%s' "$body"
        fi
        [[ -z $fmt ]] || printf '%s' "${fmt//%\{http_code\}/200}"
        exit 0
        ;;
    docker)
        if [[ $1 == buildx ]]; then exit 0; fi
        # Added for issue 1650: the folder that Compose runs in, on request.
        [[ -z ${SHIM_LOG_PWD:-} ]] || printf 'docker pwd %s\n' "$PWD" >>"$CALLS_LOG"
        if [[ -n ${SHIM_DOCKER_FAIL:-} ]]; then
            printf '%s\n' "$SHIM_SECRET_MARKER" >&2
            exit 1
        fi
        verb=''
        for a in "$@"; do
            case $a in port | exec) verb=$a; break ;; esac
        done
        case $verb in
            port)
                if [[ -z ${SHIM_WEB_PORT+set} ]]; then
                    printf '127.0.0.1:8787\n'
                elif [[ -n $SHIM_WEB_PORT ]]; then
                    printf '127.0.0.1:%s\n' "$SHIM_WEB_PORT"
                fi
                ;;
            exec)
                if [[ -n ${SHIM_EXEC_FAIL:-} ]]; then
                    printf '%s\n' "$SHIM_SECRET_MARKER"
                    printf '%s\n' "$SHIM_SECRET_MARKER" >&2
                    exit 1
                fi
                case ${SHIM_TOKEN_CASE:-valid} in
                    valid) printf '%s' lgtm1_ NOTAREALTOKEN{,,,,} | cut -c1-60 ;;
                    0) printf '%s\n' 'oops' ;;
                    1) printf '%s\n' 'lgtm1_abc def' ;;
                    2) printf '%s\n' 'lgtm1_' ;;
                    3) printf '%s\n' 'xlgtm1_abcdef' ;;
                    *) exit 1 ;;
                esac
                ;;
        esac
        exit 0
        ;;
    node)
        if [[ ${1:-} == --permission && ${SHIM_OLD_NODE:-} == yes ]]; then exit 1; fi
        if [[ ${1:-} == -p && ${SHIM_MISSING_LIBS:-} == yes ]]; then printf '%s\n' "$HOME/browser"; fi
        exit 0 ;;
    ldd) printf '%s\n' 'libgbm.so.1 => not found'; exit 0 ;;
    apt-get) exit 1 ;;
    npm) exit 0 ;;
    go)
        [[ -z ${SHIM_GO_FAIL:-} ]] || { printf 'go: stand-in build failed\n' >&2; exit 1; }
        if [[ ${SHIM_HOLD_BUILD:-} == 1 ]]; then
            printf '\n' >&8
            read -r -t 10 -u 9 || exit 1
        fi
        out=''
        prev=''
        for a in "$@"; do
            [[ $prev == -o ]] && out=$a
            prev=$a
        done
        [[ -n $out ]] || exit 1
        {
            printf '#!%s\n' "$REAL_BASH"
            printf 'CALLS_LOG=%q\nJOIN_EXIT=%q\nJOIN_ECHO=%q\n' "$CALLS_LOG" "${SHIM_JOIN_EXIT:-0}" \
                "${SHIM_JOIN_ECHO_TOKEN:-}"
            cat <<'RUNNER'
case ${1:-} in
    version)
        echo 0.0.0-test
        ;;
    join)
        if [[ $# -ne 3 || $3 != - ]]; then
            printf '%s\n' 'runner received the token in the argument list' >>"$CALLS_LOG"
            exit 2
        fi
        join_environment=$(export -p)
        if [[ -p /dev/fd/0 ]]; then
            printf '%s\n' 'join input is a pipe' >>"$CALLS_LOG"
        fi
        if IFS= read -r token; then
            token=${token%$'\r'}
        fi
        [[ -n $token ]] || exit 2
        if [[ $* == *"$token"* ]]; then
            printf '%s\n' 'runner received the token in the argument list' >>"$CALLS_LOG"
            exit 2
        fi
        if [[ $join_environment != *"$token"* ]]; then
            printf '%s\n' 'join environment contains no token' >>"$CALLS_LOG"
        fi
        hash=$(printf '%s' "$token" | sha256sum | cut -d' ' -f1)
        dir=${LGTM_RUNNER_STATE_DIR:-$HOME/.local/state/lgtm-runner}
        if [[ -e $HOME/.local/bin/lgtm-runner || -e $HOME/.config/systemd/user/lgtm-runner.service ||
            -e $HOME/Library/LaunchAgents/dev.lgtmstudio.runner.plist ]]; then
            state=present
        else
            state=absent
        fi
        printf 'runner join %s %s %s installed=%s\n' "$2" "$hash" "$dir" "$state" >>"$CALLS_LOG"
        mkdir -p "$dir"
        if [[ $JOIN_EXIT != 0 ]]; then
            : >"$dir/machine.key"
            # Added for issue 1650: a runner whose refusal repeats the token it read.
            [[ -z $JOIN_ECHO ]] || printf 'the token %s was refused\n' "$token"
            echo '{"msg":"join_refused","code":"token_used"}'
            exit "$JOIN_EXIT"
        fi
        echo 'machine-key-of-the-stand-in' >"$dir/machine.key"
        echo '{"machineId":"stand-in-machine"}' >"$dir/identity.json"
        ;;
    run)
        exit 0
        ;;
    end-agents)
        # Added for item s1-surv-X1: the role that ends every agent of the machine.
        if [[ -e $HOME/.config/systemd/user/lgtm-runner.service ||
            -e $HOME/Library/LaunchAgents/dev.lgtmstudio.runner.plist ]]; then
            service=present
        else
            service=absent
        fi
        printf 'runner end-agents %s service=%s\n' "${LGTM_RUNNER_STATE_DIR-unset}" "$service" >>"$CALLS_LOG"
        exit "${SHIM_END_AGENTS_EXIT:-0}"
        ;;
esac
RUNNER
        } >"$out"
        chmod 700 "$out"
        exit 0
        ;;
    systemctl)
        case "$*" in
            '--user show-environment')
                [[ -z ${SHIM_NO_USER_MANAGER:-} ]] || exit 1
                echo 'HOME=stand-in'
                ;;
            # Added for issue 1650: a service that becomes active late, or never.
            '--user is-active '*)
                checks=0
                [[ ! -f $SHIM_STATE/active-checks ]] || checks=$(<"$SHIM_STATE/active-checks")
                checks=$((checks + 1))
                printf '%s\n' "$checks" >"$SHIM_STATE/active-checks"
                if [[ -n ${SHIM_NEVER_ACTIVE:-} ]] || ((checks < ${SHIM_ACTIVE_AFTER:-1})); then
                    echo activating
                else
                    echo active
                fi
                ;;
            '--user is-enabled '*) echo enabled ;;
            '--user disable --now '*)
                [[ -e $home_unit ]] || exit 1
                ;;
        esac
        exit 0
        ;;
    loginctl)
        case ${1:-} in
            show-user)
                if [[ -e ${SHIM_STATE:-/nonexistent}/linger ]]; then echo yes; else echo no; fi
                ;;
            enable-linger)
                [[ -z ${SHIM_LINGER_FAIL:-} ]] || exit 1
                : >"$SHIM_STATE/linger"
                ;;
        esac
        exit 0
        ;;
    sudo)
        [[ $# == 3 && $1 == loginctl && $2 == enable-linger && $3 == "$USER" ]] || exit 64
        [[ -z ${SHIM_SUDO_FAIL:-} ]] || exit 1
        SHIM_LINGER_FAIL= exec "$@"
        ;;
    launchctl)
        # Added for item 3: no login session, and a failing bootout, each steered by a variable.
        if [[ ${1:-} == print && ${2:-} =~ ^gui/[0-9]+$ ]]; then
            [[ -z ${SHIM_NO_GUI_SESSION:-} ]] || exit 113
        fi
        if [[ ${1:-} == bootout && -n ${SHIM_BOOTOUT_FAIL:-} ]]; then
            exit 1
        fi
        if [[ ${1:-} == print && ${2:-} == */dev.lgtmstudio.runner ]]; then
            # Added for issue 1653: an agent that never runs.
            if [[ -n ${SHIM_AGENT_NEVER_RUNNING:-} ]]; then echo 'state = waiting'; else echo 'state = running'; fi
        fi
        exit 0
        ;;
esac
exit 0
SHIM
chmod 755 "$SHIMDIR/shim"

tool_names=(bash env cat mktemp mv rm mkdir rmdir chmod stat sed grep awk tr head tail sort date sleep dirname
    basename readlink realpath cp ln ls tar gzip od cut wc uniq tee xargs find git printf true false test
    expr touch install diff cmp dd hostname timeout seq flock whoami logname printenv groups base64 tty
    getconf nproc nohup sync mkfifo shuf)
shim_names=(npm node go docker systemctl loginctl launchctl uname id stat curl jq plutil sha256sum shasum)

# ---------------------------------------------------------------------------
# One folder for each run of a scenario
# ---------------------------------------------------------------------------

T='' H='' LOG='' OUT='' RC=0

# fresh makes the folder of a scenario: home, tmp, shims, tools and an empty calls.log.
fresh() {
    T=$(mktemp -d "$WORK/t.XXXXXX") || return 1
    H=$T/home
    LOG=$T/calls.log
    mkdir -p "$H" "$T/tmp" "$T/shims" "$T/tools" "$T/state"
    : >"$LOG"
    local n p
    for n in "${shim_names[@]}"; do ln -s "$SHIMDIR/shim" "$T/shims/$n"; done
    for n in "${tool_names[@]}"; do
        p=$(command -v "$n" 2>/dev/null) || continue
        [[ $p == /* ]] && ln -s "$p" "$T/tools/$n"
    done
    return 0
}

# run [NAME=value ...] [-- argument ...] runs the installer. OUT holds both output streams, RC the status.
run() {
    local -a envs=() args=()
    while (($#)); do
        if [[ $1 == -- ]]; then
            shift
            args=("$@")
            break
        fi
        envs+=("$1")
        shift
    done
    local -a command=(env -i HOME="$H" PATH="$T/shims:$T/tools" TMPDIR="$T/tmp" USER="$ME" LOGNAME="$ME" LANG=C
        GIT_OPTIONAL_LOCKS=0 CALLS_LOG="$LOG" SHIM_STATE="$T/state"
        SHIM_SECRET_MARKER="$MARKER" "${envs[@]}" "$installer" "${args[@]}")
    if [[ -n ${RUN_IN_TERMINAL:-} ]]; then
        local quoted
        printf -v quoted '%q ' "${command[@]}"
        command=("$real_script" -qec "exec $quoted </dev/null" /dev/null)
    fi
    OUT=$(cd "$T" && umask "${RUN_UMASK:-077}" && "${command[@]}" 2>&1 </dev/null)
    RC=$?
}

# runx is run, but through bash -x.
runx() {
    OUT=$(
        cd "$T" &&
            umask 077 &&
            env -i HOME="$H" PATH="$T/shims:$T/tools" TMPDIR="$T/tmp" USER="$ME" LOGNAME="$ME" LANG=C \
                GIT_OPTIONAL_LOCKS=0 CALLS_LOG="$LOG" SHIM_STATE="$T/state" \
                SHIM_SECRET_MARKER="$MARKER" "$@" "$real_bash" -x "$installer" 2>&1 </dev/null
    )
    RC=$?
}

bin() { printf '%s' "$H/.local/bin/lgtm-runner"; }
act_bin() { printf '%s' "$H/.local/bin/lgtm-act"; }
unit() { printf '%s' "$H/.config/systemd/user/lgtm-runner.service"; }
agent() { printf '%s' "$H/Library/LaunchAgents/dev.lgtmstudio.runner.plist"; }
default_state() { printf '%s' "$H/.local/state/lgtm-runner"; }

# Lines of the calls log, and the lines that a run added after a mark.
mark() { wc -l <"$LOG"; }
since() { tail -n +"$(($1 + 1))" "$LOG"; }
has_line() { grep -qxF -- "$1" "$LOG"; }
has_re() { grep -qE -- "$1" "$LOG"; }
no_re() { ! grep -qE -- "$1" "$LOG"; }
# line_of <exact line> prints the number of its first occurrence.
line_of() { grep -nxF -m1 -- "$1" "$LOG" | cut -d: -f1; }
line_of_re() { grep -nE -m1 -- "$1" "$LOG" | cut -d: -f1; }
count_of() { grep -cxF -- "$1" "$LOG"; }
count_re() { grep -cE -- "$1" "$LOG"; }

out_has() { [[ $OUT == *"$1"* ]]; }
out_lacks() { [[ $OUT != *"$1"* ]]; }
rc_is() { ((RC == $1)); }

nothing_installed() { [[ ! -e $(bin) && ! -e $(unit) && ! -e $(agent) ]]; }
bindir_empty() { [[ ! -d $H/.local/bin ]] || [[ -z $(find "$H/.local/bin" -mindepth 1 "$@" -print -quit) ]]; }

no_token_files() {
    local status=0
    grep -rlaF -f <(printf '%s\n' "$TOKEN") -- "$T" || status=$?
    ((status == 1))
}

# The lines about a service manager that a refused run may hold.
manager_lines_beyond_probe() {
    grep -E '^(systemctl|loginctl|launchctl) ' <<<"$1" |
        grep -vxE 'systemctl --user show-environment|launchctl print .*' || true
}

# snap prints a digest of the files and the modes under the given paths.
snap() {
    local p
    for p in "$@"; do
        [[ -e $p ]] || { printf 'absent %s\n' "$p"; continue; }
        find "$p" -printf '%p %y %m\n' | sort
        find "$p" -type f -exec sha256sum {} + | sort
    done
}

# ---------------------------------------------------------------------------
# The tests
# ---------------------------------------------------------------------------

unit_text_equals_template() { # <state folder> <path value> <unit file>
    local t expected
    t=$(cat "$template") || return 1
    t=${t//@LGTM_RUNNER_BIN@/$(bin)}
    t=${t//@LGTM_RUNNER_STATE_DIR@/$1}
    t=${t//@LGTM_RUNNER_PATH@/$2}
    expected=$T/expected.unit
    printf '%s\n' "$t" >"$expected"
    cmp -s "$expected" "$3"
}

mode_is() { [[ $(stat -c %a -- "$1" 2>/dev/null) == "$2" ]]; }

test_installs_linux_user_service() {
    begin installs_linux_user_service
    fresh
    run SHIM_UNAME=Linux
    check 'the exit code is 0' rc_is 0
    check 'the program exists' test -f "$(bin)"
    check 'the program has mode 0755' mode_is "$(bin)" 755
    check 'the pinned runner is executable' test -x "$(act_bin)"
    check 'the pinned runner matches the file in the archive' cmp -s "$act_fixtures/act" "$(act_bin)"
    check 'the unit file equals the template with the placeholders replaced' \
        unit_text_equals_template "$(default_state)" "$T/shims:$T/tools" "$(unit)"
    check 'the unit holds Restart=on-failure' grep -qxF 'Restart=on-failure' "$(unit)"
    check 'the unit prevents a restart after an unsafe store exit' grep -qxF 'RestartPreventExitStatus=78' "$(unit)"
    check 'the unit holds RestartSec=5' grep -qxF 'RestartSec=5' "$(unit)"
    check 'the unit holds StartLimitIntervalSec=0' grep -qxF 'StartLimitIntervalSec=0' "$(unit)"
    check 'the unit holds KillMode=process, so a stop keeps the keepers' grep -qxF 'KillMode=process' "$(unit)"
    local a b c
    a=$(line_of 'systemctl --user daemon-reload')
    b=$(line_of 'systemctl --user enable lgtm-runner.service')
    c=$(line_of 'systemctl --user restart lgtm-runner.service')
    check 'daemon-reload, enable and restart appear in that order' \
        test -n "$a" -a -n "$b" -a -n "$c" -a "${a:-0}" -lt "${b:-0}" -a "${b:-0}" -lt "${c:-0}"
    check 'lingering is turned on for the user' has_line "loginctl enable-linger $ME"
    check 'go builds with the version flag' has_re '^go build .*-X main\.version=0\.0\.0-'
    check 'capture installs the pinned Playwright package' has_re '^npm install .*@playwright/test@1.64.1'
    check 'capture installs Chromium with the pinned command' has_re '^node .*/lgtm-ui/node_modules/playwright/cli.js install chromium'
    check 'go embeds the design worker' has_re '^go build -tags openpencil -overlay .*\./src/runner/cmd/lgtm-runner'
    check 'the output says what was built' out_has 'built lgtm-runner 0.0.0-'
    check 'the output ends with the service sentence' out_has 'lgtm-runner runs as the user service lgtm-runner.service'
    end
}

test_optional_capture() {
    begin optional_capture
    fresh
    ln -s "$T/shims/node" "$H/browser"
    ln -s "$SHIMDIR/shim" "$T/shims/ldd"
    ln -s "$SHIMDIR/shim" "$T/shims/apt-get"
    run SHIM_UNAME=Linux SHIM_MISSING_LIBS=yes
    check 'runner installs with missing browser libraries' rc_is 0
    check 'the pinned CLI installs missing browser libraries' has_re '^node .*/lgtm-ui/node_modules/playwright/cli.js install-deps chromium'
    fresh
    run SHIM_UNAME=Linux SHIM_OLD_NODE=yes
    check 'older Node does not prevent runner installation' rc_is 0
    check 'older Node warns about the drawing dependency' out_has 'Drawing imports need Node.js with Zstandard support'
    local missing
    for missing in node npm; do
        fresh
        rm -f -- "$T/shims/$missing"
        run SHIM_UNAME=Linux
        check "runner installs without $missing" rc_is 0
        check "service starts without $missing" has_line 'systemctl --user restart lgtm-runner.service'
        check "capture warns without $missing" out_has 'Skipping interface capture'
        check "no capture download without $missing" no_re '^npm '
    done
    end
}

test_asks_server_for_hosts_server_token() {
    begin asks_server_for_hosts_server_token
    local compose_file=$root/deploy/compose.yaml phys
    phys=$(cd "$root" && pwd -P)/deploy/compose.yaml
    local port_line exec_line a b

    fresh
    run SHIM_UNAME=Linux
    check 'the run succeeds' rc_is 0
    a=$(line_of_re "^docker compose -f ($compose_file|$phys) port web 8080\$")
    b=$(line_of_re "^docker compose -f ($compose_file|$phys) exec -T server lgtm-server join-token --hosts-server\$")
    check 'port is asked first with the repository compose file' test -n "$a"
    check 'the token is asked after the port' test -n "$b" -a "${a:-0}" -lt "${b:-0}"
    check 'the token is asked exactly once' test "$(count_re "^docker compose -f ($compose_file|$phys) exec ")" -eq 1
    check 'the join line holds the default address' has_re '^runner join http://127\.0\.0\.1:8787 '

    fresh
    run SHIM_UNAME=Linux COMPOSE_FILE="$T/other.yaml"
    check 'with COMPOSE_FILE set the run succeeds' rc_is 0
    check 'with COMPOSE_FILE set port has no -f' has_line 'docker compose port web 8080'
    check 'with COMPOSE_FILE set the token call has no -f' \
        has_line 'docker compose exec -T server lgtm-server join-token --hosts-server'

    fresh
    run SHIM_UNAME=Linux COMPOSE_FILE=
    check 'with COMPOSE_FILE empty the run succeeds' rc_is 0
    check 'with COMPOSE_FILE empty the launcher rule uses -f' has_re "^docker compose -f ($compose_file|$phys) port web 8080\$"

    fresh
    run SHIM_UNAME=Linux SHIM_WEB_PORT=8899
    check 'with another port the join line holds that address' has_re '^runner join http://127\.0\.0\.1:8899 '

    fresh
    run SHIM_UNAME=Linux SHIM_WEB_PORT=
    check 'with no published port the run exits 1' rc_is 1
    check 'with no published port the output says so' out_has 'publishes no loopback port'
    check 'with no published port nothing is built' no_re '^go '
    check 'with no published port nothing is joined' no_re '^runner join '
    port_line=''
    end
}

field() { # <line> <number>
    awk -v n="$2" '{print $n}' <<<"$1"
}

test_joins_before_service_starts() {
    begin joins_before_service_starts
    fresh
    run SHIM_UNAME=Linux
    local jl jn first_sys unit_dir sums
    jl=$(grep -E '^runner join ' "$LOG" | head -n1)
    jn=$(line_of_re '^runner join ')
    first_sys=$(line_of_re '^systemctl --user (daemon-reload|enable|restart|start) |^systemctl --user daemon-reload$|lgtm-runner\.service')
    check 'the run succeeds and joins' test -n "$jl"
    check 'the join line ends with installed=absent' test "${jl##* }" = installed=absent
    check 'the join comes before the first service-manager line' test -n "$jn" -a -n "$first_sys" -a "${jn:-0}" -lt "${first_sys:-0}"
    check 'the join hash equals the SHA-256 of the token' \
        test "$(field "$jl" 4)" = "$(printf '%s' "$TOKEN" | sha256sum | cut -d' ' -f1)"
    unit_dir=$(sed -n 's/^Environment=LGTM_RUNNER_STATE_DIR=//p' "$(unit)" 2>/dev/null)
    check 'the join folder equals the folder in the unit' test -n "$unit_dir" -a "$(field "$jl" 5)" = "$unit_dir"

    fresh
    mkdir -p "$T/custom"
    run SHIM_UNAME=Linux LGTM_RUNNER_STATE_DIR="$T/custom"
    jl=$(grep -E '^runner join ' "$LOG" | head -n1)
    check 'with the variable set the join names that folder' test "$(field "$jl" 5)" = "$T/custom"
    check 'with the variable set the unit names that folder' grep -qxF "Environment=LGTM_RUNNER_STATE_DIR=$T/custom" "$(unit)"

    fresh
    run SHIM_UNAME=Linux LGTM_RUNNER_STATE_DIR=relative/dir
    check 'a relative folder exits 1' rc_is 1
    check 'a relative folder says the path must be absolute' out_has 'must be an absolute path'
    check 'a relative folder builds nothing' no_re '^go '
    sums=''
    end
}

test_token_never_printed() {
    begin token_never_printed
    local hash mode
    local -a compatibility
    hash=$(printf '%s' "$TOKEN" | sha256sum | cut -d' ' -f1)
    fresh
    run SHIM_UNAME=Linux
    if has_line 'runner received the token in the argument list'; then
        check 'The token was in the argument list.' false
    else
        check 'the token stays out of the argument list' true
    fi
    check 'the join line with the token hash is in the calls log' has_re "^runner join [^ ]+ $hash "
    check 'the output does not hold the token' out_lacks "$TOKEN"
    check 'no file of the test folder holds the token' no_token_files

    fresh
    run SHIM_UNAME=Linux SHIM_JOIN_EXIT=1
    check 'a failed join reached the join' has_re "^runner join [^ ]+ $hash "
    check 'a failed join does not print the token' out_lacks "$TOKEN"
    check 'no file of the failed test folder holds the token' no_token_files

    for mode in native 5.0; do
        compatibility=()
        [[ $mode == native ]] || compatibility+=("BASH_COMPAT=$mode")
        fresh
        runx SHIM_UNAME=Linux "${compatibility[@]}"
        check "[$mode] the installer exited successfully" rc_is 0
        check "[$mode] the traced join reads the token with the standard-input flag" has_re "^runner join [^ ]+ $hash "
        check "[$mode] the token stays out of the join arguments" no_re '^runner received the token in the argument list$'
        check "[$mode] the join standard input is a pipe" has_line 'join input is a pipe'
        check "[$mode] the join environment contains no token" has_line 'join environment contains no token'
        check "[$mode] the trace does not hold the token" out_lacks "$TOKEN"
        check "[$mode] no file of the traced test folder holds the token" no_token_files
    done
    end
}

test_join_failure_installs_no_service() {
    begin join_failure_installs_no_service
    fresh
    run SHIM_UNAME=Linux SHIM_JOIN_EXIT=1
    check 'the join was attempted' has_re '^runner join '
    check 'the exit code is 1' rc_is 1
    check 'the output holds the join refusal' out_has 'join_refused'
    check 'the output says the runner could not join' out_has 'lgtm-runner could not join the server.'
    check 'neither the program nor the unit exists' nothing_installed
    check 'no temporary file is left beside the verified runner' bindir_empty ! -path "$(act_bin)" ! -path "$H/.local/bin/lgtm-ui"
    check 'no service was enabled' no_re '^systemctl --user enable'
    run SHIM_UNAME=Linux SHIM_JOIN_EXIT=1
    check 'a second run exits 1' rc_is 1
    check 'a second run says the join did not finish' out_has 'did not finish'
    end
}

test_refuses_root() {
    begin refuses_root
    fresh
    run SHIM_UNAME=Linux SHIM_UID=0
    check 'the exit code is 1' rc_is 1
    check 'the output says not as root' out_has 'not as root'
    check 'nothing is built' no_re '^go '
    check 'nothing is installed' nothing_installed
    end
}

test_refuses_missing_tool() {
    begin refuses_missing_tool
    local tool
    for tool in go docker curl jq; do
        fresh
        rm -f -- "$T/shims/$tool"
        run SHIM_UNAME=Linux
        check "without $tool the exit code is 1" rc_is 1
        check "without $tool the output says it needs $tool" out_has "needs $tool"
        check "without $tool nothing is joined" no_re '^runner join '
        check "without $tool nothing is installed" nothing_installed
    done
    end
}

test_refuses_docker_failure() {
    begin refuses_docker_failure
    fresh
    run SHIM_UNAME=Linux SHIM_DOCKER_FAIL=1
    check 'the exit code is 1' rc_is 1
    check 'the output says who may run docker' out_has 'may run docker'
    check 'the output does not hold the secret marker' out_lacks "$MARKER"
    check 'nothing is built' no_re '^go '

    fresh
    run SHIM_UNAME=Linux SHIM_EXEC_FAIL=1
    check 'a failed token command exits 1' rc_is 1
    check 'a failed token command says it returned no token' out_has 'returned no token'
    check 'a failed token command does not print the marker' out_lacks "$MARKER"
    check 'a failed token command joins nothing' no_re '^runner join '
    check 'a failed token command installs nothing' nothing_installed
    end
}

test_refuses_stack_not_answering() {
    begin refuses_stack_not_answering
    local case_env
    local -a cases=(
        'SHIM_CURL_FAIL=1'
        'SHIM_CURL_BODY={"product": "other", "contract": 4}'
        'SHIM_CURL_BODY={"product": "lgtm-studio", "contract": 0}'
        'SHIM_CURL_BODY={"product": "lgtm-studio"}'
        'SHIM_CURL_BODY=not json'
    )
    for case_env in "${cases[@]}"; do
        fresh
        run SHIM_UNAME=Linux "$case_env"
        check "[$case_env] the exit code is 1" rc_is 1
        check "[$case_env] the output points to deploy/up.sh" out_has 'deploy/up.sh'
        check "[$case_env] no token was asked for" no_re ' exec '
        check "[$case_env] nothing was built" no_re '^go '
    done
    end
}

test_refuses_malformed_token() {
    begin refuses_malformed_token
    local -a malformed=(oops 'lgtm1_abc def' 'lgtm1_' 'xlgtm1_abcdef')
    local case_index bad
    for case_index in "${!malformed[@]}"; do
        bad=${malformed[case_index]}
        fresh
        run SHIM_UNAME=Linux SHIM_TOKEN_CASE="$case_index"
        check "[$bad] the exit code is 1" rc_is 1
        check "[$bad] the output says no token was returned" out_has 'returned no token'
        check "[$bad] nothing is joined" no_re '^runner join '
        check "[$bad] nothing is installed" nothing_installed
    done
    end
}

test_refuses_missing_user_manager() {
    begin refuses_missing_user_manager
    fresh
    run SHIM_UNAME=Linux SHIM_NO_USER_MANAGER=1
    check 'the exit code is 1' rc_is 1
    check 'the output names the missing user manager' out_has 'no systemd user manager'
    check 'nothing is built' no_re '^go '
    end
}

test_refuses_unsafe_home() {
    begin refuses_unsafe_home
    local bad
    fresh
    mkdir -p "$T/ho me"
    for bad in "$T/ho me" "$T/ho%me" "$T/ho\$me" 'relative/home' ''; do
        run SHIM_UNAME=Linux HOME="$bad"
        check "[$bad] the exit code is 1" rc_is 1
        check "[$bad] the output says the path holds a character a service file cannot carry" \
            out_has 'cannot carry'
        check "[$bad] nothing is built" no_re '^go '
        check "[$bad] nothing is joined" no_re '^runner join '
    done
    end
}

test_refuses_unsafe_install_folders() {
    begin refuses_unsafe_install_folders
    fresh
    mkdir -p "$H/.local/bin"
    chmod 0770 "$H/.local"
    run SHIM_UNAME=Linux
    check 'a group-writable program ancestor is refused' rc_is 1
    check 'the refusal names the unsafe ancestor' out_has "$H/.local"
    check 'the refusal happens before the build and join' no_re '^(go|runner join) '

    fresh
    mkdir -p "$H/config/systemd/user"
    chmod 0777 "$H/config/systemd"
    run SHIM_UNAME=Linux XDG_CONFIG_HOME="$H/config"
    check 'a world-writable service ancestor under XDG_CONFIG_HOME is refused' rc_is 1
    check 'the refusal names the unsafe service ancestor' out_has "$H/config/systemd"
    check 'the install writes nothing through the unsafe service path' nothing_installed
    run SHIM_UNAME=Linux XDG_CONFIG_HOME="$H/config" -- --remove
    check 'a removal through an unsafe service path is refused' rc_is 1
    check 'the unsafe removal leaves the service manager alone' no_re '^systemctl --user (disable|daemon-reload)'

    fresh
    mkdir -p "$H/.local/bin"
    run SHIM_UNAME=Linux SHIM_FOREIGN_FOLDER="$H/.local/bin"
    check 'a program folder owned by another account is refused' rc_is 1
    check 'the refusal names the foreign folder' out_has "$H/.local/bin"

    fresh
    mkdir -p "$H/elsewhere/LaunchAgents"
    ln -s "$H/elsewhere" "$H/Library"
    run SHIM_UNAME=Darwin SHIM_UID=501
    check 'a launch agent under a linked ancestor is refused' rc_is 1
    check 'the refusal names the linked ancestor' out_has "$H/Library"
    check 'no launch agent is written through the link' nothing_installed
    end
}

test_serializes_install_and_remove() {
    begin serializes_install_and_remove
    fresh
    mkfifo "$T/ready" "$T/release"
    exec 8<>"$T/ready" 9<>"$T/release"
    (run SHIM_UNAME=Linux SHIM_HOLD_BUILD=1; exit "$RC") &
    local first=$!
    check 'the first install reaches the build' read -r -t 10 -u 8

    run SHIM_UNAME=Linux -- --remove
    check 'a simultaneous removal is refused' rc_is 1
    check 'the removal says that the installer is already running' out_has 'already running'
    run SHIM_UNAME=Linux XDG_CONFIG_HOME="$H/another-config"
    check 'another install is refused even with another service folder' rc_is 1
    check 'the competing install does not build or join' test "$(count_re '^(go|runner join) ')" = 1

    printf '\n' >&9
    check 'the first installation succeeds' wait "$first"
    exec 8>&- 9>&-
    check 'only one machine joins' test "$(count_re '^runner join ')" = 1
    run SHIM_UNAME=Linux -- --remove
    check 'a later removal succeeds after the lock is released' rc_is 0
    end
}

test_creates_safe_install_folders() {
    begin creates_safe_install_folders
    fresh
    RUN_UMASK=002 run SHIM_UNAME=Linux
    check 'the install succeeds with a umask that permits group writes' rc_is 0
    check 'the program folder is private' mode_is "$H/.local/bin" 700
    check 'the service folder is private' mode_is "$H/.config/systemd/user" 700
    RUN_UMASK=002 run SHIM_UNAME=Linux
    check 'the installer can update the folders it created' rc_is 0
    check 'the update keeps the enrollment' test "$(count_re '^runner join ')" = 1
    end
}

test_refuses_unfinished_join() {
    begin refuses_unfinished_join
    fresh
    mkdir -p "$(default_state)"
    : >"$(default_state)/machine.key"
    run SHIM_UNAME=Linux
    check 'the exit code is 1' rc_is 1
    check 'the output says the join did not finish' out_has 'did not finish'
    check 'no token was asked for' no_re ' exec '
    check 'nothing is installed' nothing_installed

    fresh
    mkdir -p "$T/custom"
    : >"$T/custom/machine.key"
    run SHIM_UNAME=Linux LGTM_RUNNER_STATE_DIR="$T/custom"
    check 'with a set folder the exit code is 1' rc_is 1
    check 'with a set folder the output says the join did not finish' out_has 'did not finish'
    check 'with a set folder no token was asked for' no_re ' exec '
    end
}

test_build_failure_stops_installer() {
    begin build_failure_stops_installer
    fresh
    run SHIM_UNAME=Linux SHIM_GO_FAIL=1
    check 'the exit code is 1' rc_is 1
    check 'the output says the go build failed' out_has 'go build'
    check 'a build was attempted' has_re '^go build '
    check 'no token was asked for' no_re ' exec '
    check 'the program folder holds no file' bindir_empty
    check 'no unit exists' test ! -e "$(unit)"
    end
}

test_refuses_wrong_act_digest() {
    begin refuses_wrong_act_digest
    fresh
    run SHIM_UNAME=Linux SHIM_ACT_WRONG_DIGEST=1
    check 'the exit code is 1' rc_is 1
    check 'the output names the pinned checksum mismatch' out_has 'The Actions runner archive did not match its pinned checksum.'
    check 'the program folder holds no file' bindir_empty
    check 'the runner was never asked to join' no_re '^runner join '
    check 'no service was enabled' no_re '^systemctl --user enable'
    end
}

test_unsafe_path_entries_dropped() {
    begin unsafe_path_entries_dropped
    fresh
    mkdir -p "$T/extra" "$T/a%b" "$T/sp ace" "$T/d\$ollar" "$T/q\"uote"
    local path="$T/shims:$T/a%b:$T/tools:$T/sp ace:$T/extra:$T/d\$ollar:$T/q\"uote"
    run SHIM_UNAME=Linux PATH="$path"
    check 'the run succeeds' rc_is 0
    check 'the unit path keeps the safe entries in order and drops the others' \
        grep -qxF "Environment=PATH=$T/shims:$T/tools:$T/extra" "$(unit)"
    end
}

test_linger_failure_is_reported() {
    begin linger_failure_is_reported
    fresh
    ln -s "$SHIMDIR/shim" "$T/shims/sudo"
    run SHIM_UNAME=Linux SHIM_LINGER_FAIL=1
    check 'the unit file exists' test -f "$(unit)"
    check 'the service was restarted' has_line 'systemctl --user restart lgtm-runner.service'
    check 'sudo is skipped without a terminal' no_re '^sudo '
    check 'the output gives the exact command' linger_command_printed
    check 'the output says the runner stops at logout' out_has 'The runner stops at logout'
    check 'the installation succeeds' rc_is 0
    end
}

linger_command_printed() {
    tr -d '\r' <<<"$OUT" | grep -qxF -- "  sudo loginctl enable-linger $ME"
}

test_linger_sudo_on_a_terminal() {
    begin linger_sudo_on_a_terminal
    fresh
    ln -s "$SHIMDIR/shim" "$T/shims/sudo"
    RUN_IN_TERMINAL=1 run SHIM_UNAME=Linux SHIM_LINGER_FAIL=1
    check 'the installation succeeds' rc_is 0
    check 'the unprivileged command is tried first' test "$(line_of "loginctl enable-linger $ME")" -lt "$(line_of "sudo loginctl enable-linger $ME")"
    check 'sudo is used once for the exact command' test "$(count_of "sudo loginctl enable-linger $ME")" = 1
    check 'lingering is enabled' test -f "$T/state/linger"
    check 'no manual step is printed' out_lacks 'The runner stops at logout'
    end
}

test_linger_sudo_cannot_enable() {
    begin linger_sudo_cannot_enable
    fresh
    ln -s "$SHIMDIR/shim" "$T/shims/sudo"
    RUN_IN_TERMINAL=1 run SHIM_UNAME=Linux SHIM_LINGER_FAIL=1 SHIM_SUDO_FAIL=1
    check 'sudo is used once for the exact command' test "$(count_of "sudo loginctl enable-linger $ME")" = 1
    check 'the output gives the exact command' linger_command_printed
    check 'the output says the runner stops at logout' out_has 'The runner stops at logout'
    check 'the installation succeeds' rc_is 0
    end
}

test_linger_without_sudo() {
    begin linger_without_sudo
    fresh
    RUN_IN_TERMINAL=1 run SHIM_UNAME=Linux SHIM_LINGER_FAIL=1
    check 'the output gives the exact command' linger_command_printed
    check 'the output says the runner stops at logout' out_has 'The runner stops at logout'
    check 'the installation succeeds' rc_is 0
    end
}

test_rerun_keeps_joined_identity() {
    begin rerun_keeps_joined_identity
    fresh
    run SHIM_UNAME=Linux
    check 'the first run succeeds' rc_is 0
    local st
    st=$(default_state)
    cp -- "$st/identity.json" "$T/identity.before" 2>/dev/null
    cp -- "$st/machine.key" "$T/machine.before" 2>/dev/null
    local m
    m=$(mark)
    run SHIM_UNAME=Linux
    check 'the second run exits 0' rc_is 0
    check 'the second run asked for the port' test -n "$(since "$m" | grep -E '^docker compose .*port web 8080$')"
    check 'the second run asked for no token' test -z "$(since "$m" | grep -E ' exec ')"
    check 'the second run joined nothing' test -z "$(since "$m" | grep -E '^runner join ')"
    check 'the second run reloaded the manager' test -n "$(since "$m" | grep -xF 'systemctl --user daemon-reload')"
    check 'the second run restarted the service' test -n "$(since "$m" | grep -xF 'systemctl --user restart lgtm-runner.service')"
    check 'the second run built the program again' test -n "$(since "$m" | grep -E '^go build ')"
    check 'the output says the runner is already joined' out_has 'lgtm-runner is already joined.'
    check 'identity.json is unchanged' cmp -s "$T/identity.before" "$st/identity.json"
    check 'machine.key is unchanged' cmp -s "$T/machine.before" "$st/machine.key"
    end
}

# rerun_scenario <Linux|Darwin> runs the five-run sequence of the plan.
rerun_scenario() {
    local system=$1 s1 s2 m before after file
    fresh
    s1=$T/s1
    s2=$T/s2
    if [[ $system == Linux ]]; then file=$(unit); else file=$(agent); fi

    run SHIM_UNAME="$system" LGTM_RUNNER_STATE_DIR="$s1"
    check "[$system] the first run with a folder exits 0" rc_is 0
    check "[$system] the installed service names that folder" grep -qF -- "$s1" "$file"

    m=$(mark)
    run SHIM_UNAME="$system"
    check "[$system] a second run without the variable exits 0" rc_is 0
    check "[$system] the second run joins nothing" test -z "$(since "$m" | grep -E '^runner join |exec ')"
    check "[$system] the second run keeps the folder in the service" grep -qF -- "$s1" "$file"
    check "[$system] the second run makes no default folder" test ! -e "$(default_state)"

    m=$(mark)
    run SHIM_UNAME="$system" LGTM_RUNNER_STATE_DIR="$s1"
    check "[$system] a third run with the same folder exits 0" rc_is 0
    check "[$system] the third run joins nothing" test -z "$(since "$m" | grep -E '^runner join |exec ')"

    # A fourth run with another folder: first an empty one, then a joined one.
    local other
    for other in empty joined; do
        if [[ $other == joined ]]; then
            mkdir -p "$s2"
            echo key >"$s2/machine.key"
            echo '{"machineId":"other"}' >"$s2/identity.json"
        fi
        before=$(snap "$(bin)" "$file" "$s1" "$s2")
        m=$(mark)
        run SHIM_UNAME="$system" LGTM_RUNNER_STATE_DIR="$s2"
        after=$(snap "$(bin)" "$file" "$s1" "$s2")
        check "[$system] a run with another $other folder exits 1" rc_is 1
        check "[$system] a run with another $other folder says to remove first" out_has '--remove first'
        check "[$system] a run with another $other folder builds, asks and joins nothing" \
            test -z "$(since "$m" | grep -E '^go |exec |^runner join ')"
        check "[$system] a run with another $other folder runs only the probe of the manager" \
            test -z "$(manager_lines_beyond_probe "$(since "$m")")"
        check "[$system] a run with another $other folder leaves everything unchanged" test "$before" = "$after"
    done

    # A fifth run without the variable, with the service's folder moved away.
    mv -- "$s1" "$T/s1.moved"
    before=$(snap "$(bin)" "$file" "$s1" "$s2")
    m=$(mark)
    run SHIM_UNAME="$system"
    after=$(snap "$(bin)" "$file" "$s1" "$s2")
    check "[$system] a run with the service's folder moved exits 1" rc_is 1
    check "[$system] a run with the service's folder moved says it holds no identity" out_has 'holds no identity'
    check "[$system] a run with the service's folder moved builds, asks and joins nothing" \
        test -z "$(since "$m" | grep -E '^go |exec |^runner join ')"
    check "[$system] a run with the service's folder moved runs only the probe of the manager" \
        test -z "$(manager_lines_beyond_probe "$(since "$m")")"
    check "[$system] a run with the service's folder moved leaves everything unchanged" test "$before" = "$after"
}

test_rerun_uses_state_folder_of_installed_unit() {
    begin rerun_uses_state_folder_of_installed_unit
    rerun_scenario Linux
    if [[ -f $plist_template ]]; then
        rerun_scenario Darwin
    else
        printf 'SKIP [%s] the Darwin part waits for deploy/dev.lgtmstudio.runner.plist of item 3\n' "$TESTNAME"
    fi
    end
}

test_remove_stops_and_deletes_service() {
    begin remove_stops_and_deletes_service
    fresh
    run SHIM_UNAME=Linux
    check 'the first run succeeds' rc_is 0
    local st before after
    st=$(default_state)
    before=$(snap "$st")
    run SHIM_UNAME=Linux LGTM_RUNNER_STATE_DIR="$T/elsewhere" -- --remove
    after=$(snap "$st")
    check '--remove exits 0 and ignores the variable' rc_is 0
    check '--remove disables and stops the service' has_line 'systemctl --user disable --now lgtm-runner.service'
    local stop ended
    stop=$(line_of 'systemctl --user disable --now lgtm-runner.service')
    ended=$(line_of "runner end-agents $st service=present")
    check '--remove ends the agents with the state folder of the installed unit while the unit exists' test -n "$ended"
    check '--remove ends the agents once' test "$(count_re '^runner end-agents ')" -eq 1
    check 'the agents end after the runner stopped' test -n "$stop" -a -n "$ended" -a "${stop:-0}" -lt "${ended:-0}"
    check 'the unit file is gone' test ! -e "$(unit)"
    check 'the program is gone' test ! -e "$(bin)"
    check 'the capture runtime is gone' test ! -e "$H/.local/bin/lgtm-ui"
    check 'the manager is reloaded after the removal' test "$(count_of 'systemctl --user daemon-reload')" -ge 2
    check 'the state folder and its files are unchanged' test "$before" = "$after"
    check 'the state folder still holds the identity' test -f "$st/identity.json"
    run SHIM_UNAME=Linux -- --remove
    check 'a second removal with nothing installed exits 0' rc_is 0
    check 'a second removal runs no program' test "$(count_re '^runner end-agents ')" -eq 1
    end
}

# Added for item s1-surv-X1: the removal keeps the program and the service when an agent could not be
# ended, so that a second removal can end it.
test_remove_keeps_runner_when_agents_remain() {
    begin remove_keeps_runner_when_agents_remain
    local system
    for system in Linux Darwin; do
        fresh
        run SHIM_UNAME=$system SHIM_UID=$MAC_UID
        check "[$system] the first run succeeds" rc_is 0
        run SHIM_UNAME=$system SHIM_UID=$MAC_UID SHIM_END_AGENTS_EXIT=1 -- --remove
        check "[$system] --remove exits 1 when an agent could not be ended" rc_is 1
        check "[$system] the output says that agents could not be ended" out_has 'could not be ended'
        check "[$system] the program stays" test -x "$(bin)"
        if [[ $system == Linux ]]; then
            check "[$system] the unit file stays" test -f "$(unit)"
        else
            check "[$system] the agent file stays" test -f "$(agent)"
        fi
        run SHIM_UNAME=$system SHIM_UID=$MAC_UID -- --remove
        check "[$system] a second removal exits 0" rc_is 0
        check "[$system] a second removal ends the agents again" test "$(count_re '^runner end-agents ')" -eq 2
        check "[$system] a second removal removes the program" test ! -e "$(bin)"
    done
    end
}

test_remove_needs_no_build_tools() {
    begin remove_needs_no_build_tools
    fresh
    run SHIM_UNAME=Linux
    check 'the first run succeeds' rc_is 0
    check 'the first run installed the unit and the program' test -f "$(unit)" -a -f "$(bin)"
    local tool
    for tool in go docker curl jq; do rm -f -- "$T/shims/$tool"; done
    run SHIM_UNAME=Linux -- --remove
    check '--remove without build tools exits 0' rc_is 0
    check 'the unit file is gone' test ! -e "$(unit)"
    check 'the program is gone' test ! -e "$(bin)"
    end
}

test_usage_on_unknown_argument() {
    begin usage_on_unknown_argument
    local arg
    for arg in --frobnicate --rejoin extra; do
        fresh
        run SHIM_UNAME=Linux -- "$arg"
        check "[$arg] the exit code is 2" rc_is 2
        check "[$arg] the calls log is empty" test ! -s "$LOG"
    done
    fresh
    run SHIM_UNAME=Linux -- --remove --remove
    check '[--remove --remove] the exit code is 2' rc_is 2
    check '[--remove --remove] the calls log is empty' test ! -s "$LOG"
    end
}

test_repositories_folder_override() {
    begin repositories_folder_override
    fresh
    local settings=$T/state/settings.json
    printf '%s\n' '{"version":1,"agent_limit":7}' >"$settings"
    run SHIM_WEB_PORT=18261 LGTM_RUNNER_STATE_DIR="$T/state" -- --repositories-folder "$H/team checkouts"
    check 'the install with a repositories folder succeeds' rc_is 0
    check 'the installer saves the folder and preserves the agent limit' \
        jq -e --arg folder "$H/team checkouts" '. == {version:1, agent_limit:7, repositories_folder:$folder}' "$settings"
    run SHIM_WEB_PORT=18261
    check 'the update succeeds without a repositories folder argument' rc_is 0
    check 'the update keeps the configured repositories folder' \
        jq -e --arg folder "$H/team checkouts" '.repositories_folder == $folder' "$settings"
    end
}

# ---------------------------------------------------------------------------
# Work item 3: the installer on macOS. These tests run with SHIM_UNAME=Darwin and SHIM_UID=501,
# so an installer that takes the user identifier from anywhere but `id -u` fails them.
# ---------------------------------------------------------------------------

LABEL=dev.lgtmstudio.runner
MAC_UID=501

agent_text_equals_template() { # <state folder> <path value> <agent file>
    local t expected
    t=$(cat "$plist_template") || return 1
    t=${t//@LGTM_RUNNER_BIN@/$(bin)}
    t=${t//@LGTM_RUNNER_STATE_DIR@/$1}
    t=${t//@LGTM_RUNNER_PATH@/$2}
    t=${t//@LGTM_RUNNER_LOG@/$H/Library/Logs/lgtm-runner.log}
    expected=$T/expected.plist
    printf '%s\n' "$t" >"$expected"
    cmp -s "$expected" "$3"
}

no_manager_lines() { ! grep -qE '^(systemctl|loginctl) ' "$LOG"; }

test_installs_macos_launch_agent() {
    begin installs_macos_launch_agent
    local first_launchctl j p bo bs en pr
    local gui=gui/$MAC_UID
    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID
    check 'the exit code is 0' rc_is 0
    check 'the agent file exists' test -f "$(agent)"
    check 'the agent file equals the template with its four placeholders replaced' \
        agent_text_equals_template "$(default_state)" "$T/shims:$T/tools" "$(agent)"
    check 'the program exists with mode 0755' mode_is "$(bin)" 755
    check 'no template placeholder is left in the agent file' bash -c '! grep -q "@LGTM_" "$1"' _ "$(agent)"
    check 'the agent folder holds the agent file and nothing else' \
        test "$(find "$H/Library/LaunchAgents" -type f 2>/dev/null | wc -l)" -eq 1
    first_launchctl=$(grep -m1 -E '^launchctl ' "$LOG")
    check "the first launchctl call is print $gui" test "$first_launchctl" = "launchctl print $gui"
    j=$(line_of_re '^runner join .* installed=absent$')
    p=$(line_of "launchctl print $gui")
    bo=$(line_of "launchctl bootout $gui/$LABEL")
    bs=$(line_of "launchctl bootstrap $gui $(agent)")
    en=$(line_of "launchctl enable $gui/$LABEL")
    pr=$(grep -nxF -- "launchctl print $gui/$LABEL" "$LOG" | tail -n1 | cut -d: -f1)
    check 'the join line ends with installed=absent' test -n "$j"
    check 'print, then the join, then bootout, bootstrap and enable run in that order' \
        test -n "$p" -a -n "$bo" -a -n "$bs" -a -n "$en" -a -n "$j" \
        -a "${p:-0}" -lt "${j:-0}" -a "${j:-0}" -lt "${bo:-0}" -a "${bo:-0}" -lt "${bs:-0}" -a "${bs:-0}" -lt "${en:-0}"
    check 'the wait reads the agent state after the bootstrap' test -n "$pr" -a "${bs:-0}" -lt "${pr:-0}"
    check 'no systemctl and no loginctl line exists' no_manager_lines
    check 'the output says what was built' out_has 'built lgtm-runner 0.0.0-'
    check 'the output does not hold the token' out_lacks "$TOKEN"
    check 'no file of the test folder holds the token' \
        bash -c '! grep -rIlF -- "$1" "$2" 2>/dev/null | grep -q .' _ "$TOKEN" "$T"

    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID SHIM_JOIN_EXIT=1
    check 'with a refused join the join was attempted' has_re '^runner join '
    check 'with a refused join the exit code is 1' rc_is 1
    check 'with a refused join no agent file exists' test ! -e "$(agent)"
    check 'with a refused join the program does not exist' test ! -e "$(bin)"
    check 'with a refused join nothing was bootstrapped' no_re '^launchctl (bootstrap|enable) '

    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID SHIM_NO_GUI_SESSION=1
    check 'without a login session the exit code is 1' rc_is 1
    check 'without a login session the output says macOS starts the runner at login' \
        out_has 'macOS starts lgtm-runner at login; run install-runner.sh from a logged-in session.'
    check 'without a login session the probe was made' has_line "launchctl print $gui"
    check 'without a login session nothing is built' no_re '^go '
    check 'without a login session nothing is joined or asked for' no_re '^runner join | exec '
    check 'without a login session nothing is installed' nothing_installed
    check 'without a login session nothing is bootstrapped' no_re '^launchctl (bootout|bootstrap|enable) '
    end
}

# plist_checks <agent file> <state folder> <path value> <log file> checks the parsed agent.
plist_checks() {
    local file=$1
    if command -v plutil >/dev/null 2>&1; then
        plutil -lint "$file" >/dev/null 2>&1 || return 1
    fi
    command -v python3 >/dev/null 2>&1 || return 0
    python3 -I - "$file" "$(bin)" "$2" "$3" "$4" <<'PY'
import plistlib, sys
path, binary, state, search, log = sys.argv[1:6]
with open(path, "rb") as handle:
    d = plistlib.load(handle)
keep = d.get("KeepAlive")
env = d.get("EnvironmentVariables")
checks = [
    d.get("Label") == "dev.lgtmstudio.runner",
    d.get("ProgramArguments") == [binary, "run", "--wait-for-join"],
    isinstance(env, dict) and env.get("LGTM_RUNNER_STATE_DIR") == state and env.get("PATH") == search,
    d.get("RunAtLoad") is True,
    isinstance(keep, dict) and keep.get("SuccessfulExit") is False and len(keep) == 1,
    d.get("ThrottleInterval") == 5,
    d.get("StandardOutPath") == log,
    d.get("StandardErrorPath") == log,
    d.get("ProcessType") == "Background",
    d.get("AbandonProcessGroup") is True,
]
sys.exit(0 if all(checks) else 1)
PY
}

test_macos_agent_parses() {
    begin macos_agent_parses
    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID
    check 'the run reached the install' rc_is 0
    check 'the agent file exists' test -f "$(agent)"
    if ! command -v plutil >/dev/null 2>&1 && ! command -v python3 >/dev/null 2>&1; then
        printf 'ok %s - macos_agent_parses # SKIP no parser\n' "$TESTNO"
        return 0
    fi
    check 'the rendered agent file parses with the expected keys' \
        plist_checks "$(agent)" "$(default_state)" "$T/shims:$T/tools" "$H/Library/Logs/lgtm-runner.log"
    end
}

# Issue 1650: the lines of the unit template are fixed, so that a change of the service is a visible
# change of this test.
test_unit_template_lines() {
    begin unit_template_lines
    local expected=$WORK/expected-template.service
    printf '%s\n' '[Unit]' 'Description=LGTM Studio runner' 'StartLimitIntervalSec=0' '' '[Service]' \
        'Type=exec' '# A machine that is not joined yet waits for lgtm-runner join without holding its state folder.' 'ExecStart=@LGTM_RUNNER_BIN@ run --wait-for-join' \
        'Environment=LGTM_MANAGED_RUNNER=@LGTM_RUNNER_BIN@' 'Environment=LGTM_RUNNER_STATE_DIR=@LGTM_RUNNER_STATE_DIR@' \
        'Environment=PATH=@LGTM_RUNNER_PATH@' 'Restart=on-failure' 'RestartPreventExitStatus=78' 'RestartSec=5' 'TimeoutStopSec=10' \
        '# A stop ends only the runner. Each agent'"'"'s keeper lives on, and the next runner attaches to it.' \
        'KillMode=process' '' '[Install]' 'WantedBy=default.target' >"$expected"
    check 'the unit template holds exactly the reviewed lines' cmp -s "$expected" "$template"
    end
}

# Issue 1650: a runner that repeats the token in its refusal does not reach the output with it.
test_failed_join_output_is_redacted() {
    begin failed_join_output_is_redacted
    fresh
    run SHIM_UNAME=Linux SHIM_JOIN_EXIT=1 SHIM_JOIN_ECHO_TOKEN=1
    check 'the refused join fails the run' rc_is 1
    check "the runner's refusal is printed" out_has 'join_refused'
    check 'the token is replaced in the printed refusal' out_has 'the token [redacted] was refused'
    check 'the output does not hold the token' out_lacks "$TOKEN"
    end
}

# Issues 1650 and 1653: the installer waits until the service or the launch agent runs, and names a
# service that does not start within its ten seconds.
test_waits_for_the_service() {
    begin waits_for_the_service
    fresh
    run SHIM_UNAME=Linux SHIM_ACTIVE_AFTER=3
    check 'a service that becomes active on the third check passes' rc_is 0
    check 'the installer checked the service three times' test "$(count_of 'systemctl --user is-active lgtm-runner.service')" -eq 3
    check 'the service sentence comes after the wait' out_has 'lgtm-runner runs as the user service lgtm-runner.service'

    fresh
    run SHIM_UNAME=Linux SHIM_NEVER_ACTIVE=1
    check 'a service that never becomes active fails the run' rc_is 1
    check 'the output names the service that did not start' \
        out_has 'lgtm-runner.service did not start; read journalctl --user -u lgtm-runner.service.'
    check 'the service sentence is not printed' out_lacks 'lgtm-runner runs as the user service'

    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID SHIM_AGENT_NEVER_RUNNING=1
    check 'a launch agent that never runs fails the run' rc_is 1
    check 'the output names the agent that did not start' out_has 'dev.lgtmstudio.runner did not start'
    check 'the agent sentence is not printed' out_lacks 'lgtm-runner runs as the launch agent'
    end
}

# Issues 1650 and 1653: an empty or relative entry of the search path names a folder relative to
# the service's working folder, so neither reaches the unit or the launch agent.
test_relative_path_entries_dropped() {
    begin relative_path_entries_dropped
    fresh
    mkdir -p "$T/extra"
    local path="$T/shims::$T/tools:relative/bin:.:$T/extra:"
    run SHIM_UNAME=Linux PATH="$path"
    check 'the Linux run succeeds' rc_is 0
    check 'the unit path keeps only the absolute entries in order' \
        grep -qxF "Environment=PATH=$T/shims:$T/tools:$T/extra" "$(unit)"
    fresh
    mkdir -p "$T/extra"
    path="$T/shims::$T/tools:relative/bin:.:$T/extra:"
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID PATH="$path"
    check 'the macOS run succeeds' rc_is 0
    check 'the agent path keeps only the absolute entries in order' \
        grep -qxF "        <string>$T/shims:$T/tools:$T/extra</string>" "$(agent)"
    end
}

# Issue 1650: a relative XDG_CONFIG_HOME is ignored, as the base directory specification asks, and
# an absolute one holds the unit.
test_xdg_config_home() {
    begin xdg_config_home
    fresh
    run SHIM_UNAME=Linux XDG_CONFIG_HOME=relative-config
    check 'a run with a relative XDG_CONFIG_HOME succeeds' rc_is 0
    check 'the unit is in the default folder of the home' test -f "$(unit)"
    check 'no folder of the relative value is created' \
        bash -c '[[ ! -e $1/relative-config && ! -e $2/relative-config ]]' _ "$T" "$root"
    fresh
    run SHIM_UNAME=Linux XDG_CONFIG_HOME="$H/config"
    check 'a run with an absolute XDG_CONFIG_HOME succeeds' rc_is 0
    check 'the unit is in the folder of the absolute value' test -f "$H/config/systemd/user/lgtm-runner.service"
    end
}

# Issue 1650: Compose runs in the folder that the installer was started from, as the launcher does,
# so that a relative COMPOSE_FILE names the same files.
test_compose_runs_in_the_caller_folder() {
    begin compose_runs_in_the_caller_folder
    fresh
    run SHIM_UNAME=Linux SHIM_LOG_PWD=1 COMPOSE_FILE=stack/compose.yaml
    check 'the run succeeds' rc_is 0
    check 'Compose ran in the folder of the call' has_line "docker pwd $T"
    check 'Compose never ran in another folder' bash -c '! grep -E "^docker pwd " "$1" | grep -vxF "docker pwd $2"' _ "$LOG" "$T"
    end
}

# Issue 1653: an agent file that another tool rewrote in another layout, binary included, still
# names the state folder of the installed runner.
test_macos_agent_in_another_layout() {
    begin macos_agent_in_another_layout
    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID LGTM_RUNNER_STATE_DIR="$H/runner-state"
    check 'the first install succeeds' rc_is 0
    "$real_python" -I -c '
import plistlib, sys
with open(sys.argv[1], "rb") as handle:
    agent = plistlib.load(handle)
with open(sys.argv[1], "wb") as handle:
    plistlib.dump(agent, handle, fmt=plistlib.FMT_BINARY)
' "$(agent)"
    check 'the agent file is now binary' bash -c '[[ $(head -c 6 "$1") == bplist ]]' _ "$(agent)"
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID
    check 'a rerun with the binary agent file succeeds' rc_is 0
    check 'the rerun keeps the state folder of the installed agent' \
        grep -qxF "        <string>$H/runner-state</string>" "$(agent)"
    end
}

test_macos_remove_boots_out_agent() {
    begin macos_remove_boots_out_agent
    local gui=gui/$MAC_UID st before after m tool
    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID
    check 'the first run succeeds and installs the agent' test "$RC" -eq 0 -a -f "$(agent)" -a -f "$(bin)"
    st=$(default_state)
    before=$(snap "$st")
    m=$(mark)
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID LGTM_RUNNER_STATE_DIR="$T/elsewhere" -- --remove
    after=$(snap "$st")
    check '--remove exits 0 and ignores the variable' rc_is 0
    check 'launchctl bootout names the agent' test -n "$(since "$m" | grep -xF "launchctl bootout $gui/$LABEL")"
    check 'the macOS capture runtime is gone' test ! -e "$H/.local/bin/lgtm-ui"
    check 'the agent file is gone' test ! -e "$(agent)"
    check 'the program is gone' test ! -e "$(bin)"
    check 'the state folder and its files are unchanged' test "$before" = "$after"
    check 'no systemctl and no loginctl line exists' no_manager_lines
    check 'a removal builds and joins nothing' test -z "$(since "$m" | grep -E '^go |exec |^runner join ')"
    local bo ended
    bo=$(since "$m" | grep -nxF -m1 "launchctl bootout $gui/$LABEL" | cut -d: -f1)
    ended=$(since "$m" | grep -nxF -m1 "runner end-agents $st service=present" | cut -d: -f1)
    check '--remove ends the agents with the state folder of the agent file while it exists' test -n "$ended"
    check 'the agents end after the bootout' test -n "$bo" -a -n "$ended" -a "${bo:-0}" -lt "${ended:-0}"

    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID
    for tool in go docker curl jq; do rm -f -- "$T/shims/$tool"; done
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID -- --remove
    check '--remove without build tools exits 0' rc_is 0
    check '--remove without build tools removes the agent file and the program' \
        test ! -e "$(agent)" -a ! -e "$(bin)"

    fresh
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID
    run SHIM_UNAME=Darwin SHIM_UID=$MAC_UID SHIM_BOOTOUT_FAIL=1 -- --remove
    check 'a failed bootout of a loaded agent exits 1' rc_is 1
    end
}

test_refuses_unsupported_system() {
    begin refuses_unsupported_system
    local system
    for system in FreeBSD MINGW64_NT-10.0 DarwinX; do
        fresh
        run SHIM_UNAME="$system"
        check "[$system] the exit code is 1" rc_is 1
        check "[$system] the output says Linux and macOS only" out_has 'Linux and macOS only'
        check "[$system] nothing is built" no_re '^go '
        check "[$system] no service manager is called" no_re '^(systemctl|loginctl|launchctl) '
        check "[$system] nothing is installed" nothing_installed
    done
    end
}

# ---------------------------------------------------------------------------

if [[ $# == 1 && $1 == --repositories-folder ]]; then
    printf '1..1\n'
    test_repositories_folder_override
    printf '%s passed, %s failed\n' "$PASSED" "$FAILCOUNT"
    ((FAILCOUNT == 0))
    exit "$?"
fi

if [[ $# == 1 && $1 == --join-transport ]]; then
    printf '1..1\n'
    test_token_never_printed
    printf '%s passed, %s failed\n' "$PASSED" "$FAILCOUNT"
    ((FAILCOUNT == 0))
    exit "$?"
fi

if [[ $# == 1 && $1 == --lock-and-folders ]]; then
    printf '1..3\n'
    test_refuses_unsafe_install_folders
    test_serializes_install_and_remove
    test_creates_safe_install_folders
    printf '%s passed, %s failed\n' "$PASSED" "$FAILCOUNT"
    ((FAILCOUNT == 0))
    exit
fi

if [[ $# == 1 && $1 == --capture ]]; then
    printf '1..5\n'
    test_installs_linux_user_service
    test_optional_capture
    test_remove_stops_and_deletes_service
    test_installs_macos_launch_agent
    test_macos_remove_boots_out_agent
    printf '%s passed, %s failed\n' "$PASSED" "$FAILCOUNT"
    ((FAILCOUNT == 0))
    exit
fi

printf '1..42\n'
test_optional_capture
test_installs_linux_user_service
test_asks_server_for_hosts_server_token
test_joins_before_service_starts
test_token_never_printed
test_join_failure_installs_no_service
test_refuses_root
test_refuses_missing_tool
test_refuses_docker_failure
test_refuses_stack_not_answering
test_refuses_malformed_token
test_refuses_missing_user_manager
test_refuses_unsafe_home
test_refuses_unsafe_install_folders
test_serializes_install_and_remove
test_creates_safe_install_folders
test_refuses_unfinished_join
test_build_failure_stops_installer
test_refuses_wrong_act_digest
test_unsafe_path_entries_dropped
test_linger_failure_is_reported
test_linger_sudo_on_a_terminal
test_linger_sudo_cannot_enable
test_linger_without_sudo
test_rerun_keeps_joined_identity
test_rerun_uses_state_folder_of_installed_unit
test_remove_stops_and_deletes_service
test_remove_needs_no_build_tools
test_remove_keeps_runner_when_agents_remain
test_usage_on_unknown_argument
test_repositories_folder_override
test_installs_macos_launch_agent
test_macos_agent_parses
test_macos_remove_boots_out_agent
test_refuses_unsupported_system
test_unit_template_lines
test_failed_join_output_is_redacted
test_waits_for_the_service
test_relative_path_entries_dropped
test_xdg_config_home
test_compose_runs_in_the_caller_folder
test_macos_agent_in_another_layout

printf '%s passed, %s failed\n' "$PASSED" "$FAILCOUNT"
((FAILCOUNT == 0))
