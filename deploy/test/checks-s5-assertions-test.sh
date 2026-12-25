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

# Every Go stand-in answers the launcher's version probe from the case's go-version file.
go_version_probe='if [[ $# == 2 && $1 == env && $2 == GOVERSION && ${GOTOOLCHAIN:-} == local && $PWD == / ]]; then
    exec cat -- "$case_dir/go-version"
fi'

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
    # The launcher compares the installed Go with the candidate's go.mod before it starts a stack.
    case $variant in
        go-old) printf '%s\n' go1.25.9 ;;
        *) printf '%s\n' go1.26.0 ;;
    esac >"$case_dir/go-version" || return 1
    printf '%s\n' '#!/bin/bash' "$go_version_probe" 'offline_only' >"$case_dir/bin/go" || return 1

    local launcher=$test_dir/checks-s5.sh
    if [[ $variant == receipt-above ]]; then
        # A copy of the launcher reads a shared shape with one more ordering pair.
        launcher=$case_dir/tree/deploy/test/checks-s5.sh
        mkdir -p -- "$case_dir/tree/deploy/test" "$case_dir/tree/src/server/integration/link/testdata" &&
            cp -- "$test_dir/checks-s5.sh" "$launcher" &&
            jq '.above.retained_cutoff = ["welcome.last_event_number"]' "$cutover_shape" \
                >"$case_dir/tree/src/server/integration/link/testdata/s5-cutover-receipt.json" || return 1
    fi

    source "$test_dir/sprint4-fixture.sh" || return 1
    source "$launcher" || return 1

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
        s4_https_port=43181
        s4_display=43190-43191
        s4_commit=$candidate
        s4_daemon_id=simulated-daemon
        mkdir -p -- "$s4_state" "$s4_candidate" || return 1
        s4_paths=$(s4_path_identity "$s4_dir" "$s4_state") || return 1
        printf '%s\n' "$candidate" >"$s4_candidate/HEAD"
        printf '%s\n' 'module example.com/candidate' '' 'go 1.26.0' >"$s4_candidate/go.mod"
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
        # This rerun fails before the driver and before the end-of-run revoke is armed.
        [[ $resource != stale-selection ]] || return 1
        s4_tree=$s4_candidate
        s4_tag=$s4_project-candidate
        export COMPOSE_PROJECT_NAME=$s4_project COMPOSE_PATH_SEPARATOR=:
        export LGTM_STACK_STATE_DIR=$s4_state LGTM_IMAGE_TAG=$s4_tag LGTM_WEB_PORT=$s4_port
        export LGTM_WEB_HTTPS_PORT=$s4_https_port LGTM_DISPLAY_PORTS=$s4_display
        case $variant:$resource in
            foreign-resource:volume) printf '%s\n' 'foreign-volume' >"$case_dir/volume" ;;
            foreign-resource:project) export COMPOSE_PROJECT_NAME=lgtm-other-fixture ;;
            foreign-resource:state)
                export LGTM_STACK_STATE_DIR=$case_dir/other-state
                mkdir -- "$LGTM_STACK_STATE_DIR" || return 1
                ;;
            foreign-resource:image) export LGTM_IMAGE_TAG=lgtm-other-fixture-candidate ;;
            foreign-resource:port) export LGTM_WEB_PORT=43180 ;;
            foreign-resource:https-port) export LGTM_WEB_HTTPS_PORT=43182 ;;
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
            if [[ $variant == receipt-* ]] && staged_matches "$candidate"; then
                printf '%s\n' staged-before-cleanup >>"$case_dir/events"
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
            "volume rm ${s4_project}_pgdata")
                # The teardown of this case fails after the driver wrote its receipt.
                [[ $resource != teardown-failed* ]] || return 1
                rm -- "$case_dir/volume"
                ;;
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
                    record-missing) rm -- "$s4_dir/objects"; return 1 ;;
                    record-linked)
                        # A record with the same rows, reached through a link, is not the launcher's own file.
                        cp -- "$s4_dir/objects" "$case_dir/substitute-objects" &&
                            cp -- "$s4_dir/objects" "$case_dir/substitute-objects.expected" &&
                            ln -sf -- "$case_dir/substitute-objects" "$s4_dir/objects" &&
                            printf '%s\n' "$candidate" >"$2" || return 1
                        printf '%s\n' 'driver-exited-zero' >>"$case_dir/events"
                        return 0
                        ;;
                    driver-*|receipt-*)
                        local driver_status=0
                        s5_driver "$@" || driver_status=$?
                        if [[ -f $2 ]]; then
                            cp -- "$2" "$case_dir/completion" || return 1
                        fi
                        if [[ $variant == receipt-revoked && $driver_status == 0 ]]; then
                            fail_after_receipt "$2" || return 1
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
        go-old)
            # Issue 1805: an installed Go older than the candidate's go.mod is named before any start.
            ((status != 0)) &&
                grep -Fxq 'The installed Go 1.25.9 is older than Go 1.26.0, which the candidate go.mod names.' \
                    "$case_dir/log" &&
                ! grep -Eq '^(start|discover|driver|restart)$' "$case_dir/events" &&
                [[ ! -s $case_dir/requests && ! -e $case_dir/volume ]]
            ;;
        receipt-step)
            # Issue 1805: a refused certificate collection names its step and no value of the run.
            ((status != 0)) && [[ -f $case_dir/certificate-entered && ! -e $case_dir/go-entered ]] &&
                grep -Fxq 'The certificate proof stopped at the step relay.' "$case_dir/log" &&
                grep -Fxq 'The private Sprint 5 certificate proof did not pass.' "$case_dir/log" &&
                ! grep -Fq -- "$planted_value" "$case_dir/log" &&
                [[ -z $(find "$LGTM_S5_RECEIPT_DIR" ! -type d -print -quit) ]]
            ;;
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
        record-*)
            # Cleanup is refused, so nothing is removed, and the failure is reported.
            ((status != 0)) &&
                grep -Fxq 'The private Sprint 5 stack could not be cleaned up.' "$case_dir/log" &&
                grep -Fxq driver "$case_dir/events" && ! grep -Fxq cleanup "$case_dir/events" &&
                [[ $(<"$case_dir/volume") == owned-volume &&
                    $(<"$case_dir/unrelated-volume") == unrelated-volume &&
                    $(<"$case_dir/unrelated-listener") == unrelated-listener ]] || return 1
            if [[ $variant == record-linked ]]; then
                [[ -f $case_dir/substitute-objects && ! -L $case_dir/substitute-objects &&
                    -L $case_dir/fixture/objects ]] &&
                    cmp -s -- "$case_dir/substitute-objects" "$case_dir/substitute-objects.expected"
            fi
            ;;
        receipt-modes|receipt-durable|receipt-shape)
            check_receipt_variant
            ;;
        receipt-revoked)
            check_revoked_receipt
            ;;
        receipt-*)
            [[ -f $case_dir/go-entered && -f $case_dir/certificate-entered && ! -e $case_dir/fixture ]] &&
                ! grep -Fq -- "$planted_value" "$case_dir/log" || return 1
            if [[ $variant == receipt-retained ]]; then
                ((status == 0)) && staged_before_teardown && receipt_matches "$candidate"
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
        subtests=("$name/HTTPS" "$name/Lead" "$name/AdapterDigest")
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
            # The HTTPS case of the deployed test is required like the other two.
            if [[ $test == "$name/HTTPS" && $terminal == https-missing ]]; then
                continue
            fi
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
        printf '{"Action":"%s","Package":"./src/server/integration/link"}\n' "$action"
    } >"$case_dir/go-events" || return 1

    # This stand-in emits records only for the intended test in the selected checkout.
    {
        printf '%s\n' '#!/bin/bash' "$go_version_probe"
        cat <<'SH'
set -u
name=$(<"$case_dir/expected-test")
if [[ $# != 9 || $1 != test || $2 != -mod=readonly || $3 != -count=1 ||
    $4 != -timeout || $5 != 20m || $6 != -json || $7 != -run || $8 != "^$name\$" ||
    $9 != ./src/server/integration/link || $PWD != "$case_dir/fixture/candidate" ||
    ${LGTM_S5_CANDIDATE_COMMIT:-} != "$(<"$case_dir/expected-commit")" ||
    ${LGTM_S5_HTTPS_ORIGIN:-} != https://127.0.0.1:43181 ||
    ${LGTM_S5_HTTPS_ROOT:-} != "$case_dir/fixture/state/web-root.crt" ]]; then
    offline_only
    exit $?
fi
: >"$case_dir/go-entered"
# Exit successfully after delivering the records so the parser must validate them.
exec cat -- "$case_dir/go-events"
SH
    } >"$case_dir/bin/go"
}

prepare_cutover_records() {
    local commit=$1 outcome=$2
    export LGTM_S5_RECEIPT_DIR=$case_dir/receipts
    mkdir -- "$LGTM_S5_RECEIPT_DIR" || return 1
    planted_value=synthetic-receipt-value
    jq -nc --arg commit "$commit" '{
        candidate_commit:$commit, link_revision:9,
        refusal:{code:"failed_precondition",reason:"link_revision_mismatch",
                 message:"The server speaks revision 9 of the link."},
        welcome:{link_revision:9,last_event_number:41},
        retained_cutoff:47, fresh_report_number:53
    }' >"$case_dir/admission.json" &&
        jq -c '. + {certificate:{
            initial:{welcome_revision:9},
            rotated:{refusal:"certificate_key_mismatch",forwarded_requests:0},
            restored:{welcome_revision:9}
        }}' "$case_dir/admission.json" >"$case_dir/expected-receipt.json" || return 1
    if [[ $outcome == secret-field ]]; then
        jq -c --arg value "$planted_value" '.welcome.connection_token = $value' \
            "$case_dir/admission.json" >"$case_dir/bad-admission.json" &&
            mv -- "$case_dir/bad-admission.json" "$case_dir/admission.json" || return 1
    fi
    # Each refused record changes one validity condition of the accepted control.
    local admission_change='' certificate_change=''
    case $outcome in
        refused-commit) admission_change='.candidate_commit = "2222222222222222222222222222222222222222"' ;;
        refused-revision) admission_change='.link_revision = 3 | .welcome.link_revision = 3' ;;
        refused-refusal) admission_change='.refusal.message = "The server speaks revision 3 of the link."' ;;
        refused-welcome-revision) admission_change='.welcome.link_revision = 3' ;;
        refused-report-below-mark) admission_change='.welcome.last_event_number = 60' ;;
        refused-report-at-cutoff) admission_change='.retained_cutoff = .fresh_report_number' ;;
        refused-rotated-refusal) certificate_change='.rotated.join.refusal = "certificate_revoked"' ;;
        refused-rotated-joined) certificate_change='.rotated.join.status = 0' ;;
        refused-forwarded-count) certificate_change='.rotated.forwarded_requests = 1' ;;
        refused-forwarded-relay) certificate_change='.rotated.relay = [.initial.relay[0]]' ;;
        # The copied shape of this case also orders the retained cutoff above the Welcome mark.
        above) admission_change='.welcome.last_event_number = 50' ;;
    esac
    if [[ -n $admission_change ]]; then
        jq -c "$admission_change" "$case_dir/admission.json" >"$case_dir/bad-admission.json" &&
            mv -- "$case_dir/bad-admission.json" "$case_dir/admission.json" || return 1
    fi

    jq -nc --arg commit "$commit" '
        def trusted: {join:{status:0},relay:[
            {action:"forwarded",direction:"up",frame:"open",link_revision:9,connection_id:1,stream_id:"s"},
            {action:"forwarded",direction:"down",frame:"welcome",link_revision:9,connection_id:1,stream_id:"s"}
        ]};
        {candidate_commit:$commit, initial:trusted, restored:trusted,
         rotated:{join:{status:1,refusal:"certificate_key_mismatch"},relay:[],forwarded_requests:0}}
    ' >"$case_dir/certificate.json" || return 1
    if [[ -n $certificate_change ]]; then
        jq -c "$certificate_change" "$case_dir/certificate.json" >"$case_dir/bad-certificate.json" &&
            mv -- "$case_dir/bad-certificate.json" "$case_dir/certificate.json" || return 1
    fi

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
    if [[ $outcome == step ]]; then
        # The collection stops at its relay step, and its error output also holds a value.
        cat >>"$case_dir/certificate.sh" <<'SH' || return 1
certificate_live_on_fixture() {
    : >"$case_dir/certificate-entered"
    printf '%s\n' 'docker: token synthetic-receipt-value' 'The certificate proof stopped at the step relay.' >&2
    return 1
}
SH
    fi
    prepare_receipt_variant "$commit" "$outcome" || return 1
    prepare_driver_records "$commit" cutover && finish_receipt_variant "$outcome"
}

receipt_matches() {
    receipt_named "$1" cutover.json
}

# Issue 1799: the driver keeps its record under a staging name until the teardown passed.
staged_matches() {
    receipt_named "$1" cutover.json.staged
}

receipt_named() {
    local dir=$LGTM_S5_RECEIPT_DIR/$1 name=$2
    [[ -d $dir && ! -L $dir && -f $dir/$name && ! -L $dir/$name ]] &&
        [[ $(find "$LGTM_S5_RECEIPT_DIR" ! -type d -print) == "$dir/$name" ]] &&
        jq -es --slurpfile expected "$case_dir/expected-receipt.json" \
            '. == $expected' "$dir/$name" >/dev/null 2>&1
}

# When the teardown began, the record was staged and no receipt read as a pass.
staged_before_teardown() {
    grep -Fxq staged-before-cleanup "$case_dir/events" && ! grep -Fxq receipt-before-cleanup "$case_dir/events"
}

verify_owned_lifecycle() {
    run_launcher_case valid-owner &&
        run_launcher_case valid-owner before-discovery &&
        run_launcher_case valid-owner before-restart &&
        run_launcher_case valid-owner before-cleanup
}

reject_foreign_resources() {
    local resource
    for resource in volume project state image port https-port; do
        run_launcher_case foreign-resource "$resource" || return 1
    done
}

reject_wrong_candidate() {
    run_launcher_case wrong-candidate head && run_launcher_case wrong-candidate selection
}

run_runner_launch() (
    local file=$1 invocation=$2 variant=${3:-version}
    local case_dir=$WORK/runner-${1%.sh}-$2-$variant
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
    # The smoke functions also need their ordinary shell utilities outside the runner.
    for executable in bash chmod cp dirname env id jq ln mkdir mktemp readlink realpath rm stat timeout; do
        PATH=$original_path ln -s -- "$(PATH=$original_path type -P "$executable")" "$PATH/$executable" ||
            return 1
    done

    export HOME=$case_dir/inherited XDG_CONFIG_HOME=$case_dir/inherited/config
    export CLAUDE_CONFIG_DIR=$case_dir/inherited/config CODEX_HOME=$case_dir/inherited/config

    source "$test_dir/$file" || return 1
    scratch=$case_dir
    state_home=$case_dir/state
    runner_bin=$case_dir/runner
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

    # The substitute runner observes what the actual launch functions pass to
    # it. Its only allowed version probe is the local Git stand-in.
    printf '#!%s\ncase_dir=%q\ninvocation=%q\n' "$bash_path" "$case_dir" "$invocation" >"$runner_bin"
    local runner_script='
[[ $1 == "$invocation" && ${LGTM_RUNNER_STATE_DIR:-} == "$case_dir/"*/lgtm-runner ]] || exit 1
: >"$case_dir/runner-entered"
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
    printf '%s\n' "$runner_script" >>"$runner_bin"
    chmod 0700 "$runner_bin" || return 1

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
            [[ ! -e $case_dir/enrollment-requested && ! -e $case_dir/runner-entered &&
                ! -e $case_dir/external &&
                $(<"$case_dir/log") == 'The smoke check requires a trusted Git-only directory.' ]]
        return
    fi

    if [[ $invocation == run ]]; then
        start_runner synthetic || return 1
        wait "$runner_pid" || launch_status=$?
    elif [[ $file == checks.sh ]]; then
        runner_join "$state_home" || launch_status=$?
    else
        rpc() {
            http_code=200
            body='{"tokenId":"fixture-token-id","token":"synthetic-join-value"}'
        }
        open_watch() { return 0; }
        wait_runner() { record='{"id":"fixture-machine"}'; }
        (enroll_machine synthetic) || launch_status=$?
    fi

    ((launch_status == 0)) && [[ -e $case_dir/runner-entered && -e $case_dir/version-probed &&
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
            check "$assertion" 'The Git prerequisite refuses this path before enrolling or launching a runner.' \
                run_runner_launch "$script" join "$variant" || :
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
    ASSERTIONS+=(driver-passed driver-missing driver-https-missing driver-skipped driver-failed)
    check driver-passed 'The real driver records completion for an executed and passing named run.' \
        run_launcher_case driver-passed || :
    check driver-missing 'The real driver refuses a named run without a terminal result.' \
        run_launcher_case driver-missing || :
    check driver-https-missing 'The real driver refuses a named run without its HTTPS case.' \
        run_launcher_case driver-https-missing || :
    check driver-skipped 'The real driver refuses a skipped named run.' \
        run_launcher_case driver-skipped || :
    check driver-failed 'The real driver refuses a failed named run.' \
        run_launcher_case driver-failed || :
}

# A refused record differs from the accepted control in one condition. The
# driver fails, and neither a receipt nor a completion result is left.
run_refused_receipt() {
    local log=$WORK/receipt-refused-$1-volume/log
    run_launcher_case "receipt-refused-$1" &&
        grep -Fxq 'The private Sprint 5 driver did not finish.' "$log" &&
        ! grep -Fq 'Executed and passed' "$log"
}

assert_receipt_conditions() {
    local condition
    ASSERTIONS+=(receipt-conditions)
    check receipt-conditions 'The accepted control record leaves a receipt bound to the candidate.' \
        run_launcher_case receipt-retained control || :
    for condition in commit revision refusal welcome-revision report-below-mark report-at-cutoff \
        rotated-refusal rotated-joined forwarded-count forwarded-relay; do
        check receipt-conditions "A cutover record with a wrong $condition leaves no receipt and fails the driver." \
            run_refused_receipt "$condition" || :
    done
}

assert_cleanup_record() {
    ASSERTIONS+=(cleanup-record)
    check cleanup-record 'A missing objects record refuses cleanup and reports the failure.' \
        run_launcher_case record-missing || :
    check cleanup-record 'A linked objects record refuses cleanup, reports the failure and leaves other resources alone.' \
        run_launcher_case record-linked || :
}

# These test-writer stand-ins answer the mount query and the owner and mode
# query. The walk, the link handling and the access checks stay in the launcher.
fixture_git_mount() {
    [[ $# == 1 ]] || return 1
    if [[ $1 == "$tree" || $1 == "$tree/"* ]]; then
        grep -Fxq -- "$1" "$case_dir/read-only-mounts"
    else
        ! grep -Fxq -- "$1" "$case_dir/writable-mounts"
    fi
}

fixture_git_stat() {
    local entry
    if [[ $# == 4 && $1 == -c && $2 == '%u %a' && $3 == -- ]]; then
        if entry=$(awk -F '\t' -v path="$4" '$1 == path {print $2; found = 1} END {exit !found}' \
            "$case_dir/owners"); then
            printf '%s\n' "$entry"
            return 0
        fi
        if [[ $4 == "$tree" || $4 == "$tree/"* ]]; then
            printf '%s\n' '0 755'
            return 0
        fi
    fi
    command stat "$@"
}

# The walk runs in a child shell under a failure deadline, so a walk that
# never ends shows as status 124 instead of a refusal.
git_trust_walk() {
    local -a prefix=(timeout 20)
    if [[ $1 == superuser ]]; then
        prefix+=(unshare -r)
    fi
    "${prefix[@]}" bash -c '
        source "$1" || exit 2
        s5_git_path_read_only() { fixture_git_mount "$@"; }
        stat() { fixture_git_stat "$@"; }
        s5_trusted_git_executable "$2"
    ' bash "$test_dir/checks-s5.sh" "$2"
}

git_owner() { printf '%s\t%s\n' "$1" "$2" >>"$case_dir/owners"; }

run_git_trust_case() (
    local variant=$1 expected=$2
    local case_dir=$WORK/git-trust-$variant
    local tree=$case_dir/tree path user=ordinary status=0 link next
    mkdir -p -- "$tree/bin" || return 1
    trap 'find "$case_dir" ! -type l -exec chmod u+w {} + 2>/dev/null' EXIT
    : >"$case_dir/owners" && : >"$case_dir/read-only-mounts" && : >"$case_dir/writable-mounts" &&
        printf '%s\n' '#!/bin/sh' 'exit 0' >"$tree/bin/git" && chmod 0755 -- "$tree/bin/git" || return 1
    path=$tree/bin/git

    case $variant in
        root-owned) ;;
        root-group-write) git_owner "$tree/bin" '0 775' ;;
        root-other-write) git_owner "$tree/bin" '0 757' ;;
        root-not-owner) git_owner "$tree/bin" '4242 755' ;;
        root-writable) ;;
        absolute-link|absolute-link-untrusted)
            ln -s -- "$tree/bin" "$tree/link" || return 1
            path=$tree/link/git
            [[ $variant == absolute-link ]] || git_owner "$tree/bin" '0 777'
            ;;
        relative-link|relative-link-untrusted)
            # A distinct name keeps a target resolved from the root from finding a host folder.
            mkdir -- "$tree/s5-relative" && cp -- "$tree/bin/git" "$tree/s5-relative/git" &&
                ln -s -- s5-relative "$tree/link" || return 1
            path=$tree/link/git
            [[ $variant == relative-link ]] || git_owner "$tree/s5-relative" '0 777'
            ;;
        link-chain)
            ln -s -- chain-b "$tree/chain-a" && ln -s -- bin "$tree/chain-b" || return 1
            path=$tree/chain-a/git
            ;;
        link-loop)
            ln -s -- loop-b "$tree/loop-a" && ln -s -- loop-a "$tree/loop-b" || return 1
            path=$tree/loop-a/git
            ;;
        dotdot)
            mkdir -- "$tree/side" || return 1
            path=$tree/side/../bin/git
            ;;
        dotdot-after-link)
            # The parent of a link target is the physical one, not the lexical one.
            mkdir -p -- "$tree/deep/inner" "$tree/deep/bin" &&
                cp -- "$tree/bin/git" "$tree/deep/bin/git" &&
                ln -s -- "$tree/deep/inner" "$tree/jump" || return 1
            git_owner "$tree/deep/bin" '0 777'
            path=$tree/jump/../bin/git
            ;;
        links-40|links-41)
            local count=${variant#links-} index
            for ((index = 1; index < count; index++)); do
                ln -s -- "l$((index + 1))" "$tree/l$index" || return 1
            done
            ln -s -- bin "$tree/l$count" || return 1
            path=$tree/l1/git
            ;;
        executable) ;;
        directory)
            rm -- "$tree/bin/git" && mkdir -- "$tree/bin/git" || return 1
            ;;
        not-executable) chmod 0644 -- "$tree/bin/git" || return 1 ;;
        superuser-read-only|superuser)
            user=superuser
            for next in "$tree" "$tree/bin" "$tree/bin/git"; do
                printf '%s\n' "$next" >>"$case_dir/read-only-mounts"
            done
            if [[ $variant == superuser ]]; then
                printf '%s\n' / >>"$case_dir/writable-mounts"
                git_owner / '0 755'
            fi
            ;;
        *) return 1 ;;
    esac

    find "$tree" ! -type l -exec chmod a-w {} + || return 1
    if [[ $variant == root-writable ]]; then
        chmod u+w -- "$tree/bin" || return 1
    fi
    export case_dir tree test_dir
    export -f fixture_git_mount fixture_git_stat
    git_trust_walk "$user" "$path" >/dev/null 2>&1 || status=$?
    [[ $status == "$expected" ]]
)

assert_git_trust() {
    local assertion variant expected description
    while IFS='|' read -r assertion variant expected description; do
        [[ ${NCHECKS[$assertion]:-0} -gt 0 ]] || ASSERTIONS+=("$assertion")
        check "$assertion" "$description" run_git_trust_case "$variant" "$expected" || :
    done <<'CASES'
git-trust-root-owned|root-owned|0|A root-owned path closed to others is trusted without a read-only mount.
git-trust-root-owned|root-group-write|1|A root-owned folder writable by its group is refused.
git-trust-root-owned|root-other-write|1|A root-owned folder writable by others is refused.
git-trust-root-owned|root-not-owner|1|A folder owned by another user is refused.
git-trust-root-owned|root-writable|1|A root-owned folder that the launcher can write is refused.
git-trust-absolute-link|absolute-link|0|An absolute link to a trusted folder is followed and trusted.
git-trust-absolute-link|absolute-link-untrusted|1|An absolute link to a writable folder is refused.
git-trust-relative-link|relative-link|0|A relative link is resolved from its own folder and trusted.
git-trust-relative-link|relative-link-untrusted|1|A relative link to a writable folder is refused.
git-trust-link-loop|link-chain|0|A chain of two links to a trusted folder is trusted.
git-trust-link-loop|link-loop|1|A link loop is refused within the deadline.
git-trust-dotdot|dotdot|0|A path with a parent step inside trusted folders is trusted.
git-trust-dotdot|dotdot-after-link|1|A parent step after a link uses the physical parent and refuses its writable folder.
git-trust-link-limit|links-40|0|A path through 40 links is trusted.
git-trust-link-limit|links-41|1|A path through 41 links is refused.
git-trust-final-executable|executable|0|A regular executable file at the end of the path is trusted.
git-trust-final-executable|directory|1|A folder at the end of the path is refused.
git-trust-final-executable|not-executable|1|A file without the execute permission at the end of the path is refused.
git-trust-superuser|superuser-read-only|0|The superuser trusts a path whose every entry is on a read-only mount.
git-trust-superuser|superuser|1|The superuser refuses a root-owned entry that is not on a read-only mount.
CASES
}

# The test writer added the cases below for issues 1759, 1760 and 1761 and for
# the certificate predicate, which now expects revision 9. They share the record shape with the
# paired test in src/server/integration/link.
cutover_shape=$test_dir/../../src/server/integration/link/testdata/s5-cutover-receipt.json

# A receipt variant changes the folders, the interpreter or the record of the
# accepted control. It runs inside run_launcher_case, so it sees its locals.
prepare_receipt_variant() {
    local commit=$1 outcome=$2 field
    case $resource in
        rerun|stale-selection)
            # The receipt of an earlier passing run of the same commit is in place.
            cp -a -- "$S5_EARLIER_RECEIPTS"/. "$LGTM_S5_RECEIPT_DIR"/ &&
                [[ -f $LGTM_S5_RECEIPT_DIR/$commit/cutover.json ]] || return 1
            ;;
        fresh) export LGTM_S5_RECEIPT_DIR=$LGTM_S5_RECEIPT_DIR/base ;;
        open-mask)
            # Issue 1801: two missing folders above the commit folder, and an interpreter
            # that runs under an open mask.
            export LGTM_S5_RECEIPT_DIR=$LGTM_S5_RECEIPT_DIR/above/base
            printf '%s\n' '#!/bin/bash' 'umask 000' "exec $(printf '%q' "$(type -P python3)") \"\$@\"" \
                >"$case_dir/bin/python3" && chmod 0700 "$case_dir/bin/python3" || return 1
            ;;
        open-base) chmod 0755 -- "$LGTM_S5_RECEIPT_DIR" || return 1 ;;
        open-commit) mkdir -m 0750 -- "$LGTM_S5_RECEIPT_DIR/$commit" || return 1 ;;
        durable) install_durability_probe || return 1 ;;
    esac
    case $outcome in
        missing-field)
            jq -c 'del(.retained_cutoff)' "$case_dir/admission.json" >"$case_dir/bad-admission.json" &&
                mv -- "$case_dir/bad-admission.json" "$case_dir/admission.json" || return 1
            ;;
        shape|shape-missing-*)
            field=${outcome#shape-missing-}
            [[ $outcome != shape ]] || field=''
            jq -c --arg commit "$commit" --arg field "$field" '
                .example | .candidate_commit = $commit
                | if $field == "" then . else delpaths([$field | split(".")]) end
            ' "$cutover_shape" >"$case_dir/admission.json" &&
                jq -c '. + {certificate:{
                    initial:{welcome_revision:9},
                    rotated:{refusal:"certificate_key_mismatch",forwarded_requests:0},
                    restored:{welcome_revision:9}
                }}' "$case_dir/admission.json" >"$case_dir/expected-receipt.json" || return 1
            ;;
    esac
}

finish_receipt_variant() {
    local outcome=$1 test prefix
    case $outcome in
        test-failed)
            # The named test runs and fails after it printed a valid record.
            jq -c 'if .Action == "pass" and (.Test == "TestSprintFiveCutoverAdmission" or has("Package"))
                then .Action = "fail" else . end' "$case_dir/go-events" >"$case_dir/go-events.failed" &&
                mv -- "$case_dir/go-events.failed" "$case_dir/go-events"
            ;;
        shape|shape-missing-*)
            # The test name and the output prefix come from the shared shape.
            test=$(jq -er '.test' "$cutover_shape") &&
                prefix=$(jq -er '.output_prefix' "$cutover_shape") &&
                printf '%s\n' "$test" >"$case_dir/expected-test" &&
                jq -c --arg test "$test" --arg prefix "$prefix" --rawfile receipt "$case_dir/admission.json" '
                    if has("Test") then .Test = $test + (.Test | ltrimstr("TestSprintFiveCutoverAdmission")) else . end
                    | if .Action == "output" and (.Output | startswith("S5_CUTOVER_RECEIPT "))
                        then .Output = $prefix + $receipt else . end
                ' "$case_dir/go-events" >"$case_dir/go-events.shape" &&
                mv -- "$case_dir/go-events.shape" "$case_dir/go-events"
            ;;
    esac
}

# The probe wraps the real interpreter for one case. It records whether the
# file renamed to cutover.json was flushed to disk with its final size.
install_durability_probe() {
    local real
    real=$(type -P python3) && [[ $real != "$case_dir/bin/"* ]] || return 1
    cat >"$case_dir/durability-probe.py" <<'PY' || return 1
import os
import runpy
import stat
import sys

synced = set()
log = os.environ["S5_DURABILITY_LOG"]


def identity(info):
    return info.st_dev, info.st_ino, info.st_size


moved = []


def note(line):
    with open(log, "a") as record:
        record.write(line + "\n")


def wrap_sync(real):
    def sync(fd):
        real(fd)
        info = os.fstat(fd)
        synced.add(identity(info))
        # Issue 1801: the folder is flushed after the rename to cutover.json.
        if moved and stat.S_ISDIR(info.st_mode):
            moved.clear()
            note("folder-synced")
    return sync


def wrap_move(real):
    def move(source, destination, *args, **kwargs):
        final = os.path.basename(os.fspath(destination)) == "cutover.json"
        if final:
            note("synced" if identity(os.stat(source)) in synced else "unsynced")
        result = real(source, destination, *args, **kwargs)
        if final:
            moved.append(destination)
        return result
    return move


os.fsync, os.fdatasync = wrap_sync(os.fsync), wrap_sync(os.fdatasync)
os.replace, os.rename = wrap_move(os.replace), wrap_move(os.rename)

arguments = sys.argv[1:]
while arguments and arguments[0].startswith("-") and arguments[0] not in ("-", "-c", "-m"):
    arguments.pop(0)
if not arguments or arguments[0] == "-":
    sys.argv = ["-"] + arguments[1:]
    exec(compile(sys.stdin.read(), "<stdin>", "exec"), {"__name__": "__main__"})
elif arguments[0] == "-c":
    sys.argv = ["-c"] + arguments[2:]
    exec(compile(arguments[1], "<string>", "exec"), {"__name__": "__main__"})
elif arguments[0] == "-m":
    sys.argv = arguments[1:]
    runpy.run_module(arguments[1], run_name="__main__", alter_sys=True)
else:
    sys.argv = arguments
    runpy.run_path(arguments[0], run_name="__main__")
PY
    printf '%s\n' '#!/bin/bash' \
        "exec $(printf '%q' "$real") $(printf '%q' "$case_dir/durability-probe.py") \"\$@\"" \
        >"$case_dir/bin/python3" && chmod 0700 "$case_dir/bin/python3" || return 1
    export S5_DURABILITY_LOG=$case_dir/durability
}

private_to_owner() {
    python3 - "$1" "$2" <<'PY'
import os
import stat
import sys

info = os.lstat(sys.argv[1])
kind = stat.S_ISDIR if sys.argv[2] == "dir" else stat.S_ISREG
sys.exit(not (kind(info.st_mode) and info.st_uid == os.geteuid() and not info.st_mode & 0o077))
PY
}

# This runs at the end of run_launcher_case for the variants above.
check_receipt_variant() {
    local base=$LGTM_S5_RECEIPT_DIR
    local file=$base/$candidate/cutover.json
    [[ -f $case_dir/go-entered && -f $case_dir/certificate-entered && ! -e $case_dir/fixture ]] || return 1
    case $variant in
        receipt-modes)
            if [[ -e $file || -L $file ]]; then
                ((status == 0)) && receipt_matches "$candidate" &&
                    private_to_owner "$base" dir && private_to_owner "$base/$candidate" dir &&
                    private_to_owner "$file" file || return 1
                [[ $resource != open-mask ]] || private_to_owner "${base%/*}" dir
            else
                # A launcher may refuse a folder that is open to others instead of closing it.
                [[ $resource != fresh && $resource != open-mask ]] && ((status != 0)) &&
                    [[ ! -e $case_dir/completion ]] && [[ -z $(find "$base" ! -type d -print -quit) ]]
            fi
            ;;
        receipt-durable)
            ((status == 0)) && receipt_matches "$candidate" && [[ -f $case_dir/durability &&
                $(<"$case_dir/durability") == $'synced\nfolder-synced' ]]
            ;;
        receipt-shape)
            ((status == 0)) && staged_before_teardown && receipt_matches "$candidate"
            ;;
    esac
}

# Issue 1759: a rerun that fails leaves nothing that reads as the earlier pass.
run_rerun_receipt() {
    local outcome=$1
    run_launcher_case receipt-retained "rerun-first-$outcome" || return 1
    S5_EARLIER_RECEIPTS=$WORK/receipt-retained-rerun-first-$outcome/receipts \
        run_launcher_case "receipt-$outcome" rerun &&
        grep -Fxq 'The private Sprint 5 driver did not finish.' "$WORK/receipt-$outcome-rerun/log"
}

# Issue 1759: a refused record names its failed condition and no field value.
run_named_refusal() {
    local condition=$1 variant=receipt-refused-$1 sentence log value
    case $condition in
        secret-field|missing-field) variant=receipt-$condition ;;
    esac
    log=$WORK/$variant-named/log
    sentence=$(jq -er --arg condition "$condition" '.refusals[$condition]' "$cutover_shape") || return 1
    run_launcher_case "$variant" named && grep -Fxq -- "$sentence" "$log" || return 1
    for value in 1111111111111111111111111111111111111111 2222222222222222222222222222222222222222 \
        'revision 2 of the link' certificate_revoked synthetic-receipt-value; do
        ! grep -Fq -- "$value" "$log" || return 1
    done
}

assert_receipt_runs() {
    local condition
    ASSERTIONS+=(receipt-rerun receipt-reason)
    check receipt-rerun 'A refused rerun of a passed commit leaves no receipt that reads as a pass.' \
        run_rerun_receipt refused-report-below-mark || :
    check receipt-rerun 'A rerun of a passed commit whose cutover test fails leaves no receipt that reads as a pass.' \
        run_rerun_receipt test-failed || :
    for condition in commit revision refusal welcome-revision report-below-mark report-at-cutoff \
        rotated-refusal rotated-joined forwarded-count forwarded-relay secret-field missing-field; do
        check receipt-reason "A record with a wrong $condition names the failed condition without a field value." \
            run_named_refusal "$condition" || :
    done
}

assert_receipt_privacy() {
    ASSERTIONS+=(receipt-modes receipt-durable)
    check receipt-modes 'The receipt folders that the launcher creates are owned by the user and closed to others.' \
        run_launcher_case receipt-modes fresh || :
    check receipt-modes 'A base folder that others can read never ends up holding a receipt.' \
        run_launcher_case receipt-modes open-base || :
    check receipt-modes 'A commit folder that its group can read never ends up holding a receipt.' \
        run_launcher_case receipt-modes open-commit || :
    check receipt-durable 'The receipt file is flushed to disk with its full content before it is renamed into place.' \
        run_launcher_case receipt-durable durable || :
}

# The cases below cover issues 1799, 1800, 1801 and 1805.
assert_receipt_after_teardown() {
    ASSERTIONS+=(receipt-final receipt-clear-refused receipt-above go-version certificate-step)
    check receipt-final 'The receipt holds a staging name until the teardown has passed.' \
        run_launcher_case receipt-retained staged || :
    check receipt-clear-refused 'A refused removal of the receipt at the end of a failed run is named.' \
        run_launcher_case receipt-revoked teardown-failed-open || :
    check receipt-above 'The launcher reads the ordering pairs of the record from the shared shape.' \
        run_launcher_case receipt-above copied-shape || :
    check receipt-modes 'Folders that the launcher creates above the receipt base are closed to others.' \
        run_launcher_case receipt-modes open-mask || :
    check go-version 'An installed Go older than the candidate go.mod is named before the stack starts.' \
        run_launcher_case go-old || :
    check certificate-step 'A refused certificate collection names its step without a value of the run.' \
        run_launcher_case receipt-step || :
}

shape_readers() {
    grep -Fq '"testdata/s5-cutover-receipt.json"' "$test_dir/../../src/server/integration/link/sprint_five_cutover_test.go" &&
        jq -e '.test == "TestSprintFiveCutoverAdmission" and (.fields | type == "object")
            and (.example | type == "object")' "$cutover_shape" >/dev/null
}

assert_receipt_shape() {
    local path
    ASSERTIONS+=(receipt-shape)
    check receipt-shape 'The paired test and these assertions read the same shape file.' shape_readers || :
    check receipt-shape 'The example record of the shared shape leaves a receipt bound to the candidate.' \
        run_launcher_case receipt-shape || :
    while IFS= read -r path; do
        check receipt-shape "A record of the shared shape without $path leaves no receipt." \
            run_launcher_case "receipt-shape-missing-$path" || :
    done < <(jq -r '[.fields | paths | join(".")] | .[]' "$cutover_shape")
}

# The certificate predicate expects revision 9 in its matcher, its messages,
# its offline fixture and its wait for Welcome. Revision 3 is the earlier one that it refuses.
certificate_case() (
    local certificate_observation certificate_reason='' stub_window
    source "$test_dir/sprint4-certificate.sh" || exit 1
    revision() {
        jq -c --argjson revision "$1" \
            'walk(if type == "object" and has("link_revision") then .link_revision = $revision else . end)'
    }
    case $1 in
        current)
            certificate_observation=$(certificate_offline_observation | revision 9) &&
                off_loopback_certificate_pin
            ;;
        welcome-three)
            certificate_observation=$(certificate_offline_observation | revision 9 |
                jq -c '(.initial.relay[] | select(.frame == "welcome")).link_revision = 3') || exit 1
            ! off_loopback_certificate_pin &&
                [[ $certificate_reason == 'The initial matching leaf'*'revision 9'* &&
                    $certificate_reason != *'revision 3'* ]]
            ;;
        all-three)
            certificate_observation=$(certificate_offline_observation | revision 3) || exit 1
            ! off_loopback_certificate_pin
            ;;
        offline-fixture)
            certificate_offline_observation | jq -e '
                [.. | objects | select(has("link_revision")) | .link_revision]
                | length > 0 and all(. == 8)' >/dev/null
            ;;
        wait-welcome)
            # A test-controlled clock: each wait moves past the 30-second limit.
            sleep() { SECONDS=$((SECONDS + 31)); }
            # The function under test declares its own local named window.
            certificate_window() { printf '%s\n' "$stub_window"; }
            stub_window='[{"action":"forwarded","direction":"down","frame":"welcome","machine_id":"m","link_revision":9}]'
            certificate_wait_welcome m || exit 1
            stub_window='[{"action":"forwarded","direction":"down","frame":"welcome","machine_id":"m","link_revision":3}]'
            ! certificate_wait_welcome m
            ;;
        live-on-fixture)
            declare -F certificate_live_on_fixture >/dev/null &&
                declare -f certificate_live | grep -q 'certificate_live_on_fixture'
            ;;
        *) exit 2 ;;
    esac
)

assert_certificate_revision() {
    ASSERTIONS+=(certificate-revision)
    check certificate-revision 'The offline certificate gate passes.' \
        bash "$test_dir/sprint4-certificate.sh" --assertions || :
    check certificate-revision 'An observation of revision 9 Open and Welcome frames passes the predicate.' \
        certificate_case current || :
    check certificate-revision 'A revision 3 Welcome on a revision 9 Open fails its phase with a revision 9 message.' \
        certificate_case welcome-three || :
    check certificate-revision 'An observation of revision 3 frames fails the predicate.' certificate_case all-three || :
    check certificate-revision 'The offline certificate fixture forwards only revision 9 frames.' \
        certificate_case offline-fixture || :
    check certificate-revision 'The wait for Welcome accepts revision 9 and refuses revision 3.' \
        certificate_case wait-welcome || :
    check certificate-revision 'The standalone certificate run collects through certificate_live_on_fixture.' \
        certificate_case live-on-fixture || :
}

# The test writer added the cases below after the review of the launcher half
# of item 1. In each, the real driver writes a valid receipt and the run then
# fails, so only the revoke at the end of the run can remove that receipt.

# This runs in the launcher's own shell, from the driver stand-in, after the
# real driver passed and wrote the receipt.
fail_after_receipt() {
    local completion=$1
    case $resource in
        completion-missing) rm -- "$completion" ;;
        signal-HUP|signal-INT|signal-TERM)
            if staged_matches "$candidate"; then
                printf '%s\n' receipt-before-signal >>"$case_dir/events"
            fi
            # The launcher receives the signal while its run is still going.
            kill -s "${resource#signal-}" "$BASHPID"
            ;;
        teardown-failed-open)
            # The commit folder becomes writable by its group, so the clear refuses it.
            chmod g+w -- "$LGTM_S5_RECEIPT_DIR/$candidate"
            ;;
        teardown-failed|stale-selection) ;;
        *) return 1 ;;
    esac
}

# This runs at the end of run_launcher_case for the receipt-revoked variant.
check_revoked_receipt() {
    local -A signal_status=([HUP]=129 [INT]=130 [TERM]=143)
    if [[ $resource == teardown-failed-open ]]; then
        # Issue 1800: the refusal is named, and no file under the final name remains.
        [[ -z $(find "$LGTM_S5_RECEIPT_DIR" -name cutover.json -print -quit) ]] || return 1
    else
        [[ -z $(find "$LGTM_S5_RECEIPT_DIR" ! -type d -print -quit) ]] || return 1
    fi
    if [[ $resource == stale-selection ]]; then
        # Only the clear at the start of the cutover can remove the earlier receipt here.
        ((status != 0)) &&
            grep -Fxq 'The private Sprint 5 stack could not be verified.' "$case_dir/log" &&
            grep -Fxq select "$case_dir/events" &&
            ! grep -Eq '^(start|discover|driver|restart|receipt-before-cleanup|staged-before-cleanup)$' \
                "$case_dir/events" &&
            [[ ! -e $case_dir/go-entered && ! -e $case_dir/fixture ]]
        return
    fi
    # The driver passed and its receipt was in place when the teardown began.
    [[ -f $case_dir/go-entered && -f $case_dir/certificate-entered && -f $case_dir/completion &&
        $(<"$case_dir/completion") == "$candidate" ]] &&
        grep -Fxq 'Executed and passed TestSprintFiveCutoverAdmission' "$case_dir/log" &&
        staged_before_teardown &&
        grep -Fxq cleanup "$case_dir/events" &&
        ! grep -Fq -- "$planted_value" "$case_dir/log" || return 1
    case $resource in
        teardown-failed)
            ((status == 1)) &&
                grep -Fxq 'The private Sprint 5 stack could not be cleaned up.' "$case_dir/log"
            ;;
        teardown-failed-open)
            ((status == 1)) &&
                grep -Fxq 'The private Sprint 5 stack could not be cleaned up.' "$case_dir/log" &&
                grep -Fxq 'The private Sprint 5 cutover receipt could not be removed.' "$case_dir/log"
            ;;
        completion-missing)
            ((status == 1)) &&
                grep -Fxq 'The private Sprint 5 driver did not leave a completion result.' "$case_dir/log" &&
                [[ ! -e $case_dir/fixture && ! -e $case_dir/volume && ! -e $case_dir/running ]]
            ;;
        signal-HUP|signal-INT|signal-TERM)
            ((status == ${signal_status[${resource#signal-}]})) &&
                grep -Fxq receipt-before-signal "$case_dir/events" &&
                [[ ! -e $case_dir/fixture && ! -e $case_dir/volume && ! -e $case_dir/running ]]
            ;;
        *) return 1 ;;
    esac
}

# A rerun of a passed commit fails before its driver, so the end-of-run revoke
# is not armed and only the clear at the start removes the earlier receipt.
run_cleared_receipt() {
    run_launcher_case receipt-retained stale-first || return 1
    S5_EARLIER_RECEIPTS=$WORK/receipt-retained-stale-first/receipts \
        run_launcher_case receipt-revoked stale-selection
}

assert_receipt_revoke() {
    ASSERTIONS+=(receipt-revoke receipt-clear)
    check receipt-revoke 'A cutover whose teardown fails after its driver wrote the receipt leaves no receipt.' \
        run_launcher_case receipt-revoked teardown-failed || :
    check receipt-revoke 'A cutover without a completion result after its driver wrote the receipt leaves no receipt.' \
        run_launcher_case receipt-revoked completion-missing || :
    check receipt-clear 'A rerun of a passed commit that fails before its driver leaves no receipt.' \
        run_cleared_receipt || :
}

assert_receipt_signal() {
    local signal
    ASSERTIONS+=(receipt-signal)
    for signal in TERM INT HUP; do
        check receipt-signal "A cutover that receives $signal after its driver wrote the receipt cleans up and leaves no receipt." \
            run_launcher_case receipt-revoked "signal-$signal" || :
    done
}

# The daemon stand-in keeps a small container and network table in a file and
# records every call. It answers only the calls the collector makes.
write_daemon_stand_in() {
    cat >"$case_dir/daemon.py" <<'PY' || return 1
import json
import os
import sys

case_dir = os.environ["case_dir"]
table_path = os.path.join(case_dir, "daemon.json")
arguments = sys.argv[1:]
with open(os.path.join(case_dir, "docker-calls"), "a") as calls:
    calls.write(json.dumps(arguments) + "\n")
with open(table_path) as table_file:
    table = json.load(table_file)
containers, networks = table["containers"], table["networks"]


def save():
    with open(table_path, "w") as table_file:
        json.dump(table, table_file)


def option_values(name):
    return [arguments[i + 1] for i in range(len(arguments) - 1) if arguments[i] == name]


def matches(labels, condition):
    if not condition.startswith("label="):
        sys.exit(1)
    key, separator, value = condition[len("label="):].partition("=")
    return key in labels and (not separator or labels[key] == value)


def labels_of(values):
    return dict(value.partition("=")[::2] for value in values)


a = arguments
if a[:4] == ["container", "inspect", "--format", "{{.Image}}"] and len(a) == 5 and a[4] in containers:
    print(containers[a[4]]["image"])
elif a[:4] == ["image", "inspect", "--format", "{{.Architecture}}"] and len(a) == 5:
    print("amd64")
elif a[:2] == ["container", "inspect"] and len(a) == 3 and a[2] in containers:
    print(json.dumps([{"Id": a[2], "Config": {"Labels": containers[a[2]]["labels"]},
                       "NetworkSettings": {"Networks": containers[a[2]]["networks"]}}]))
elif a[:2] == ["network", "create"]:
    identifier = table["next_network"]
    networks[identifier] = {"name": a[-1], "labels": labels_of(option_values("--label")), "containers": []}
    save()
    print(identifier)
elif a[:3] == ["network", "connect", "--alias"] and len(a) == 6 and a[4] in networks and a[5] in containers:
    networks[a[4]]["containers"].append(a[5])
    containers[a[5]]["networks"][networks[a[4]]["name"]] = {"NetworkID": a[4], "IPAddress": "10.2.3.4"}
    save()
elif a[:2] == ["run", "-d"]:
    # The container is created and then fails to start. Like Docker, the stand-in
    # gives it the labels of its image, and a --label value replaces an inherited one.
    names = option_values("--name")
    images = table.get("images", {})
    image = next((argument for argument in a[2:] if argument in images), "")
    labels = dict(images[image]["labels"]) if image else {}
    labels.update(labels_of(option_values("--label")))
    with open(os.path.join(case_dir, "created-labels"), "a") as created:
        created.write(json.dumps(labels) + "\n")
    containers[table["next_container"]] = {
        "name": names[0] if names else "", "image": image, "networks": {}, "labels": labels}
    save()
    sys.exit(125)
elif a[:5] == ["container", "ls", "--all", "--no-trunc", "--quiet"]:
    filters = a[5:]
    conditions = [filters[i + 1] for i in range(0, len(filters) - 1, 2) if filters[i] == "--filter"]
    if not conditions or len(conditions) * 2 != len(filters):
        sys.exit(1)
    for identifier, container in containers.items():
        if all(matches(container["labels"], condition) for condition in conditions):
            print(identifier)
elif a[:3] == ["container", "rm", "-f"] and len(a) == 4 and a[3] in containers:
    del containers[a[3]]
    for network in networks.values():
        if a[3] in network["containers"]:
            network["containers"].remove(a[3])
    save()
elif a[:2] == ["network", "inspect"] and len(a) == 3 and a[2] in networks:
    network = networks[a[2]]
    print(json.dumps([{"Id": a[2], "Name": network["name"], "Labels": network["labels"],
                       "Containers": {c: {} for c in network["containers"]}}]))
elif (a[:2] == ["network", "disconnect"] and len(a) == 4 and a[2] in networks
        and a[3] in networks[a[2]]["containers"]):
    networks[a[2]]["containers"].remove(a[3])
    containers[a[3]]["networks"].pop(networks[a[2]]["name"], None)
    save()
elif a[:2] == ["network", "rm"] and len(a) == 3 and a[2] in networks:
    del networks[a[2]]
    save()
else:
    sys.exit(1)
PY
    printf '%s\n' '#!/bin/bash' "exec $(printf '%q' "$(type -P python3)") $(printf '%q' "$case_dir/daemon.py") \"\$@\"" \
        >"$case_dir/daemon" && chmod 0700 "$case_dir/daemon"
}

# Issue 1761: the collector runs on the caller's fixture and removes only what
# its own run started. The caller's containers carry only the Compose label.
run_collector_case() (
    local case_dir=$WORK/certificate-collector tool status=0
    local run=0123456789abcdef0123456789abcdef other_run=fedcba9876543210fedcba9876543210
    local caddy server database other relay network compose_network
    caddy=$(printf 'a%.0s' {1..64}) server=$(printf 'b%.0s' {1..64}) database=$(printf 'c%.0s' {1..64})
    other=$(printf 'd%.0s' {1..64}) relay=$(printf 'e%.0s' {1..64}) network=$(printf 'f%.0s' {1..64})
    compose_network=$(printf '9%.0s' {1..64})
    mkdir -p -- "$case_dir/bin" "$case_dir/fixture" || return 1
    for tool in docker podman curl wget git go node psql; do
        printf '%s\n' '#!/bin/bash' 'offline_only' >"$case_dir/bin/$tool" &&
            chmod 0700 "$case_dir/bin/$tool" || return 1
    done
    # The pin is computed from a stand-in digest. No key material exists in this case.
    printf '%s\n' '#!/bin/bash' '[[ ! -p /dev/stdin ]] || cat >/dev/null' \
        "printf '%s *stdin\n' $(printf '0%.0s' {1..64})" >"$case_dir/bin/openssl" &&
        chmod 0700 "$case_dir/bin/openssl" || return 1
    export -f offline_only
    export case_dir PATH="$case_dir/bin:$PATH"
    write_daemon_stand_in || return 1

    jq -n --arg caddy "$caddy" --arg server "$server" --arg database "$database" --arg other "$other" \
        --arg relay "$relay" --arg network "$network" --arg compose_network "$compose_network" \
        --arg other_run "$other_run" '
        def caller($name): {name: ("lgtm-s5-assertions-" + $name + "-1"), image: "sha256:caller",
            labels: {"com.docker.compose.project": "lgtm-s5-assertions"},
            networks: {"lgtm-s5-assertions_default": {NetworkID: $compose_network, IPAddress: "10.2.3.4"}}};
        {next_container: $relay, next_network: $network,
         images: {"sha256:caller": {labels: {"com.docker.compose.project": "lgtm-s5-assertions",
             "com.docker.compose.service": "web"}}},
         containers: {($caddy): caller("web"), ($server): caller("server"), ($database): caller("postgres"),
             ($other): {name: "lgtm-s4cert-other-relay", image: "sha256:caller", networks: {},
                 labels: {"lgtm.sprint4.certificate": $other_run}}},
         networks: {($compose_network): {name: "lgtm-s5-assertions_default",
             labels: {"com.docker.compose.project": "lgtm-s5-assertions"},
             containers: [$caddy, $server, $database]}}}
    ' >"$case_dir/daemon.json" && cp -- "$case_dir/daemon.json" "$case_dir/daemon.before.json" || return 1

    source "$test_dir/sprint4-fixture.sh" && source "$test_dir/sprint4-certificate.sh" || return 1
    s4_dir=$case_dir/fixture s4_project=lgtm-s5-assertions s4_run=$run
    s4_commit=1111111111111111111111111111111111111111
    s4_daemon_id=simulated-daemon s4_docker=$case_dir/daemon
    printf 'container %s %s\n' "$s4_project-web-1" "$caddy" "$s4_project-server-1" "$server" \
        "$s4_project-postgres-1" "$database" >"$s4_dir/objects" || return 1
    # These test-writer stand-ins replace the caller's open fixture and the
    # certificate material. The collector and its cleanup are the real ones.
    s4_daemon() { printf '%s\n' simulated-daemon; }
    sprint4_fixture_ready() { return 0; }
    sprint4_fixture_close() { : >"$case_dir/fixture-closed"; }
    certificate_build() { return 0; }
    certificate_make_pair() { return 0; }
    certificate_pair_on_listener() { return 0; }

    certificate_live_on_fixture >/dev/null 2>&1 || status=$?
    ((status != 0)) && [[ ! -e $case_dir/fixture-closed && ! -e $case_dir/external ]] || return 1
    # The caller's containers, the other run's container and the Compose network remain.
    jq -e --slurpfile before "$case_dir/daemon.before.json" '
        .containers == $before[0].containers and .networks == $before[0].networks
    ' "$case_dir/daemon.json" >/dev/null || return 1
    # From the first listing on, the calls name only this run's label and network.
    jq -es --arg run "$run" --arg relay "$relay" --arg network "$network" --arg caddy "$caddy" '
        (map(.[0:2] == ["container", "ls"]) | index(true)) as $first
        | $first != null and .[$first:] == [
            ["container", "ls", "--all", "--no-trunc", "--quiet", "--filter",
                ("label=lgtm.sprint4.certificate=" + $run)],
            ["container", "rm", "-f", $relay],
            ["network", "inspect", $network],
            ["network", "disconnect", $network, $caddy],
            ["network", "rm", $network]]
    ' "$case_dir/docker-calls" >/dev/null || return 1
    # No call names another container of the caller or the other run's container. No call
    # that lists, inspects, removes, disconnects or filters names a Compose label.
    ! grep -Eq -- "$server|$database|$other" "$case_dir/docker-calls" || return 1
    jq -es '
        map(select(.[0] != "run")) | all(.[]; all(.[]; test("com\\.docker\\.compose") | not))
    ' "$case_dir/docker-calls" >/dev/null || return 1
    # The first live cutover showed that the stand-in's image, like the stack's web image,
    # carries the Compose project and service labels. Every run of the collector clears
    # both with an empty value and sets no other Compose label.
    jq -es '
        map(select(.[0] == "run")) as $runs
        | ($runs | length) > 0 and all($runs[];
            . as $call
            | [range(0; length - 1) | select($call[.] == "--label") | $call[. + 1]
                | select(startswith("com.docker.compose."))] | sort
            | . == ["com.docker.compose.project=", "com.docker.compose.service="])
    ' "$case_dir/docker-calls" >/dev/null || return 1
    # Each container the collector created holds no inherited Compose value.
    jq -es '
        length > 0 and all(.[]; to_entries
            | all(.[]; (.key | startswith("com.docker.compose.") | not) or .value == ""))
    ' "$case_dir/created-labels" >/dev/null
)

assert_certificate_collector() {
    ASSERTIONS+=(certificate-collector)
    check certificate-collector "The collector on the caller's fixture removes only its own run's container and network." \
        run_collector_case || :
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
        assert_receipt_conditions
        assert_cleanup_record
        assert_git_trust
        assert_receipt_runs
        assert_receipt_privacy
        assert_receipt_shape
        assert_certificate_revision
        assert_receipt_revoke
        assert_receipt_signal
        assert_certificate_collector
        assert_receipt_after_teardown
        ;;
    1)
        case "$1" in
            --receipt-conditions) assert_receipt_conditions ;;
            --cleanup-record) assert_cleanup_record ;;
            --git-trust) assert_git_trust ;;
            --repair-cleanup) assert_cleanup_repair ;;
            --git-prerequisite) assert_git_prerequisite ;;
            --receipts) assert_cutover_receipts ;;
            --driver) assert_driver_results ;;
            --receipt-runs) assert_receipt_runs ;;
            --receipt-privacy) assert_receipt_privacy ;;
            --receipt-shape) assert_receipt_shape ;;
            --certificate-revision) assert_certificate_revision ;;
            --receipt-revoke) assert_receipt_revoke ;;
            --receipt-signal) assert_receipt_signal ;;
            --certificate-collector) assert_certificate_collector ;;
            --receipt-after-teardown) assert_receipt_after_teardown ;;
            --runner-environment)
                original_path=$PATH
                for script in checks.sh checks-s4.sh; do
                    for invocation in join run; do
                        assertion=${script%.sh}-$invocation-discovery
                        ASSERTIONS+=("$assertion")
                        check "$assertion" 'The isolated runner runs the allowed version probe without the inherited discovery marker.' \
                            run_runner_launch "$script" "$invocation" || :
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
