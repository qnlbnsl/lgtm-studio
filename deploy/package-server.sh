#!/usr/bin/env bash
# Build on the release host. Only the selected Git tree enters the build.
set +x
set -euo pipefail
umask 077
unset CDPATH

if [[ $# != 3 || ! $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ||
    ${#1} -gt 128 || ! $2 =~ ^[0-9a-f]{40}$ || $3 != *.tar.gz ]]; then
    echo 'Usage: deploy/package-server.sh VERSION REVISION OUTPUT.tar.gz' >&2
    exit 2
fi
version=$1
revision=$2
output=$3
repo=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
[[ $(git -C "$repo" rev-parse HEAD) == "$revision" ]] ||
    { echo 'The checkout does not match the selected revision.' >&2; exit 1; }
[[ ! -e $output && ! -L $output ]] || { echo 'The output already exists.' >&2; exit 1; }

work=$(mktemp -d -- "$(dirname -- "$output")/.server-build.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
source_tree=$work/source
name=lgtm-server-$version
bundle=$work/$name
mkdir "$source_tree" "$bundle"
git -C "$repo" archive "$revision" | tar -xpf - -C "$source_tree"
cp "$source_tree"/{LICENSE,NOTICE} "$bundle/"
cp "$source_tree"/deploy/{server-setup.md,server.sh,up.sh,web-address.sh,stack-prepare.sh,postgres-init.sql,openbao.hcl,openbao-start.sh,openbao-init.sh,openbao-server-policy.hcl} "$bundle/"
# The OpenBao container runs as a different user and reads these bind mounts.
chmod 644 "$bundle"/openbao*.{sh,hcl}
printf '%s\n' "$version" >"$bundle/VERSION"
printf '%s\n' "$revision" >"$bundle/REVISION"

for key in "${!LGTM_@}" "${!COMPOSE_@}"; do unset "$key"; done
export COMPOSE_DISABLE_ENV_FILE=1 DOCKER_DEFAULT_PLATFORM=linux/amd64
export LGTM_IMAGE_TAG=$version LGTM_BUILD_REVISION=$revision
compose=(docker compose -f "$source_tree/deploy/compose.yaml")
# Keep relative mounts and runtime substitutions. A Docker archive retains tags but
# does not reliably retain the original repository digests. Save local aliases
# for the pinned dependencies, and record their source references alongside them.
"${compose[@]}" --profile '*' config --no-interpolate --no-normalize --no-path-resolution \
    --format json >"$work/model.json"
jq -e --arg version "$version" '
    .name = "lgtm-dedicated"
    | .services |= with_entries(
        .value |= (del(.build) | .pull_policy = "never")
        | .value.image = ("lgtm-" + (if .key == "prepare" then "postgres"
                                      elif .key == "openbao-init" then "openbao"
                                      elif .key == "website-port" then "web"
                                      else .key end) + ":" + $version))
    | .services.server.environment.LGTM_SERVER_PROFILE = "dedicated"
    # The packaged server always runs its own database. Compose also refuses a setting as the name of a network here.
    | .services.postgres.networks = {data: null, vault: null}
    | .services.postgres.environment.LGTM_DATABASE_ADDRESS = ""
' "$work/model.json" >"$bundle/compose.yaml"
docker compose -f "$bundle/compose.yaml" --profile '*' config --format json |
    jq -e '(.services | length == 9) and all(.services[]; .pull_policy == "never" and (has("build") | not))' >/dev/null

"${compose[@]}" -f "$source_tree/deploy/compose.build.yaml" build server web editor review-browser
images=()
for service in server web editor review-browser postgres openbao; do
    tag=lgtm-$service:$version
    pin=''
    if [[ $service == postgres || $service == openbao ]]; then
        pin=$(jq -er --arg service "$service" '.services[$service].image' "$work/model.json")
        [[ $pin =~ @sha256:[0-9a-f]{64}$ ]] || { echo "Missing pin for $service." >&2; exit 1; }
        docker pull --platform=linux/amd64 "$pin"
        docker image tag "$pin" "$tag"
    fi
    if [[ $service == server ]] && ! docker image inspect --format '{{json .Config.Env}}' "$tag" 2>/dev/null |
            grep -F '"LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner"' >/dev/null; then
        echo "The image $tag holds no runner files." >&2
        exit 1
    fi
    details=$(docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$tag")
    [[ $details =~ ^sha256:[0-9a-f]{64}\ linux/amd64$ ]] ||
        { echo "Expected a Linux amd64 image for $tag." >&2; exit 1; }
    printf '%s %s%s\n' "$tag" "$details" "${pin:+ $pin}" >>"$bundle/images.txt"
    images+=("$tag")
done
docker image save --platform=linux/amd64 -o "$bundle/images.tar" "${images[@]}"
[[ -s $bundle/images.tar ]]
(cd "$bundle" && sha256sum -- * >SHA256SUMS)
tar --owner=0 --group=0 --numeric-owner -czf "$work/server.tar.gz" -C "$work" "$name"
ln -- "$work/server.tar.gz" "$output"
