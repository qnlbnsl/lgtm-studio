#!/usr/bin/env bash
# Watch the containers that Studio cannot work without, for as long as the stack's service runs.
# Docker restarts a container that ends. When a restart itself fails, Docker gives up, and the
# container can lose one of its networks, so that it cannot work after a later start either.
# This script then removes the container and fails. systemd starts the service again, and
# deploy/up.sh creates the container anew and leaves the others running.
set -u -o pipefail
export LC_ALL=C

project=${COMPOSE_PROJECT_NAME:?} state=${LGTM_STACK_STATE_DIR:?}
services=(postgres openbao server web)
interval=15
# Docker waits at most one minute between two restarts of a container.
stopped_checks=5   # a container that stopped with an error, or that is missing
restart_checks=20  # a container that started again and was not healthy since then

declare -A healthy_start=() bad=()

# One line for each container of the stack. A failed restart leaves its reason in Error and keeps
# the status of the earlier end.
read_containers() {
    local ids
    ids=$(timeout 60 docker ps --all --quiet --filter "label=com.docker.compose.project=$project" \
        --filter label=com.docker.compose.oneoff=False 2>/dev/null) || return 1
    [[ -n $ids ]] || return 0
    # shellcheck disable=SC2086
    timeout 60 docker inspect $ids 2>/dev/null | jq -r '.[] | [
        .Config.Labels["com.docker.compose.service"], .Id, .State.Status, .State.ExitCode,
        (.State.Health.Status // "none"), .State.StartedAt,
        (if (.State.Error // "") == "" then "-" else "refused" end)] | join(" ")'
}

# The launcher holds the lock of the state folder while it changes the stack.
launcher_runs() {
    ! flock --shared --nonblock "$state" true
}

give_up() {
    local service=$1 id=$2 what=$3
    printf 'The %s container %s. The service creates it again.\n' "$service" "$what"
    if [[ -n $id ]]; then
        printf 'The last lines of its log:\n'
        timeout 60 docker logs --tail 20 "$id" 2>&1
        timeout 60 docker rm --force "$id" >/dev/null 2>&1
    fi
    exit 1
}

check() {
    local rows service id status code health started refused limit what
    if ! rows=$(read_containers) || launcher_runs; then
        # Docker does not answer or starts, or the stack is being changed.
        bad=()
        return
    fi
    # The whole stack was stopped by hand.
    [[ $rows == *' running '* ]] || { bad=(); return; }
    for service in "${services[@]}"; do
        id='' status='' code='' health='' started='' refused=''
        read -r _ id status code health started refused < <(grep "^$service " <<<"$rows")
        limit=$stopped_checks
        case ${status:-missing}:$code:$refused in
            running:* | restarting:*)
                if [[ $health == healthy ]]; then
                    healthy_start[$service]=$started
                    unset "bad[$service]"
                    continue
                fi
                # A container that only answers slowly still has the start at which it was healthy.
                if [[ $status == running && $started == "${healthy_start[$service]:-$started}" ]]; then
                    unset "bad[$service]"
                    continue
                fi
                limit=$restart_checks what='does not become healthy after a restart' ;;
            exited:0:- | paused:*)
                # Someone stopped it by hand.
                unset "bad[$service]"
                continue ;;
            missing:*) what='is missing' ;;
            *) what="stopped with status $code, and Docker did not start it again" ;;
        esac
        bad[$service]=$((${bad[$service]:-0} + 1))
        ((bad[$service] < limit)) || give_up "$service" "$id" "$what"
    done
}

while true; do
    check
    sleep "$interval"
done
