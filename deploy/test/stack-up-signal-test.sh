#!/usr/bin/env bash
# Signal two parallel cases of stack-up.sh while their stacks start, and check that each case
# removes its Compose project, its images and its folder, and that no launcher keeps running.
# The first run sends the interrupt signal to the script only, as a runner that passes it on
# would. The second run sends the terminate signal to the whole process group, as a gate's
# time limit would.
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
    for tag in "lgtm-server:$project" "lgtm-web:$project"; do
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
        for tag in "lgtm-server:$project" "lgtm-web:$project"; do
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

# $1 is the signal, $2 is "script" or "group".
signal_two_cases() {
    local signal=$1 target=$2 pid pgid deadline start status=0 project counts folders pids
    local containers networks volumes images failed=0
    # The check runs in a subshell of web_check, so it sets its own exit trap there.
    trap 'remove_leftovers' EXIT
    work=$(mktemp -d) && work=$(cd -- "$work" && pwd -P) && mkdir -- "$work/tmp" || return 1
    seen_projects=()
    # Setsid makes the script the leader of a new process group. The default handling of the
    # interrupt signal undoes the ignoring that a background start sets.
    TMPDIR=$work/tmp setsid env --default-signal=INT,QUIT bash "$web_root/deploy/test/stack-up.sh" \
        --parallel --case "${signal_cases[0]}" --case "${signal_cases[1]}" </dev/null >"$work/run.log" 2>&1 &
    pid=$!
    sleep 0.2
    pgid=$(ps -o pgid= -p "$pid" | tr -d ' ')
    if [[ $pgid != "$pid" ]]; then
        printf '  stack-up.sh does not lead its own process group.\n' >&2
        return 1
    fi

    # Signal once both cases have containers, while their launchers start the stacks.
    deadline=$((SECONDS + 300))
    while :; do
        mapfile -t seen_projects < <(own_projects)
        ((${#seen_projects[@]} >= 2)) && break
        if ((SECONDS >= deadline)) || ! kill -0 "$pid" 2>/dev/null; then
            printf '  The two cases did not both start containers.\n' >&2
            sed 's/^/  | /' "$work/run.log" >&2
            return 1
        fi
        sleep 0.5
    done
    folders=$(find "$work/tmp" -mindepth 1 -maxdepth 1 -name 'tmp.*' -type d | wc -l)
    printf '  signal %s to the %s with %d projects and %d fixture folders in flight\n' \
        "$signal" "$target" "${#seen_projects[@]}" "$folders"
    if [[ $target == group ]]; then
        kill "-$signal" -- "-$pid" || return 1
    else
        kill "-$signal" "$pid" || return 1
    fi
    start=$SECONDS

    # The runner must wait for its cases' cleanup and then end.
    deadline=$((SECONDS + 180))
    while kill -0 "$pid" 2>/dev/null; do
        if ((SECONDS >= deadline)); then
            printf '  stack-up.sh did not end within 180 seconds of the signal.\n' >&2
            return 1
        fi
        sleep 0.5
    done
    wait "$pid" || status=$?
    printf '  stack-up.sh ended with status %d after %d seconds\n' "$status" "$((SECONDS - start))"
    if ((status < 128)); then
        printf '  stack-up.sh did not end through the signal.\n' >&2
        failed=1
    fi
    # A runner that does not pass the signal on lets its cases run to their end and report.
    if grep -Eq '^(PASS|FAIL) \[' "$work/run.log"; then
        printf '  A case ran to its end after the signal.\n' >&2
        failed=1
    fi

    # An orphaned launcher could still create containers, so look again after a pause.
    sleep 15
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
