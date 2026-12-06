#!/usr/bin/env bash
# Save a website port through the real server, then start the deployment on that port.
set -euo pipefail

source "$(dirname -- "${BASH_SOURCE[0]}")/web-testlib.sh"
web_fixture_create
trap web_fixture_cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
unset LGTM_WEBSITE_ADMIN_FILE LGTM_WEBSITE_ADMIN_DIGEST LGTM_WEBSITE_PUBLISHED_PORT
export BUILDX_CONFIG=$web_folder/buildx
export LGTM_DISPLAY_PORTS LGTM_DISPLAY_PLAIN_PORTS
LGTM_DISPLAY_PORTS=$(test_display_ports)
LGTM_DISPLAY_PLAIN_PORTS=$(test_display_ports)
requested=$(web_fixture_port "$web_port" "$web_https_port")
[[ $requested -lt ${LGTM_DISPLAY_PORTS%-*} || $requested -gt ${LGTM_DISPLAY_PORTS#*-} ]]
[[ $requested -lt ${LGTM_DISPLAY_PLAIN_PORTS%-*} || $requested -gt ${LGTM_DISPLAY_PLAIN_PORTS#*-} ]]
docker compose --profile website-port config --format json | web_fixture_owns_model

"$web_root/deploy/up.sh"
original=http://127.0.0.1:$web_port
moved=http://127.0.0.1:$requested
cookie=$web_folder/sign-in.cookie
api=$web_root/deploy/test/stack-service-api.py
LGTM_WEB_PASSWORD=$web_password python3 -I "$api" signin "$original" "$cookie"
python3 -I - "$api" "$original" "$cookie" "$requested" <<'PY'
import json
import runpy
import sys
import urllib.request
import uuid

helper, origin, cookie_path, port = sys.argv[1:]
api = runpy.run_path(helper)
with open(cookie_path) as file:
    cookie = file.read().strip()
view = api['first_message'](origin, 'SettingsService/WatchServiceSettings', cookie)['views'][0]
settings = view['settings']
settings['sitePort'] = int(port)
body = {'baseRevision': settings['revision'], 'settings': settings}
request = urllib.request.Request(
    origin + '/lgtm.v1.SettingsService/SetServiceSettings',
    data=json.dumps(body).encode(),
    headers={'Content-Type': 'application/json', 'Connect-Protocol-Version': '1',
             'Origin': origin, 'Cookie': cookie, 'Lgtm-Request-Key': uuid.uuid4().hex},
)
with api['OPENER'].open(request, timeout=15) as response:
    assert json.load(response)['settings']['sitePort'] == int(port)
view = api['first_message'](origin, 'SettingsService/WatchServiceSettings', cookie)['views'][0]
assert view['siteApplyState'] == 'SITE_APPLY_STATE_PENDING'
assert view['effectiveSitePort'] != int(port)
PY

docker compose stop server
"$web_root/deploy/up.sh" --no-build
code() {
    curl --noproxy '*' --silent --show-error --max-time 5 --output /dev/null --write-out '%{http_code}' "$1"
}
[[ $(code "$moved/") == 200 && $(code "$original/") == 503 ]]
[[ $(code "$original/lgtm.link.v1.LinkService/Open") == 405 ]]
python3 -I "$api" signed-in "$moved" "$cookie"
printf '%s\n' 'Server startup published the requested website port and kept the original machine endpoint.'
