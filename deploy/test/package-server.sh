#!/usr/bin/env bash
# Exercise the actual Compose parser and launcher with a synthetic checkout,
# image store and data volume. No command can contact a Docker daemon.
set -euo pipefail
cd -- "$(dirname -- "$0")/../.."
FIXTURE=$(mktemp -d "${TMPDIR:-/tmp}/server test.XXXXXXXX")
export FIXTURE
trap 'rm -rf -- "$FIXTURE"' EXIT
export TMPDIR=$FIXTURE HOME=$FIXTURE DOCKER_CONFIG=$FIXTURE
export DOCKER_HOST=unix://$FIXTURE/no-engine
unset DOCKER_CONTEXT
export FIXTURE_COMPOSE=${COMPOSE_BIN:-/usr/libexec/docker/cli-plugins/docker-compose}
[[ -x $FIXTURE_COMPOSE ]] || { echo 'Set COMPOSE_BIN to the Docker Compose plugin.' >&2; exit 1; }
export REVISION=0123456789abcdef0123456789abcdef01234567
export PATH=$FIXTURE:$PATH
cat >"$FIXTURE/git" <<'GIT'
#!/usr/bin/env bash
set -eu
case $3 in
    rev-parse) echo "$REVISION" ;;
    archive)
        [[ $4 == "$REVISION" ]]
        tar -cf - LICENSE NOTICE deploy/{*.sh,compose.yaml,*.hcl,postgres-init.sql,server-setup.md} ;;
    *) exit 89 ;;
esac
GIT
cat >"$FIXTURE/docker" <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >>"$FIXTURE/log"
case "$*" in
    'compose version --short') echo 5.5.0 ;;
    'compose -f '*' config '*) shift; exec "$FIXTURE_COMPOSE" "$@" ;;
    'compose -f '*'/deploy/compose.yaml -f '*'/deploy/compose.build.yaml build server web editor review-browser')
        [[ $LGTM_BUILD_REVISION == "$REVISION" && $DOCKER_DEFAULT_PLATFORM == linux/amd64 ]] ;;
    'pull --platform=linux/amd64 '*@sha256:*|'image tag '*@sha256:*' lgtm-'*) ;;
    "image inspect --format {{json .Config.Env}} lgtm-server:"*)
        [[ ${BARE:-} ]] && echo '["PATH=/usr/bin"]' || echo '["LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner"]' ;;
    'image inspect '*)
        [[ ${LGTM_BUILD_REVISION:-} || -f $FIXTURE/loaded ]] || exit 1
        printf 'sha256:%064d linux/%s\n' "${IMAGE_ID:-1}" "${ARCH:-amd64}" ;;
    'image save --platform=linux/amd64 -o '*)
        [[ ${6} == "lgtm-server:$LGTM_IMAGE_TAG" && ${11} == "lgtm-openbao:$LGTM_IMAGE_TAG" ]]
        echo archive >"$5" ;;
    'image load -i images.tar') touch "$FIXTURE/loaded" ;;
    'context inspect --format '*) echo "${ENDPOINT:-unix://fixture}" ;;
    'version --format '*) echo "${ENGINE:-28.1.0} linux/amd64" ;;
    'volume ls --format '*)
        [[ -z ${FAIL_VOLUME_LIST:-} ]] || exit 1
        for pg in "$FIXTURE"/lgtm-dedicated-*_pgdata; do
            if [[ -d $pg ]]; then basename "$pg"; fi
        done ;;
    'volume inspect lgtm-dedicated-'*) [[ -z ${FAIL_VOLUME_INSPECT:-} && -d $FIXTURE/$3 ]] ;;
    'inspect --format '*) echo healthy ;;
    'network ls '*) ;;
    'compose -f '*)
        [[ $COMPOSE_PROJECT_NAME == lgtm-dedicated-* && -z ${LGTM_WEB_PASSWORD:-} ]]
        pg=$FIXTURE/${COMPOSE_PROJECT_NAME}_pgdata
        state=$LGTM_STACK_STATE_DIR
        case "$*" in
            *' prepare _prepare-db')
                [[ ! ${FAIL_PREPARE:-} ]] || exit 1
                mkdir -p "$pg/pgdata" "$state/admin" "$state/bao"
                touch "$pg/pgdata/PG_VERSION" "$state/bao/unseal.key" ;;
            *' prepare _seal f'|*' -T openbao-init'|*' up -d postgres'|*' up -d openbao') ;;
            *' exec -T --user 70:70 postgres '*) cat >/dev/null; echo f ;;
            *' ps --all --quiet '*) echo container ;;
            *' up -d --wait '*' --no-deps --no-build --pull never '*)
                if [[ ${FAIL_HEALTH:-} && ${!#} == server ]]; then touch "$FIXTURE/health-failed"; exit 1; fi ;;
            *' logs --no-log-prefix --tail 20 server'|*' stop server') [[ ${FAIL_HEALTH:-} ]] ;;
            *' exec -T web cat '*) echo certificate ;;
            *' website-admin status') cat >/dev/null; echo '{"revision":1,"port":17887,"original_port":17887,"effective_port":17887,"enabled":true,"effective_enabled":true}' ;;
            *' rm -fs website-port'|*' --profile * down') ;;
            *' port web 8080') echo "$LGTM_WEB_ADDRESS:17887" ;;
            *' port web 8443') echo "$LGTM_WEB_ADDRESS:17888" ;;
            *' prepare -czf - -C /var/lib/postgresql/data .') tar -czf - -C "$pg" . ;;
            *' prepare -czf - -C /state .') tar -czf - -C "$state" . ;;
            *' prepare -xzpf - -C /var/lib/postgresql/data') mkdir "$pg"; tar -xzpf - -C "$pg" ;;
            *' prepare -ec '*'/state/website-admin.key'*) tar -xzpf - -C "$state" ;;
            *) echo unexpected >>"$FIXTURE/log"; exit 90 ;;
        esac ;;
    *) echo unexpected >>"$FIXTURE/log"; exit 91 ;;
esac
DOCKER
for tool in sudo git-clone wget curl hostname; do
    printf '#!/bin/sh\nexit 1\n' >"$FIXTURE/$tool"
done
# The launcher compares the networks of the stack with the routes of the host. This host has none.
cat >"$FIXTURE/ip" <<'IP'
#!/bin/sh
[ "$*" = '-j -4 route show table all' ] && echo '[]'
IP
chmod +x "$FIXTURE"/{docker,git,sudo,git-clone,wget,curl,ip,hostname}

reject() {
    if "$@" >"$FIXTURE/error" 2>&1; then echo "Unexpected success for $1" >&2; exit 1; fi
}
export LGTM_WEB_PASSWORD=fixture-canary LGTM_WEB_ADDRESS=0.0.0.0 COMPOSE_PROJECT_NAME=existing
export LGTM_STACK_STATE_DIR="$FIXTURE/another"
export COMPOSE_ENV_FILES=$FIXTURE/missing
reject deploy/package-server.sh latest "$REVISION" "$FIXTURE/bad.tar.gz"
reject deploy/package-server.sh v1.0.0 "${REVISION//1/2}" "$FIXTURE/bad.tar.gz"
ARCH=arm64 reject deploy/package-server.sh v1.0.0 "$REVISION" "$FIXTURE/bad.tar.gz"
BARE=1 reject deploy/package-server.sh v1.0.0 "$REVISION" "$FIXTURE/bad.tar.gz"
grep -q 'holds no runner files' "$FIXTURE/error"
[[ ! -e $FIXTURE/bad.tar.gz ]]
for version in v1.2.0 v1.2.1; do
    deploy/package-server.sh "$version" "$REVISION" "$FIXTURE/$version.tar.gz"
    tar -xzpf "$FIXTURE/$version.tar.gz" -C "$FIXTURE"
done
[[ $(grep -c '^pull .*@sha256:' "$FIXTURE/log") == 4 ]]
: >"$FIXTURE/log"

app=$FIXTURE/lgtm-server-v1.2.0
new=$FIXTURE/lgtm-server-v1.2.1
data=$FIXTURE/lgtm-data
cd "$app"
sha256sum --check --status SHA256SUMS
[[ $(<VERSION) == v1.2.0 && $(<REVISION) == "$REVISION" && $(wc -l <images.txt) == 6 ]]
[[ ! -e .env && ! -e .state && ! -e stack.env && ! -e server.Dockerfile ]]
if grep -q fixture-canary compose.yaml; then exit 1; fi
jq -e '
    .services.server.environment.LGTM_SERVER_PROFILE == "dedicated" and
    ([.services[].image] | unique | length == 6) and
    all(.services[]; .build == null and .pull_policy == "never" and (.image | endswith(":v1.2.0")))
' compose.yaml >/dev/null
reject ./server.sh start
reject ./server.sh start --lan
./server.sh init >"$FIXTURE/out"
reject ./server.sh init
[[ ! -s $FIXTURE/log && $(stat -c %a "$data/stack.env") == 600 && $(stat -c %a "$data") == 700 ]]
password=$(sed -n 's/^LGTM_WEB_PASSWORD=//p' "$data/stack.env")
[[ $password =~ ^[0-9a-f]{64}$ ]]
cat >>"$data/stack.env" <<'SETTINGS'
LGTM_WEB_PORT=17887
LGTM_WEB_HTTPS_PORT=17888
LGTM_DISPLAY_PORTS=17890-17909
LGTM_DISPLAY_PLAIN_PORTS=17930-17949
SETTINGS
cp "$data/stack.env" "$FIXTURE/settings"
echo "COMPOSE_PROJECT_NAME=existing" >>"$data/stack.env"
reject ./server.sh start --confirm
cp "$FIXTURE/settings" "$data/stack.env"
chmod 644 "$data/stack.env"
reject ./server.sh start --confirm
chmod 600 "$data/stack.env"
ENGINE=27.0.1 reject ./server.sh start --confirm
ENDPOINT=remote reject ./server.sh start --confirm
echo damaged >>images.tar
reject ./server.sh start --confirm
echo archive >images.tar
[[ ! -e $FIXTURE/loaded && ! -e $data/state ]]
FAIL_PREPARE=true reject ./server.sh start --confirm
[[ -f $data/state/website-admin.key && $(<"$data/release") == "v1.2.0 $REVISION" ]]
# Only an interrupted first start without a volume or database state can
# switch to a newer release before a backup exists.
reject ./server.sh backup --confirm
grep -q 'No database was created' "$FIXTURE/error"
FAIL_VOLUME_LIST=true reject "$new/server.sh" start --confirm
grep -q 'Could not verify the PostgreSQL volume' "$FIXTURE/error"
project=$(<"$data/project")
mkdir "$FIXTURE/${project}_pgdata"
FAIL_VOLUME_INSPECT=true reject "$new/server.sh" start --confirm
grep -q 'Could not inspect the existing PostgreSQL volume' "$FIXTURE/error"
reject "$new/server.sh" start --confirm
rmdir "$FIXTURE/${project}_pgdata"
mkdir "$data/state/admin"
reject "$new/server.sh" start --confirm
rmdir "$data/state/admin"
[[ $(<"$data/release") == "v1.2.0 $REVISION" ]]
# Once the volume is prepared, a failed health check must still guard the schema.
FAIL_HEALTH=true reject ./server.sh start --confirm
[[ -e $FIXTURE/health-failed && $(<"$data/release") == "v1.2.0 $REVISION" ]]
reject "$new/server.sh" start --confirm
grep -q 'First run backup' "$FIXTURE/error"
./server.sh start --confirm >>"$FIXTURE/out"
grep -Fxq LGTM_WEB_ADDRESS=127.0.0.1 "$data/stack.env"
[[ -f $data/state/website-admin.key && ! -e $FIXTURE/another && ! -e $data/initializing ]]
project=$(<"$data/project")
mv "$FIXTURE/${project}_pgdata" "$FIXTURE/missing-volume"
reject ./server.sh start --confirm
mv "$FIXTURE/missing-volume" "$FIXTURE/${project}_pgdata"
IMAGE_ID=3 reject ./server.sh start --confirm
BARE=1 reject ./server.sh start --confirm
grep -q 'holds no runner files' "$FIXTURE/error"
./server.sh start --lan --confirm >>"$FIXTURE/out"
grep -Fxq LGTM_WEB_ADDRESS=0.0.0.0 "$data/stack.env"
./server.sh stop --confirm
reject "$new/server.sh" start --confirm
./server.sh backup --confirm >>"$FIXTURE/out"
backups=("$data"/backups/*)
backup=${backups[0]}
reject ./server.sh restore "$backup" --confirm
mv "$backup" "$FIXTURE/moved"
reject "$new/server.sh" start --confirm
mv "$FIXTURE/moved" "$backup"
"$new/server.sh" start --confirm >>"$FIXTURE/out"
grep -Fxq LGTM_WEB_ADDRESS=127.0.0.1 "$data/stack.env"
grep -Fq "v1.2.1 $REVISION" "$data/release"
"$new/server.sh" stop --confirm
reject ./server.sh start --confirm

# Retry an empty first start on a newer version, and never allow a downgrade.
mkdir "$FIXTURE/empty"
for version in v1.2.0 v1.2.1; do
    tar -xzpf "$FIXTURE/$version.tar.gz" -C "$FIXTURE/empty"
done
cd "$FIXTURE/empty/lgtm-server-v1.2.0"
./server.sh init >>"$FIXTURE/out"
FAIL_PREPARE=true reject ./server.sh start --confirm
FAIL_PREPARE=true reject ../lgtm-server-v1.2.1/server.sh start --confirm
[[ $(<../lgtm-data/release) == "v1.2.1 $REVISION" ]]
reject ./server.sh start --confirm
grep -q 'Refusing to downgrade' "$FIXTURE/error"
../lgtm-server-v1.2.1/server.sh start --confirm >>"$FIXTURE/out"
[[ ! -e ../lgtm-data/initializing ]]

# A new install can fail after the newer server ran its migrations.
# Even an intact backup of that failed start cannot authorize a downgrade.
mkdir "$FIXTURE/failed"
for version in v1.2.0 v1.2.1; do
    tar -xzpf "$FIXTURE/$version.tar.gz" -C "$FIXTURE/failed"
done
cd "$FIXTURE/failed/lgtm-server-v1.2.1"
./server.sh init >>"$FIXTURE/out"
FAIL_HEALTH=true reject ./server.sh start --confirm
[[ $(<../lgtm-data/release) == "v1.2.1 $REVISION" ]]
./server.sh backup --confirm >>"$FIXTURE/out"
reject ../lgtm-server-v1.2.0/server.sh start --confirm
grep -q 'Refusing to downgrade' "$FIXTURE/error"

mkdir "$FIXTURE/recovery"
tar -xzpf "$FIXTURE/v1.2.0.tar.gz" -C "$FIXTURE/recovery"
cd "$FIXTURE/recovery/lgtm-server-v1.2.0"
cp -r "$backup" "$FIXTURE/damaged"
echo damage >>"$FIXTURE/damaged/state.tar.gz"
reject ./server.sh restore "$FIXTURE/damaged" --confirm
./server.sh restore "$backup" --confirm >>"$FIXTURE/out"
cmp ../lgtm-data/state/website-admin.key "$data/state/website-admin.key"
[[ $(<../lgtm-data/project) != "$project" ]]
./server.sh start --confirm >>"$FIXTURE/out"
[[ $(grep -c '^image load' "$FIXTURE/log") == 1 ]]
if grep -Eq "fixture-canary|$password|unexpected|^pull | build |^push | down -v" "$FIXTURE"/{log,error,out}; then
    echo 'The offline or privacy checks failed.' >&2
    exit 1
fi
echo 'Dedicated packaging, offline startup, backup, upgrade and fresh restore passed.'
