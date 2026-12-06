#!/usr/bin/env bash
# This suite checks the public name of the stack (sprint 10, item X10-1). The web rules run twice,
# once with LGTM_WEB_PUBLIC_ORIGIN set and once with it empty, in front of an upstream that echoes
# the host it sees. Compose's rendered settings show the origin in the server's list.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
caddy=caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
public_origin=https://studio.example.net:9443
work=$(mktemp -d) || exit 1
project=lgtm-s10x-${work##*.}
project=${project,,}
server=$project-server
named=$project-named
plain=$project-plain
network=$project-net
security=(--user 10003:10003 --read-only --cap-drop ALL --security-opt no-new-privileges:true
    --tmpfs /tmp -e XDG_DATA_HOME=/tmp -e XDG_CONFIG_HOME=/tmp)
passed=0
failed=0
status=''
version=''

cleanup() {
    docker rm -fv "$named" "$plain" "$server" >/dev/null 2>&1 || true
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

# published CONTAINER PORT prints the loopback port that Docker chose for the container's port.
published() {
    local address
    address=$(docker port "$1" "$2/tcp") || return 1
    [[ $address == 127.0.0.1:* ]] || return 1
    printf '%s' "${address##*:}"
}

# plain_request PORT HOST METHOD PATH sends a request to the plain listener with the Host header.
plain_request() {
    status=$(curl --noproxy '*' --silent --show-error --max-time 3 --request "$3" \
        --header "Host: $2" --output "$work/body" --write-out '%{http_code}' \
        "http://127.0.0.1:$1$4")
}

# secure_request PORT HOST METHOD PATH sends a request to the HTTPS listener without a server
# name, as a proxy does that forwards to the loopback address, with the Host header of the browser.
secure_request() {
    local answer
    answer=$(curl --noproxy '*' --silent --show-error --max-time 3 --http2 --insecure \
        --request "$3" --header "Host: $2" --output "$work/body" \
        --write-out '%{http_code} %{http_version}' "https://127.0.0.1:$1$4") || return 1
    status=${answer% *}
    version=${answer#* }
}

setup() {
    mkdir -p -- "$work/site" &&
        printf '<!doctype html><div id="app"></div>\n' >"$work/site/index.html" &&
        chmod -R a+rX -- "$work" || return 1
    cat >"$work/upstream.Caddyfile" <<'UPSTREAM' || return 1
{
	admin off
	auto_https off
	persist_config off
	servers {
		protocols h1 h2c
	}
}

http://:8080 {
	respond "{method} {path} host={http.request.host}"
}
UPSTREAM
    docker network create "$network" >/dev/null &&
        docker run -d --name "$server" --network "$network" --network-alias server "${security[@]}" \
            -v "$work/upstream.Caddyfile:/etc/caddy/Caddyfile:ro" "$caddy" >/dev/null || return 1
    local web origin
    for web in "$named" "$plain"; do
        origin=''
        [[ $web == "$named" ]] && origin=$public_origin
        docker run -d --name "$web" --network "$network" --publish 127.0.0.1::8080 \
            --publish 127.0.0.1::8443 "${security[@]}" -e LGTM_WEB_PUBLIC_ORIGIN="$origin" \
            -v "$root/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" -v "$work/site:/srv/site:ro" \
            "$caddy" >/dev/null || return 1
    done
    named_port=$(published "$named" 8080) && named_https=$(published "$named" 8443) &&
        plain_port=$(published "$plain" 8080) && plain_https=$(published "$plain" 8443) || return 1
    local deadline=$((SECONDS + 15))
    until plain_request "$named_port" 127.0.0.1 GET / 2>/dev/null && [[ $status == 200 ]] &&
        plain_request "$plain_port" 127.0.0.1 GET / 2>/dev/null && [[ $status == 200 ]] &&
        secure_request "$named_https" 127.0.0.1 GET / 2>/dev/null &&
        secure_request "$plain_https" 127.0.0.1 GET / 2>/dev/null &&
        docker exec "$server" wget -q -T 2 -O /dev/null http://127.0.0.1:8080/probe-ready; do
        ((SECONDS < deadline)) || return 1
        sleep 0.2
    done
}

# The public host name, with and without the proxy's port, is served on the plain listener, and
# a contract call reaches the server with that host.
public_name_served_on_the_plain_listener() {
    local host
    for host in studio.example.net studio.example.net:9443; do
        plain_request "$named_port" "$host" GET / && [[ $status == 200 ]] &&
            grep -Fq 'id="app"' "$work/body" || return 1
    done
    plain_request "$named_port" studio.example.net:9443 POST /lgtm.v1.SessionService/GetServer &&
        [[ $status == 200 ]] &&
        [[ $(cat "$work/body") == 'POST /lgtm.v1.SessionService/GetServer host=studio.example.net' ]]
}

public_name_served_on_the_https_listener() {
    secure_request "$named_https" studio.example.net:9443 GET / &&
        [[ $status == 200 && $version == 2 ]] && grep -Fq 'id="app"' "$work/body" &&
        secure_request "$named_https" studio.example.net POST /lgtm.v1.SessionService/GetServer &&
        [[ $status == 200 && $version == 2 ]] &&
        [[ $(cat "$work/body") == 'POST /lgtm.v1.SessionService/GetServer host=studio.example.net' ]]
}

loopback_names_still_served() {
    local host
    for host in 127.0.0.1 localhost '[::1]'; do
        plain_request "$named_port" "$host" GET / && [[ $status == 200 ]] || return 1
    done
    secure_request "$named_https" localhost GET / && [[ $status == 200 ]]
}

# Over HTTPS, other names are refused, because the stack's certificate names only its own hosts.
# Plain HTTP serves every name of the local network, decided on 2026-12-06.
other_names_refused_with_421_over_https() {
    local host
    for host in evil.example.com studio.example.ne xstudio.example.net studio.example.net.evil.test \
        www.example.net; do
        plain_request "$named_port" "$host" GET / && [[ $status == 200 ]] &&
            secure_request "$named_https" "$host" GET / && [[ $status == 421 ]] || return 1
    done
}

empty_setting_refuses_the_public_name_over_https() {
    plain_request "$plain_port" studio.example.net GET / && [[ $status == 200 ]] &&
        secure_request "$plain_https" studio.example.net GET / && [[ $status == 421 ]] &&
        plain_request "$plain_port" localhost GET / && [[ $status == 200 ]]
}

# compose_value FILE SERVICE NAME prints one environment value of Compose's rendered settings.
compose_value() {
    COMPOSE_ENV_FILES=$1 LGTM_STACK_STATE_DIR=$work/state \
        docker compose -f "$root/deploy/compose.yaml" -p "$project" config --format json |
        jq -r --arg service "$2" --arg name "$3" '.services[$service].environment[$name] // ""'
}

compose_lists_the_public_origin() {
    printf 'LGTM_WEB_PASSWORD=x\nLGTM_WEB_HTTPS_PORT=8788\nLGTM_WEB_PUBLIC_ORIGIN=%s\n' \
        "$public_origin" >"$work/named.env" &&
        printf 'LGTM_WEB_PASSWORD=x\nLGTM_WEB_HTTPS_PORT=8788\nLGTM_WEB_PUBLIC_ORIGIN=\n' >"$work/plain.env" ||
        return 1
    local loopback=https://127.0.0.1:8788,https://localhost:8788
    [[ $(compose_value "$work/named.env" server LGTM_ALLOWED_ORIGINS) == "$loopback,$public_origin" ]] &&
        [[ $(compose_value "$work/named.env" web LGTM_WEB_PUBLIC_ORIGIN) == "$public_origin" ]] &&
        [[ $(compose_value "$work/plain.env" server LGTM_ALLOWED_ORIGINS) == "$loopback" ]] &&
        [[ $(compose_value "$work/plain.env" web LGTM_WEB_PUBLIC_ORIGIN) == '' ]]
}

if ! setup; then
    printf 'FAIL [setup] The web rules or the upstream did not start.\n' >&2
    docker logs "$named" >&2 || true
    docker logs "$plain" >&2 || true
    printf '0 passed, 1 failed\n'
    exit 1
fi
check public_name_served_on_the_plain_listener
check public_name_served_on_the_https_listener
check loopback_names_still_served
check other_names_refused_with_421_over_https
check empty_setting_refuses_the_public_name_over_https
check compose_lists_the_public_origin
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
