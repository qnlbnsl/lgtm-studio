#!/usr/bin/env bash

s5_fixture_open() {
    # The mounted files in the candidate checkout must be readable by container users.
    umask 022
    sprint4_fixture_open "$s5_root" "$1" || return 1
    trap - EXIT
    umask 077
    sprint4_select 4
}

s5_owned() {
    [[ ${s4_commit:-} == "$s5_commit" && ${s4_tree:-} == "${s4_candidate:-}" &&
        ${s4_port:-} =~ ^[0-9]{1,5}$ && $s4_port != 8787 ]] &&
        ((10#$s4_port >= 1 && 10#$s4_port <= 65535)) &&
        [[ -f $s4_dir/objects && -O $s4_dir/objects && ! -L $s4_dir/objects ]] &&
        s4_selected_settings &&
        s4_source_clean >/dev/null 2>&1 &&
        s4_inventory selected "$1" 2>/dev/null
}

s5_restart() {
    s5_owned running && s5_fixture_action restart ||
        s4_fail 'The private Sprint 5 server could not be restarted.'
}

s5_discover() {
    sprint4_fixture_run curl -q --silent --fail --max-time 5 \
        --header 'Content-Type: application/json' --header 'Connect-Protocol-Version: 1' \
        --data-binary '{}' "$1" |
        jq -es 'length == 1 and (.[0] | .product == "lgtm-studio" and .contract == 1
            and .sample != true
            and (.services | type == "array" and index("lgtm.v1.ProjectService") != null))' \
            >/dev/null 2>&1
}

s5_fixture_action() {
    local deadline images image
    case $1 in
        start)
            # The store images must be available locally before the launcher can start them.
            images=$(s4_model | jq -er '
                [.services.postgres.image, .services.openbao.image] |
                select(all(.[]; type == "string" and test("@sha256:[0-9a-f]{64}$"))) | .[]
            ' 2>/dev/null) || return 1
            while IFS= read -r image; do
                "$s4_docker" image inspect "$image" >/dev/null 2>&1 || return 1
            done <<<"$images"

            sprint4_fixture_run bash "$s4_candidate/deploy/up.sh" >/dev/null 2>&1
            ;;
        discover)
            s5_discover "$2"
            ;;
        driver)
            s5_driver "$2" "$3"
            ;;
        restart)
            sprint4_fixture_run docker compose restart server >/dev/null 2>&1 || return 1
            deadline=$((SECONDS + 90))
            while s5_owned running; do
                s5_discover "$LGTM_S5_ORIGIN/lgtm.v1.SessionService/GetServer" && return 0
                ((SECONDS < deadline)) || break
                sleep 1
            done
            return 1
            ;;
        cleanup)
            sprint4_fixture_close
            ;;
        *) return 2 ;;
    esac
}

s5_driver() (
    local mode=$1 completion=$2 test_name certificate_observation='' certificate_reason=''
    local -a required
    export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOWORK=off GOFLAGS=
    unset LGTM_TEST_POSTGRES

    case $mode in
        cutover)
            source "$s4_candidate/deploy/test/sprint4-certificate.sh" >/dev/null 2>&1 &&
                s5_owned running &&
                certificate_observation=$(certificate_live_on_fixture 2>/dev/null) &&
                off_loopback_certificate_pin >/dev/null 2>&1 &&
                jq -e --arg commit "$s5_commit" '.candidate_commit == $commit' \
                    <<<"$certificate_observation" >/dev/null 2>&1 ||
                { s4_fail 'The private Sprint 5 certificate proof did not pass.'; exit 1; }
            printf '%s\n' \
                'The initial trusted key received an authenticated revision 3 Welcome.' \
                'The wrong key was refused before any application call was forwarded.' \
                'The restored trusted key received an authenticated revision 3 Welcome.'
            test_name=TestSprintFiveCutoverAdmission
            required=("$test_name")
            ;;
        candidate)
            test_name=TestSprintFiveDeployed
            required=("$test_name" "$test_name/Lead" "$test_name/AdapterDigest")
            ;;
        *) exit 1 ;;
    esac

    export LGTM_S5_ORIGIN="http://127.0.0.1:$s4_port"
    export LGTM_S5_CANDIDATE_COMMIT="$s5_commit" LGTM_S5_OWNERSHIP_RECORD="$s4_dir/objects"
    export LGTM_S5_RESTART="$s4_dir/restart-server"
    export s5_commit s5_launcher s4_commit
    export s5_tool_path=$PATH
    cat >"$LGTM_S5_RESTART" <<'SH' || exit 1
#!/usr/bin/env bash
set +x
set -u -o pipefail
export PATH=$s5_tool_path
source "$s4_library" && source "$s5_launcher" && s5_restart
SH
    chmod 0700 "$LGTM_S5_RESTART" || exit 1

    s5_owned running &&
        sprint4_fixture_run bash -c '
            cd -- "$S4_CANDIDATE_ROOT" &&
                exec go test -mod=readonly -count=1 -timeout 20m -json -run "^$1\$" ./src/linktest
        ' bash "$test_name" 2>/dev/null |
        jq -c --arg test "$test_name" '
            select(.Test == $test or (.Test // "" | startswith($test + "/"))) |
            select(.Action == "run" or .Action == "pass" or .Action == "skip" or .Action == "fail") |
            {Test, Action}
        ' 2>/dev/null |
        jq -es --args '
            . as $events | $ARGS.positional |
            all(.[]; . as $name |
                [$events[] | select(.Test == $name) | .Action] == ["run", "pass"]) and
            all($events[]; .Action != "skip" and .Action != "fail")
        ' "${required[@]}" >/dev/null 2>&1 ||
        { s4_fail 'The private Sprint 5 driver did not execute and pass its required tests.'; exit 1; }

    printf 'Executed and passed %s\n' "${required[@]}"
    printf '%s\n' "$s5_commit" >"$completion"
)

s5_finish() {
    local status=$1
    trap - EXIT
    trap '' HUP INT TERM
    if ! s5_owned available || ! s5_fixture_action cleanup; then
        s4_fail 'The private Sprint 5 stack could not be cleaned up.' || :
        exit 1
    fi
    exit "$status"
}

s5_launch() (
    local s5_commit=$1 mode=$2 completion result trailing
    [[ $mode == cutover || $mode == candidate ]] || return 2
    s5_fixture_open "$s5_commit" && s5_owned available ||
        { s4_fail 'The private Sprint 5 stack could not be verified.'; return 1; }
    trap 's5_finish "$?"' EXIT
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM

    s5_fixture_action start ||
        { s4_fail 'The private Sprint 5 stack could not be started.'; return 1; }
    s5_owned running &&
        s5_fixture_action discover "http://127.0.0.1:$s4_port/lgtm.v1.SessionService/GetServer" ||
        { s4_fail 'The private Sprint 5 website could not be discovered.'; return 1; }

    completion=$s4_dir/sprint5-complete
    [[ ! -e $completion && ! -L $completion ]] &&
        s5_owned running && s5_fixture_action driver "$mode" "$completion" ||
        { s4_fail 'The private Sprint 5 driver did not finish.'; return 1; }
    [[ -f $completion && -O $completion && ! -L $completion ]] && {
        IFS= read -r result && [[ $result == "$s5_commit" ]] &&
            ! IFS= read -r trailing && [[ -z $trailing ]]
    } <"$completion" ||
        s4_fail 'The private Sprint 5 driver did not leave a completion result.'
)

# Prepare the environment array used by the smoke scripts for each client process.
s5_client_environment() {
    local state=$1 area git_path tool_path
    local -a entries
    area=$(mktemp -d "$scratch/client-env.XXXXXXXX") &&
        mkdir -p -- "$area"/{home,config/claude,config/codex,bin,tmp} || return 1

    tool_path=$area/bin
    if [[ -n ${LGTM_SMOKE_GIT_DIR:-} ]]; then
        # The repository checks need a Git path the client can trust.
        tool_path=${LGTM_SMOKE_GIT_DIR%/}
        [[ $tool_path == /* && $tool_path != *:* && -f $tool_path/git && -x $tool_path/git ]] &&
            (
                shopt -s dotglob nullglob
                entries=("$tool_path"/*)
                [[ ${#entries[@]} == 1 && ${entries[0]} == "$tool_path/git" ]]
            ) || return 1
    elif git_path=$(type -P git); then
        git_path=$(realpath -- "$git_path") &&
            ln -s -- "$git_path" "$tool_path/git" || return 1
    fi

    fixture_env=(
        "HOME=$area/home" "XDG_CONFIG_HOME=$area/config"
        "CLAUDE_CONFIG_DIR=$area/config/claude" "CODEX_HOME=$area/config/codex"
        "TMPDIR=$area/tmp" "PATH=$tool_path" "LC_ALL=C" "GIT_CONFIG_NOSYSTEM=1"
        "LGTM_CLIENT_STATE_DIR=$state"
    )
}

s5_main() {
    local mode=candidate commit test_dir
    local s5_root s5_launcher
    test_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P) || return 2
    if [[ $# == 1 && $1 == --assertions ]]; then
        exec bash "$test_dir/checks-s5-assertions-test.sh"
    fi
    if [[ $# == 2 && $1 == --cutover ]]; then
        mode=cutover
        shift
    fi
    if [[ $# != 1 || -z $1 || $1 == -* ]]; then
        printf '%s\n' 'Usage: checks-s5.sh --assertions | [--cutover] <candidate-commit>' >&2
        return 2
    fi

    s5_root=$(CDPATH='' cd -- "$test_dir/../.." && pwd -P) &&
        s5_launcher=$s5_root/deploy/test/checks-s5.sh &&
        source "$s5_root/deploy/test/sprint4-fixture.sh" &&
        commit=$(s4_git -C "$s5_root" rev-parse --verify --end-of-options "$1^{commit}" 2>/dev/null) ||
        { printf '%s\n' 'The candidate commit could not be resolved.' >&2; return 1; }
    s5_launch "$commit" "$mode"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    set +x
    set -u -o pipefail
    s5_main "$@"
fi
