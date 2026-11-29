#!/usr/bin/env bash
set +x
set +a
set -u -o pipefail
umask 077

test_dir=$(cd -- "${BASH_SOURCE[0]%/*}" && pwd -P) || exit 2
source "$test_dir/stack-testlib.sh" || exit 2
# The shared assertion cleanup has no stack entries in this suite.
trap 'rm -rf -- "$WORK"' EXIT

offline_only() {
    printf '%s\n' 'An external action was attempted.' >>"$case_dir/external"
    return 125
}

run_launcher_case() (
    local variant=$1 resource=${2:-volume}
    case_dir=$WORK/$variant-$resource
    mkdir -- "$case_dir" || return 1
    : >"$case_dir/events"
    : >"$case_dir/requests"

    # An accidental call to any of these tools fails and is recorded without arguments.
    mkdir -- "$case_dir/bin" || return 1
    for tool in docker podman curl wget go node; do
        printf '%s\n' '#!/bin/bash' 'offline_only' >"$case_dir/bin/$tool" &&
            chmod 0700 "$case_dir/bin/$tool" || return 1
    done
    export -f offline_only
    export case_dir
    export PATH="$case_dir/bin:$PATH"

    source "$test_dir/sprint4-fixture.sh" || return 1
    source "$test_dir/checks-s5.sh" || return 1

    local candidate=1111111111111111111111111111111111111111
    local other_commit=2222222222222222222222222222222222222222
    local origin=http://127.0.0.1:43179
    local discovery=$origin/lgtm.v1.SessionService/GetServer
    local status=0

    # The open operation selects the simulated fixture in one shell. The
    # verification predicates still read the selected settings and inventory.
    s5_fixture_open() {
        [[ $# == 1 && $1 == "$candidate" ]] || return 1
        s4_dir=$case_dir/fixture
        s4_state=$s4_dir/state
        s4_candidate=$s4_dir/candidate
        s4_tree=$s4_candidate
        s4_project=lgtm-s5-assertions
        s4_tag=$s4_project-candidate
        s4_port=43179
        s4_commit=$candidate
        s4_daemon_id=simulated-daemon
        mkdir -p -- "$s4_state" "$s4_candidate" || return 1
        s4_paths=$(s4_path_identity "$s4_dir" "$s4_state") || return 1
        printf '%s\n' "$candidate" >"$s4_candidate/HEAD"
        if [[ $variant != missing-owner ]]; then
            printf '%s\n' "volume ${s4_project}_pgdata owned-volume" >"$s4_dir/objects"
        fi
        printf '%s\n' 'owned-volume' >"$case_dir/volume"
        export COMPOSE_PROJECT_NAME=$s4_project COMPOSE_PATH_SEPARATOR=:
        export LGTM_STACK_STATE_DIR=$s4_state LGTM_IMAGE_TAG=$s4_tag LGTM_WEB_PORT=$s4_port
        case $variant:$resource in
            foreign-resource:volume) printf '%s\n' 'foreign-volume' >"$case_dir/volume" ;;
            foreign-resource:project) export COMPOSE_PROJECT_NAME=lgtm-other-fixture ;;
            foreign-resource:state)
                export LGTM_STACK_STATE_DIR=$case_dir/other-state
                mkdir -- "$LGTM_STACK_STATE_DIR" || return 1
                ;;
            foreign-resource:image) export LGTM_IMAGE_TAG=lgtm-other-fixture-candidate ;;
            foreign-resource:port) export LGTM_WEB_PORT=43180 ;;
            wrong-candidate:head) printf '%s\n' "$other_commit" >"$s4_candidate/HEAD" ;;
            wrong-candidate:selection)
                s4_commit=$other_commit
                printf '%s\n' "$other_commit" >"$s4_candidate/HEAD"
                ;;
        esac
    }

    s4_same_config() { return 0; }
    s4_daemon() { printf '%s\n' 'simulated-daemon'; }
    s4_git() {
        [[ $1 == -C && $2 == "$s4_candidate" ]] || return 1
        case $3 in
            rev-parse) cat -- "$s4_candidate/HEAD" ;;
            status) return 0 ;;
            *) return 1 ;;
        esac
    }
    s4_scan() {
        local volume
        IFS= read -r volume <"$case_dir/volume" || return 1
        printf '%s\n' 'inventory' >>"$case_dir/events"
        printf '%s\n' "volume ${s4_project}_pgdata $volume"
    }
    s4_binding() {
        [[ $s4_port == 43179 ]] || return 1
        if [[ $2 == running ]]; then
            [[ -f $case_dir/running ]] || return 1
            printf '%s\n' 'owned-listener' >>"$case_dir/events"
        fi
    }

    s5_fixture_action() {
        local action=$1
        shift
        printf '%s\n' "$action" >>"$case_dir/events"
        case $action in
            start)
                : >"$case_dir/running"
                if [[ $resource == before-discovery ]]; then
                    printf '%s\n' 'foreign-volume' >"$case_dir/volume"
                fi
                ;;
            discover)
                printf '%s\n' 'request' >>"$case_dir/requests"
                [[ $# == 1 && $1 == "$discovery" && -f $case_dir/running ]] || return 1
                printf '%s\n' 'fixture-discovered' >>"$case_dir/events"
                ;;
            driver)
                [[ $# == 2 && $1 == candidate && $2 == "$s4_dir/"* ]] || return 1
                if [[ $variant != skipped-driver ]]; then
                    if [[ $resource == before-restart ]]; then
                        printf '%s\n' 'foreign-volume' >"$case_dir/volume"
                    fi
                    s5_restart || return 1
                    printf '%s\n' "$candidate" >"$2" || return 1
                    if [[ $resource == before-cleanup ]]; then
                        printf '%s\n' 'foreign-volume' >"$case_dir/volume"
                    fi
                fi
                printf '%s\n' 'driver-exited-zero' >>"$case_dir/events"
                ;;
            restart) [[ -f $case_dir/running ]] ;;
            cleanup) rm -- "$case_dir/volume" ;;
            *) return 1 ;;
        esac
    }

    s5_launch "$candidate" candidate >"$case_dir/log" 2>&1 || status=$?
    [[ ! -e $case_dir/external ]] || return 1
    case $variant in
        valid-owner)
            case $resource in
                before-discovery)
                    ((status != 0)) && [[ ! -s $case_dir/requests ]] &&
                        [[ $(cat -- "$case_dir/volume") == foreign-volume ]]
                    return
                    ;;
                before-restart|before-cleanup)
                    local forbidden=restart
                    [[ $resource != before-cleanup ]] || forbidden=cleanup
                    ((status != 0)) &&
                        grep -Fxq driver "$case_dir/events" &&
                        ! grep -Fxq "$forbidden" "$case_dir/events" &&
                        [[ $(cat -- "$case_dir/volume") == foreign-volume ]]
                    return
                    ;;
            esac
            ((status == 0)) &&
                [[ $(cat -- "$case_dir/requests") == request ]] &&
                awk '
                    $0 == "inventory" {checked = 1}
                    $0 == "owned-listener" {running = 1}
                    /^(start|discover|driver|restart|cleanup)$/ {
                        if (!checked || (($0 == "discover" || $0 == "driver") && !running)) bad = 1
                        actions = actions " " $0
                        checked = running = 0
                    }
                    $0 == "fixture-discovered" {discovered++}
                    $0 == "driver-exited-zero" {completed++}
                    END {
                        exit (bad || actions != " start discover driver restart cleanup" ||
                            discovered != 1 || completed != 1)
                    }
                ' "$case_dir/events"
            ;;
        missing-owner|foreign-resource|wrong-candidate)
            ((status != 0)) &&
                [[ -d $case_dir/fixture && ! -s $case_dir/requests ]] &&
                ! grep -Eq '^(start|discover|driver|restart)$' "$case_dir/events" &&
                if [[ $variant:$resource == foreign-resource:volume ]]; then
                    [[ $(cat -- "$case_dir/volume") == foreign-volume ]]
                fi
            ;;
        skipped-driver)
            ((status != 0)) &&
                [[ $(cat -- "$case_dir/requests") == request ]] &&
                grep -Fxq fixture-discovered "$case_dir/events" &&
                grep -Fxq driver-exited-zero "$case_dir/events" &&
                grep -Fxq cleanup "$case_dir/events" &&
                [[ ! -e $case_dir/volume ]]
            ;;
    esac
)

verify_owned_lifecycle() {
    run_launcher_case valid-owner &&
        run_launcher_case valid-owner before-discovery &&
        run_launcher_case valid-owner before-restart &&
        run_launcher_case valid-owner before-cleanup
}

reject_foreign_resources() {
    local resource
    for resource in volume project state image port; do
        run_launcher_case foreign-resource "$resource" || return 1
    done
}

reject_wrong_candidate() {
    run_launcher_case wrong-candidate head && run_launcher_case wrong-candidate selection
}

run_client_launch() (
    local file=$1 invocation=$2 case_dir=$WORK/client-${1%.sh}-$2
    local bash_path launch_status=0
    bash_path=$(type -P bash) || return 1
    mkdir -p -- "$case_dir"/{inherited/bin,inherited/config,state} || return 1

    # No real harness is on this path. The stand-ins record only which probe ran.
    printf '%s\n' "#!$bash_path" ': >"${0%/*}/../discovery-marker"' \
        'printf "%s\n" "1.0.0 (Claude Code)"' >"$case_dir/inherited/bin/claude"
    printf '%s\n' "#!$bash_path" '[[ $1 == --version ]] || exit 1' \
        'printf "%s\n" "git version 1.0.0-fixture"' >"$case_dir/inherited/bin/git"
    printf '%s\n' 'discovery marker' >"$case_dir/inherited/config/marker"
    chmod 0700 "$case_dir/inherited/bin/claude" "$case_dir/inherited/bin/git" || return 1

    local executable
    export PATH="$case_dir/inherited/bin"
    # The smoke functions also need their ordinary shell utilities outside the client.
    for executable in bash chmod cp dirname env jq ln mkdir mktemp readlink realpath rm timeout; do
        PATH=$original_path ln -s -- "$(PATH=$original_path type -P "$executable")" "$PATH/$executable" ||
            return 1
    done

    export HOME=$case_dir/inherited XDG_CONFIG_HOME=$case_dir/inherited/config
    export CLAUDE_CONFIG_DIR=$case_dir/inherited/config CODEX_HOME=$case_dir/inherited/config

    source "$test_dir/$file" || return 1
    scratch=$case_dir
    state_home=$case_dir/state
    client_bin=$case_dir/client
    web_url=http://127.0.0.1:43179
    token=synthetic-join-value
    fixture_ids=() fixture_tokens=() fixture_pids=()
    [[ $invocation == join || $invocation == run ]] || return 1

    # The substitute client observes what the actual launch functions pass to
    # it. Its only allowed version probe is the local Git stand-in.
    printf '#!%s\ncase_dir=%q\ninvocation=%q\n' "$bash_path" "$case_dir" "$invocation" >"$client_bin"
    local client_script='
[[ $1 == "$invocation" && ${LGTM_CLIENT_STATE_DIR:-} == "$case_dir/"*/lgtm-client ]] || exit 1
: >"$case_dir/client-entered"
claude_path=$(type -P claude)
if [[ $claude_path == "$case_dir/inherited/bin/claude" ]]; then
    "$claude_path" --version >/dev/null 2>&1 || exit 1
elif [[ -n $claude_path ]]; then
    : >"$case_dir/inherited/discovery-marker"
fi
git_path=$(type -P git)
[[ -f $git_path && $(<"$git_path") == "$(<"$case_dir/inherited/bin/git")" &&
    $("$git_path" --version 2>/dev/null) == "git version 1.0.0-fixture" ]] &&
    : >"$case_dir/version-probed"
[[ ${HOME:-} == "$case_dir/"* && $HOME != "$case_dir/inherited"* && -d $HOME ]] || exit 1
for config in "${XDG_CONFIG_HOME:-}" "${CLAUDE_CONFIG_DIR:-}" "${CODEX_HOME:-}"; do
    [[ -z $config || ( $config == "$case_dir/"* && $config != "$case_dir/inherited"* ) ]] || exit 1
done
[[ $PATH != *"$case_dir/inherited/bin"* ]] || exit 1
: >"$case_dir/environment-isolated"
'
    printf '%s\n' "$client_script" >>"$client_bin"
    chmod 0700 "$client_bin" || return 1

    if [[ $invocation == run ]]; then
        start_client synthetic || return 1
        wait "$client_pid" || launch_status=$?
    elif [[ $file == checks.sh ]]; then
        client_join "$state_home" || launch_status=$?
    else
        rpc() {
            http_code=200
            body='{"tokenId":"fixture-token-id","token":"synthetic-join-value"}'
        }
        open_watch() { return 0; }
        wait_client() { record='{"id":"fixture-machine"}'; }
        (enroll_machine synthetic) || launch_status=$?
    fi

    ((launch_status == 0)) && [[ -e $case_dir/client-entered && -e $case_dir/version-probed &&
        -e $case_dir/environment-isolated && ! -e $case_dir/inherited/discovery-marker ]]
)

case "$#" in
    0)
        ASSERTIONS=(valid-owner missing-owner foreign-resource wrong-candidate skipped-driver)
        check valid-owner 'The fixture verifies ownership before each phase and discovers only its own listener.' \
            verify_owned_lifecycle || :
        check missing-owner 'A missing ownership record is refused before start and the first request.' \
            run_launcher_case missing-owner || :
        check foreign-resource 'A foreign resource is refused before start and the first request.' \
            reject_foreign_resources || :
        check wrong-candidate 'A different checked-out commit is refused before start and the first request.' \
            reject_wrong_candidate || :
        check skipped-driver 'A driver that exited zero without a completion result is refused.' \
            run_launcher_case skipped-driver || :
        ;;
    1)
        [[ $1 == --client-environment ]] || exit 2
        original_path=$PATH
        for script in checks.sh checks-s4.sh; do
            for invocation in join run; do
                assertion=${script%.sh}-$invocation-discovery
                ASSERTIONS+=("$assertion")
                check "$assertion" 'The isolated client runs the allowed version probe without the inherited discovery marker.' \
                    run_client_launch "$script" "$invocation" || :
            done
        done
        ;;
    *) exit 2 ;;
esac
finish
