#!/usr/bin/env bash
# This suite runs the web rules with a static site and an upstream that records requests.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
caddy=caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
work=$(mktemp -d) || exit 1
project=lgtm-s2w-${work##*.}
project=${project,,}
web=$project-web
server=$project-server
network=$project-net
security=(--user 10003:10003 --read-only --cap-drop ALL --security-opt no-new-privileges:true
    --tmpfs /tmp -e XDG_DATA_HOME=/tmp -e XDG_CONFIG_HOME=/tmp)
passed=0
failed=0
port=''
https_port=''
https_state=''
secure_host=127.0.0.1
status=''
version=''

cleanup() {
    docker rm -fv "$web" "$server" >/dev/null 2>&1 || true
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

request() {
    local method=$1 path=$2
    shift 2
    status=$(curl --noproxy '*' --silent --show-error --max-time 3 --request "$method" \
        --dump-header "$work/headers" --output "$work/body" --write-out '%{http_code}' \
        "http://127.0.0.1:$port$path" "$@")
}

# A request to the HTTPS listener at $secure_host. The leaf must verify against the web server's
# own root, and the protocol that curl negotiated is kept in $version. Docker publishes on
# 127.0.0.1 only, so localhost is resolved there.
secure_request() {
    local method=$1 path=$2
    shift 2
    local answer
    answer=$(curl --noproxy '*' --silent --show-error --max-time 3 --http2 --cacert "$work/root.crt" \
        --request "$method" --dump-header "$work/headers" --output "$work/body" \
        --write-out '%{http_code} %{http_version}' --resolve "localhost:$https_port:127.0.0.1" \
        "https://$secure_host:$https_port$path" "$@") || return 1
    status=${answer% *}
    version=${answer#* }
}

# The HTTPS listener and its root exist once Caddy's local authority has issued the leaf.
# Without the listener every HTTPS case fails here, once, without waiting again. The probe
# sends the server name localhost, so that only the case without a name tests default_sni.
https_ready() {
    case $https_state in
        ready) return 0 ;;
        failed) return 1 ;;
    esac
    local deadline=$((SECONDS + 15)) secure_host=localhost
    until docker exec "$web" cat /tmp/caddy/pki/authorities/local/root.crt >"$work/root.crt" 2>/dev/null &&
        secure_request GET / 2>/dev/null; do
        if ((SECONDS >= deadline)); then
            https_state=failed
            return 1
        fi
        sleep 0.2
    done
    https_state=ready
}

setup() {
    mkdir "$work/site" "$work/site/assets" || return 1
    printf '%s\n' '<main id="app"></main><script src="/assets/a.js"></script>' >"$work/site/index.html"
    printf '%s\n' 'console.log("fixture");' >"$work/site/assets/a.js"
    cat >"$work/upstream.Caddyfile" <<'UPSTREAM'
{
	admin off
	auto_https off
	persist_config off
	servers {
		protocols h1 h2c
	}
}

http://:8080 {
	log {
		output stdout
		format json
	}
	handle /lgtm.v1.SessionService/SignOut {
		header Content-Type application/json
		respond `{"code":"unauthenticated","message":"Sign in first."}` 401
	}
	handle {
		respond "{http.request.proto} {method} {path} host={http.request.host} xfp={header.X-Forwarded-Proto}"
	}
}
UPSTREAM
    docker network create "$network" >/dev/null &&
        docker run -d --name "$server" --network "$network" --network-alias server "${security[@]}" \
            -v "$work/upstream.Caddyfile:/etc/caddy/Caddyfile:ro" "$caddy" >/dev/null &&
        docker run -d --name "$web" --network "$network" --publish 127.0.0.1::8080 \
            --publish 127.0.0.1::8443 "${security[@]}" \
            -v "$root/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" -v "$work/site:/srv/site:ro" "$caddy" >/dev/null ||
        return 1
    port=$(docker port "$web" 8080/tcp) || return 1
    [[ $port == 127.0.0.1:* ]] || return 1
    port=${port##*:}
    https_port=$(docker port "$web" 8443/tcp) || return 1
    [[ $https_port == 127.0.0.1:* ]] || return 1
    https_port=${https_port##*:}
    local deadline=$((SECONDS + 15))
    until request GET / 2>/dev/null &&
        docker exec "$server" wget -q -T 2 -O /dev/null http://127.0.0.1:8080/probe-ready; do
        ((SECONDS < deadline)) || return 1
        sleep 0.2
    done
}

# A known request has been logged before the log can prove the absence of another.
upstream_saw_no_paths() {
    local known=$1
    shift
    local paths deadline=$((SECONDS + 4))
    while :; do
        paths=$(docker logs "$server" 2>/dev/null |
            jq -r 'select((.logger // "") | startswith("http.log.access")) | .request.uri') || return 1
        if grep -Fxq -- "$known" <<<"$paths"; then
            break
        fi
        ((SECONDS < deadline)) || return 1
        sleep 0.1
    done
    local path
    for path; do
        if grep -Fxq -- "$path" <<<"$paths"; then
            return 1
        fi
    done
}

rules_serve_the_website() {
    request GET / && [[ $status == 200 ]] && grep -Fq 'id="app"' "$work/body" &&
        request GET /assets/a.js && [[ $status == 200 ]] &&
        grep -Eiq '^Content-Type:[[:blank:]]*text/javascript([;[:space:]]|$)' "$work/headers" &&
        request GET /no/such/file && [[ $status == 404 ]]
}

rules_pass_contract_paths_on() {
    local path
    for path in /lgtm.v1.SessionService/GetServer /lgtm.link.v1.LinkService/Join; do
        request POST "$path" && [[ $status == 200 ]] &&
            [[ $(cat "$work/body") == "HTTP/2.0 POST $path "* ]] || return 1
    done
    request POST /lgtm.v2.X && [[ $status == 404 ]] &&
        request GET /frames/x && [[ $status == 404 ]] &&
        upstream_saw_no_paths /lgtm.link.v1.LinkService/Join /lgtm.v2.X /frames/x
}

rules_keep_status_and_body() {
    request POST /lgtm.v1.SessionService/SignOut && [[ $status == 401 ]] &&
        grep -Fixq $'Content-Type: application/json\r' "$work/headers" &&
        printf '%s' '{"code":"unauthenticated","message":"Sign in first."}' | cmp -s - "$work/body"
}

rules_keep_host_and_set_forwarded_proto() {
    request POST /lgtm.v1.SessionService/GetServer --header 'Host: 127.0.0.1' \
        --header 'X-Forwarded-Proto: https' && [[ $status == 200 ]] &&
        [[ $(cat "$work/body") == *' host=127.0.0.1 xfp=http' ]]
}

# Plain HTTP serves every host name and address of the local network (decided on 2026-12-06), and
# keeps the name for the server's origin check.
rules_serve_every_host_name() {
    request GET / --header 'Host: lgtm.test:8787' && [[ $status == 200 ]] &&
        grep -Fq 'id="app"' "$work/body" &&
        request POST /lgtm.v1.SessionService/GetServer --header 'Host: lgtm.test:8787' && [[ $status == 200 ]] &&
        [[ $(cat "$work/body") == *' host=lgtm.test xfp=http' ]] || return 1
    local host
    for host in localhost '[::1]' 192.0.2.10; do
        request GET / --header "Host: $host:8787" && [[ $status == 200 ]] &&
            grep -Fq 'id="app"' "$work/body" || return 1
    done
}

rules_answer_health_inside_only() {
    docker exec "$web" wget -q -T 3 -O /dev/null http://127.0.0.1:8081/healthz &&
        docker exec "$server" wget -q -T 3 -O /dev/null --header 'Host: localhost' "http://$web:8080/" ||
        return 1
    local output
    output=$(docker exec "$server" wget -T 3 -O /dev/null "http://$web:8081/healthz" 2>&1) && return 1
    [[ $output == *'Connection refused'* ]]
}

# A browser sends no server name for an IP address. Behind Docker's address translation the
# listener must still choose the loopback leaf and negotiate HTTP/2.
rules_https_negotiates_http2_without_a_server_name() {
    https_ready && secure_request GET / && [[ $status == 200 && $version == 2 ]] &&
        grep -Fq 'id="app"' "$work/body"
}

rules_https_negotiates_http2_on_localhost() {
    local secure_host=localhost
    https_ready && secure_request GET / && [[ $status == 200 && $version == 2 ]] &&
        grep -Fq 'id="app"' "$work/body"
}

rules_https_serves_the_same_bytes() {
    https_ready || return 1
    local path
    for path in / /assets/a.js; do
        request GET "$path" && [[ $status == 200 ]] &&
            grep -i '^Content-Type:' "$work/headers" | tr -d '\r' | tr 'A-Z' 'a-z' >"$work/plain.type" &&
            cp -- "$work/body" "$work/plain.body" &&
            secure_request GET "$path" && [[ $status == 200 && $version == 2 ]] &&
            cmp -s -- "$work/plain.body" "$work/body" &&
            grep -i '^Content-Type:' "$work/headers" | tr -d '\r' | tr 'A-Z' 'a-z' |
            cmp -s -- "$work/plain.type" - || return 1
    done
    secure_request GET /no/such/file && [[ $status == 404 ]]
}

# The upstream sees the original host and the scheme of the listener, never a forwarded claim.
rules_https_pass_contract_calls_over_http2() {
    https_ready || return 1
    local path
    for path in /lgtm.v1.SessionService/GetServer /lgtm.link.v1.LinkService/Join; do
        secure_request POST "$path" --header 'X-Forwarded-Proto: http' &&
            [[ $status == 200 && $version == 2 ]] &&
            [[ $(cat "$work/body") == "HTTP/2.0 POST $path host=127.0.0.1 xfp=https" ]] || return 1
    done
    secure_request POST /lgtm.v2.X && [[ $status == 404 ]] &&
        upstream_saw_no_paths /lgtm.link.v1.LinkService/Join /lgtm.v2.X
}

rules_https_refuse_other_host_names() {
    https_ready || return 1
    secure_request GET / --header 'Host: lgtm.test:8788' && [[ $status == 421 && $version == 2 ]] &&
        secure_request POST /lgtm.v1.SessionService/WrongHostOverTLS --header 'Host: lgtm.test:8788' &&
        [[ $status == 421 ]] &&
        secure_host=localhost secure_request POST /lgtm.v1.SessionService/WrongHostOverTLS \
            --header "Host: lgtm.test:$https_port" && [[ $status == 421 ]] || return 1
    # An unknown server name gets no certificate, even from a client that trusts any leaf.
    local answer rc=0
    answer=$(curl --noproxy '*' --silent --max-time 3 --insecure --http2 --output /dev/null \
        --write-out '%{http_code}' --resolve "lgtm.test:$https_port:127.0.0.1" \
        "https://lgtm.test:$https_port/lgtm.v1.SessionService/UnknownServerName") || rc=$?
    ((rc != 0)) && [[ $answer == 000 ]] &&
        upstream_saw_no_paths /probe-ready /lgtm.v1.SessionService/WrongHostOverTLS \
            /lgtm.v1.SessionService/UnknownServerName
}

# Strict Transport Security would hold for the whole loopback host and force HTTPS onto the
# plain listener. HTTP/3 stays off, so no alternative service is announced.
rules_send_no_alt_svc_or_strict_transport() {
    https_ready || return 1
    local call
    for call in 'secure_request GET /' 'secure_request POST /lgtm.v1.SessionService/GetServer' \
        'request GET /' 'request POST /lgtm.v1.SessionService/GetServer'; do
        $call && [[ $status == 200 ]] &&
            ! grep -Eiq '^(Alt-Svc|Strict-Transport-Security):' "$work/headers" || return 1
    done
}

# The leaf verifies against the root that the web server keeps, for both names, and fails
# without it, so the other cases prove the chain and not a skipped check.
rules_https_leaf_verifies_against_the_root() {
    https_ready && grep -Fxq -- '-----BEGIN CERTIFICATE-----' "$work/root.crt" &&
        ! grep -Fq 'PRIVATE KEY' "$work/root.crt" || return 1
    local host rc
    for host in 127.0.0.1 localhost; do
        curl --noproxy '*' --silent --max-time 3 --cacert "$work/root.crt" --output /dev/null \
            --resolve "localhost:$https_port:127.0.0.1" "https://$host:$https_port/" || return 1
        # Without the root the system store does not trust the leaf, and curl reports code 60.
        rc=0
        curl --noproxy '*' --silent --max-time 3 --output /dev/null \
            --resolve "localhost:$https_port:127.0.0.1" "https://$host:$https_port/" || rc=$?
        ((rc == 60)) || return 1
    done
}

if ! setup; then
    printf 'FAIL [setup] The web rules or the upstream did not start.\n' >&2
    docker logs "$web" >&2 || true
    docker logs "$server" >&2 || true
    printf '0 passed, 1 failed\n'
    exit 1
fi

check rules_serve_the_website
check rules_pass_contract_paths_on
check rules_keep_status_and_body
check rules_keep_host_and_set_forwarded_proto
check rules_serve_every_host_name
check rules_answer_health_inside_only
check rules_https_negotiates_http2_without_a_server_name
check rules_https_negotiates_http2_on_localhost
check rules_https_serves_the_same_bytes
check rules_https_pass_contract_calls_over_http2
check rules_https_refuse_other_host_names
check rules_send_no_alt_svc_or_strict_transport
check rules_https_leaf_verifies_against_the_root
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
