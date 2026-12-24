#!/usr/bin/env bash
# The default run checks the Compose model and the server's network. --model checks only the
# Compose model. --remote-access checks the built gateway and machine link.
set -u -o pipefail
export LC_ALL=C

source "$(dirname -- "${BASH_SOURCE[0]}")/web-testlib.sh" || exit 1
web_passed=0 web_failed=0
model_only=0
if [[ ${1:-} == --model ]]; then
    model_only=1
    unset "${!LGTM_@}" "${!COMPOSE_@}" DOCKER_DEFAULT_PLATFORM
    web_folder=$(mktemp -d) || exit 1
    trap 'rm -rf -- "$web_folder"' EXIT
    web_project=lgtm-web-model
    web_password=fixture-password
    export COMPOSE_PROJECT_NAME=$web_project LGTM_IMAGE_TAG=$web_project COMPOSE_FILE=$web_root/deploy/compose.yaml
    export LGTM_STACK_STATE_DIR=$web_folder/state COMPOSE_ENV_FILES=$web_folder/settings.env COMPOSE_PATH_SEPARATOR=:
    : >"$COMPOSE_ENV_FILES"
else
    web_fixture_create || exit 1
    trap web_fixture_cleanup EXIT
fi
unset LGTM_WEB_ADDRESS
trap 'exit 130' INT
trap 'exit 143' TERM

remote_api() {
    python3 -I - "$web_root/deploy/test/stack-service-api.py" "$@" <<'PY'
import json
import runpy
import sys
import urllib.request
import uuid

helpers = runpy.run_path(sys.argv[1])
origin, cookie_file, command, *args = sys.argv[2:]
with open(cookie_file) as file:
    cookie = file.read().strip()
first_message = helpers["first_message"]

if command == "settings":
    result = first_message(origin, "SettingsService/WatchServiceSettings", cookie)["views"][0]
elif command == "machine":
    machines = first_message(origin, "RunnerService/WatchRunners", cookie)["runners"]
    result = next((machine for machine in machines if not args or machine["id"] == args[0]), {})
else:
    if command == "approve":
        procedure = "RunnerService/ApproveRunner"
        body = {"id": args[0], "name": "Website fixture machine", "runsAgents": True}
    else:
        procedure = "SettingsService/SetServiceSettings"
        settings = first_message(origin, "SettingsService/WatchServiceSettings", cookie)["views"][0]["settings"]
        settings.update(sitePort=int(args[0]), siteEnabled=args[1] == "true")
        body = {"baseRevision": settings["revision"], "settings": settings}
    request = urllib.request.Request(
        f"{origin}/lgtm.v1.{procedure}", data=json.dumps(body).encode(), method="POST",
        headers={
            "Content-Type": "application/json", "Connect-Protocol-Version": "1",
            "Cookie": cookie, "Origin": origin, "Lgtm-Request-Key": str(uuid.uuid4()),
        },
    )
    with helpers["OPENER"].open(request, timeout=15) as response:
        result = json.load(response)
print(json.dumps(result))
PY
}

remote_status() {
    curl --noproxy '*' --silent --show-error --max-time 5 --output /dev/null --write-out '%{http_code}' "$1"
}

remote_access_live() (
    set -e
    umask 077
    local runner_pid='' occupied_pid='' machine connected current moved_port occupied_port display plain_display digest
    local original=http://127.0.0.1:$web_port cookie=$web_folder/first.cookie recovered_cookie=$web_folder/recovered.cookie
    finish_remote_case() {
        if [[ -n $occupied_pid ]]; then kill "$occupied_pid" 2>/dev/null || :; wait "$occupied_pid" 2>/dev/null || :; fi
        if [[ -n $runner_pid ]]; then kill "$runner_pid" 2>/dev/null || :; wait "$runner_pid" 2>/dev/null || :; fi
        if docker image inspect "lgtm-editor:$web_project" >/dev/null 2>&1; then
            docker compose stop editor >/dev/null 2>&1 || :
            docker compose rm -f editor >/dev/null 2>&1 || :
            docker image rm "lgtm-editor:$web_project" >/dev/null 2>&1 || :
        fi
    }
    trap finish_remote_case EXIT
    moved_port=$(web_fixture_port "$web_port" "$web_https_port")
    display=$(test_display_ports)
    plain_display=$(test_display_ports)
    [[ $moved_port -lt ${display%-*} || $moved_port -gt ${display#*-} ]]
    [[ $moved_port -lt ${plain_display%-*} || $moved_port -gt ${plain_display#*-} ]]
    export LGTM_STACK_NAME=$web_project LGTM_STACK_HOME=$web_folder
    export LGTM_RUNNER_STATE_DIR=$web_folder/runner
    export LGTM_WEBSITE_ADMIN_FILE=$web_folder/website-admin.key
    mkdir -m 0700 -- "$LGTM_RUNNER_STATE_DIR"
    mv -- "$COMPOSE_ENV_FILES" "$web_folder/stack.env"
    COMPOSE_ENV_FILES=$web_folder/stack.env
    web_fixture_random 32 | tr -d '\n' >"$web_folder/website-admin.key"
    digest=$(sha256sum <"$web_folder/website-admin.key")
    printf 'LGTM_WEBSITE_ADMIN_DIGEST=%s\nLGTM_DISPLAY_PORTS=%s\nLGTM_DISPLAY_PLAIN_PORTS=%s\n' \
        "${digest%% *}" "$display" "$plain_display" >>"$COMPOSE_ENV_FILES"
    docker compose --profile website-port config --format json | web_fixture_owns_model

    "$web_root/deploy/up.sh"
    (cd -- "$web_root" && go build -o "$web_folder/lgtm-runner" ./src/runner/cmd/lgtm-runner)
    LGTM_WEB_PASSWORD=$web_password python3 -I "$web_root/deploy/test/stack-service-api.py" signin "$original" "$cookie"
    docker compose exec -T server /usr/local/bin/lgtm-server join-token |
        "$web_folder/lgtm-runner" join "$original" -
    machine=$(remote_api "$original" "$cookie" machine | jq -er .id)
    remote_api "$original" "$cookie" approve "$machine" >/dev/null
    # The runner connects and reports its link state with an empty harness search path.
    PATH='' "$web_folder/lgtm-runner" run >"$web_folder/runner.log" 2>&1 &
    runner_pid=$!
    connected=''
    for attempt in {1..30}; do
        if connected=$(remote_api "$original" "$cookie" machine "$machine" |
            jq -er 'select(.state == "RUNNER_STATE_ONLINE") | .connectedAt // empty'); then break; fi
        sleep 1
    done
    [[ -n $connected ]]

    remote_api "$original" "$cookie" set "$moved_port" true >/dev/null
    "$web_root/deploy/stack-service.sh" apply
    current=http://127.0.0.1:$moved_port
    [[ $(remote_status "$current/") == 200 && $(remote_status "$original/") == 503 ]]
    remote_api "$current" "$cookie" settings | jq -e --argjson port "$moved_port" '
        .effectiveSiteEnabled and .effectiveSitePort == $port and .siteApplyState == "SITE_APPLY_STATE_APPLIED"' >/dev/null

    python3 -u - >"$web_folder/occupied.port" <<'PY' &
import signal
import socket

with socket.socket() as listener:
    listener.bind(("127.0.0.1", 0))
    listener.listen()
    print(listener.getsockname()[1])
    signal.pause()
PY
    occupied_pid=$!
    for attempt in {1..30}; do
        [[ ! -s $web_folder/occupied.port ]] || break
        sleep 0.1
    done
    read -r occupied_port <"$web_folder/occupied.port"
    remote_api "$current" "$cookie" set "$occupied_port" true >/dev/null
    if "$web_root/deploy/stack-service.sh" apply; then return 1; fi
    [[ $(remote_status "$current/") == 200 ]]
    remote_api "$current" "$cookie" settings | jq -e --argjson port "$moved_port" '
        .effectiveSitePort == $port and .siteApplyState == "SITE_APPLY_STATE_FAILED"' >/dev/null

    remote_api "$current" "$cookie" set "$moved_port" false >/dev/null
    "$web_root/deploy/stack-service.sh" apply
    [[ $(remote_status "$current/") == 503 && $(remote_status "$original/lgtm.link.v1.LinkService/Open") == 405 ]]
    "$web_root/deploy/stack-service.sh" recover
    [[ $(remote_status "$current/") == 200 ]]
    if python3 -I "$web_root/deploy/test/stack-service-api.py" signed-in "$current" "$cookie" 2>/dev/null; then return 1; fi
    LGTM_WEB_PASSWORD=$web_password python3 -I "$web_root/deploy/test/stack-service-api.py" signin "$current" "$recovered_cookie"
    remote_api "$current" "$recovered_cookie" machine "$machine" | jq -e --arg connected "$connected" '
        .state == "RUNNER_STATE_ONLINE" and .connectedAt == $connected' >/dev/null
    printf '%s\n' 'Website port, occupied-port recovery, session revocation and uninterrupted machine connection passed.'
)

if [[ ${1:-} == --remote-access ]]; then
    remote_access_live
    exit $?
fi

config() { docker compose --profile '*' config --format json; }

with_ports_only() {
    printf 'LGTM_WEB_PORT=%s\nLGTM_WEB_HTTPS_PORT=%s\n' "$1" "$2" >"$COMPOSE_ENV_FILES"
}

# The web server publishes the plain website on 8080 and the website over HTTPS on 8443, both on
# loopback by default. The HTTPS port defaults to 8788.
web_publishes_on_loopback_only() {
    local ports port https_port
    for ports in '8787 8788' '18787 18788'; do
        read -r port https_port <<<"$ports"
        if [[ $port == 8787 ]]; then
            : >"$COMPOSE_ENV_FILES"
        else
            with_ports_only "$port" "$https_port"
        fi
        config | jq -e --arg port "$port" --arg https "$https_port" '
            (.services.web.ports | map(select(.target == 8080 or .target == 8443)) | sort_by(.target)) == [
                {mode:"ingress", host_ip:"127.0.0.1", published:$port, target:8080, protocol:"tcp"},
                {mode:"ingress", host_ip:"127.0.0.1", published:$https, target:8443, protocol:"tcp"}]
            and (.services.web.ports | all(.[]; .host_ip == "127.0.0.1"))
            # The display range and the plain display range, at the same numbers inside, so that each
            # frame has its own origin.
            and (.services.web.ports | map(select(.target != 8080 and .target != 8443)) | sort_by(.target)) ==
                [(range(8790; 8810), range(8830; 8850)) | {mode:"ingress", host_ip:"127.0.0.1", published:tostring, target:., protocol:"tcp"}]
            and (.services["website-port"] |
                .profiles == ["website-port"] and
                .ports == [{mode:"ingress", host_ip:"127.0.0.1", published:"8787", target:8080, protocol:"tcp"}])
            and (.services | del(.web, .["website-port"]) | all(.[]; ((.ports // []) == [])))
        ' >/dev/null || return 1
    done
}

# LGTM_WEB_ADDRESS=0.0.0.0 publishes the plain and HTTPS website ports, the plain display ports
# and the moved website listener on every address of the network, and keeps the HTTPS display
# ports on loopback.
web_address_publishes_on_the_network() {
    local source
    for source in file environment; do
        if [[ $source == file ]]; then
            printf 'LGTM_WEB_ADDRESS=0.0.0.0\n' >"$COMPOSE_ENV_FILES"
        else
            printf 'LGTM_WEB_ADDRESS=127.0.0.1\n' >"$COMPOSE_ENV_FILES"
            export LGTM_WEB_ADDRESS=0.0.0.0
        fi
        config | jq -e '
        def published($from; $to): [.ports[] | select(.target >= $from and .target <= $to) | .host_ip] | unique;
        (.services.web | published(8080; 8080) == ["0.0.0.0"] and published(8443; 8443) == ["0.0.0.0"]
            and published(8830; 8849) == ["0.0.0.0"] and published(8790; 8809) == ["127.0.0.1"]
            and ([.ports[] | select(.target >= 8830 and .target <= 8849)] | length) == 20)
        and (.services["website-port"].ports | map(.host_ip) == ["0.0.0.0"])
        and .services.server.environment.LGTM_WEB_ADDRESS == "0.0.0.0"
        ' >/dev/null || return 1
    done
}

server_reaches_out_only_through_outbound() {
    config | jq -e '
        ((.services.server.networks // {}) | keys) == ["app", "data", "outbound", "review", "vault"]
        and (.services["review-browser"].networks | keys) == ["review"]
        and .networks.review.internal == true
        # Only the server joins the network outbound, which is an ordinary bridge.
        and ([.services | to_entries[] | select((.value.networks // {}) | has("outbound")) | .key] == ["server"])
        and (.networks.outbound | type == "object" and .internal != true and (.driver // "bridge") == "bridge")
        and ((.services.web.networks // {}) | keys) == ["app", "display", "edge"]
        and ((.services.editor.networks // {}) | keys) == ["app"]
        and ([.networks.app, .networks.data, .networks.vault] | all(.[]; .internal == true))
        and (.networks.edge | type == "object" and .internal != true and (.driver // "bridge") == "bridge")
        # The display ports need a network that is not internal; it translates no address on the way out.
        and (.networks.display | .internal != true and (.driver // "bridge") == "bridge"
            and .driver_opts == {"com.docker.network.bridge.enable_ip_masquerade": "false"})
    ' >/dev/null || return 1
    ((model_only == 0)) || return 0

    cat >"$web_folder/network.yaml" <<EOF_NETWORK
services:
  target:
    image: $web_caddy
    entrypoint: ["caddy", "respond", "--listen", ":9000", "ok"]
    networks: [app]
  probe:
    image: $web_caddy
    entrypoint: ["/bin/sh"]
    networks: [app, data, vault]
EOF_NETWORK
    web_fixture_override "$web_folder/network.yaml" &&
        config | web_fixture_owns_model || return 1
    docker compose run -d --rm --no-deps --use-aliases --name "$web_project-target" target \
        >"$web_folder/network.log" 2>&1 || { cat "$web_folder/network.log" >&2; return 1; }
    timeout 35 docker compose run --rm --no-deps -T --name "$web_project-probe" probe -ec '
        for attempt in 1 2 3 4 5; do
            body=$(wget -T 3 -qO- http://target:9000/) && [ "$body" = ok ] && break
            sleep 1
        done
        [ "$body" = ok ]
        status=0
        timeout 10 wget -T 3 -O /dev/null http://example.com/ || status=$?
        [ "$status" -eq 1 ]
    ' >>"$web_folder/network.log" 2>&1 || { cat "$web_folder/network.log" >&2; return 1; }
}

# The public address stays the plain one, because every join address is built from it. The
# two names of the HTTPS listener are listed beside it.
server_settings_are_named() {
    printf 'LGTM_WEB_PORT=18787\nLGTM_WEB_HTTPS_PORT=18788\nLGTM_WEB_PASSWORD=%s\n' "$web_password" \
        >"$COMPOSE_ENV_FILES"
    config | WEB_TEST_PASSWORD=$web_password jq -e '
        .services.server.environment == {
            LGTM_WEB_PASSWORD:env.WEB_TEST_PASSWORD, LGTM_LISTEN_ADDR:":8080",
            LGTM_REVIEW_BROWSER_URL:"http://review-browser:8090",
            LGTM_PUBLIC_URL:"http://127.0.0.1:18787", LGTM_WEB_ADDRESS:"127.0.0.1",
            LGTM_WEBSITE_ADMIN_DIGEST:"", LGTM_WEBSITE_HTTPS_PORT:"18788",
            LGTM_ALLOWED_ORIGINS:"https://127.0.0.1:18788,https://localhost:18788",
            LGTM_DISPLAY_PORTS:"8790-8809", LGTM_DISPLAY_HTTPS:"true", LGTM_DISPLAY_PLAIN_PORTS:"8830-8849",
            LGTM_POSTGRES_HOST:"postgres",
            LGTM_POSTGRES_PORT:"5432", LGTM_POSTGRES_DATABASE:"lgtm_app", LGTM_POSTGRES_USER:"lgtm_app",
            LGTM_POSTGRES_PASSWORD_FILE:"/run/lgtm/postgres.password", LGTM_ALLOW_PRIVATE_STACK:"true",
            LGTM_OPENBAO_ADDR:"http://openbao:8200", LGTM_OPENBAO_CREDENTIAL_FILE:"/run/lgtm/openbao.json",
            LGTM_WORKFLOWS_FOLDER:"/etc/lgtm/workflows",
            LGTM_OPENPENCIL_URL:"http://editor:8080", LGTM_OPENPENCIL_TOOLS_URL:"http://editor:8081"
        }
    ' >/dev/null || return 1
    printf 'LGTM_WEB_PASSWORD=%s\n' "$web_password" >"$COMPOSE_ENV_FILES"
    config | jq -e '.services.server.environment | .LGTM_PUBLIC_URL == "http://127.0.0.1:8787"
        and .LGTM_ALLOWED_ORIGINS == "https://127.0.0.1:8788,https://localhost:8788"' >/dev/null
}

password_follows_the_checks() {
    local original override shell_password
    printf 'LGTM_WEB_PASSWORD=%s\n' "$web_password" >"$COMPOSE_ENV_FILES"
    original=$(config) || return 1
    shell_password=$(web_fixture_random 16) || return 1
    LGTM_WEB_PASSWORD=$shell_password config |
        WEB_TEST_PASSWORD=$shell_password jq -e '.services.server.environment.LGTM_WEB_PASSWORD == env.WEB_TEST_PASSWORD' \
        >/dev/null || return 1

    # Read the same override that the frozen rollout driver feeds to Compose.
    override=$web_folder/check-c2.yaml
    awk '
        /^check_c2\(\)/ { in_check = 1 }
        in_check && /<<.YAML./ { copying = 1; next }
        copying && /^YAML$/ { exit }
        copying { print }
    ' "$web_root/deploy/test/checks.sh" >"$override" || return 1
    [[ -s $override ]] && web_fixture_override "$override" || return 1
    config | jq -e --slurpfile original <(printf '%s\n' "$original") '
        .services.server.environment == ($original[0].services.server.environment | del(.LGTM_WEB_PASSWORD))
        and ($original[0].services.server.environment | has("LGTM_WEB_PASSWORD"))
    ' >/dev/null
}

services_are_unprivileged() {
    config | jq -e '
        .services as $s |
        $s.server.user == "10001:10001" and $s.web.user == "10003:10003"
        and $s["website-port"].user == "10003:10003" and $s.editor.user == "10004:10004"
        # The editor keeps no state: it has no mount of its own.
        and (($s.editor.volumes // []) | length) == 0
        and ([$s.server, $s.web, $s["website-port"], $s.editor] | all(.[]; .read_only == true and .cap_drop == ["ALL"]
            and (.security_opt | index("no-new-privileges:true") != null)
            and (.tmpfs | index("/tmp") != null) and .restart == "unless-stopped"
            and (has("cap_add") or has("privileged") or has("pid") | not)))
    ' >/dev/null
}

# The two secrets are read-only. The folder of workflow files is the one writable bind, so that a
# save of the service's workflow override from the website reaches it.
server_mounts_are_read_only() {
    config | jq -e --arg state "$LGTM_STACK_STATE_DIR" '
        ((.services.server.volumes // []) | sort_by(.target)) ==
        [{type:"bind", source:($state + "/workflows"), target:"/etc/lgtm/workflows",
          bind:{create_host_path:false}},
         {type:"bind", source:($state + "/server/openbao.json"), target:"/run/lgtm/openbao.json",
          read_only:true, bind:{create_host_path:false}},
         {type:"bind", source:($state + "/server/postgres-app.password"), target:"/run/lgtm/postgres.password",
          read_only:true, bind:{create_host_path:false}}]
        and .services.server.read_only == true
    ' >/dev/null
}

# The web server's local authority lives in the state folder, so that a root that a browser
# trusts once survives a restart. This one bind is writable; the container stays read-only.
web_keeps_its_authority_in_the_state() {
    config | jq -e --arg state "$LGTM_STACK_STATE_DIR" '
        .services.web.volumes == [{type:"bind", source:($state + "/web"), target:"/data",
            bind:{create_host_path:false}}]
        and .services.web.environment ==
            {XDG_DATA_HOME:"/data", LGTM_WEB_PUBLIC_ORIGIN:"", LGTM_DISPLAY_PORTS:"8790-8809",
                LGTM_DISPLAY_PLAIN_PORTS:"8830-8849"}
        and .services.web.read_only == true
    ' >/dev/null
}

server_waits_for_database_and_vault() {
    config | jq -e '
        def dependency_conditions: (. // {}) | map_values(.condition);
        .services as $s |
        ($s.server.depends_on | dependency_conditions) ==
            {postgres:"service_healthy", openbao:"service_healthy", editor:"service_healthy", "review-browser":"service_started"}
        and (($s.editor.depends_on // {}) | length) == 0
        and ($s.editor.healthcheck | .test[0:3] == ["CMD", "bun", "-e"] and .retries == 3)
        and ($s.web.depends_on | dependency_conditions) == {server:"service_healthy"}
        and $s.server.healthcheck == {
            test:["CMD", "/usr/local/bin/lgtm-server", "health"], start_period:"8m0s",
            start_interval:"2s", interval:"10s", timeout:"3s", retries:3}
        and $s.web.healthcheck == {
            test:["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8081/healthz"], start_period:"30s",
            start_interval:"1s", interval:"10s", timeout:"3s", retries:3}
    ' >/dev/null
}

images_are_built_from_the_pinned_files() {
    local tag
    for tag in local "$web_project"; do
        if [[ $tag == local ]]; then
            unset LGTM_IMAGE_TAG
        else
            export LGTM_IMAGE_TAG=$tag
        fi
        config | jq -e --arg root "$(git -C "$web_root" rev-parse --show-toplevel)" --arg tag "$tag" '
            .services as $s |
            $s.server.build == null and $s.server.pull_policy == "never"
            and ($s.web.build | [.context, .dockerfile, .target]) == [$root, "deploy/web.Dockerfile", "runtime"]
            and $s.server.image == ("lgtm-server:" + $tag) and $s.web.image == ("lgtm-web:" + $tag)
            and $s["website-port"].image == $s.web.image
            # The editor is built from OpenPencil at one pinned commit, with the integration of this checkout.
            and ($s.editor.build | [.context, .dockerfile, .target]) ==
                [$root + "/third_party/open-pencil", "../../deploy/editor.Dockerfile", "runtime"]
            and $s.editor.build.additional_contexts == {
                openpencil: "https://github.com/open-pencil/open-pencil.git#cb717376a6252b0387f95d1e8bf33a0b196eb9bf",
                integration: ($root + "/deploy/editor"), openpencil_adapter: ($root + "/deploy/openpencil-tools")}
            and $s.editor.image == ("lgtm-editor:" + $tag)
            and ($s | del(.server, .web, .["website-port"], .editor, .["review-browser"]) | all(.[]; .image | test("@sha256:[0-9a-f]{64}$")))
        ' >/dev/null || return 1
    done
}

# The example lists the password, the publishing address, both ports, the display range, the plain
# display range and the public origin, each once and under its own comment. The comment of
# LGTM_WEB_PORT calls it the plain port, the comment of LGTM_WEB_HTTPS_PORT names HTTPS, and the
# comment of LGTM_WEB_ADDRESS names both of its values.
example_settings_list_every_setting() {
    awk '
        /^[[:space:]]*$/ { comment = ""; next }
        /^[[:space:]]*#[[:space:]]*[^[:space:]]/ { comment = comment " " $0; next }
        {
            if (comment == "" || ($0 != "LGTM_WEB_PASSWORD=" && $0 != "LGTM_WEB_ADDRESS=127.0.0.1" &&
                $0 != "LGTM_STACK_NETWORK_PREFIX=10.253.247" && $0 != "LGTM_WEB_PORT=8787" && $0 != "LGTM_WEB_HTTPS_PORT=8788" &&
                $0 != "LGTM_DISPLAY_PORTS=8790-8809" && $0 != "LGTM_DISPLAY_PLAIN_PORTS=8830-8849" &&
                $0 != "LGTM_WEB_PUBLIC_ORIGIN=")) bad = 1
            count[$0]++
            above[$0] = comment
            comment = ""
        }
        END {
            exit (bad || count["LGTM_WEB_PASSWORD="] != 1 || count["LGTM_WEB_ADDRESS=127.0.0.1"] != 1 ||
                count["LGTM_STACK_NETWORK_PREFIX=10.253.247"] != 1 || count["LGTM_WEB_PORT=8787"] != 1 ||
                count["LGTM_WEB_HTTPS_PORT=8788"] != 1 || count["LGTM_DISPLAY_PORTS=8790-8809"] != 1 ||
                count["LGTM_DISPLAY_PLAIN_PORTS=8830-8849"] != 1 || count["LGTM_WEB_PUBLIC_ORIGIN="] != 1 ||
                above["LGTM_WEB_ADDRESS=127.0.0.1"] !~ /127\.0\.0\.1/ || above["LGTM_WEB_ADDRESS=127.0.0.1"] !~ /0\.0\.0\.0/ ||
                tolower(above["LGTM_WEB_PORT=8787"]) !~ /(^|[^a-z])plain([^a-z]|$)/ ||
                above["LGTM_WEB_HTTPS_PORT=8788"] !~ /HTTPS/)
        }
    ' "$web_root/deploy/example.env"
}

# The tests change only their fixture settings, and restore them between assertions.
cp -- "$COMPOSE_ENV_FILES" "$web_folder/original.env" || exit 1
for assertion in web_publishes_on_loopback_only web_address_publishes_on_the_network server_reaches_out_only_through_outbound server_settings_are_named \
    password_follows_the_checks services_are_unprivileged server_mounts_are_read_only \
    web_keeps_its_authority_in_the_state server_waits_for_database_and_vault images_are_built_from_the_pinned_files example_settings_list_every_setting; do
    cp -- "$web_folder/original.env" "$COMPOSE_ENV_FILES" || exit 1
    web_check "$assertion"
done
web_finish
