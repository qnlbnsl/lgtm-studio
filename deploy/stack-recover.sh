#!/usr/bin/env bash
# Start a container of the stack again after Docker gave up on it. Docker restarts a container
# that ended, but it does not try again when that restart failed itself, for example because the
# computer had no free memory. Such a container is stopped and still holds the error of the
# restart. A container that a person stopped holds no error, and it stays stopped.
#
# A stop by a person always wins. A failed container stays down when a person stopped any other
# container of the stack after the failure, because Docker does not record that a stop also meant
# the failed one. The stop of the stack's service ends this script first.
#
# This script never removes, creates, stops or restarts a container. It only starts one that is
# stopped, and connects one to a network that it lost.
set -u -o pipefail
export LC_ALL=C

here=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
project=${COMPOSE_PROJECT_NAME:?} state=${LGTM_STACK_STATE_DIR:?}
interval=15
longest_delay=600
declare -A tries=() next_try=() told=()
stops='' stops_pid=''
stopped_at=0      # the time of the last stop by a person
steady_parts=''   # which containers were up and which were down at the last look

engine() {
    timeout 60 docker "$@"
}

# The networks of each service. The resolved model also holds the website password, so it goes
# to jq only. Compose's own message can hold it too.
expected=$(docker compose -f "$here/compose.yaml" --profile website-port config --format json 2>/dev/null |
    jq -c '.networks as $networks | .services | map_values([.networks // {} | keys[] | $networks[.].name])') &&
    [[ -n $expected ]] || { printf '%s\n' 'The networks of the stack could not be read.' >&2; exit 1; }

# Docker reports a stop when it begins, while the containers still shut down. Its history is short,
# so this script follows the reports.
follow_stops() {
    [[ -z $stops ]] || exec {stops}<&-
    exec {stops}< <(exec docker events --since 60s --filter type=container --filter event=kill \
        --filter "label=com.docker.compose.project=$project" --filter label=com.docker.compose.oneoff=False \
        --format '{{.Time}}' 2>/dev/null)
    stops_pid=$!
}
trap '[[ -z $stops_pid ]] || kill "$stops_pid" 2>/dev/null' EXIT

note_stop() {
    ((stopped_at >= $1)) || stopped_at=$1
}

# This fails when the reports ended, because a stop can have been missed.
read_stops() {
    local time status
    while true; do
        read -r -t 0.2 -u "$stops" time
        status=$?
        ((status <= 128)) || return 0
        ((status == 0)) || return 1
        note_stop "$time"
    done
}

# The first line holds which containers are up and which are down, and the time of the last stop
# that Docker still shows. Then follows one line for each container that needs a look: its kind,
# service, number, name, lost networks, time of the failure and error. The kind is "down" when
# Docker gave up, "cut" when it runs without one of its networks, and "well" when it works.
#
# Docker drops a network from a container when the start failed at that network, so a later start
# alone would bring the container back without it.
read_containers() {
    local ids
    ids=$(engine ps --all --quiet --no-trunc --filter "label=com.docker.compose.project=$project" \
        --filter label=com.docker.compose.oneoff=False 2>/dev/null) || return 1
    [[ -n $ids ]] || return 1
    # shellcheck disable=SC2086
    engine inspect $ids 2>/dev/null | jq -r --argjson expected "$expected" '
        def ended: .State.FinishedAt[:19] + "Z" | fromdate;
        def part: if .State.Status == "exited" and .State.Error != "" then "down"
            elif .State.Status | IN("running", "restarting") then "up" else .State.Status end;
        ["stack", (map(.Id + ":" + part) | sort | join(",")), (map(select(part == "exited") | ended) | max // 0)],
        (.[]
        | .Config.Labels["com.docker.compose.service"] as $service
        | (($expected[$service] // []) - (.NetworkSettings.Networks // {} | keys)) as $lost
        | (if part == "down" then "down"
            elif part == "up" and $lost != [] then "cut"
            elif .State.Status == "running" and (.State.Health.Status // "healthy") == "healthy" then "well"
            else empty end) as $kind
        | [$kind, $service, .Id, (.Name | ltrimstr("/")), ($lost | join(" ") | if . == "" then "-" else . end), ended,
            (.State.Error | gsub("[[:cntrl:]]+"; " ") | if . == "" then "-" else . end)]) | @tsv'
}

# The answer is true when a start cannot undo a stop: no person stopped anything since the failure,
# and the other containers are as they were at the last look.
may_start() {
    local id=$1 failed=$2 rows kind parts stop
    read_stops && rows=$(read_containers) || return 1
    IFS=$'\t' read -r kind parts stop <<<"$rows"
    note_stop "$stop"
    [[ $parts == "$steady_parts" && $parts == *"$id:down"* ]] && ((failed > stopped_at))
}

# A container that keeps restarting takes a network only while its process runs, and Docker waits
# at most one minute between two restarts.
connect() {
    local id=$1 name=$2 service=$3 network=$4 output deadline=$((SECONDS + 65))
    until output=$(engine network connect --alias "$name" --alias "$service" "$network" "$id" 2>&1); do
        if ((SECONDS >= deadline)) ||
            [[ $(engine inspect --format '{{.State.Status}}' "$id" 2>/dev/null) != restarting ]]; then
            printf 'The %s container could not join its network %s: %s\n' "$service" "$network" "$output"
            return 1
        fi
        sleep 0.2 || exit 1
    done
    printf 'The %s container had lost its network %s and joined it again.\n' "$service" "$network"
}

repair() {
    local kind=$1 service=$2 id=$3 name=$4 lost=$5 failed=$6 network output delay
    [[ $kind == cut ]] || may_start "$id" "$failed" || return 0
    tries[$id]=$((${tries[$id]:-0} + 1))
    delay=$((tries[$id] > 6 ? longest_delay : interval << (tries[$id] - 1)))
    next_try[$id]=$((SECONDS + delay))
    if [[ $lost != - ]]; then
        for network in $lost; do
            connect "$id" "$name" "$service" "$network"
        done
        # The connection takes a moment, and a person can stop the stack in it.
        [[ $kind == cut ]] || may_start "$id" "$failed" || return 0
    fi
    [[ $kind == down ]] || return 0
    if output=$(engine start "$id" 2>&1); then
        printf 'The %s container started again at try %s.\n' "$service" "${tries[$id]}"
    else
        printf 'The %s container did not start. The next try follows in %s seconds.\n' "$service" "$delay"
    fi
}

# tell writes a line once for each failure of a container.
tell() {
    [[ ${told[$1]:-} != "$2" ]] || return 0
    told[$1]=$2
    printf '%s\n' "$3"
}

look() {
    local rows kind parts stop service id name lost failed reason lock steady=0
    local -a broken=()
    if [[ -z $stops ]] || ! read_stops; then
        follow_stops
        steady_parts=''
    fi
    # Docker does not answer, or a container went away between the two questions.
    rows=$(read_containers) || { steady_parts=''; return 0; }
    IFS=$'\t' read -r kind parts stop <<<"$rows"
    note_stop "$stop"
    [[ $parts != "$steady_parts" ]] || steady=1
    steady_parts=$parts
    while IFS=$'\t' read -r kind service id name lost failed reason; do
        case $kind in
            well) unset "tries[$id]" "next_try[$id]" ;;
            cut) ((SECONDS < ${next_try[$id]:-0})) || broken+=("$kind"$'\t'"$service"$'\t'"$id"$'\t'"$name"$'\t'"$lost"$'\t'"$failed") ;;
            down)
                tell "$id" "$failed" "The $service container is down, and Docker does not start it again: $reason"
                if ((failed <= stopped_at)); then
                    tell "$id stop" "$failed" "The $service container stays down, because a person stopped a part of the stack after it failed."
                elif ((steady && SECONDS >= ${next_try[$id]:-0})); then
                    broken+=("$kind"$'\t'"$service"$'\t'"$id"$'\t'"$name"$'\t'"$lost"$'\t'"$failed")
                fi
                ;;
        esac
    done <<<"$rows"
    ((${#broken[@]})) || return 0
    # The launcher and the website command hold this lock while they change the stack.
    exec {lock}<"$state" || return 0
    if flock --nonblock "$lock"; then
        for rows in "${broken[@]}"; do
            IFS=$'\t' read -r kind service id name lost failed <<<"$rows"
            repair "$kind" "$service" "$id" "$name" "$lost" "$failed"
        done
    fi
    exec {lock}<&-
}

while true; do
    look
    sleep "$interval" || exit 1
done
