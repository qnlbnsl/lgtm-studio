#!/usr/bin/env bash
# Start a container of the stack again after Docker gave up on it. Docker restarts a container
# that ended, but it does not try again when that restart failed itself, for example because the
# computer had no free memory. Such a container is stopped and still holds the error of the
# restart. A container that a person stopped holds no error, and it stays stopped.
# This script never removes, creates, stops or restarts a container. It only starts one that is
# stopped, and connects one to a network that it lost.
set -u -o pipefail
export LC_ALL=C

here=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
project=${COMPOSE_PROJECT_NAME:?} state=${LGTM_STACK_STATE_DIR:?}
interval=15
longest_delay=600
declare -A tries=() next_try=()

engine() {
    timeout 60 docker "$@"
}

# The networks of each service. The resolved model also holds the website password, so it goes
# to jq only. Compose's own message can hold it too.
expected=$(docker compose -f "$here/compose.yaml" --profile website-port config --format json 2>/dev/null |
    jq -c '.networks as $networks | .services | map_values([.networks // {} | keys[] | $networks[.].name])') &&
    [[ -n $expected ]] || { printf '%s\n' 'The networks of the stack could not be read.' >&2; exit 1; }

# One line for each container of the stack that needs a look: its kind, service, number, name,
# lost networks and error. The kind is "down" when Docker gave up, "cut" when it runs without one
# of its networks, and "well" when it works.
#
# Docker drops a network from a container when the start failed at that network, so a later start
# alone would bring the container back without it.
#
# When nothing runs and a person stopped a container after the failure, the person stopped the
# whole stack. Docker keeps the error of a container that was already down at that moment.
read_containers() {
    local ids
    ids=$(engine ps --all --quiet --no-trunc --filter "label=com.docker.compose.project=$project" \
        --filter label=com.docker.compose.oneoff=False 2>/dev/null) || return 1
    [[ -n $ids ]] || return 0
    # shellcheck disable=SC2086
    engine inspect $ids 2>/dev/null | jq -r --argjson expected "$expected" '
        any(.[]; .State.Status | IN("running", "restarting", "paused")) as $alive
        | ([.[] | select(.State.Status == "exited" and .State.Error == "") | .State.FinishedAt[:19]] | max // "") as $stopped
        | .[]
        | .Config.Labels["com.docker.compose.service"] as $service
        | (($expected[$service] // []) - (.NetworkSettings.Networks // {} | keys)) as $lost
        | (if .State.Status == "exited" and .State.Error != "" and ($alive or .State.FinishedAt[:19] > $stopped) then "down"
            elif (.State.Status | IN("running", "restarting")) and $lost != [] then "cut"
            elif .State.Status == "running" and (.State.Health.Status // "healthy") == "healthy" then "well"
            else empty end) as $kind
        | [$kind, $service, .Id, (.Name | ltrimstr("/")), ($lost | join(" ") | if . == "" then "-" else . end),
            (.State.Error | gsub("[[:cntrl:]]+"; " ") | if . == "" then "-" else . end)] | @tsv'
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
    local kind=$1 service=$2 id=$3 name=$4 lost=$5 reason=$6 network output delay
    ((SECONDS >= ${next_try[$id]:-0})) || return 0
    tries[$id]=$((${tries[$id]:-0} + 1))
    delay=$((tries[$id] > 6 ? longest_delay : interval << (tries[$id] - 1)))
    if [[ $kind == down ]]; then
        printf 'The %s container is down, and Docker does not start it again: %s\n' "$service" "$reason"
    fi
    if [[ $lost != - ]]; then
        for network in $lost; do
            connect "$id" "$name" "$service" "$network"
        done
    fi
    if [[ $kind == down ]]; then
        if output=$(engine start "$id" 2>&1); then
            printf 'The %s container started again at try %s.\n' "$service" "${tries[$id]}"
        else
            printf 'The %s container did not start. The next try follows in %s seconds.\n' "$service" "$delay"
        fi
    fi
    next_try[$id]=$((SECONDS + delay))
}

look() {
    local rows row kind service id name lost reason lock broken=0
    # Docker does not answer, or a container went away between the two questions.
    rows=$(read_containers) || return 0
    while IFS=$'\t' read -r kind service id name lost reason; do
        case $kind in
            well) unset "tries[$id]" "next_try[$id]" ;;
            down | cut) ((SECONDS < ${next_try[$id]:-0})) || broken=1 ;;
        esac
    done <<<"$rows"
    ((broken)) || return 0
    # The launcher and the website command hold this lock while they change the stack.
    exec {lock}<"$state" || return 0
    if flock --nonblock "$lock" && rows=$(read_containers); then
        while IFS=$'\t' read -r -u 3 kind service id name lost reason; do
            case $kind in
                down | cut) repair "$kind" "$service" "$id" "$name" "$lost" "$reason" ;;
            esac
        done 3<<<"$rows"
    fi
    exec {lock}<&-
}

while true; do
    look
    sleep "$interval" || exit 1
done
