#!/usr/bin/env bash
# This suite checks deploy/stack-recover.sh, which starts a container of the stack again after
# Docker gave up on it. It uses small real containers in a project of its own, because the suite
# also has to show what Docker keeps and what it loses after a failed restart. It starts no stack
# and no service. It needs Docker, Compose, jq and Python 3.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
image=$(sed -n 's/^x-postgres-image: &postgres-image //p' "$root/deploy/compose.yaml")
work=$(mktemp -d) || exit 1
project=recover-test-$$-$RANDOM
prefix=10.$((192 + RANDOM % 32)).$((RANDOM % 256))
port=$((20000 + RANDOM % 10000))
passed=0 failed=0 watcher='' holder=''
export COMPOSE_PROJECT_NAME=$project LGTM_STACK_STATE_DIR=$work/state

compose() { docker compose -f "$work/deploy/compose.yaml" "$@"; }

cleanup() {
    [[ -z $watcher ]] || kill "$watcher" 2>/dev/null
    [[ -z $holder ]] || kill "$holder" 2>/dev/null
    compose down --timeout 1 >/dev/null 2>&1
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir -p -- "$work/deploy" "$work/state" "$work/flags" || exit 1
# The real script waits longer between two looks.
sed 's/^interval=15$/interval=1/' "$root/deploy/stack-recover.sh" >"$work/deploy/stack-recover.sh"
grep -qx 'interval=1' "$work/deploy/stack-recover.sh" || { printf 'The interval could not be shortened.\n'; exit 1; }
cat >"$work/deploy/compose.yaml" <<YAML
x-part: &part
  image: $image
  restart: unless-stopped
  user: "0:0"
  volumes: ["$work/flags:/flags:ro"]
  # The process ends with an error while its flag exists.
  entrypoint: ["sh", "-c", "trap '[ ! -e /flags/slow ] || sleep 6; exit 0' INT TERM; while [ ! -e /flags/\$\$PART ]; do sleep 0.1; done; exit 1"]
services:
  postgres:
    <<: *part
    environment: {PART: postgres}
    networks: [data]
  editor:
    <<: *part
    environment: {PART: editor}
    networks: [app]
  server:
    <<: *part
    environment: {PART: server}
    networks: [app, data]
    ports: ["127.0.0.1:$port:80"]
  website-port:
    <<: *part
    profiles: [website-port]
    networks: [app]
networks:
  app: {ipam: {config: [{subnet: "$prefix.0/28"}]}}
  data: {ipam: {config: [{subnet: "$prefix.16/28"}]}}
YAML

state_of() { docker inspect --format "$2" "$(compose ps --all --quiet "$1")"; }
status() { state_of "$1" '{{.State.Status}}'; }
identity() { state_of "$1" '{{.Id}} {{.State.StartedAt}}'; }
networks() { state_of "$1" '{{range $name, $_ := .NetworkSettings.Networks}}{{$name}} {{end}}'; }

# within SECONDS COMMAND... waits until the command succeeds.
within() {
    local deadline=$((SECONDS + $1))
    shift
    until "$@"; do
        ((SECONDS < deadline)) || return 1
        sleep 0.2
    done
}

fresh() {
    stop_watcher
    release_port
    rm -f -- "$work"/flags/*
    compose down --timeout 1 >/dev/null 2>&1
    compose up -d >/dev/null 2>&1 || { printf 'The containers did not start.\n'; return 1; }
}

start_watcher() {
    bash "$work/deploy/stack-recover.sh" >"$work/log" 2>&1 </dev/null &
    watcher=$!
}

stop_watcher() {
    [[ -n $watcher ]] || return 0
    kill "$watcher" 2>/dev/null
    wait "$watcher" 2>/dev/null
    watcher=''
}

release_port() {
    [[ -n $holder ]] || return 0
    kill "$holder" 2>/dev/null
    wait "$holder" 2>/dev/null
    holder=''
}

gave_up() { [[ $(state_of "$1" '{{.State.Status}} {{ne .State.Error ""}}') == 'exited true' ]]; }
is() { [[ $(status "$1") == "$2" ]]; }

# Another program takes the server's port while Docker waits to restart it.
break_server() {
    python3 -c '
import socket, sys, time
while True:
    listener = socket.socket()
    listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        listener.bind(("127.0.0.1", int(sys.argv[1])))
        listener.listen()
        break
    except OSError:
        time.sleep(0.005)
time.sleep(600)' "$port" &
    holder=$!
    : >"$work/flags/server"
    within 30 gave_up server || { printf 'Docker did not give up on the server.\n'; return 1; }
    rm -f -- "$work/flags/server"
}

# The networks of the server before the failure, in the order of Docker.
both() { [[ $(networks server) == "${project}_app ${project}_data " ]]; }
reachable() { compose exec -T postgres getent hosts server >/dev/null; }

docker_gives_up_and_the_server_comes_back() {
    fresh || return 1
    local server postgres editor
    server=$(state_of server '{{.Id}}') postgres=$(identity postgres) editor=$(identity editor)
    break_server || return 1
    both && { printf 'Docker kept every network, so this case shows less than it should.\n'; return 1; }
    start_watcher
    # The cause is still there. The tries become rarer, and each one names the cause.
    sleep 8
    gave_up server && grep -Fq 'address already in use' "$work/log" || return 1
    local tries
    tries=$(grep -c 'The server container did not start' "$work/log")
    ((tries >= 2 && tries <= 4)) || { printf '%s tries in 8 seconds\n' "$tries"; return 1; }
    release_port
    within 30 is server running && within 10 grep -q 'The server container started again' "$work/log" || return 1
    both && reachable && [[ $(state_of server '{{.Id}}') == "$server" ]] || return 1
    [[ $(identity postgres) == "$postgres" && $(identity editor) == "$editor" ]] || return 1
    # A container that works again is left alone.
    server=$(identity server)
    sleep 3
    [[ $(identity server) == "$server" ]]
}

a_container_that_a_person_stopped_stays_stopped() {
    fresh && compose stop --timeout 1 editor >/dev/null 2>&1 && sleep 1.1 && break_server || return 1
    release_port
    start_watcher
    within 30 is server running && sleep 3 && is editor exited && ! grep -q editor "$work/log"
}

a_stack_that_a_person_stopped_stays_stopped() {
    fresh || return 1
    start_watcher
    compose stop --timeout 1 >/dev/null 2>&1
    sleep 3
    is server exited && is postgres exited && is editor exited || return 1
    # Docker had given up on the server before the person stopped the rest.
    fresh && break_server || return 1
    release_port
    sleep 1
    compose stop --timeout 1 >/dev/null 2>&1
    start_watcher
    sleep 4
    gave_up server && is postgres exited && is editor exited && stays_down_and_says_so
}

stays_down_and_says_so() {
    ! grep -q 'started again' "$work/log" && [[ $(grep -c 'server container stays down, because a person' "$work/log") == 1 ]]
}

# The other containers take six seconds to end, so they still run when the recovery looks.
a_stop_in_progress_wins() {
    local stopping watcher_first
    for watcher_first in yes no; do
        fresh && : >"$work/flags/slow" && break_server || return 1
        [[ $watcher_first == no ]] || { start_watcher; sleep 1; }
        compose stop --timeout 20 >/dev/null 2>&1 &
        stopping=$!
        sleep 1
        is editor running && is postgres running || { printf 'The stop was over too soon.\n'; return 1; }
        release_port
        [[ $watcher_first == yes ]] || start_watcher
        wait "$stopping"
        sleep 2
        gave_up server && is editor exited && is postgres exited && stays_down_and_says_so || return 1
    done
    # The start of one part does not release the others, also when no stopped part is left.
    compose start editor >/dev/null 2>&1 && sleep 4 && gave_up server || return 1
    compose start postgres >/dev/null 2>&1 && sleep 4 && gave_up server && stays_down_and_says_so
}

# The stop comes after the look and before the start.
a_stop_just_before_the_start_wins() {
    fresh && break_server || return 1
    release_port
    local docker
    docker=$(command -v docker)
    mkdir -p -- "$work/bin" && cat >"$work/bin/docker" <<FAKE && chmod 0755 "$work/bin/docker" || return 1
#!/bin/sh
[ "\$1 \$2" != "network connect" ] || "$docker" stop --time 1 "$(compose ps --quiet editor)" >/dev/null
exec "$docker" "\$@"
FAKE
    PATH=$work/bin:$PATH start_watcher
    within 20 is editor exited && sleep 4 && gave_up server && stays_down_and_says_so
}

# A part that ends again and again for want of the failed one does not hold the recovery up.
a_restarting_part_does_not_block_the_recovery() {
    fresh && break_server && : >"$work/flags/editor" || return 1
    release_port
    start_watcher
    within 30 is server running
}

# After a failure of everything no container runs, and still no person stopped the stack.
the_whole_stack_comes_back() {
    fresh && compose stop --timeout 1 editor postgres >/dev/null 2>&1 && sleep 1.1 && break_server || return 1
    release_port
    start_watcher
    within 30 is server running && is postgres exited
}

# A restart of Docker starts such a container without the network that it lost.
a_running_container_gets_its_network_back() {
    fresh && break_server || return 1
    release_port
    docker start "$(compose ps --all --quiet server)" >/dev/null && ! both || return 1
    local server
    server=$(identity server)
    start_watcher
    within 20 both && reachable && [[ $(identity server) == "$server" ]] || return 1

    # The same with a server that ends again and again, because it cannot reach its database.
    fresh && break_server || return 1
    release_port
    : >"$work/flags/server"
    docker start "$(compose ps --all --quiet server)" >/dev/null && sleep 3 && ! both || return 1
    start_watcher
    within 70 both
}

the_launcher_is_not_disturbed() {
    fresh && break_server || return 1
    release_port
    flock --exclusive "$work/state" sleep 5 &
    sleep 0.5
    start_watcher
    sleep 3
    gave_up server && within 20 is server running
}

check() {
    if "$1"; then
        printf 'PASS [%s]\n' "$1"
        ((passed += 1))
    else
        printf 'FAIL [%s]\n' "$1"
        sed 's/^/    /' "$work/log" 2>/dev/null
        ((failed += 1))
    fi
    : >"$work/log"
}

check docker_gives_up_and_the_server_comes_back
check a_container_that_a_person_stopped_stays_stopped
check a_stack_that_a_person_stopped_stays_stopped
check a_stop_in_progress_wins
check a_stop_just_before_the_start_wins
check a_restarting_part_does_not_block_the_recovery
check the_whole_stack_comes_back
check a_running_container_gets_its_network_back
check the_launcher_is_not_disturbed
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
