#!/bin/sh
# Give each configured display port its own HTTPS origin under the website's local authority.
set -eu

if [ "${LGTM_WEBSITE_RELAY:-}" = 1 ]; then
    relay=$(mktemp /tmp/lgtm-relay.XXXXXX)
    cat >"$relay" <<'CADDY'
{
    admin off
    auto_https off
    persist_config off
    servers {
        protocols h1 h2c
    }
}
http://:8080 {
    reverse_proxy h2c://web:8080 {
        flush_interval -1
    }
}
http://127.0.0.1:8081 {
    bind 127.0.0.1
    reverse_proxy /healthz h2c://web:8080
}
CADDY
    exec caddy run --config "$relay" --adapter caddyfile
fi

config=/etc/caddy/Caddyfile
if [ -n "${LGTM_DISPLAY_PORTS:-}" ]; then
    first=${LGTM_DISPLAY_PORTS%-*}
    last=${LGTM_DISPLAY_PORTS#*-}
    for port in "$first" "$last"; do
        case "$port" in
            ''|*[!0-9]*) echo 'Invalid display port range.' >&2; exit 1 ;;
        esac
    done
    if [ "$first" -lt 1 ] || [ "$last" -gt 65535 ] || [ "$first" -gt "$last" ] ||
        [ "$((last - first))" -ge 20 ]; then
        echo 'Invalid display port range.' >&2
        exit 1
    fi

    public=${LGTM_WEB_PUBLIC_ORIGIN:-}
    public=${public#https://}
    public=${public%%:*}
    case "$public" in
        localhost|127.0.0.1|*[!a-zA-Z0-9.-]*) public= ;;
    esac
    rendered=$(mktemp /tmp/lgtm-Caddyfile.XXXXXX)
    cp "$config" "$rendered"
    port=$first
    while [ "$port" -le "$last" ]; do
        {
            printf '\nhttps://127.0.0.1:%s, https://localhost:%s' "$port" "$port"
            if [ -n "$public" ]; then
                printf ', https://%s:%s' "$public" "$port"
            fi
            printf ' {\n\ttls internal\n\treverse_proxy server:%s\n' "$port"
            printf '\thandle_errors 502 {\n\t\trespond 404\n\t}\n}\n'
        } >>"$rendered"
        port=$((port + 1))
    done
    config=$rendered
fi

exec caddy run --config "$config" --adapter caddyfile
