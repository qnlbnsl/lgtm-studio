#!/usr/bin/env bash
# Assemble an unpacked app from a trusted set of locally installed images.
set -euo pipefail
unset CDPATH
if [[ $# != 3 || $1 == - ]]; then
    echo 'Usage: stage-desktop.sh NEW_DIRECTORY SERVER_AND_WEB_TAG EDITOR_TAG' >&2
    exit 2
fi
here=$(cd "$(dirname "$0")" && pwd -P)
mkdir -- "$1"
cd -- "$1"
mkdir -p deploy src/client/electron
cp "$here"/{compose.yaml,compose.desktop.yaml,desktop-images.sh,stack-prepare.sh,postgres-init.sql,openbao.hcl,openbao-start.sh,openbao-init.sh,openbao-server-policy.hcl} deploy/
cp "$here/desktop-prebuilt.yaml" deploy/compose.prebuilt.yaml
cd deploy
export COMPOSE_DISABLE_ENV_FILE=1 COMPOSE_ENV_FILES='' COMPOSE_PROFILES=''
unset DOCKER_DEFAULT_PLATFORM
source ./desktop-images.sh
desktop_images "$2" "$3" > desktop.images
cd ..
cp "$here"/../src/client/electron/{single-node.sh,package.json} src/client/electron/
for module in "$here"/../src/client/electron/*.mjs; do
    [[ $module == *.test.mjs ]] || cp "$module" src/client/electron/
done
