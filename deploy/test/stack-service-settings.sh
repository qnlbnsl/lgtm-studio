#!/usr/bin/env bash
# This suite checks the settings file that deploy/stack-service.sh writes for the everyday stack,
# and the Compose model that the file gives. It starts nothing.
set -u -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d) || exit 1
trap 'rm -rf -- "$work"' EXIT
passed=0
failed=0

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

# The script's own defaults and its writer, without running the script.
eval "$(grep -E '^default_(port|https_port|display_ports)=' "$root/deploy/stack-service.sh")"
eval "$(sed -n '/^write_settings() {$/,/^}$/p' "$root/deploy/stack-service.sh")"
fail() { printf '%s\n' "$*" >&2; return 1; }
name=lgtm
settings=$work/stack.env
write_settings || exit 1
mkdir -m 0700 -- "$work/state"
unset LGTM_WEB_ADDRESS

# The publishing address is in the file once, with its default and one comment line of its own.
settings_name_the_publishing_address() {
    [[ $(grep -c '^LGTM_WEB_ADDRESS=' "$settings") == 1 ]] &&
        awk '
            /^LGTM_WEB_ADDRESS=/ {
                exit !($0 == "LGTM_WEB_ADDRESS=127.0.0.1" && previous ~ /^# .*127\.0\.0\.1.*0\.0\.0\.0/ && before == "")
            }
            { before = previous; previous = $0 }
        ' "$settings"
}

# model prints every published binding of the stack that the file describes, as host:port.
model() {
    LGTM_WEB_PASSWORD=fixture-password COMPOSE_ENV_FILES=$settings LGTM_STACK_STATE_DIR=$work/state \
        docker compose -f "$root/deploy/compose.yaml" -p lgtm-settings-check --profile '*' config --format json |
        jq -r '.services[] | .ports // [] | .[] | "\(.host_ip):\(.published)"'
}

# The database has no route out, unless the settings name one on another computer.
database_model() {
    env "$@" LGTM_WEB_PASSWORD=fixture-password COMPOSE_ENV_FILES="$settings" LGTM_STACK_STATE_DIR="$work/state" \
        docker compose -f "$root/deploy/compose.yaml" -p lgtm-settings-check config --format json |
        jq -cr '.services.postgres | [(.networks | keys), .environment.LGTM_DATABASE_ADDRESS]'
}

a_database_elsewhere_is_one_setting() {
    [[ $(database_model A=) == '[["data","vault"],""]' ]] &&
        [[ $(database_model LGTM_DATABASE_ADDRESS=192.0.2.10:5432 LGTM_DATABASE_NETWORK=outbound) == '[["data","outbound"],"192.0.2.10:5432"]' ]]
}

# A backup of the stack's own volume would hold old data.
a_backup_refuses_a_database_elsewhere() {
    (
        eval "$(sed -n '/^require_own_database() {$/,/^}$/p' "$root/deploy/stack-service.sh")"
        settings=$work/elsewhere.env
        printf 'LGTM_DATABASE_ADDRESS=\n' >"$settings"
        require_own_database || exit 1
        printf 'LGTM_DATABASE_ADDRESS=192.0.2.10:5432\n' >"$settings"
        ! require_own_database 2>/dev/null
    )
}

# No two services or ranges of the everyday stack publish the same port, and the display range and
# the plain display range of the web server do not overlap.
the_everyday_stack_publishes_each_port_once() {
    local bindings
    bindings=$(model) || return 1
    LGTM_WEB_PASSWORD=fixture-password COMPOSE_ENV_FILES=$settings LGTM_STACK_STATE_DIR=$work/state \
        docker compose -f "$root/deploy/compose.yaml" -p lgtm-settings-check config --format json |
        jq -e '.services.web.environment | [.LGTM_DISPLAY_PORTS, .LGTM_DISPLAY_PLAIN_PORTS]
            | map(split("-") | map(tonumber)) | .[0][1] < .[1][0] or .[1][1] < .[0][0]' >/dev/null || return 1
    # The moved website listener takes the website's port by design, and only one runs at a time.
    [[ -n $bindings && -z $(grep -v ":$default_port\$" <<<"$bindings" | sort | uniq -d) ]] &&
        grep -q ":$default_https_port\$" <<<"$bindings" &&
        [[ $(grep -c '^127\.0\.0\.1:' <<<"$bindings") == $(wc -l <<<"$bindings") ]]
}

# On the network, the same file publishes the website's ports on every address.
the_network_option_keeps_each_port_once() {
    sed -i 's/^LGTM_WEB_ADDRESS=.*/LGTM_WEB_ADDRESS=0.0.0.0/' "$settings" || return 1
    local bindings ports
    bindings=$(model) || return 1
    ports=$(grep -v ":$default_port\$" <<<"$bindings" | sed 's/.*://' | sort | uniq -d)
    [[ -z $ports ]] && grep -qx "0.0.0.0:$default_port" <<<"$bindings"
}

# Run the public commands with stand-ins for systemd and the stack. No container is started.
service_flags_persist_through_later_updates() (
    export LGTM_STACK_HOME=$work/service XDG_CONFIG_HOME=$work/config LGTM_STACK_NAME=lgtm-settings-check
    export TEST_COMPOSE=$(command -v docker)
    mkdir -p "$work/bin"
    cat >"$work/bin/docker" <<'SH'
#!/usr/bin/env bash
case " $* " in
    *' config --format json '*) exec "$TEST_COMPOSE" "$@" ;;
    *' port web 8080 '*) printf '127.0.0.1:18787\n' ;;
    *' port web 8443 '*) printf '127.0.0.1:18788\n' ;;
esac
SH
    cat >"$work/bin/systemctl" <<'SH'
#!/usr/bin/env bash
[[ $2 != is-active ]]
SH
    printf '#!/bin/sh\nprintf "yes\\n"\n' >"$work/bin/loginctl"
    printf '#!/bin/sh\necho "[]"\n' >"$work/bin/ip"
    chmod +x "$work/bin/ip" "$work/bin/docker" "$work/bin/systemctl" "$work/bin/loginctl"
    export PATH=$work/bin:$PATH
    local service=$root/deploy/stack-service.sh file=$LGTM_STACK_HOME/stack.env
    ! bash "$service" install --lan >"$work/service-output" 2>&1 &&
        grep -q 'Set LGTM_WEB_PASSWORD' "$work/service-output" &&
        grep -qx 'LGTM_WEB_ADDRESS=0.0.0.0' "$file" &&
        sed -i 's/^LGTM_WEB_PASSWORD=$/LGTM_WEB_PASSWORD=fixture/' "$file" &&
        bash "$service" install >/dev/null &&
        LGTM_WEB_ADDRESS=0.0.0.0 bash "$service" update --loopback --no-backup --no-runner >/dev/null &&
        grep -qx 'LGTM_WEB_ADDRESS=127.0.0.1' "$file" &&
        bash "$service" update --lan --no-backup --no-runner >/dev/null &&
        bash "$service" update --no-backup --no-runner >/dev/null &&
        grep -qx 'LGTM_WEB_ADDRESS=0.0.0.0' "$file" &&
        LGTM_WEB_ADDRESS=127.0.0.1 bash "$service" update --no-backup --no-runner >/dev/null &&
        grep -qx 'LGTM_WEB_ADDRESS=127.0.0.1' "$file" &&
        [[ $(grep -c '^LGTM_WEB_ADDRESS=' "$file") == 1 ]]
)

mkdir -p "$work/launcher-bin"
cat >"$work/launcher-bin/docker" <<'SH'
#!/usr/bin/env bash
case " $* " in
    *' network ls '*) exit 0 ;;
    *' config --quiet '*) exit 0 ;;
    *' config --format json '*) exec "$TEST_COMPOSE" "$@" ;;
    *) exit 1 ;;
esac
SH
printf '#!/bin/sh\necho "[]"\n' >"$work/launcher-bin/ip"
chmod +x "$work/launcher-bin/"{docker,ip}

launcher_flags_write_the_selected_stack_env() (
    local launcher=$work/launcher-deploy/up.sh
    mkdir -p "$work/launcher-settings" "$work/launcher-deploy" || return 1
    cp -- "$root/deploy/"{up.sh,web-address.sh,compose.yaml} "$work/launcher-deploy/" || return 1
    export LGTM_STACK_STATE_DIR=$work/launcher-state COMPOSE_ENV_FILES=$work/launcher-settings/stack.env
    export TEST_COMPOSE=$(command -v docker)
    export PATH=$work/launcher-bin:$PATH
    printf 'LGTM_WEB_PASSWORD=fixture\n' >"$COMPOSE_ENV_FILES"
    ! bash "$launcher" --lan >"$work/launcher-output" 2>&1 &&
        grep -qx 'phase database start' "$work/launcher-output" &&
        grep -qx 'LGTM_WEB_ADDRESS=0.0.0.0' "$COMPOSE_ENV_FILES" &&
        ! bash "$launcher" --loopback >"$work/launcher-output" 2>&1 &&
        grep -qx 'LGTM_WEB_ADDRESS=127.0.0.1' "$COMPOSE_ENV_FILES" &&
        grep -qx 'LGTM_WEB_PASSWORD=fixture' "$COMPOSE_ENV_FILES" &&
        ! LGTM_WEB_ADDRESS=0.0.0.0 bash "$launcher" >"$work/launcher-output" 2>&1 &&
        grep -qx 'LGTM_WEB_ADDRESS=0.0.0.0' "$COMPOSE_ENV_FILES"
)

standalone_flags_persist_alongside_dotenv() (
    local checkout=$work/standalone deploy=$work/standalone/deploy
    mkdir -p "$deploy" || return 1
    cp -- "$root/deploy/"{up.sh,web-address.sh,compose.yaml} "$deploy/" || return 1
    cat >"$deploy/stack-prepare.sh" <<'SH'
#!/usr/bin/env bash
docker compose -f "$(dirname -- "$0")/compose.yaml" config --format json >"$TEST_MODEL" || exit 1
exit 47
SH
    chmod +x "$deploy/stack-prepare.sh" || return 1
    printf 'LGTM_WEB_PASSWORD=fixture\nLGTM_WEB_PORT=18787\nLGTM_WEB_ADDRESS=127.0.0.1\n' >"$checkout/original.env"
    cp -- "$checkout/original.env" "$deploy/.env" || return 1
    printf 'LGTM_WEB_ADDRESS=127.0.0.1\n' >"$deploy/stack.env"

    launch_on() {
        local address=$1 status=0
        shift
        env -i PATH="$work/launcher-bin:$PATH" TEST_COMPOSE="$(command -v docker)" HOME="$HOME" TMPDIR="$work" TEST_MODEL="$checkout/model.json" \
            LGTM_STACK_STATE_DIR="$checkout/state" bash "$deploy/up.sh" "$@" \
            >"$checkout/launcher-output" 2>&1 || status=$?
        [[ $status == 47 ]] &&
            jq -e --arg address "$address" '
                .services.server.environment |
                .LGTM_WEB_ADDRESS == $address and .LGTM_WEB_PASSWORD == "fixture" and
                .LGTM_PUBLIC_URL == "http://127.0.0.1:18787"
            ' "$checkout/model.json" >/dev/null
    }

    launch_on 0.0.0.0 --lan &&
        grep -qx 'LGTM_WEB_ADDRESS=0.0.0.0' "$deploy/stack.env" &&
        launch_on 0.0.0.0 &&
        launch_on 127.0.0.1 --loopback &&
        grep -qx 'LGTM_WEB_ADDRESS=127.0.0.1' "$deploy/stack.env" &&
        launch_on 127.0.0.1 &&
        cmp -s -- "$checkout/original.env" "$deploy/.env"
)

compose_model_ignores_shell_settings() {
    LGTM_WEB_PORT=28787 LGTM_WEB_HTTPS_PORT=28788 LGTM_WEB_ADDRESS=0.0.0.0 \
        LGTM_WEB_PASSWORD=ambient-password LGTM_WEBSITE_ADMIN_DIGEST=ambient-digest \
        LGTM_DISPLAY_PLAIN_PORTS=28930-28949 LGTM_WEBSITE_PUBLISHED_PORT=28888 \
        COMPOSE_PATH_SEPARATOR=';' COMPOSE_DISABLE_ENV_FILE=true \
        bash "$root/deploy/test/stack-web.sh" --model >"$work/model-output" 2>&1 || {
            cat "$work/model-output"
            return 1
        }
}

check a_database_elsewhere_is_one_setting
check a_backup_refuses_a_database_elsewhere
check settings_name_the_publishing_address
check the_everyday_stack_publishes_each_port_once
check the_network_option_keeps_each_port_once
check service_flags_persist_through_later_updates
check launcher_flags_write_the_selected_stack_env
check standalone_flags_persist_alongside_dotenv
check compose_model_ignores_shell_settings
printf '%d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
