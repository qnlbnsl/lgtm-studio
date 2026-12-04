#!/usr/bin/env bash
# This suite observes the launcher through real and stand-in Compose services.
set -u -o pipefail
export LC_ALL=C

source "$(dirname -- "${BASH_SOURCE[0]}")/web-testlib.sh" || exit 1
web_passed=0 web_failed=0
vault_launcher_pid='' launch_job='' launch_unset=()
vault_phases=(database seal vault ready)
full_phases=(database seal vault images editor server web ready)
service_path=/lgtm.v1.SessionService
settings_error='the settings cannot be read; check the quoting in deploy/.env'
password_error='LGTM_WEB_PASSWORD is missing or invalid.'
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

dc() { docker compose "$@"; }

# Hold the hangup, interrupt and terminate signals while a case creates something that its
# cleanup must know about, such as its fixture or a background job. Each held signal only
# records its exit status. The release restores the traps one signal at a time, so no signal
# finds the default action in between, and then exits with the first held status, which runs
# the case's cleanup.
hold_signals() {
    local signal saved
    held_traps='' held_status=''
    for signal in HUP INT TERM; do
        saved=$(trap -p "$signal")
        held_traps+="${saved:-trap - $signal}"$'\n'
    done
    trap 'held_status=${held_status:-129}' HUP
    trap 'held_status=${held_status:-130}' INT
    trap 'held_status=${held_status:-143}' TERM
}

release_signals() {
    eval "$held_traps"
    if [[ -n $held_status ]]; then
        trap '' HUP INT TERM
        exit "$held_status"
    fi
}

settings() {
    printf 'LGTM_WEB_PORT=%s\nLGTM_WEB_HTTPS_PORT=%s\n' "$web_port" "$web_https_port" >"$COMPOSE_ENV_FILES" ||
        return 1
    if (($#)); then
        printf 'LGTM_WEB_PASSWORD=%s\n' "$1" >>"$COMPOSE_ENV_FILES"
    fi
}

setup() {
    local status=0
    # The wait for a stack slot creates nothing, so a signal may end it at once.
    test_claim_stack_slot || return 1
    # The cleanup is in place before the fixture exists, and the fixture is recorded before a
    # signal can end the case. A further signal must not cut the cleanup short.
    web_folder='' web_project=''
    hold_signals
    trap 'result=$?; trap "" HUP INT TERM; cleanup || result=1; exit "$result"' EXIT
    web_fixture_create || status=1
    release_signals
    ((status == 0)) || return 1
    # The web server publishes a display range of the fixture's own, never the everyday 8790 to
    # 8809, and the moved website listener stays off.
    web_display=$(test_display_ports) || return 1
    export LGTM_DISPLAY_PORTS=$web_display
    unset LGTM_WEBSITE_ADMIN_FILE LGTM_WEBSITE_PUBLISHED_PORT
    export BUILDX_CONFIG=$web_folder/buildx
    launcher=$web_root/deploy/up.sh
    launch_dir=$web_root
    output=$web_folder/up.log
    times=$web_folder/phases.log
}

cleanup() {
    stop_launch
    if [[ -n ${vault_launcher_pid:-} ]]; then
        kill "$vault_launcher_pid" 2>/dev/null || true
        wait "$vault_launcher_pid" 2>/dev/null || true
    fi
    if [[ -n ${blocker:-} ]]; then
        docker rm -fv "$blocker" >/dev/null 2>&1 || true
    fi
    if [[ -n ${other_project:-} ]]; then
        web_fixture_remove_project "$other_project" || return 1
    fi
    # A signal can come before the fixture exists.
    [[ -z ${web_folder:-} ]] || web_fixture_cleanup
}

# Capture both streams and record when the launcher prints each phase line.
# The launch runs as a background job, so that a signal to the case runs the case's trap at once
# instead of after the launch. The case's cleanup then signals timeout, which passes the signal
# on to the launcher and to Compose in its own process group, and waits for the job. The job
# ignores the signals itself: a signal to the whole process group must not end the reader while
# the launcher still writes, or the launcher would die before its own cleanup. Timeout sets its
# own handlers, and the launcher starts with the default ones. The case holds signals until it
# has recorded the job, so its cleanup always knows the job. The job leaves out the variables
# named in launch_unset, so a case can change the launcher's environment without a subshell
# of its own that the cleanup could not reach.
#
# The launch process and the cleanup race to create the file launch-gate, which only one of
# them can create. If the launch process creates it, the launch starts, and the cleanup waits
# until timeout catches the signal. If the cleanup creates it, the launch does not start. So
# the cleanup always learns, without a fixed wait, whether its signal can reach the launcher.
launch() {
    local -a statuses
    rm -f -- "$web_folder/launch-pid" "$web_folder/launch-status" "$web_folder/launch-gate" || return 1
    hold_signals
    {
        trap '' HUP INT TERM
        (cd -- "$launch_dir" && unset -v "${launch_unset[@]}" &&
            printf '%s\n' "$BASHPID" >"$web_folder/launch-pid" &&
            claim_launch_gate start &&
            exec timeout 1000 "$launcher" "$@") 2>&1 |
            while IFS= read -r line || [[ -n $line ]]; do
                printf '%s\n' "$line"
                if [[ $line == 'phase '* ]]; then
                    printf '%s %s\n' "$EPOCHREALTIME" "$line" >>"$times"
                fi
            done >"$output"
        printf '%s\n' "${PIPESTATUS[*]}" >"$web_folder/launch-status"
    } &
    launch_job=$!
    release_signals
    wait "$launch_job"
    launch_job=''
    read -ra statuses <"$web_folder/launch-status" || return 1
    rc=${statuses[0]}
    ((statuses[1] == 0))
}

launch_child() { (($(ps -o ppid= -p "$1" 2>/dev/null || echo 0) == launch_job)); }

# Create the launch gate with the given decision, and fail when it exists already.
claim_launch_gate() (
    set -o noclobber
    printf '%s\n' "$1" >"$web_folder/launch-gate"
) 2>/dev/null

# Report whether a process catches the terminate signal, from the mask of caught signals.
catches_term() {
    local mask
    mask=$(awk '$1 == "SigCgt:" { print $2 }' "/proc/$1/status" 2>/dev/null) &&
        [[ $mask =~ ^[0-9a-fA-F]+$ ]] && (((16#$mask >> 14) & 1))
}

# Stop the launch and wait until the launcher has cleaned up. If the cleanup wins the launch
# gate, the launch does not start, and the job ends by itself. Otherwise the launch process
# wrote its number before it took the gate. It ignores the signal until it has become timeout
# and timeout has set its handlers, so the cleanup waits for that, or for the process to end,
# before it sends the signal through timeout.
stop_launch() {
    local pid
    [[ -n ${launch_job:-} ]] || return 0
    pid=$(cat -- "$web_folder/launch-pid" 2>/dev/null)
    [[ $pid =~ ^[1-9][0-9]*$ ]] || pid=''
    if claim_launch_gate cancel; then
        # The launch process can no longer start the launcher, so a stalled one may end at once.
        if [[ -n $pid ]] && launch_child "$pid"; then kill -KILL "$pid" 2>/dev/null || true; fi
    else
        pid=$(cat -- "$web_folder/launch-pid" 2>/dev/null)
        [[ $pid =~ ^[1-9][0-9]*$ ]] || pid=''
        # The process must still be the job's child, so that a reused number gets no signal.
        while [[ -n $pid ]] && launch_child "$pid" && ! catches_term "$pid"; do
            sleep 0.05
        done
        if [[ -n $pid ]] && launch_child "$pid"; then kill -TERM "$pid" 2>/dev/null || true; fi
    fi
    wait "$launch_job" 2>/dev/null || true
    launch_job=''
}

run_up() {
    : >"$times"
    launch "$@"
}

phase_lines() { grep '^phase ' "$output"; }
last_line() { awk 'NF { line = $0 } END { print line }' "$output"; }

expected_phases() {
    local phase
    for phase in "$@"; do
        printf 'phase %s start\nphase %s done\n' "$phase" "$phase"
    done
}

completed_phases() { [[ $(phase_lines) == "$(expected_phases "$@")" ]]; }

failed_in_phase() {
    local failed=$1
    shift
    [[ $(phase_lines) == "$(expected_phases "$@"; printf 'phase %s start\n' "$failed")" ]]
}

cid() {
    local id
    id=$(dc ps -a -q "$1") && [[ -n $id && $id != *$'\n'* ]] || return 1
    printf '%s\n' "$id"
}

inspect_service() {
    local id
    id=$(cid "$1") || return 1
    docker inspect --format "$2" "$id"
}

has_no_container() {
    local ids
    ids=$(docker ps -aq --filter "label=com.docker.compose.project=$web_project" \
        --filter "label=com.docker.compose.service=$1") || return 1
    [[ -z $ids ]]
}

healthy() { [[ $(inspect_service "$1" '{{.State.Running}} {{.State.Health.Status}}') == 'true healthy' ]]; }

# Reject a model that would create resources outside the fixture or publish another port.
# The web server publishes the plain website and the website over HTTPS, each on its own port,
# and the fixture's display range, each display port at the same number inside. The moved
# website listener has no port of its own, so the launcher never starts it.
safe_model() {
    local model status=0
    model=$(dc --profile '*' config --format json) || return 1
    web_fixture_owns_model <<<"$model" &&
        jq -e --arg port "$web_port" --arg https "$web_https_port" --arg tag "$web_project" \
            --arg caddy "$web_caddy" --arg display "$web_display" '
            .services as $s
            | ($display | split("-") | map(tonumber)) as $range
            | ($range[1] < 8790 or $range[0] > 8809)
            and ([$s.web.ports[] | [.host_ip, .published, .target]] | sort_by(.[2])) ==
                ([["127.0.0.1", $port, 8080], ["127.0.0.1", $https, 8443]]
                    + [range($range[0]; $range[1] + 1) | ["127.0.0.1", tostring, .]] | sort_by(.[2]))
            and ($s | del(.web, .["website-port"]) | all(.[]; (.ports // []) == []))
            and $s["website-port"].profiles == ["website-port"]
            and $s["website-port"].environment.LGTM_WEBSITE_PUBLISHED_PORT == ""
            and $s.web.image == ("lgtm-web:" + $tag)
            and $s.editor.image == ("lgtm-editor:" + $tag)
            and ($s.server.image == ("lgtm-server:" + $tag) or $s.server.image == $caddy)
        ' <<<"$model" >/dev/null || status=$?
    if ((status)); then
        printf '  The Compose model does not assign the web port and images to the fixture.\n' >&2
    fi
    return "$status"
}

needs_real_server() {
    [[ -f $web_root/src/server/cmd/lgtm-server/main.go ]] || {
        printf '  This check requires the real server entry point from Server item 9.\n' >&2
        return 1
    }
}

elapsed() {
    awk -v phase="$1" -v end="$2" -v minimum="$3" -v maximum="$4" '
        $2 == "phase" && $3 == phase && $4 == "start" { start = $1 }
        $2 == "phase" && $3 == phase && $4 == "done" { end = $1 }
        END { exit !(start && end && end - start > minimum && end - start < maximum) }
    ' "$times"
}

stand_in_server() {
    local script=$1 override=$web_folder/server.yaml
    printf '%s\n' "$script" >"$web_folder/server-command"
    cat >"$override" <<EOF_SERVER
services:
  server:
    build: !reset null
    image: $web_caddy
    entrypoint: ["/bin/sh", "-c"]
    command:
      - |-
        $script
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/healthz"]
EOF_SERVER
    web_fixture_override "$override" && safe_model || return 1
    dc config --format json |
        jq -e --arg image "$web_caddy" --rawfile script "$web_folder/server-command" '
            .services.server | .image == $image and .entrypoint == ["/bin/sh", "-c"]
            and .command == [($script | rtrimstr("\n"))] and .build == null
            and .restart == "unless-stopped"
            and .healthcheck == {
                test:["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/healthz"],
                start_period:"8m0s", start_interval:"2s", interval:"10s", timeout:"3s", retries:3}
        ' >/dev/null
}

# Block image builds and application starts in checks that only exercise the vault route.
restrict_to_vault() {
    local docker_path
    docker_path=$(command -v docker) || return 1
    export WEB_TEST_DOCKER=$docker_path WEB_TEST_COMPOSE_CALLS=$web_folder/compose-calls
    mkdir "$web_folder/bin" || return 1
    cat >"$web_folder/bin/docker" <<'EOF_DOCKER'
#!/usr/bin/env bash
if [[ $1 == compose ]]; then
    printf '%s\n' "$*" >>"$WEB_TEST_COMPOSE_CALLS"
    for arg in "$@"; do
        case $arg in
            build|server|web) printf 'Unexpected application operation on the vault route.\n' >&2; exit 77 ;;
        esac
    done
fi
exec "$WEB_TEST_DOCKER" "$@"
EOF_DOCKER
    chmod +x "$web_folder/bin/docker" || return 1
    export PATH=$web_folder/bin:$PATH
}

up_until_vault_needs_no_web_settings() {
    setup && restrict_to_vault || return 1
    LGTM_WEB_PORT=8787 dc --profile '*' config --format json | web_fixture_owns_model || return 1
    printf 'LGTM_WEB_PORT=bad\n' >"$COMPOSE_ENV_FILES"
    run_up --until vault && ((rc == 0)) && completed_phases "${vault_phases[@]}" &&
        [[ $(last_line) == 'postgres and openbao are healthy' ]] || return 1
    : >"$COMPOSE_ENV_FILES"
    LGTM_WEB_PORT=bad run_up --until vault && ((rc == 0)) && completed_phases "${vault_phases[@]}" &&
        [[ $(last_line) == 'postgres and openbao are healthy' ]] &&
        has_no_container server && has_no_container web &&
        ! docker image inspect "lgtm-server:$web_project" >/dev/null 2>&1 &&
        ! docker image inspect "lgtm-web:$web_project" >/dev/null 2>&1
}

rpc() {
    local method=$1 input=$2
    shift 2
    http_status=$(curl --silent --show-error --noproxy '*' --max-time 10 \
        --header 'Content-Type: application/json' --header 'Connect-Protocol-Version: 1' \
        --data-binary @- --dump-header "$web_folder/headers" --output "$web_folder/body" \
        --write-out '%{http_code}' "$url$service_path/$method" "$@" <<<"$input")
}

sign_in() {
    local origin=$1 json
    json=$(WEB_TEST_PASSWORD=$web_password jq -nc '{password: env.WEB_TEST_PASSWORD}') || return 1
    rpc SignIn "$json" --header "Origin: $origin" --cookie-jar "$web_folder/session.cookies" &&
        [[ $http_status == 200 ]] && grep -iq '^set-cookie:' "$web_folder/headers" &&
        jq -e '.result == "SIGN_IN_RESULT_SIGNED_IN" or .result == 1' "$web_folder/body" >/dev/null
}

signed_in() {
    rpc GetServer '{}' --cookie "$web_folder/session.cookies" &&
        [[ $http_status == 200 ]] && jq -e '.signedIn == true' "$web_folder/body" >/dev/null
}

website_line() { [[ $(last_line) == "the website is at http://127.0.0.1:$web_port/" ]]; }

# The HTTPS address and the path of the copied root come before the plain line, which stays last.
https_lines() {
    local https="the website over HTTPS is at https://127.0.0.1:$1/" root=$LGTM_STACK_STATE_DIR/web-root.crt
    awk -v https="$https" -v root="$root" '
        NF { lines[++n] = $0 }
        END {
            for (i = 1; i < n; i++) {
                if (lines[i] == https) seen_https = i
                if (index(lines[i], root)) seen_root = i
            }
            exit !(seen_https && seen_root && n > 1)
        }
    ' "$output"
}

# Run a command in the file-only checkout without the fixture's Compose settings. The command
# runs in a child, so the case keeps its settings for its cleanup.
file_only_unset=(COMPOSE_FILE COMPOSE_ENV_FILES COMPOSE_PROJECT_NAME LGTM_WEB_PORT LGTM_WEB_HTTPS_PORT
    LGTM_WEB_PASSWORD)
in_file_only_checkout() {
    (cd -- "$web_folder/checkout" && unset -v "${file_only_unset[@]}" && exec "$@")
}

# Reproduce the operator's lookup from a checkout with competing root and deployment settings.
# This runs in the case's own shell, not in a subshell: the launch stays the case's job, so a
# signal to the case stops the launcher at once. The launch job drops the fixture's settings.
file_only_project_and_port() {
    local checkout=$web_folder/checkout model
    mkdir "$checkout" || return 1
    (
        cd "$web_root" || exit 1
        git ls-files -z -- . ':(exclude).env' ':(exclude)deploy/.env' ':(exclude)deploy/.state/**' |
            tar -c --ignore-failed-read --no-recursion --null -T - |
            tar -xf - -C "$checkout"
    ) || return 1
    cp -- "$web_root"/deploy/{server.Dockerfile,server.Dockerfile.dockerignore,website.Dockerfile,website.Dockerfile.dockerignore,compose.yaml,up.sh,Caddyfile,web-start.sh,editor.Dockerfile} \
        "$checkout/deploy/" &&
        cp -R -- "$web_root/deploy/editor" "$web_root/deploy/openpencil-tools" "$checkout/deploy/" || return 1
    # Generate a different project and ports for the decoy settings file.
    (umask 077; printf 'LGTM_WEB_PORT=%s\nLGTM_WEB_HTTPS_PORT=%s\nCOMPOSE_PROJECT_NAME=%s\n' \
            "$other_port" "$other_https_port" "$other_project" >"$checkout/.env" &&
        printf 'LGTM_WEB_PORT=%s\nLGTM_WEB_HTTPS_PORT=%s\nCOMPOSE_PROJECT_NAME=%s\nLGTM_WEB_PASSWORD=%s\n' \
            "$web_port" "$web_https_port" "$web_project" "$web_password" >"$checkout/deploy/.env") || return 1
    launcher=$checkout/deploy/up.sh launch_dir=$checkout launch_unset=("${file_only_unset[@]}")
    model=$(in_file_only_checkout docker compose -f deploy/compose.yaml config --format json) || return 1
    web_fixture_owns_model <<<"$model" || return 1
    run_up && ((rc == 0)) && website_line && https_lines "$web_https_port" &&
        [[ $(in_file_only_checkout docker compose -f deploy/compose.yaml port web 8080) == "127.0.0.1:$web_port" ]] &&
        [[ $(in_file_only_checkout docker compose -f deploy/compose.yaml port web 8443) == "127.0.0.1:$web_https_port" ]]
}

up_starts_everything_in_order() {
    needs_real_server && setup && settings && safe_model || return 1
    url=http://127.0.0.1:$web_port
    LGTM_WEB_PASSWORD=$web_password run_up && ((rc == 0)) &&
        completed_phases "${full_phases[@]}" && website_line &&
        healthy postgres && healthy openbao && healthy server && healthy web &&
        curl --noproxy '*' -fsS --max-time 10 "$url/" >"$web_folder/index.html" &&
        grep -Fq 'id="app"' "$web_folder/index.html" &&
        sign_in "$url" && sign_in "http://localhost:$web_port" || return 1

    # Run the file-only case on a different disposable project and empty state.
    web_fixture_cleanup || return 1
    setup || return 1
    other_project=lgtm-s2w-$(web_fixture_random 4)
    other_port=$(web_fixture_port "$web_port" "$web_https_port") &&
        other_https_port=$(web_fixture_port "$web_port" "$web_https_port" "$other_port") || return 1
    file_only_project_and_port
}

up_starts_no_server_before_the_vault() {
    setup && safe_model || return 1
    run_up --until vault && ((rc == 0)) || return 1
    docker run --rm --name "$web_project-malform" --user 0:0 --network none \
        --volume "$web_folder:/fixture" --entrypoint sh "$web_caddy" \
        -ec 'printf "{malformed" >/fixture/state/server/openbao.json' || return 1
    run_up && ((rc > 0 && rc < 124)) && failed_in_phase vault database seal &&
        grep -Fq 'server vault credential needs repair' "$output" &&
        has_no_container server && has_no_container web
}

# Record the real server wait arguments and record a stop only after Docker confirms it.
# Any Compose call that stops, kills or removes the server counts as a stop, with any options.
observe_server_compose() {
    local docker_path
    docker_path=$(command -v docker) || return 1
    export WEB_TEST_DOCKER=$docker_path WEB_TEST_SERVER_CALLS=$web_folder
    mkdir -- "$web_folder/bin" || return 1
    cat >"$web_folder/bin/docker" <<'EOF_DOCKER'
#!/usr/bin/env bash
if [[ ${1:-} == compose ]]; then
    action='' names_server=no
    for arg in "${@:2}"; do
        if [[ -z $action ]]; then
            case $arg in up|stop|kill|rm|down) action=$arg ;; esac
        elif [[ $arg == server ]]; then
            names_server=yes
        fi
    done
    if [[ $names_server == yes ]]; then
        case $action in
            up) printf '%s\n' "$*" >"$WEB_TEST_SERVER_CALLS/server-up" || exit 1 ;;
            stop|kill|rm|down)
                "$WEB_TEST_DOCKER" "$@" && : >"$WEB_TEST_SERVER_CALLS/server-stopped"
                exit "$?"
                ;;
        esac
    fi
fi
exec "$WEB_TEST_DOCKER" "$@"
EOF_DOCKER
    chmod +x "$web_folder/bin/docker" || return 1
    export PATH=$web_folder/bin:$PATH
}

up_waits_for_a_slow_server() {
    # Five seconds span two startup health probes at two-second intervals. Check the full
    # launcher wait budget on the real Compose call without spending it in the fixture.
    setup && observe_server_compose &&
        stand_in_server 'echo slow-stand-in; sleep 5; exec caddy respond --listen :8080 ok' &&
        run_up || return 1
    if ((rc != 0)) || ! completed_phases "${full_phases[@]}"; then
        printf '  The launcher did not finish after the slow server became healthy.\n' >&2
        return 1
    fi
    if ! grep -Eq '(^| )--wait( |$)' "$web_folder/server-up" ||
        ! grep -Eq '(^| )--wait-timeout(=| )540( |$)' "$web_folder/server-up"; then
        printf '  The launcher did not give Compose 540 seconds to wait for the server.\n' >&2
        return 1
    fi
    elapsed server 0 5 540 && healthy server &&
        dc logs --no-log-prefix server | grep 'slow-stand-in' >/dev/null
}

up_stops_on_a_failed_server() {
    setup && observe_server_compose &&
        stand_in_server 'echo failed-stand-in >&2; echo "LGTM_WEB_PASSWORD is missing or invalid." >&2; exit 1' &&
        run_up && ((rc == 1)) && failed_in_phase server database seal vault images editor &&
        elapsed server "$EPOCHREALTIME" 0 60 && grep -Fxq failed-stand-in "$output" &&
        grep -Fxq "$password_error" "$output" || return 1
    # A successful manual stop suppresses Docker's restart policy. Check the stop and the
    # resulting state, since a crashed container can also appear exited between restarts.
    if [[ ! -f $web_folder/server-stopped ]]; then
        printf '  The launcher did not stop the failed server.\n' >&2
        return 1
    fi
    if [[ $(inspect_service server '{{.State.Status}} {{.State.Restarting}}') != 'exited false' ]]; then
        printf '  The failed server is not kept as a stopped container.\n' >&2
        return 1
    fi
    has_no_container web
}

up_names_a_taken_port() {
    setup || return 1
    blocker=$web_project-blocker
    # A host socket produces the bind error. Two Docker publications collide in its port allocator.
    docker run -d --name "$blocker" --network host --user 10003:10003 --read-only --cap-drop ALL \
        --security-opt no-new-privileges:true \
        --entrypoint caddy "$web_caddy" respond --listen "127.0.0.1:$web_port" occupied >/dev/null || return 1
    local deadline=$((SECONDS + 10))
    until [[ $(curl --noproxy '*' -fsS --max-time 2 "http://127.0.0.1:$web_port/" 2>/dev/null) == occupied ]]; do
        ((SECONDS < deadline)) || return 1
        sleep 1
    done
    stand_in_server 'exec caddy respond --listen :8080 ok' &&
        run_up && ((rc == 1)) && failed_in_phase web database seal vault images editor server &&
        grep -Fq 'address already in use' "$output" &&
        healthy postgres && healthy openbao && healthy server || return 1
    docker rm -f "$blocker" >/dev/null || return 1
    blocker=''
    run_up && ((rc == 0)) && website_line && healthy web &&
        [[ $(dc port web 8080) == "127.0.0.1:$web_port" ]] &&
        curl --noproxy '*' -sS --max-time 5 --output /dev/null "http://127.0.0.1:$web_port/"
}

# The lines that name an address or the copied root.
address_lines() { grep -Eq '^the website (over HTTPS )?is at |^the website root certificate is at ' "$output"; }

# Equal web ports collide only when Docker binds the second one, after four phases. The launcher
# refuses them before the first phase, whether they come from the settings file or the environment.
equal_ports_sentence='LGTM_WEB_PORT and LGTM_WEB_HTTPS_PORT name the same port.'
refused_equal_ports() {
    ((rc > 0 && rc < 124)) && [[ -z $(phase_lines) && $(last_line) == "$equal_ports_sentence" ]] &&
        ! address_lines &&
        has_no_container postgres && has_no_container openbao && has_no_container server && has_no_container web
}

up_refuses_equal_web_ports() {
    setup && stand_in_server 'exec caddy respond --listen :8080 ok' || return 1
    sed -i -e "s/^LGTM_WEB_HTTPS_PORT=.*/LGTM_WEB_HTTPS_PORT=$web_port/" -- "$COMPOSE_ENV_FILES" &&
        grep -Fxq "LGTM_WEB_HTTPS_PORT=$web_port" "$COMPOSE_ENV_FILES" || return 1
    run_up && refused_equal_ports || return 1
    settings "$web_password" || return 1
    LGTM_WEB_HTTPS_PORT=$web_port run_up && refused_equal_ports
}

# The launcher runs with a search path that holds every command of this host except jq.
up_names_a_missing_jq() {
    setup || return 1
    local folder=$web_folder/no-jq dir file wrapper=$web_folder/up-without-jq
    local -a dirs
    mkdir -- "$folder" || return 1
    IFS=: read -ra dirs <<<"$PATH"
    for dir in "${dirs[@]}"; do
        [[ $dir == /* && -d $dir ]] || continue
        for file in "$dir"/*; do
            [[ -x $file && ! -d $file && ${file##*/} != jq && ! -e $folder/${file##*/} ]] || continue
            ln -s -- "$file" "$folder/${file##*/}" || return 1
        done
    done
    [[ ! -e $folder/jq ]] || return 1
    printf '#!%s\nPATH=%q exec %q "$@"\n' "$BASH" "$folder" "$web_root/deploy/up.sh" >"$wrapper" &&
        chmod +x -- "$wrapper" || return 1
    launcher=$wrapper
    run_up && ((rc == 1)) && [[ -z $(phase_lines) ]] &&
        [[ $(last_line) == 'The launcher needs the jq command, which is not installed.' ]] &&
        ! grep -Fq "$settings_error" "$output" && ! address_lines &&
        has_no_container postgres && has_no_container openbao && has_no_container server && has_no_container web
}

up_is_idempotent() {
    needs_real_server && setup && safe_model && run_up && ((rc == 0)) || return 1
    local server_before web_before
    server_before=$(inspect_service server '{{.Id}} {{.Image}}') &&
        web_before=$(inspect_service web '{{.Id}} {{.Image}}') &&
        run_up && ((rc == 0)) && website_line &&
        [[ $(inspect_service server '{{.Id}} {{.Image}}') == "$server_before" ]] &&
        [[ $(inspect_service web '{{.Id}} {{.Image}}') == "$web_before" ]]
}

revocation_commits_and_stops_server() {
    run_up && ((rc == 1)) && failed_in_phase server database seal vault images editor &&
        grep -Fxq 'Session revocation committed.' "$output" && grep -Fxq "$password_error" "$output" &&
        [[ $(inspect_service server '{{.State.Status}}') == exited ]]
}

old_cookie_is_refused() {
    rpc GetServer '{}' --cookie "$web_folder/session.cookies" && [[ $http_status == 200 ]] &&
        jq -e '(.signedIn // false) == false' "$web_folder/body" >/dev/null &&
        rpc SignOut '{}' --cookie "$web_folder/session.cookies" && [[ $http_status == 401 ]] &&
        jq -e '.code == "unauthenticated"' "$web_folder/body" >/dev/null
}

up_password_removal_ends_sessions() {
    needs_real_server && setup && safe_model && run_up && ((rc == 0)) || return 1
    url=http://127.0.0.1:$web_port
    sign_in "$url" && signed_in && settings || return 1

    # A password still exported in the shell takes precedence over the file.
    LGTM_WEB_PASSWORD=$web_password run_up && ((rc == 0)) && signed_in || return 1
    local before after
    before=$(cid server) || return 1
    unset LGTM_WEB_PASSWORD
    revocation_commits_and_stops_server && after=$(cid server) && [[ $before != "$after" ]] &&
        settings "$web_password" &&
        run_up && ((rc == 0)) && old_cookie_is_refused || return 1

    # The launcher restarts PostgreSQL, so make it unreachable from the server only.
    sign_in "$url" && signed_in && dc stop postgres >/dev/null && settings || return 1
    local original_files=$COMPOSE_FILE
    cat >"$web_folder/database-unavailable.yaml" <<'EOF_DATABASE'
services:
  server:
    environment:
      LGTM_POSTGRES_HOST: unavailable-postgres.invalid
EOF_DATABASE
    web_fixture_override "$web_folder/database-unavailable.yaml" && safe_model &&
        run_up && ((rc == 1)) && failed_in_phase server database seal vault images editor &&
        grep -Fxq 'Session revocation was not confirmed.' "$output" &&
        ! grep -Fxq 'Session revocation committed.' "$output" &&
        [[ $(inspect_service server '{{.State.Status}}') == exited ]] || return 1
    export COMPOSE_FILE=$original_files
    revocation_commits_and_stops_server && settings "$web_password" &&
        run_up && ((rc == 0)) && old_cookie_is_refused
}

up_keeps_the_password_out_of_its_output() {
    setup && restrict_to_vault || return 1
    local marker option
    marker=$(web_fixture_random 16) || return 1
    printf 'LGTM_WEB_PASSWORD="%s\n' "$marker" >"$COMPOSE_ENV_FILES"
    for option in full vault; do
        local -a args=()
        if [[ $option == vault ]]; then args=(--until vault); fi
        : >"$WEB_TEST_COMPOSE_CALLS"
        run_up "${args[@]}" && ((rc == 2)) && grep -Fxq "$settings_error" "$output" &&
            ! grep -q '^phase ' "$output" && [[ $(<"$output") != *"$marker"* ]] &&
            [[ $(wc -l <"$WEB_TEST_COMPOSE_CALLS") -eq 1 ]] &&
            grep -Eq '^compose( .+)? config (--quiet|-q)$' "$WEB_TEST_COMPOSE_CALLS" || return 1
    done
    : >"$WEB_TEST_COMPOSE_CALLS"
    run_up --remove-password && ((rc == 2)) &&
        grep -Fxq 'usage: deploy/up.sh [--until vault] [--no-build]' "$output" &&
        ! grep -q '^phase ' "$output" && [[ $(<"$output") != *"$marker"* && ! -s $WEB_TEST_COMPOSE_CALLS ]]
}

# A stand-in for Docker on the search path. It renders the real model for every Compose call with
# that call's own options, records the result of WEB_TEST_MODEL_FILTER, and simulates the
# operations that would need a Docker daemon.
model_recording_docker() {
    mkdir -p -- "$web_folder/bin" || return 1
    cat >"$web_folder/bin/docker" <<'EOF_DOCKER'
#!/usr/bin/env bash
set -euo pipefail
if [[ $1 == inspect ]]; then
    printf 'healthy\n'
    exit
fi
[[ $1 == compose ]] || exit 77
shift
options=()
while [[ ${1:-} == -* ]]; do
    case $1 in
        -f|--file|-p|--project-name|--project-directory|--env-file|--profile)
            options+=("$1" "$2")
            shift 2
            ;;
        *=*) options+=("$1"); shift ;;
        *) exit 77 ;;
    esac
done
model=$("$WEB_TEST_DOCKER" compose "${options[@]}" config --format json </dev/null |
    jq -erf "$WEB_TEST_MODEL_FILTER")
printf '%s\n' "$model" >>"$WEB_TEST_COMPOSE_CALLS"
case $1 in
    config) exec "$WEB_TEST_DOCKER" compose "${options[@]}" "$@" ;;
    ps) printf 'fixture-container\n' ;;
    # The web server's copy of its root is the only file that the launcher reads from it.
    exec)
        if [[ " $* " == *' web '* ]]; then
            printf '%s\n' '-----BEGIN CERTIFICATE-----' 'c3RhbmQtaW4=' '-----END CERTIFICATE-----'
        else
            printf 'f\n'
        fi
        ;;
    port)
        IFS=$'\t' read -r project port https_port password_matches <<<"$model"
        case " $* " in
            *' web 8080 '*) printf '127.0.0.1:%s\n' "$port" ;;
            *' web 8443 '*) printf '127.0.0.1:%s\n' "$https_port" ;;
            *) exit 77 ;;
        esac
        ;;
    build|up|run) ;;
    *) exit 77 ;;
esac
EOF_DOCKER
    chmod +x "$web_folder/bin/docker" || return 1
    export PATH=$web_folder/bin:$PATH
}

up_uses_the_working_folder_settings_with_compose_file() {
    setup || return 1
    trap 'rm -rf -- "$web_folder"' EXIT
    local deployment=$web_folder/deploy working=$web_folder/working
    local other_project other_port other_https_port other_password expected published https_published
    other_project=lgtm-s2w-$(web_fixture_random 4) || return 1
    other_port=$(web_fixture_port "$web_port" "$web_https_port") &&
        other_https_port=$(web_fixture_port "$web_port" "$web_https_port" "$other_port") || return 1
    other_password=$(web_fixture_random 16) || return 1
    [[ $other_project != "$web_project" && $other_password != "$web_password" ]] || return 1
    mkdir -- "$deployment" "$working" "$web_folder/bin" || return 1
    cp -- "$web_root"/deploy/{up.sh,stack-prepare.sh,compose.yaml,postgres-init.sql} "$deployment/" || return 1
    (
        umask 077
        printf 'COMPOSE_PROJECT_NAME=%s\nLGTM_WEB_PORT=%s\nLGTM_WEB_HTTPS_PORT=%s\nLGTM_WEB_PASSWORD=%s\n' \
            "$web_project" "$web_port" "$web_https_port" "$web_password" >"$working/.env" &&
        printf 'COMPOSE_PROJECT_NAME=%s\nLGTM_WEB_PORT=%s\nLGTM_WEB_HTTPS_PORT=%s\nLGTM_WEB_PASSWORD=%s\n' \
            "$other_project" "$other_port" "$other_https_port" "$other_password" >"$deployment/.env"
    ) || return 1
    launcher=$deployment/up.sh launch_dir=$working
    export COMPOSE_FILE=../deploy/compose.yaml
    unset COMPOSE_ENV_FILES COMPOSE_PROJECT_NAME

    export WEB_TEST_DOCKER WEB_TEST_MODEL_FILTER WEB_TEST_COMPOSE_CALLS WEB_TEST_EXPECTED_PASSWORD
    WEB_TEST_DOCKER=$(command -v docker) || return 1
    WEB_TEST_MODEL_FILTER=$web_folder/model.jq
    WEB_TEST_COMPOSE_CALLS=$web_folder/compose-calls
    WEB_TEST_EXPECTED_PASSWORD=$web_password
    cat >"$WEB_TEST_MODEL_FILTER" <<'EOF_JQ'
[.name, (.services.web.ports[] | select(.target == 8080) | .published),
    (.services.web.ports[] | select(.target == 8443) | .published),
    (.services.server.environment.LGTM_WEB_PASSWORD == env.WEB_TEST_EXPECTED_PASSWORD)] | @tsv
EOF_JQ
    expected=$(printf '%s\t%s\t%s\ttrue' "$web_project" "$web_port" "$web_https_port")
    if [[ $(cd -- "$working" && dc config --format json 2>/dev/null |
        jq -erf "$WEB_TEST_MODEL_FILTER" 2>/dev/null) != "$expected" ]]; then
        printf '  Direct Compose configuration did not select the working folder settings.\n' >&2
        return 1
    fi

    model_recording_docker || return 1

    if ! run_up || ((rc != 0)) || ! completed_phases "${full_phases[@]}"; then
        printf '  The launcher did not complete its phases with the Compose stand-in.\n' >&2
        return 1
    fi
    published=$(cd -- "$working" && dc port web 8080 2>>"$output") &&
        https_published=$(cd -- "$working" && dc port web 8443 2>>"$output") || return 1
    if [[ ! -s $WEB_TEST_COMPOSE_CALLS ]] || grep -Fvxq -- "$expected" "$WEB_TEST_COMPOSE_CALLS"; then
        printf '  A launcher or port lookup Compose call selected different settings from direct Compose configuration.\n' >&2
        return 1
    fi
    [[ $published == "127.0.0.1:$web_port" && $https_published == "127.0.0.1:$web_https_port" ]] &&
        website_line && https_lines "$web_https_port"
}

# Issue 1663: with COMPOSE_FILE and COMPOSE_ENV_FILES both set, an override that names the
# project decides it for every call, the database helper's included. Without that, the helper
# would read the base file alone and act on its default project.
up_keeps_one_project_with_compose_file_and_settings() {
    setup || return 1
    # The stand-in creates nothing in the daemon, and the fixture's cleanup would call the stand-in.
    trap 'rm -rf -- "$web_folder"' EXIT
    local override=$web_folder/named.yaml expected
    printf 'name: %s\n' "$web_project" >"$override" && web_fixture_override "$override" || return 1
    unset COMPOSE_PROJECT_NAME
    export WEB_TEST_DOCKER WEB_TEST_MODEL_FILTER WEB_TEST_COMPOSE_CALLS WEB_TEST_EXPECTED_PASSWORD
    WEB_TEST_DOCKER=$(command -v docker) || return 1
    WEB_TEST_MODEL_FILTER=$web_folder/model.jq
    WEB_TEST_COMPOSE_CALLS=$web_folder/compose-calls
    WEB_TEST_EXPECTED_PASSWORD=$web_password
    printf '%s\n' '[.name] | @tsv' >"$WEB_TEST_MODEL_FILTER" || return 1
    [[ $(dc config --format json 2>/dev/null | jq -erf "$WEB_TEST_MODEL_FILTER" 2>/dev/null) == "$web_project" ]] ||
        { printf '  Direct Compose configuration did not take the project from the override.\n' >&2; return 1; }
    model_recording_docker || return 1
    run_up && ((rc == 0)) && completed_phases "${full_phases[@]}" ||
        { printf '  The launcher did not complete its phases with the Compose stand-in.\n' >&2; return 1; }
    if [[ ! -s $WEB_TEST_COMPOSE_CALLS ]] || grep -Fvxq -- "$web_project" "$WEB_TEST_COMPOSE_CALLS"; then
        printf '  A Compose call of the launcher or its database helper selected another project.\n' >&2
        return 1
    fi
}

start_up_waiting_for_state_lock() {
    local deadline
    mkdir -m 0700 -- "$LGTM_STACK_STATE_DIR" || return 1
    mkdir -m 0700 -- "$web_folder/launcher-tmp" || return 1
    exec {lock_fd}<"$LGTM_STACK_STATE_DIR" || return 1
    flock --exclusive "$lock_fd" || return 1

    # Close the fixture's lock descriptor in the launcher so it holds only its own lock. The
    # cleanup learns the launcher before a signal can end the case.
    hold_signals
    (cd -- "$launch_dir" && TMPDIR=$web_folder/launcher-tmp exec timeout --kill-after=5 180 "$launcher" --until vault) \
        {lock_fd}<&- >"$output" 2>&1 &
    vault_launcher_pid=$!
    release_signals
    deadline=$((SECONDS + 30))
    # The timeout process owns the launcher's process group. The kernel reports a blocked flock.
    until ps -e -o pgid=,comm=,wchan= |
        awk -v group="$vault_launcher_pid" '
            $1 == group && $2 == "flock" && $3 ~ /lock.*wait/ { waiting = 1 }
            END { exit !waiting }
        '; do
        if ((SECONDS >= deadline)) || ! kill -0 "$vault_launcher_pid" 2>/dev/null; then
            printf '  The launcher did not wait for the fixture state lock.\n' >&2
            return 1
        fi
        sleep 0.05
    done
}

up_cleans_up_settings_when_terminated_while_waiting_for_the_lock() {
    setup && restrict_to_vault || return 1
    local lock_fd launcher_pid snapshot deadline
    start_up_waiting_for_state_lock || return 1
    launcher_pid=$(ps --ppid "$vault_launcher_pid" -o pid= | awk '{print $1}') || return 1
    [[ $launcher_pid =~ ^[1-9][0-9]*$ ]] || return 1
    snapshot=$(find "$web_folder/launcher-tmp" -type f \
        -exec grep -lFx -- "LGTM_WEB_PASSWORD=$web_password" {} +) || return 1
    if [[ -z $snapshot ]]; then
        printf '  The fixture found no private password copy before sending the termination signal.\n' >&2
        return 1
    fi

    # Signal only the launcher. The fixture still holds the state lock.
    kill -TERM "$launcher_pid" || return 1
    deadline=$((SECONDS + 5))
    while kill -0 "$launcher_pid" 2>/dev/null; do
        if ((SECONDS >= deadline)); then
            printf '  The launcher did not exit after process-only termination while the fixture held the state lock.\n' >&2
            return 1
        fi
        sleep 0.05
    done
    wait "$vault_launcher_pid" || true
    vault_launcher_pid=''
    if [[ -e $snapshot || -n $(find "$web_folder/launcher-tmp" -mindepth 1 -print -quit) ]]; then
        printf '  The launcher left its private settings copy after termination.\n' >&2
        return 1
    fi
    exec {lock_fd}<&-
}

up_keeps_changed_settings_password_out_of_its_output() {
    setup && safe_model && restrict_to_vault || return 1
    local lock_fd marker status=0
    marker=$(web_fixture_random 16) || return 1
    start_up_waiting_for_state_lock || return 1
    printf 'LGTM_WEB_PORT=%s\nLGTM_WEB_PASSWORD="%s\n' "$web_port" "$marker" >"$COMPOSE_ENV_FILES" || return 1
    flock --unlock "$lock_fd" || return 1
    exec {lock_fd}<&-
    wait "$vault_launcher_pid" || status=$?
    vault_launcher_pid=''
    if [[ $(<"$output") == *"$marker"* ]]; then
        printf '  The launcher exposed the password from settings changed during the lock wait.\n' >&2
        return 1
    fi
    if ((status != 0)); then
        printf '  The launcher exited with status %d after the fixture released the lock. Expected status 0.\n' "$status" >&2
        return 1
    fi
    if [[ $(last_line) != 'postgres and openbao are healthy' ]]; then
        printf '  The launcher did not print the vault-ready line after the settings edit.\n' >&2
        return 1
    fi
}

# The vault route fixes the HTTPS port as it fixes the plain one. The prepare step makes the
# web server's own state folder, owned by the web user and closed to everyone else.
up_until_vault_needs_no_https_settings() {
    setup && restrict_to_vault || return 1
    printf 'LGTM_WEB_HTTPS_PORT=bad\n' >"$COMPOSE_ENV_FILES"
    run_up --until vault && ((rc == 0)) && completed_phases "${vault_phases[@]}" &&
        [[ $(last_line) == 'postgres and openbao are healthy' ]] || return 1
    : >"$COMPOSE_ENV_FILES"
    LGTM_WEB_HTTPS_PORT=bad run_up --until vault && ((rc == 0)) && completed_phases "${vault_phases[@]}" &&
        [[ $(last_line) == 'postgres and openbao are healthy' ]] &&
        has_no_container server && has_no_container web &&
        [[ $(web_fixture_stat "$LGTM_STACK_STATE_DIR/web") == '10003:10003 700' ]]
}

# The launcher names the HTTPS address and copies the web server's root certificate, and only
# that certificate, to a file that the host user can read. The private key stays inside.
up_prints_the_https_address_and_copies_only_the_root() {
    setup && stand_in_server 'exec caddy respond --listen :8080 ok' && safe_model || return 1
    run_up && ((rc == 0)) && completed_phases "${full_phases[@]}" && healthy web &&
        website_line && https_lines "$web_https_port" && ! grep -Fq 'PRIVATE KEY' "$output" || return 1
    [[ $(web_fixture_stat "$LGTM_STACK_STATE_DIR/web") == '10003:10003 700' ]] || return 1
    local root=$LGTM_STACK_STATE_DIR/web-root.crt files id inside version host
    files=$(find "$LGTM_STACK_STATE_DIR" -mindepth 1 -maxdepth 1 ! -type d -print) &&
        [[ $files == "$root" && -f $root && ! -L $root && -O $root ]] &&
        [[ $(stat -c '%a' -- "$root") =~ ^[46]00$ ]] &&
        [[ $(grep -c -- '^-----BEGIN CERTIFICATE-----$' "$root") == 1 &&
            $(grep -c -- '^-----BEGIN ' "$root") == 1 ]] &&
        ! grep -Fq 'PRIVATE KEY' "$root" || return 1
    id=$(cid web) && inside=$(docker exec "$id" cat /data/caddy/pki/authorities/local/root.crt) &&
        [[ $inside == "$(<"$root")" ]] || return 1
    for host in 127.0.0.1 localhost; do
        version=$(curl --noproxy '*' --silent --show-error --max-time 10 --http2 --cacert "$root" \
            --resolve "localhost:$web_https_port:127.0.0.1" --output "$web_folder/index.html" \
            --write-out '%{http_version}' "https://$host:$web_https_port/") &&
            [[ $version == 2 ]] && grep -Fq 'id="app"' "$web_folder/index.html" || return 1
    done
}

# The stand-in answers the launcher's reads of the web server's root through 'compose exec'.
# The first reads given by $1 fail, odd ones with an error and even ones with nothing; the rest
# reach the web container. With 'all', every read fails. Every other call goes to Docker.
root_read_stand_in() {
    local docker_path
    docker_path=$(command -v docker) || return 1
    export WEB_TEST_DOCKER=$docker_path WEB_TEST_ROOT_READS=$web_folder/root-reads WEB_TEST_ROOT_FAILS=$1
    : >"$WEB_TEST_ROOT_READS" && mkdir -p -- "$web_folder/bin" || return 1
    cat >"$web_folder/bin/docker" <<'EOF_DOCKER'
#!/usr/bin/env bash
if [[ ${1:-} == compose && " $* " == *' exec '* && " $* " == *' web '* &&
    " $* " == *' /data/caddy/pki/authorities/local/root.crt '* ]]; then
    printf 'read\n' >>"$WEB_TEST_ROOT_READS"
    reads=$(wc -l <"$WEB_TEST_ROOT_READS")
    if [[ $WEB_TEST_ROOT_FAILS == all ]] || ((reads <= WEB_TEST_ROOT_FAILS)); then
        if ((reads % 2)); then
            printf 'stand-in: the root is not written yet\n' >&2
            exit 1
        fi
        exit 0
    fi
fi
exec "$WEB_TEST_DOCKER" "$@"
EOF_DOCKER
    chmod +x "$web_folder/bin/docker" || return 1
    export PATH=$web_folder/bin:$PATH
}

root_reads() { wc -l <"$WEB_TEST_ROOT_READS"; }

# The state folder holds the copied root and no other file, and the copy is the web server's root.
holds_the_copied_root() {
    local root=$LGTM_STACK_STATE_DIR/web-root.crt files id inside
    files=$(find "$LGTM_STACK_STATE_DIR" -mindepth 1 -maxdepth 1 ! -type d -print) &&
        [[ $files == "$root" && -f $root && ! -L $root && -s $root ]] &&
        [[ $(grep -c -- '^-----BEGIN CERTIFICATE-----$' "$root") == 1 ]] &&
        id=$(cid web) && inside=$(docker exec "$id" cat /data/caddy/pki/authorities/local/root.crt) &&
        [[ -n $inside && $inside == "$(<"$root")" ]]
}

# A web server whose root is not readable at first: one read errors and one returns nothing.
up_retries_the_root_copy() {
    setup && stand_in_server 'exec caddy respond --listen :8080 ok' && root_read_stand_in 2 || return 1
    run_up && ((rc == 0)) && completed_phases "${full_phases[@]}" && healthy web &&
        [[ $(root_reads) == 3 ]] && holds_the_copied_root &&
        website_line && https_lines "$web_https_port" &&
        ! grep -Fq 'Could not copy the website root certificate.' "$output"
}

# When no read gives the root, the launcher fails with its message, names no certificate path,
# and leaves no copy: neither a partial file nor the copy of an earlier run.
up_fails_when_the_root_cannot_be_copied() {
    setup && stand_in_server 'exec caddy respond --listen :8080 ok' && root_read_stand_in 0 || return 1
    run_up && ((rc == 0)) && holds_the_copied_root || return 1
    export WEB_TEST_ROOT_FAILS=all
    : >"$WEB_TEST_ROOT_READS" || return 1
    run_up && ((rc > 0 && rc < 124)) && (($(root_reads) > 1)) &&
        grep -Fxq 'Could not copy the website root certificate.' "$output" &&
        ! grep -Fq 'web-root.crt' "$output" && ! address_lines &&
        [[ ! -e $LGTM_STACK_STATE_DIR/web-root.crt && ! -L $LGTM_STACK_STATE_DIR/web-root.crt ]] &&
        [[ -z $(find "$LGTM_STACK_STATE_DIR" -mindepth 1 -maxdepth 1 ! -type d -print) ]]
}

settings_assertions=(up_uses_the_working_folder_settings_with_compose_file
    up_keeps_one_project_with_compose_file_and_settings
    up_cleans_up_settings_when_terminated_while_waiting_for_the_lock
    up_keeps_changed_settings_password_out_of_its_output)
assertions=(up_until_vault_needs_no_web_settings up_until_vault_needs_no_https_settings
    up_prints_the_https_address_and_copies_only_the_root up_retries_the_root_copy
    up_fails_when_the_root_cannot_be_copied up_starts_everything_in_order
    up_starts_no_server_before_the_vault up_waits_for_a_slow_server up_stops_on_a_failed_server
    up_names_a_taken_port up_refuses_equal_web_ports up_names_a_missing_jq up_is_idempotent up_password_removal_ends_sessions
    up_keeps_the_password_out_of_its_output
    "${settings_assertions[@]}")

usage() {
    printf 'Usage: %s [--stand-ins] [--parallel] [--case NAME]...\n' "$0" >&2
    exit 2
}

# Each --case names one of the selected cases, which then run alone, in the order given.
parallel=no stand_ins=no
selected=()
while (($#)); do
    case $1 in
        --stand-ins) stand_ins=yes ;;
        --parallel) parallel=yes ;;
        --case) (($# > 1)) || usage; selected+=("$2"); shift ;;
        *) usage ;;
    esac
    shift
done

if [[ $stand_ins == yes ]]; then
    assertions=(up_until_vault_needs_no_web_settings up_until_vault_needs_no_https_settings
        up_prints_the_https_address_and_copies_only_the_root up_retries_the_root_copy
        up_fails_when_the_root_cannot_be_copied up_starts_no_server_before_the_vault
        up_waits_for_a_slow_server up_stops_on_a_failed_server up_names_a_taken_port up_refuses_equal_web_ports
        up_names_a_missing_jq
        up_keeps_the_password_out_of_its_output "${settings_assertions[@]}")
fi
if ((${#selected[@]})); then
    for name in "${selected[@]}"; do
        [[ " ${assertions[*]} " == *" $name "* ]] || usage
    done
    assertions=("${selected[@]}")
fi

# A parallel case ends on a signal through exit, so its EXIT trap removes its fixture. A signal
# to the whole process group and the runner's own signal arrive together, so the first one
# makes the case ignore the rest before the cleanup starts. A signal during the claim of a stack
# slot also ends the claim's running query of the Docker daemon.
run_case() {
    trap 'trap "" HUP INT TERM; test_cancel_daemon_query; exit 129' HUP
    trap 'trap "" HUP INT TERM; test_cancel_daemon_query; exit 130' INT
    trap 'trap "" HUP INT TERM; test_cancel_daemon_query; exit 143' TERM
    "$1"
}

# A signal while the runner starts a case waits until the runner has recorded the case, so the
# signal reaches every case that exists.
runner_signal() {
    if [[ -n $parallel_starting ]]; then
        parallel_held=${parallel_held:-$1}
    else
        stop_cases "$1"
    fi
}

# Pass a signal on to every running case as the terminate signal. The first signal also ends
# the runner, whose EXIT trap waits until each case has removed its fixture. A later signal only
# passes the terminate signal on again.
stop_cases() {
    local pid
    for pid in "${parallel_pids[@]}"; do
        if [[ -n $pid ]]; then kill -TERM "$pid" 2>/dev/null || :; fi
    done
    if [[ -z $parallel_stopping ]]; then
        parallel_stopping=$1
        exit "$1"
    fi
}

# Wait for each case, also when a signal interrupts the wait. Bash keeps the status of a
# collected case, so the loop ends when the case no longer exists.
wait_cases() {
    local pid
    for pid in "${parallel_pids[@]}"; do
        if [[ -n $pid ]]; then
            while kill -0 "$pid" 2>/dev/null; do wait "$pid" 2>/dev/null; done
        fi
    done
    parallel_pids=()
}

# The runner runs in the script's own shell, not in a subshell, so that a signal sent only to
# the script reaches it while it waits. A background case ignores the interrupt signal, so the
# runner passes every signal on as the terminate signal.
parallel_pids=() parallel_stopping='' parallel_logs='' parallel_starting='' parallel_held=''
run_parallel() {
    local start end index status jobs=4
    parallel_logs=$(mktemp -d) || exit 1
    trap 'wait_cases; rm -rf -- "$parallel_logs"' EXIT
    trap 'runner_signal 129' HUP
    trap 'runner_signal 130' INT
    trap 'runner_signal 143' TERM
    if [[ -z ${LGTM_TEST_PORT_POOL:-} ]]; then
        mkdir -- "$parallel_logs/ports" || exit 1
        export LGTM_TEST_PORT_POOL=$parallel_logs/ports
    fi

    for ((start = 0; start < ${#assertions[@]}; start = end)); do
        parallel_pids=()
        for ((end = start; end < ${#assertions[@]} && end - start < jobs; end++)); do
            parallel_starting=yes
            run_case "${assertions[end]}" </dev/null >"$parallel_logs/$end" 2>&1 &
            parallel_pids+=("$!")
            parallel_starting=''
            if [[ -n $parallel_held ]]; then stop_cases "$parallel_held"; fi
        done
        for ((index = start; index < end; index++)); do
            status=0
            wait "${parallel_pids[index-start]}" || status=$?
            # A collected case's process number may be reused, so it gets no more signals.
            parallel_pids[index-start]=''
            cat -- "$parallel_logs/$index" || status=1
            web_check_result "${assertions[index]}" "$status"
        done
    done
    web_finish
}

if [[ $parallel == yes ]]; then
    run_parallel
else
    for assertion in "${assertions[@]}"; do
        web_check "$assertion"
    done
    web_finish
fi
