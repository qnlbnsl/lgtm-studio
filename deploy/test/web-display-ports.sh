#!/usr/bin/env bash
# This suite starts the web server through deploy/web-start.sh with two display ports and two plain
# display ports, beside an upstream that names the display port it answers on.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
caddy=caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
work=$(mktemp -d) || exit 1
project=lgtm-s2d-${work##*.}
project=${project,,}
web=$project-web
server=$project-server
network=$project-net
security=(--user 10003:10003 --read-only --cap-drop ALL --security-opt no-new-privileges:true
    --tmpfs /tmp -e XDG_DATA_HOME=/tmp -e XDG_CONFIG_HOME=/tmp)
passed=0
failed=0

cleanup() {
    docker rm -fv "$web" "$server" "$project-short" >/dev/null 2>&1 || true
    docker network rm "$network" >/dev/null 2>&1 || true
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

check() {
    local name=$1
    if "$name"; then
        printf 'PASS [%s]\n' "$name"
        ((passed += 1))
    else
        printf 'FAIL [%s]\n' "$name"
        ((failed += 1))
    fi
}

# start_web runs the web image's start script in the pinned Caddy image.
start_web() {
    local name=$1 plain=$2
    shift 2
    docker run -d --name "$name" --network "$network" "$@" "${security[@]}" \
        -e LGTM_DISPLAY_PORTS=8790-8791 -e LGTM_DISPLAY_PLAIN_PORTS="$plain" \
        -v "$root/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
        -v "$root/deploy/web-start.sh:/usr/local/bin/web-start.sh:ro" \
        "$caddy" /bin/sh /usr/local/bin/web-start.sh >/dev/null
}

setup() {
    cat >"$work/upstream.Caddyfile" <<'UPSTREAM'
{
	admin off
	auto_https off
	persist_config off
}

http://:8790 {
	respond "display 8790 host={http.request.host}"
}

http://:8791 {
	respond "display 8791 host={http.request.host}"
}
UPSTREAM
    docker network create "$network" >/dev/null &&
        docker run -d --name "$server" --network "$network" --network-alias server "${security[@]}" \
            -v "$work/upstream.Caddyfile:/etc/caddy/Caddyfile:ro" "$caddy" >/dev/null &&
        start_web "$web" 8810-8811 --publish 127.0.0.1::8810 --publish 127.0.0.1::8811 || return 1
    local deadline=$((SECONDS + 15))
    until plain_request 8810 studio.example.test 2>/dev/null; do
        ((SECONDS < deadline)) || return 1
        sleep 0.2
    done
}

# plain_request sends a request to the published plain display port with the given host name.
plain_request() {
    local container_port=$1 host=$2 published
    published=$(docker port "$web" "$container_port/tcp") || return 1
    [[ $published == 127.0.0.1:* ]] || return 1
    curl --noproxy '*' --silent --show-error --max-time 3 --fail --output "$work/body" \
        --header "Host: $host:${published##*:}" "http://127.0.0.1:${published##*:}/"
}

plain_ports_reach_their_display_ports_in_order() {
    plain_request 8810 studio.example.test && [[ $(cat "$work/body") == 'display 8790 host=studio.example.test' ]] &&
        plain_request 8811 192.0.2.10 && [[ $(cat "$work/body") == 'display 8791 host=192.0.2.10' ]]
}

plain_ports_answer_every_host_name() {
    plain_request 8810 localhost && [[ $(cat "$work/body") == 'display 8790 host=localhost' ]] &&
        plain_request 8810 lgtm.test && [[ $(cat "$work/body") == 'display 8790 host=lgtm.test' ]]
}

a_short_or_overlapping_plain_range_is_refused() {
    refused 8810-8810 && refused 8791-8792
}

refused() {
    docker rm -fv "$project-short" >/dev/null 2>&1
    start_web "$project-short" "$1" || return 1
    local deadline=$((SECONDS + 15)) state
    until state=$(docker inspect -f '{{.State.Status}} {{.State.ExitCode}}' "$project-short") &&
        [[ $state == exited* ]]; do
        ((SECONDS < deadline)) || return 1
        sleep 0.2
    done
    [[ $state == 'exited 1' ]] && docker logs "$project-short" 2>&1 | grep -qx 'Invalid plain display port range.'
}

if ! setup; then
    printf 'FAIL [setup]\n'
    docker logs "$web" 2>&1 | tail -5
    exit 1
fi
check plain_ports_reach_their_display_ports_in_order
check plain_ports_answer_every_host_name
check a_short_or_overlapping_plain_range_is_refused
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
