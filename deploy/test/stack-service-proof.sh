#!/usr/bin/env bash
# Prove deploy/stack-service.sh on a private stack: its own name, unit, project, image tag, ports
# and scratch data folder. The proof installs the stack as a user service, creates a machine, a
# repository, a project and its lead through the website's API, and checks after an update with
# rebuilt images, after a stop and start of the unit, and after a backup, the removal of the data
# and a restore, that the same records are there and the first website session is still signed
# in. At the end it removes every unit, container, network, volume, image and folder it made,
# each by its exact name. Run it from the repository root on a Linux host with a systemd user
# manager, Docker, Go, jq, curl and python3. It keeps nothing.
set +x
set -uo pipefail
umask 077

fail() {
    printf 'FAIL: %s\n' "$1" >&2
    exit 1
}

step() {
    printf '== %s\n' "$1"
}

repo=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P) || exit 1
for tool in docker systemctl go jq curl python3 git ss; do
    command -v "$tool" >/dev/null 2>&1 || fail "$tool is missing."
done
systemctl --user show-environment >/dev/null 2>&1 || fail 'There is no systemd user manager.'
# shellcheck source=deploy/test/test-ports.sh
source "$repo/deploy/test/test-ports.sh" || exit 1

random() {
    LC_ALL=C tr -dc 'a-z0-9' </dev/urandom | head -c "$1"
}

free_port() {
    local low high port
    read -r low high < <(test_fixture_port_range) || return 1
    while true; do
        port=$((low + (RANDOM * 32768 + RANDOM) % (high - low + 1)))
        [[ $port != 8787 && $port != 8788 && $port != "${1:-}" ]] || continue
        [[ -z $(ss -ltnH "sport = :$port") ]] && break
    done
    printf '%s' "$port"
}

name=lgtm-move-$(random 6)
scratch=$(mktemp -d "${TMPDIR:-/tmp}/lgtm-move.XXXXXXXX") || exit 1
copy=$scratch/repo
fixture=$scratch/fixture
export LGTM_STACK_NAME=$name LGTM_STACK_HOME=$scratch/home
unit=$name.service
volume=${name}_pgdata
port=$(free_port) && https_port=$(free_port "$port") || fail 'No free ports.'
origin=http://127.0.0.1:$port
password=$(random 32)
postgres_image=$(sed -n 's/^x-postgres-image: &postgres-image //p' "$repo/deploy/compose.yaml")
old_images=()
# The files of this change, which the proof takes from the working checkout.
proof_files=(deploy/up.sh deploy/stack-service.sh deploy/stack-recover.sh deploy/lgtm-stack.service deploy/lgtm-stack.recover.service deploy/web-address.sh
    deploy/test/stack-service-api.py deploy/test/stack-service-proof.sh)
printf 'private stack %s on loopback ports %s and %s in %s\n' "$name" "$port" "$https_port" "$scratch"

stack_compose() {
    env -u COMPOSE_FILE COMPOSE_PROJECT_NAME="$name" LGTM_IMAGE_TAG="$name" \
        LGTM_STACK_STATE_DIR="$LGTM_STACK_HOME/state" COMPOSE_ENV_FILES="$LGTM_STACK_HOME/stack.env" \
        docker compose -f "$copy/deploy/compose.yaml" "$@"
}

# The state folder holds files of the containers' users, so a root container removes it.
remove_state() {
    [[ -d $LGTM_STACK_HOME/state ]] || return 0
    docker run --rm --network none --user 0:0 -v "$LGTM_STACK_HOME:/stack-home" \
        --entrypoint rm "$postgres_image" -rf /stack-home/state
}

cleanup() {
    local status=$? network image
    trap '' HUP INT TERM
    step cleanup
    if [[ -f $copy/deploy/stack-service.sh ]]; then
        bash "$copy/deploy/stack-service.sh" remove >/dev/null 2>&1 || :
    fi
    rm -f -- "${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/"{"$unit","$name.recover.service"}
    systemctl --user daemon-reload 2>/dev/null || :
    if [[ -f $copy/deploy/compose.yaml ]]; then
        stack_compose --profile setup down --remove-orphans >/dev/null 2>&1 || :
    fi
    docker volume rm "$volume" >/dev/null 2>&1 || :
    for network in edge app data vault; do
        docker network rm "${name}_$network" >/dev/null 2>&1 || :
    done
    docker image rm "lgtm-server:$name" "lgtm-runner-artifacts:$name" "lgtm-design-worker:$name" "lgtm-web:$name" "lgtm-editor:$name" "lgtm-review-browser:$name" >/dev/null 2>&1 || :
    for image in "${old_images[@]}"; do
        docker image rm "$image" >/dev/null 2>&1 || :
    done
    remove_state || :
    rm -rf -- "$scratch"
    printf 'left behind: unit=%s containers=%s volume=%s networks=%s images=%s folder=%s\n' \
        "$(systemctl --user list-unit-files "$unit" "$name.recover.service" --no-legend 2>/dev/null | wc -l)" \
        "$(docker ps -a --filter "label=com.docker.compose.project=$name" -q | wc -l)" \
        "$(docker volume ls -q --filter "name=^${volume}\$" | wc -l)" \
        "$(docker network ls -q --filter "name=^${name}_" | wc -l)" \
        "$(docker image ls -q "lgtm-*:$name" | wc -l)" \
        "$([[ -e $scratch ]] && echo 1 || echo 0)"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

api() {
    python3 -I "$copy/deploy/test/stack-service-api.py" "$1" "$origin" "$fixture/session.cookie"
}

wait_answer() {
    local deadline=$((SECONDS + 120))
    until curl -q --silent --noproxy '*' --max-time 5 --fail --output /dev/null \
        --header 'Content-Type: application/json' --header 'Connect-Protocol-Version: 1' \
        --data-binary '{}' "$origin/lgtm.v1.SessionService/GetServer"; do
        ((SECONDS < deadline)) || return 1
        sleep 1
    done
}

image_ids() {
    printf '%s %s' "$(docker image inspect --format '{{.Id}}' "lgtm-server:$name")" \
        "$(docker image inspect --format '{{.Id}}' "lgtm-web:$name")"
}

running_ids() {
    local service id
    for service in server web; do
        id=$(stack_compose ps --quiet "$service") && [[ -n $id ]] || return 1
        printf '%s ' "$(docker inspect --format '{{.Image}}' "$id")"
    done
}

same_records() {
    local now
    wait_answer || fail "The stack did not answer after $1."
    api signed-in || fail "The first website session was not signed in after $1."
    now=$(api records) || fail "The records could not be read after $1."
    [[ $now == "$records" ]] || fail "The records changed after $1: $now"
    printf 'after %s: the same records, and the first session is still signed in\n' "$1"
}

step 'copy the checkout'
mkdir -p -- "$fixture" || exit 1
chmod 0755 -- "$scratch" || exit 1
commit=$(git -C "$repo" rev-parse --verify HEAD) || exit 1
# A clone with its own Git directory, at the commit of the checkout, with the files under proof
# laid over it, so that other unfinished work in the checkout reaches neither the images nor
# the link test. The files that the stack mounts must be readable by the containers' users.
(
    umask 022
    git clone -q --no-checkout -- "$repo" "$copy" &&
        git -C "$copy" -c advice.detachedHead=false checkout -q --detach "$commit" &&
        for file in "${proof_files[@]}"; do
            cp -- "$repo/$file" "$copy/$file" || exit 1
        done
) || fail 'The checkout could not be copied.'

step 'install'
mkdir -p -m 0700 -- "$LGTM_STACK_HOME" || exit 1
printf 'LGTM_WEB_PASSWORD=%s\nLGTM_WEB_PORT=%s\nLGTM_WEB_HTTPS_PORT=%s\n' "$password" "$port" "$https_port" \
    >"$LGTM_STACK_HOME/stack.env" || exit 1
bash "$copy/deploy/stack-service.sh" install || fail 'The install failed.'
[[ $(systemctl --user is-active "$unit") == active ]] || fail "$unit is not active."
[[ $(systemctl --user is-enabled "$unit") == enabled ]] || fail "$unit is not enabled."
LGTM_WEB_PASSWORD=$password api signin || fail 'The first sign-in failed.'

step 'create a machine, a repository, a project and its lead through the API'
printf '%s\n' "container $(stack_compose ps --quiet server)" >"$fixture/objects"
cat >"$fixture/restart-server" <<EOF
#!/usr/bin/env bash
env -u COMPOSE_FILE COMPOSE_PROJECT_NAME=$name LGTM_IMAGE_TAG=$name \\
    LGTM_STACK_STATE_DIR=$LGTM_STACK_HOME/state COMPOSE_ENV_FILES=$LGTM_STACK_HOME/stack.env \\
    docker compose -f $copy/deploy/compose.yaml restart server >/dev/null 2>&1 || exit 1
for _ in \$(seq 90); do
    curl -q --silent --noproxy '*' --max-time 5 --fail --output /dev/null \\
        --header 'Content-Type: application/json' --header 'Connect-Protocol-Version: 1' \\
        --data-binary '{}' $origin/lgtm.v1.SessionService/GetServer && exit 0
    sleep 1
done
exit 1
EOF
chmod 0700 "$fixture/restart-server" || exit 1
(
    cd -- "$copy" &&
        LGTM_S5_ORIGIN=$origin LGTM_S5_OWNERSHIP_RECORD=$fixture/objects \
            LGTM_S5_RESTART=$fixture/restart-server LGTM_WEB_PASSWORD=$password \
            LGTM_S5_CANDIDATE_COMMIT=$commit GOPROXY=off GOFLAGS=-mod=readonly \
            go test -v -count=1 -timeout 15m -run '^TestSprintFiveDeployed$/^Lead$' ./src/server/integration/link
) || fail 'The link test could not create the records.'
records=$(api records) || fail 'The records could not be read.'
jq -e '[.machines, .repositories, .projects, .agents] | all(length > 0)' <<<"$records" >/dev/null ||
    fail "A kind of record is missing: $records"
printf 'records: %s\n' "$records"

step 'update with rebuilt images'
read -r -a old_images <<<"$(image_ids)"
for file in server.Dockerfile web.Dockerfile; do
    printf '\nLABEL dev.lgtmstudio.move-proof="%s"\n' "$name" >>"$copy/deploy/$file" || exit 1
done
bash "$copy/deploy/stack-service.sh" update || fail 'The update failed.'
read -r -a new_images <<<"$(image_ids)"
[[ ${new_images[0]} != "${old_images[0]}" && ${new_images[1]} != "${old_images[1]}" ]] ||
    fail 'The update did not rebuild both images.'
[[ $(running_ids) == "${new_images[0]} ${new_images[1]} " ]] || fail 'The stack does not run the rebuilt images.'
printf 'the server image changed from %s to %s and the website image from %s to %s\n' \
    "${old_images[0]:7:12}" "${new_images[0]:7:12}" "${old_images[1]:7:12}" "${new_images[1]:7:12}"
update_backups=("$LGTM_STACK_HOME"/backups/2*)
((${#update_backups[@]} == 1)) && [[ -f ${update_backups[0]}/backup.json ]] ||
    fail 'The update did not leave one backup.'
same_records 'the update'

step 'stop and start the user unit'
systemctl --user stop "$unit" || fail "$unit did not stop."
[[ -z $(stack_compose ps --all --quiet) ]] || fail 'Containers remained after the stop.'
docker volume inspect "$volume" >/dev/null 2>&1 || fail 'The stop removed the PostgreSQL volume.'
systemctl --user start "$unit" || fail "$unit did not start."
same_records 'a stop and start of the unit'

step 'back up, remove the data, restore'
bash "$copy/deploy/stack-service.sh" backup || fail 'The backup failed.'
[[ $(systemctl --user is-active "$unit") == active ]] || fail "$unit did not come back after the backup."
backup=$(find "$LGTM_STACK_HOME/backups" -mindepth 1 -maxdepth 1 -name '2*' -newer "${update_backups[0]}/backup.json" | head -n 1)
[[ -n $backup ]] || fail 'The backup command made no backup.'
same_records 'the backup'
systemctl --user stop "$unit" || fail "$unit did not stop."
docker volume rm "$volume" >/dev/null || fail 'The PostgreSQL volume could not be removed.'
remove_state || fail 'The state folder could not be removed.'
[[ ! -e $LGTM_STACK_HOME/state ]] || fail 'The state folder remained.'
printf 'removed the volume %s and the state folder\n' "$volume"
bash "$copy/deploy/stack-service.sh" restore "$backup" || fail 'The restore failed.'
[[ $(systemctl --user is-active "$unit") == active ]] || fail "$unit is not active after the restore."
same_records 'the removal of the data and a restore'

step 'passed'
