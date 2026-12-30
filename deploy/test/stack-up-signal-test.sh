#!/usr/bin/env bash
# Signal two parallel cases of stack-up.sh while their stacks start, and check that each case
# removes its Compose project, its images and its folder, and that no launcher keeps running.
# The first run sends the interrupt signal to the script only, as a runner that passes it on
# would. The second run sends the terminate signal to the whole process group, as a gate's
# time limit would.
#
# A stand-in for Docker on the cases' search path holds each launcher at its start of OpenBao,
# after PostgreSQL exists, until the launcher receives a signal. Only cancellation releases it,
# so a runner that does not pass the signal on leaves both launchers held. The stand-in also
# holds each case's removal of its project behind a barrier. While both cases wait there, the
# runner must still run, because it waits for its cases' cleanup. Then the check releases the
# barrier and expects the runner to end with nothing left behind.
set -u -o pipefail
export LC_ALL=C

source "$(dirname -- "${BASH_SOURCE[0]}")/web-testlib.sh" || exit 1
web_passed=0 web_failed=0
signal_cases=(up_until_vault_needs_no_web_settings up_until_vault_needs_no_https_settings)
work=''

# The projects whose containers mount a folder of this run. Only those belong to this check.
own_projects() {
    local id project sources
    for id in $(docker ps -aq --filter label=com.docker.compose.project); do
        IFS=$'\t' read -r project sources < <(docker inspect --format \
            '{{index .Config.Labels "com.docker.compose.project"}}{{"\t"}}{{range .Mounts}}{{.Source}} {{end}}' \
            "$id" 2>/dev/null) || continue
        if [[ $project =~ ^lgtm-s2w-[0-9a-f]{8}$ && " $sources" == *" $work/"* ]]; then
            printf '%s\n' "$project"
        fi
    done | sort -u
}

# Processes of this user whose environment names this run's folder, such as an orphaned launcher.
own_processes() {
    local entry pid
    for entry in /proc/[0-9]*/environ; do
        pid=${entry#/proc/}
        pid=${pid%/environ}
        [[ $pid != "$$" && $pid != "$BASHPID" && -O $entry ]] || continue
        if { tr '\0' '\n' <"$entry"; } 2>/dev/null | grep -Fxq -- "TMPDIR=$work/tmp"; then
            printf '%s\n' "$pid"
        fi
    done
}

# Count what one project left behind: containers, networks, volumes and images.
project_leftovers() {
    local project=$1 containers networks volumes images=0 tag
    containers=$(docker ps -aq --filter "label=com.docker.compose.project=$project" | wc -l) &&
        networks=$(docker network ls -q --filter "label=com.docker.compose.project=$project" | wc -l) &&
        volumes=$(docker volume ls -q --filter "label=com.docker.compose.project=$project" | wc -l) ||
        return 1
    for tag in "lgtm-server:$project" "lgtm-runner-artifacts:$project" "lgtm-design-worker:$project" "lgtm-web:$project" "lgtm-editor:$project" "lgtm-review-browser:$project"; do
        if docker image inspect "$tag" >/dev/null 2>&1; then ((images += 1)); fi
    done
    printf '%d %d %d %d\n' "$containers" "$networks" "$volumes" "$images"
}

# Remove whatever this run left, so that a failed check leaves nothing on the host.
remove_leftovers() {
    local pid project tag
    [[ -n $work ]] || return 0
    for pid in $(own_processes); do kill -KILL "$pid" 2>/dev/null || :; done
    for project in $(printf '%s\n' "${seen_projects[@]}" $(own_projects) | sort -u); do
        web_fixture_remove_project "$project" || :
        for tag in "lgtm-server:$project" "lgtm-runner-artifacts:$project" "lgtm-design-worker:$project" "lgtm-web:$project" "lgtm-editor:$project" "lgtm-review-browser:$project"; do
            docker image rm "$tag" >/dev/null 2>&1 || :
        done
    done
    # The state folders hold files of the container users.
    docker run --rm --user 0:0 --network none --volume "$work:/work" --entrypoint sh "$web_caddy" \
        -ec 'find /work -mindepth 1 -depth -delete' >/dev/null 2>&1 || :
    rm -rf -- "$work"
    work=''
}

seen_projects=()
trap 'remove_leftovers' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# The stand-in for Docker. Every call goes on to the real Docker, except two that it holds.
write_docker_stand_in() {
    mkdir -- "$work/bin" "$work/marks" || return 1
    cat >"$work/bin/docker" <<'EOF_DOCKER'
#!/usr/bin/env bash
marks=$SIGNAL_TEST_MARKS
if [[ ${1:-} == compose ]]; then
    up=no openbao=no down=no orphans=no project=${COMPOSE_PROJECT_NAME:-} previous=''
    for arg in "${@:2}"; do
        case $arg in
            up) up=yes ;;
            openbao) openbao=yes ;;
            down) down=yes ;;
            --remove-orphans) orphans=yes ;;
        esac
        [[ $previous == -p ]] && project=$arg
        previous=$arg
    done
    # The launcher's start of OpenBao waits until the launcher is cancelled.
    if [[ $up == yes && $openbao == yes && ! -e $marks/held-$project ]]; then
        trap ': >"$marks/cancelled-$project"; exit 143' HUP INT TERM
        : >"$marks/held-$project"
        for ((tick = 0; tick < 3000; tick++)); do sleep 0.1; done
        exit 1
    fi
    # The case's removal of its project waits at the barrier.
    if [[ $down == yes && $orphans == yes ]]; then
        : >"$marks/cleaning-$project"
        for ((tick = 0; tick < 1200; tick++)); do
            [[ -e $marks/release ]] && break
            sleep 0.1
        done
    fi
fi
exec "$SIGNAL_TEST_DOCKER" "$@"
EOF_DOCKER
    chmod +x -- "$work/bin/docker"
}

# Print the projects that have a mark of the given kind.
marked_projects() {
    find "$work/marks" -maxdepth 1 -name "$1-lgtm-s2w-*" -printf '%f\n' | sed "s/^$1-//" | sort
}

# Wait up to $2 seconds until every project of the run has a mark of kind $1, or print the rest.
wait_for_marks() {
    local kind=$1 deadline=$((SECONDS + $2)) project missing
    while :; do
        missing=''
        for project in "${seen_projects[@]}"; do
            [[ -e $work/marks/$kind-$project ]] || missing+=" $project"
        done
        [[ -z $missing ]] && return 0
        if ((SECONDS >= deadline)); then
            printf '%s\n' "$missing"
            return 1
        fi
        sleep 0.1
    done
}

# $1 is the signal, $2 is "script" or "group".
signal_two_cases() {
    local signal=$1 target=$2 pid pgid deadline start status=0 project counts folders pids missing
    local containers networks volumes images failed=0 docker_path
    # The check runs in a subshell of web_check, so it sets its own exit trap there.
    trap 'remove_leftovers' EXIT
    work=$(mktemp -d) && work=$(cd -- "$work" && pwd -P) && mkdir -- "$work/tmp" || return 1
    seen_projects=()
    docker_path=$(command -v docker) && [[ $docker_path == /* ]] && write_docker_stand_in || return 1
    # Setsid makes the script the leader of a new process group. The default handling of the
    # interrupt signal undoes the ignoring that a background start sets.
    PATH=$work/bin:$PATH SIGNAL_TEST_DOCKER=$docker_path SIGNAL_TEST_MARKS=$work/marks TMPDIR=$work/tmp \
        setsid env --default-signal=INT,QUIT bash "$web_root/deploy/test/stack-up.sh" \
        --parallel --case "${signal_cases[0]}" --case "${signal_cases[1]}" </dev/null >"$work/run.log" 2>&1 &
    pid=$!
    sleep 0.2
    pgid=$(ps -o pgid= -p "$pid" | tr -d ' ')
    if [[ $pgid != "$pid" ]]; then
        printf '  stack-up.sh does not lead its own process group.\n' >&2
        return 1
    fi

    # Signal once both launchers are held, with PostgreSQL started.
    deadline=$((SECONDS + 300))
    while :; do
        mapfile -t seen_projects < <(marked_projects held)
        ((${#seen_projects[@]} >= 2)) && break
        if ((SECONDS >= deadline)) || ! kill -0 "$pid" 2>/dev/null; then
            printf '  The two launchers did not both reach the start of OpenBao.\n' >&2
            sed 's/^/  | /' "$work/run.log" >&2
            return 1
        fi
        sleep 0.1
    done
    folders=$(find "$work/tmp" -mindepth 1 -maxdepth 1 -name 'tmp.*' -type d | wc -l)
    printf '  signal %s to the %s with %d held launchers and %d fixture folders\n' \
        "$signal" "$target" "${#seen_projects[@]}" "$folders"
    if [[ $target == group ]]; then
        kill "-$signal" -- "-$pid" || return 1
    else
        kill "-$signal" "$pid" || return 1
    fi
    start=$SECONDS

    # Each case must stop its launcher and reach the removal of its project. The runner waits
    # for the cleanup of its cases, so it still runs while they wait at the barrier.
    if ! missing=$(wait_for_marks cancelled 60); then
        printf '  These launchers were not cancelled within 60 seconds:%s\n' "$missing" >&2
        failed=1
    elif ! missing=$(wait_for_marks cleaning 60); then
        printf '  These cases did not start their cleanup within 60 seconds:%s\n' "$missing" >&2
        failed=1
    else
        printf '  both launchers cancelled and both cases at the barrier after %d seconds\n' \
            "$((SECONDS - start))"
        sleep 2
        if ! kill -0 "$pid" 2>/dev/null; then
            printf '  stack-up.sh ended while its cases were still cleaning up.\n' >&2
            failed=1
        fi
    fi
    : >"$work/marks/release"
    if ((failed)); then
        sed 's/^/  | /' "$work/run.log" >&2
        remove_leftovers
        return 1
    fi

    # The runner must end once its cases have removed their fixtures.
    deadline=$((SECONDS + 120))
    while kill -0 "$pid" 2>/dev/null; do
        if ((SECONDS >= deadline)); then
            printf '  stack-up.sh did not end within 120 seconds of the release.\n' >&2
            remove_leftovers
            return 1
        fi
        sleep 0.1
    done
    wait "$pid" || status=$?
    printf '  stack-up.sh ended with status %d after %d seconds\n' "$status" "$((SECONDS - start))"
    if ((status < 128)); then
        printf '  stack-up.sh did not end through the signal.\n' >&2
        failed=1
    fi

    # Nothing of the run may remain once the runner has ended.
    pids=$(own_processes)
    if [[ -n $pids ]]; then
        printf '  Processes of the run are still running: %s\n' "$(tr '\n' ' ' <<<"$pids")" >&2
        failed=1
    fi
    for project in "${seen_projects[@]}"; do
        counts=$(project_leftovers "$project") || return 1
        read -r containers networks volumes images <<<"$counts"
        printf '  %s left %d containers, %d networks, %d volumes and %d images\n' \
            "$project" "$containers" "$networks" "$volumes" "$images"
        if ((containers + networks + volumes + images)); then failed=1; fi
    done
    if [[ -n $(find "$work/tmp" -mindepth 1 -maxdepth 1 -print -quit) ]]; then
        printf '  The run left these folders: %s\n' \
            "$(find "$work/tmp" -mindepth 1 -maxdepth 1 -printf '%f ')" >&2
        failed=1
    fi
    if ((failed)); then
        sed 's/^/  | /' "$work/run.log" >&2
    fi
    remove_leftovers
    ((failed == 0))
}

interrupt_to_the_script_cleans_up_both_cases() { signal_two_cases INT script; }
terminate_to_the_group_cleans_up_both_cases() { signal_two_cases TERM group; }

for check in interrupt_to_the_script_cleans_up_both_cases terminate_to_the_group_cleans_up_both_cases; do
    web_check "$check"
done
web_finish
