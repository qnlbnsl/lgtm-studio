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
    local mode=candidate real_open=no
    case $variant in
        dirty-driver|selection-failed|receipt-*) real_open=yes ;;
    esac
    [[ $variant != receipt-* ]] || mode=cutover
    case_dir=$WORK/$variant-$resource
    mkdir -- "$case_dir" || return 1
    : >"$case_dir/events"
    : >"$case_dir/requests"

    # An accidental call to any of these tools fails and is recorded without arguments.
    mkdir -- "$case_dir/bin" || return 1
    for tool in docker podman curl wget git go node psql openssl; do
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
    local status=0 planted_value
    local s5_root=$case_dir s5_launcher=$test_dir/checks-s5.sh

    case $variant in
        driver-*) prepare_driver_records "$candidate" "${variant#driver-}" || return 1 ;;
        receipt-*) prepare_cutover_records "$candidate" "${variant#receipt-}" || return 1 ;;
    esac

    # Stand in for allocation and selection without starting a daemon.
    allocate_fixture() {
        [[ $# == 1 && $1 == "$candidate" ]] || return 1
        s4_dir=$case_dir/fixture
        s4_state=$s4_dir/state
        s4_candidate=$s4_dir/candidate
        s4_project=lgtm-s5-assertions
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
        printf '%s\n' 'unrelated-volume' >"$case_dir/unrelated-volume"
        printf '%s\n' 'unrelated-listener' >"$case_dir/unrelated-listener"
        if [[ $mode == cutover ]]; then
            mkdir -p -- "$s4_candidate/deploy/test" &&
                cp -- "$case_dir/certificate.sh" "$s4_candidate/deploy/test/sprint4-certificate.sh" ||
                return 1
        fi
        if [[ $real_open == yes ]]; then
            s4_claimed=yes
            s4_folder_id=$(s4_path_identity "$s4_dir") || return 1
            s4_docker=simulate_owned_removal
            trap 's4_exit "$?"' EXIT
        fi
    }
    select_fixture() {
        printf '%s\n' select >>"$case_dir/events"
        [[ $variant != selection-failed ]] || return 1
        s4_tree=$s4_candidate
        s4_tag=$s4_project-candidate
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
    if [[ $real_open == yes ]]; then
        sprint4_fixture_open() {
            [[ $# == 2 && $1 == "$case_dir" ]] && allocate_fixture "$2"
        }
        sprint4_select() { [[ $# == 1 && $1 == 4 ]] && select_fixture; }
    else
        s5_fixture_open() { allocate_fixture "$@" && select_fixture; }
    fi

    s4_same_config() { return 0; }
    s4_daemon() { printf '%s\n' 'simulated-daemon'; }
    s4_git() {
        [[ $1 == -C && $2 == "$s4_candidate" ]] || return 1
        case $3 in
            rev-parse) cat -- "$s4_candidate/HEAD" ;;
            status)
                if [[ -f $s4_candidate/trace ]]; then
                    printf '%s\n' '?? trace'
                fi
                ;;
            *) return 1 ;;
        esac
    }
    s4_scan() {
        local volume
        IFS= read -r volume <"$case_dir/volume" || return 1
        printf '%s\n' 'inventory' >>"$case_dir/events"
        if [[ $1 == cleanup && $real_open == yes ]]; then
            if [[ $variant == receipt-* ]] && receipt_matches "$candidate"; then
                printf '%s\n' receipt-before-cleanup >>"$case_dir/events"
            fi
            s4_record cleanup volume "${s4_project}_pgdata" "$volume" || return 1
            if [[ -f $case_dir/running ]]; then
                s4_record cleanup container "${s4_project}-web-1" owned-listener || return 1
            fi
            return 0
        fi
        printf '%s\n' "volume ${s4_project}_pgdata $volume"
        if [[ $real_open == yes && -f $case_dir/running ]]; then
            printf '%s\n' "container ${s4_project}-web-1 owned-listener"
        fi
    }
    s4_volume() {
        [[ $# == 1 && $1 == "${s4_project}_pgdata" ]] && cat -- "$case_dir/volume"
    }
    simulate_owned_removal() {
        case "$*" in
            "volume rm ${s4_project}_pgdata") rm -- "$case_dir/volume" ;;
            'container rm -f owned-listener') rm -- "$case_dir/running" ;;
            *) offline_only ;;
        esac
    }
    sprint4_fixture_run() {
        [[ $variant == driver-* || $variant == receipt-* ]] &&
            [[ $# == 5 && $1 == bash && $2 == -c && $4 == bash &&
               $5 == "$(<"$case_dir/expected-test")" ]] || { offline_only; return; }
        export S4_CANDIDATE_ROOT=$s4_candidate
        "$@"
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
                [[ $# == 2 && $1 == "$mode" && $2 == "$s4_dir/"* ]] || return 1
                case $variant in
                    dirty-driver) : >"$s4_candidate/trace"; return 1 ;;
                    driver-*|receipt-*)
                        local driver_status=0
                        s5_driver "$@" || driver_status=$?
                        if [[ -f $2 ]]; then
                            cp -- "$2" "$case_dir/completion" || return 1
                        fi
                        return "$driver_status"
                        ;;
                esac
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
            cleanup)
                if [[ $real_open == yes ]]; then
                    sprint4_fixture_close
                else
                    rm -- "$case_dir/volume"
                fi
                ;;
            *) return 1 ;;
        esac
    }

    s5_launch "$candidate" "$mode" >"$case_dir/log" 2>&1 || status=$?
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
        dirty-driver|selection-failed)
            ((status != 0)) &&
                [[ ! -e $case_dir/fixture && ! -e $case_dir/volume && ! -e $case_dir/running &&
                    $(<"$case_dir/unrelated-volume") == unrelated-volume &&
                    $(<"$case_dir/unrelated-listener") == unrelated-listener ]] || return 1
            if [[ $variant == dirty-driver ]]; then
                grep -Fxq driver "$case_dir/events" && [[ $(<"$case_dir/requests") == request ]]
            else
                grep -Fxq select "$case_dir/events" &&
                    ! grep -Eq '^(start|discover|driver|restart)$' "$case_dir/events" &&
                    [[ ! -s $case_dir/requests ]]
            fi
            ;;
        driver-*)
            [[ -f $case_dir/go-entered ]] || return 1
            if [[ $variant == driver-passed ]]; then
                ((status == 0)) && [[ -f $case_dir/completion && $(<"$case_dir/completion") == "$candidate" ]]
            else
                ((status != 0)) && [[ ! -e $case_dir/completion ]] &&
                    grep -Fxq 'The private Sprint 5 driver did not execute and pass its required tests.' "$case_dir/log"
            fi
            ;;
        receipt-*)
            [[ -f $case_dir/go-entered && -f $case_dir/certificate-entered && ! -e $case_dir/fixture ]] &&
                ! grep -Fq -- "$planted_value" "$case_dir/log" || return 1
            if [[ $variant == receipt-retained ]]; then
                ((status == 0)) && grep -Fxq receipt-before-cleanup "$case_dir/events" && receipt_matches "$candidate"
            else
                ((status != 0)) && [[ ! -e $case_dir/completion ]] &&
                    [[ -z $(find "$LGTM_S5_RECEIPT_DIR" ! -type d -print -quit) ]]
            fi
            ;;
    esac
)

prepare_driver_records() {
    local commit=$1 outcome=$2 name=TestSprintFiveDeployed
    local terminal=$outcome
    local -a subtests=()
    if [[ $outcome == cutover ]]; then
        name=TestSprintFiveCutoverAdmission
        terminal=passed
    else
        subtests=("$name/Lead" "$name/AdapterDigest")
    fi
    printf '%s\n' "$name" >"$case_dir/expected-test" &&
        printf '%s\n' "$commit" >"$case_dir/expected-commit" || return 1

    local test action
    {
        for test in "$name" "${subtests[@]}"; do
            printf '{"Action":"run","Test":"%s"}\n' "$test"
        done
        if [[ $outcome == cutover ]]; then
            jq -nc --arg test "$name" --rawfile receipt "$case_dir/admission.json" \
                '{Action:"output",Test:$test,Output:("S5_CUTOVER_RECEIPT " + $receipt)}' || return 1
            jq -nc --arg test "$name" '{Action:"output",Test:$test,Output:"Raw fixture log.\n"}' || return 1
        fi
        for test in "${subtests[@]}" "$name"; do
            action=pass
            if [[ $test == "$name/Lead" ]]; then
                case $terminal in
                    missing) continue ;;
                    skipped) action=skip ;;
                    failed) action=fail ;;
                esac
            fi
            if [[ $test == "$name" && $terminal == failed ]]; then
                action=fail
            fi
            printf '{"Action":"%s","Test":"%s"}\n' "$action" "$test"
        done
        action=pass
        [[ $terminal != failed ]] || action=fail
        printf '{"Action":"%s","Package":"./src/linktest"}\n' "$action"
    } >"$case_dir/go-events" || return 1

    # This stand-in emits records only for the intended test in the selected checkout.
    cat >"$case_dir/bin/go" <<'SH'
#!/bin/bash
set -u
name=$(<"$case_dir/expected-test")
if [[ $# != 9 || $1 != test || $2 != -mod=readonly || $3 != -count=1 ||
    $4 != -timeout || $5 != 20m || $6 != -json || $7 != -run || $8 != "^$name\$" ||
    $9 != ./src/linktest || $PWD != "$case_dir/fixture/candidate" ||
    ${LGTM_S5_CANDIDATE_COMMIT:-} != "$(<"$case_dir/expected-commit")" ]]; then
    offline_only
    exit $?
fi
: >"$case_dir/go-entered"
# Exit successfully after delivering the records so the parser must validate them.
exec cat -- "$case_dir/go-events"
SH
}

prepare_cutover_records() {
    local commit=$1 outcome=$2
    export LGTM_S5_RECEIPT_DIR=$case_dir/receipts
    mkdir -- "$LGTM_S5_RECEIPT_DIR" || return 1
    planted_value=synthetic-receipt-value
    jq -nc --arg commit "$commit" '{
        candidate_commit:$commit, link_revision:3,
        refusal:{code:"failed_precondition",reason:"link_revision_mismatch",
                 message:"The server speaks revision 3 of the link."},
        welcome:{link_revision:3,last_event_number:41},
        retained_cutoff:47, fresh_report_number:53
    }' >"$case_dir/admission.json" &&
        jq -c '. + {certificate:{
            initial:{welcome_revision:3},
            rotated:{refusal:"certificate_key_mismatch",forwarded_requests:0},
            restored:{welcome_revision:3}
        }}' "$case_dir/admission.json" >"$case_dir/expected-receipt.json" || return 1
    if [[ $outcome == secret-field ]]; then
        jq -c --arg value "$planted_value" '.welcome.connection_token = $value' \
            "$case_dir/admission.json" >"$case_dir/bad-admission.json" &&
            mv -- "$case_dir/bad-admission.json" "$case_dir/admission.json" || return 1
    fi

    jq -nc --arg commit "$commit" '
        def trusted: {join:{status:0},relay:[
            {action:"forwarded",direction:"up",frame:"open",link_revision:3,connection_id:1,stream_id:"s"},
            {action:"forwarded",direction:"down",frame:"welcome",link_revision:3,connection_id:1,stream_id:"s"}
        ]};
        {candidate_commit:$commit, initial:trusted, restored:trusted,
         rotated:{join:{status:1,refusal:"certificate_key_mismatch"},relay:[],forwarded_requests:0}}
    ' >"$case_dir/certificate.json" || return 1

    # These are test-writer stubs for the candidate's live certificate calls.
    cat >"$case_dir/certificate.sh" <<'SH' || return 1
certificate_live_on_fixture() {
    [[ $# == 0 ]] || { offline_only; return; }
    : >"$case_dir/certificate-entered"
    cat -- "$case_dir/certificate.json"
}
off_loopback_certificate_pin() {
    [[ $# == 0 && -f $case_dir/certificate-entered &&
        $certificate_observation == "$(<"$case_dir/certificate.json")" ]] || { offline_only; return; }
}
SH
    prepare_driver_records "$commit" cutover
}

receipt_matches() {
    local dir=$LGTM_S5_RECEIPT_DIR/$1
    [[ -d $dir && ! -L $dir && -f $dir/cutover.json && ! -L $dir/cutover.json ]] &&
        [[ $(find "$LGTM_S5_RECEIPT_DIR" ! -type d -print) == "$dir/cutover.json" ]] &&
        jq -es --slurpfile expected "$case_dir/expected-receipt.json" \
            '. == $expected' "$dir/cutover.json" >/dev/null 2>&1
}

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
    local file=$1 invocation=$2 variant=${3:-version}
    local case_dir=$WORK/client-${1%.sh}-$2-$variant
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

    unset LGTM_SMOKE_GIT_DIR
    if [[ $variant != default ]]; then
        export LGTM_SMOKE_GIT_DIR=$case_dir/git-only
        mkdir -- "$LGTM_SMOKE_GIT_DIR" || return 1
        if [[ $variant == version || $variant == writable-target ]]; then
            ln -s -- "$case_dir/inherited/bin/git" "$LGTM_SMOKE_GIT_DIR/git" || return 1
        else
            cp -- "$case_dir/inherited/bin/git" "$LGTM_SMOKE_GIT_DIR/git" || return 1
        fi
        if [[ $variant == extra-entry ]]; then
            : >"$LGTM_SMOKE_GIT_DIR/.unexpected"
        fi
    fi

    local executable
    export PATH="$case_dir/inherited/bin"
    # The smoke functions also need their ordinary shell utilities outside the client.
    for executable in bash chmod cp dirname env id jq ln mkdir mktemp readlink realpath rm stat timeout; do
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

    # This test-writer stub supplies mount facts. Keep path resolution, the
    # directory inventory, and all other trust checks in the launch code.
    fixture_git_path_read_only() {
        [[ $# == 1 ]] || { offline_only; return; }
        case $variant in
            default|writable-directory) [[ $1 != "$case_dir" && $1 != "$case_dir/"* ]] ;;
            writable-target) [[ $1 != "$case_dir/inherited" && $1 != "$case_dir/inherited/"* ]] ;;
            *) return 0 ;;
        esac
    }
    source() {
        builtin source "$@" || return
        if [[ ${1##*/} == checks-s5.sh ]]; then
            s5_git_path_read_only() { fixture_git_path_read_only "$@"; }
        fi
    }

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

    if [[ $variant != version ]]; then
        local jar=$case_dir/session.cookies
        rpc() { : >"$case_dir/enrollment-requested"; offline_only; }
        open_watch() { offline_only; }
        if [[ $file == checks.sh ]]; then
            (watch_join synthetic) >"$case_dir/log" 2>&1 || launch_status=$?
        else
            (enroll_machine synthetic) >"$case_dir/log" 2>&1 || launch_status=$?
        fi
        ((launch_status != 0)) &&
            [[ ! -e $case_dir/enrollment-requested && ! -e $case_dir/client-entered &&
                ! -e $case_dir/external &&
                $(<"$case_dir/log") == 'The smoke check requires a trusted Git-only directory.' ]]
        return
    fi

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

assert_cleanup_repair() {
    ASSERTIONS+=(dirty-driver selection-failed)
    check dirty-driver 'A failed driver that dirties the checkout releases the owned listener, volume and fixture.' \
        run_launcher_case dirty-driver || :
    check selection-failed 'A failed selection releases the allocated fixture before any start or request.' \
        run_launcher_case selection-failed || :
}

assert_git_prerequisite() {
    local script variant assertion
    original_path=$PATH
    for script in checks.sh checks-s4.sh; do
        for variant in default writable-directory writable-target extra-entry; do
            assertion=${script%.sh}-git-$variant
            ASSERTIONS+=("$assertion")
            check "$assertion" 'The Git prerequisite refuses this path before enrolling or launching a client.' \
                run_client_launch "$script" join "$variant" || :
        done
    done
}

assert_cutover_receipts() {
    ASSERTIONS+=(receipt-retained receipt-secret-field)
    check receipt-retained 'Cutover evidence is bound to the candidate and survives fixture cleanup.' \
        run_launcher_case receipt-retained || :
    check receipt-secret-field 'A cutover record with a secret-bearing field is refused without a receipt.' \
        run_launcher_case receipt-secret-field || :
}

assert_driver_results() {
    ASSERTIONS+=(driver-passed driver-missing driver-skipped driver-failed)
    check driver-passed 'The real driver records completion for an executed and passing named run.' \
        run_launcher_case driver-passed || :
    check driver-missing 'The real driver refuses a named run without a terminal result.' \
        run_launcher_case driver-missing || :
    check driver-skipped 'The real driver refuses a skipped named run.' \
        run_launcher_case driver-skipped || :
    check driver-failed 'The real driver refuses a failed named run.' \
        run_launcher_case driver-failed || :
}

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
        assert_cleanup_repair
        assert_cutover_receipts
        assert_driver_results
        ;;
    1)
        case "$1" in
            --repair-cleanup) assert_cleanup_repair ;;
            --git-prerequisite) assert_git_prerequisite ;;
            --receipts) assert_cutover_receipts ;;
            --driver) assert_driver_results ;;
            --client-environment)
                original_path=$PATH
                for script in checks.sh checks-s4.sh; do
                    for invocation in join run; do
                        assertion=${script%.sh}-$invocation-discovery
                        ASSERTIONS+=("$assertion")
                        check "$assertion" 'The isolated client runs the allowed version probe without the inherited discovery marker.' \
                            run_client_launch "$script" "$invocation" || :
                    done
                done
                assert_git_prerequisite
                ;;
            *) exit 2 ;;
        esac
        ;;
    *) exit 2 ;;
esac
finish
