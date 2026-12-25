#!/usr/bin/env bash
# This suite checks deploy/stack-watch.sh, which lets the stack's service repair a container that
# Docker does not start again. Most cases use stand-ins for docker and sleep. One case shows with
# real containers that Docker gives up after a failed restart, and one case shows with a transient
# user service that systemd then runs the start again. The two skip where the host has no Docker or
# no user manager. No case starts a stack.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
watch=$root/deploy/stack-watch.sh
image='postgres:16.16-alpine@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d'
work=$(mktemp -d) || exit 1
name=lgtm-watch-$$-$RANDOM
passed=0 failed=0 output='' status=0

cleanup() {
    systemctl --user stop "$name.service" >/dev/null 2>&1
    systemctl --user reset-failed "$name.service" >/dev/null 2>&1
    docker rm -f "$name-server" "$name-postgres" >/dev/null 2>&1
    docker network rm "$name-app" "$name-data" >/dev/null 2>&1
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

check() {
    local case=$1 result
    output=''
    "$case"
    result=$?
    case $result in
        0) printf 'PASS [%s]\n' "$case"; ((passed += 1)) ;;
        77) printf 'SKIP [%s] %s\n' "$case" "$output" ;;
        *) printf 'FAIL [%s]\n%s\n' "$case" "$output"; ((failed += 1)) ;;
    esac
}

# The stand-in for docker shows the containers of the file rows/<n>, where n counts the sleeps of
# the watch. The watch ends with status 99 after the last file.
mkdir -p -- "$work/bin" "$work/state" || exit 1
cat >"$work/bin/docker" <<'FAKE'
#!/usr/bin/env bash
rows=$FAKE/rows/$(<"$FAKE/turn")
case $1 in
    ps) [[ ! -e $FAKE/docker-is-away ]] && awk '{print $2}' "$rows" ;;
    inspect) jq -R -n '[inputs | split(" ") | {Config: {Labels: {"com.docker.compose.service": .[0]}}, Id: .[1],
        State: {Status: .[2], ExitCode: (.[3] | tonumber), Health: {Status: .[4]}, StartedAt: .[5],
            Error: (if .[6] == "-" then "" else "a network is missing" end)}}]' "$rows" ;;
    *) printf '%s\n' "$*" >>"$FAKE/calls" ;;
esac
FAKE
cat >"$work/bin/sleep" <<'FAKE'
#!/usr/bin/env bash
turn=$(($(<"$FAKE/turn") + 1))
printf '%s\n' "$turn" >"$FAKE/turn"
[[ -e $FAKE/rows/$turn ]] || kill "$PPID"
FAKE
chmod +x "$work/bin/docker" "$work/bin/sleep" || exit 1

# rows COUNT SERVER appends COUNT checks in which the server has the given state and the others are healthy.
rows() {
    local count=$1 server=$2 service
    while ((count-- > 0)); do
        {
            for service in postgres openbao web; do printf '%s id-%s running 0 healthy first -\n' "$service" "$service"; done
            [[ -z $server ]] || printf 'server id-server %s\n' "$server"
        } >"$FAKE/rows/$next"
        ((next += 1))
    done
}

fresh() {
    FAKE=$(mktemp -d -- "$work/case.XXXXXX") && mkdir -- "$FAKE/rows" && printf '0\n' >"$FAKE/turn" && : >"$FAKE/calls" || return 1
    export FAKE
    next=0
    rows 1 'running 0 healthy first -'
}

run_watch() {
    output=$(PATH=$work/bin:$PATH COMPOSE_PROJECT_NAME=proof LGTM_STACK_STATE_DIR=$work/state timeout 60 "$watch" 2>&1)
    status=$?
}

# The watch removed the server for the next start, and wrote why.
repaired() { run_watch; ((status == 1)) && grep -qx 'rm --force id-server' "$FAKE/calls" && grep -Fq "$1" <<<"$output"; }
# The watch ran to its last check, where the stand-in for sleep ended it.
left_alone() { run_watch; ((status == 143)) && [[ ! -s $FAKE/calls ]]; }

a_container_that_docker_gave_up_is_removed() {
    fresh && rows 5 'exited 1 unhealthy first -' && repaired 'stopped with status 1' &&
        fresh && rows 5 'exited 0 unhealthy first refused' && repaired 'Docker did not start it again' &&
        fresh && rows 5 '' && run_watch
    ((status == 1)) && grep -Fq 'The server container is missing' <<<"$output"
}

a_container_that_comes_back_in_time_is_left_alone() {
    fresh && rows 4 'exited 1 unhealthy first -' && rows 15 'running 0 starting second -' &&
        rows 1 'running 0 healthy second -' && rows 30 'running 0 healthy second -' && left_alone
}

a_container_that_restarts_for_ever_is_removed() {
    fresh || return 1
    local turn
    for turn in {1..10}; do
        rows 1 "running 0 starting start-$turn -" && rows 1 "restarting 1 unhealthy start-$turn -"
    done
    repaired 'does not become healthy after a restart'
}

a_slow_container_is_left_alone() { fresh && rows 60 'running 0 unhealthy first -' && left_alone; }

a_container_that_a_person_stopped_is_left_alone() {
    fresh && rows 30 'exited 0 unhealthy first -' && left_alone || return 1
    # The whole project was stopped by hand.
    fresh && rows 30 '' && sed -i 's/ running 0 / exited 0 /' "$FAKE"/rows/* && left_alone
}

a_change_by_the_launcher_and_a_silent_docker_are_left_alone() {
    local lock
    fresh && rows 30 'exited 1 unhealthy first -' || return 1
    exec {lock}<"$work/state" && flock --exclusive "$lock" || return 1
    left_alone
    local result=$?
    exec {lock}<&-
    ((result == 0)) && : >"$FAKE/docker-is-away" && printf '0\n' >"$FAKE/turn" && left_alone
}

# A network that is gone while the container waits for its restart makes that restart fail.
docker_gives_up_after_a_failed_restart() {
    docker image inspect "$image" >/dev/null 2>&1 || { output='the PostgreSQL image is not on this host'; return 77; }
    local prefix=10.$((192 + RANDOM % 32)).$((RANDOM % 256)) try labels=(--label "com.docker.compose.project=$name" --label com.docker.compose.oneoff=False)
    docker network create --subnet "$prefix.0/28" "$name-app" >/dev/null &&
        docker network create --subnet "$prefix.16/28" "$name-data" >/dev/null &&
        docker run -d --name "$name-postgres" "${labels[@]}" --label com.docker.compose.service=postgres \
            --network "$name-app" --entrypoint sleep "$image" 300 >/dev/null &&
        docker create --name "$name-server" "${labels[@]}" --label com.docker.compose.service=server --restart unless-stopped \
            --network "$name-app" --entrypoint sh "$image" -c 'echo the last words; sleep 1; exit 1' >/dev/null &&
        docker network connect "$name-data" "$name-server" && docker start "$name-server" >/dev/null || { output='the containers did not start'; return 1; }
    for try in {1..600}; do docker network rm "$name-data" >/dev/null 2>&1 && break; done
    mkdir -p -- "$work/quick" && printf '#!/bin/sh\nexec /bin/sleep 0.5\n' >"$work/quick/sleep" && chmod +x "$work/quick/sleep" || return 1
    output=$(PATH=$work/quick:$PATH COMPOSE_PROJECT_NAME=$name LGTM_STACK_STATE_DIR=$work/state timeout 60 \
        bash -c 'source <(sed "s/^services=.*/services=(postgres server)/" "$1")' _ "$watch" 2>&1)
    status=$?
    ((status == 1)) && grep -Fq 'The server container stopped with status 1' <<<"$output" && grep -Fxq 'the last words' <<<"$output" &&
        ! docker inspect "$name-server" >/dev/null 2>&1 && docker inspect "$name-postgres" >/dev/null 2>&1
}

# The unit's own settings, with a stand-in for the launcher.
systemd_runs_the_start_again() {
    systemctl --user show-environment >/dev/null 2>&1 || { output='this user has no systemd user manager'; return 77; }
    fresh && rows 5 'exited 1 unhealthy first -' && rm -- "$FAKE/rows/0" && mv -- "$FAKE/rows/5" "$FAKE/rows/0" || return 1
    local type restart
    type=$(sed -n 's/^Type=//p' "$root/deploy/lgtm-stack.service")
    restart=$(sed -n 's/^Restart=//p' "$root/deploy/lgtm-stack.service")
    cat >"$work/up.sh" <<'FAKE'
#!/usr/bin/env bash
printf 'start\n' >>"$FAKE/starts"
if [[ $(wc -l <"$FAKE/starts") == 2 ]]; then
    printf '0\n' >"$FAKE/turn"
    for row in "$FAKE"/rows/*; do sed -i 's/ exited 1 unhealthy first / running 0 healthy second /' "$row"; done
    printf '#!/bin/sh\nexec /bin/sleep 1\n' >"$FAKE/../bin/sleep"
fi
FAKE
    chmod +x "$work/up.sh" || return 1
    systemd-run --user --quiet --no-block --unit="$name" --property="Type=$type" --property="Restart=$restart" --property=RestartSec=1 \
        --property="ExecStartPre=$work/up.sh" --setenv=FAKE="$FAKE" --setenv=PATH="$work/bin:$PATH" \
        --setenv=COMPOSE_PROJECT_NAME=proof --setenv=LGTM_STACK_STATE_DIR="$work/state" "$watch" || return 1
    local deadline=$((SECONDS + 60))
    until [[ $(cat "$FAKE/starts" 2>/dev/null | wc -l) == 2 && $(systemctl --user is-active "$name.service") == active ]]; do
        ((SECONDS < deadline)) || { output=$(journalctl --user -u "$name.service" --no-pager 2>&1 | tail -n 20); return 1; }
        /bin/sleep 0.2
    done
    /bin/sleep 3
    [[ $(wc -l <"$FAKE/starts") == 2 && $(systemctl --user is-active "$name.service") == active ]] &&
        grep -qx 'rm --force id-server' "$FAKE/calls"
}

check a_container_that_docker_gave_up_is_removed
check a_container_that_comes_back_in_time_is_left_alone
check a_container_that_restarts_for_ever_is_removed
check a_slow_container_is_left_alone
check a_container_that_a_person_stopped_is_left_alone
check a_change_by_the_launcher_and_a_silent_docker_are_left_alone
check docker_gives_up_after_a_failed_restart
check systemd_runs_the_start_again
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
