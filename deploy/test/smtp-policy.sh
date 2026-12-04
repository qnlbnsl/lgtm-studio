#!/usr/bin/env bash
# Check the exact SMTP secret grant with the deployed OpenBao AppRole.
source "$(dirname -- "${BASH_SOURCE[0]}")/stack-testlib.sh"

V=smtp_credentials_policy
ASSERTIONS=("$V")
data=lgtm/data/server/notifications/smtp-credentials
metadata=lgtm/metadata/server/notifications/smtp-credentials

forbidden() {
    local output status
    output=$(as_server "$1" 2>&1)
    status=$?
    [[ $status -ne 0 && $output == *"permission denied"* ]]
}

absent() {
    local output status
    output=$(as_server "bao read $data" 2>&1)
    status=$?
    [[ $status -ne 0 && $output == *"No value found"* ]]
}

initialize() {
    up_db && sp_ok seal && dc up -d openbao && await 90 vault_uninitialized &&
        dc --profile setup run --rm -T openbao-init
}

write_smtp() {
    as_server "printf '%s' '{\"data\":{\"value_b64\":\"$1\"}}' | bao write $data -"
}

read_smtp() {
    as_server "bao read -format=json $data" | jq -r '.data.data.value_b64'
}

stack_new
if check "$V" "the deployed role is initialized" initialize; then
    check "$V" "the role writes the SMTP key" write_smtp bWFpbA==
    check "$V" "the role replaces the SMTP key" write_smtp bWFpbDI=
    check "$V" "the role reads the updated key" test "$(read_smtp)" = bWFpbDI=
    check "$V" "the key cannot be soft-deleted" forbidden "bao delete $data"
    check "$V" "the metadata cannot be read" forbidden "bao read $metadata"
    check "$V" "notification credentials cannot be listed" forbidden 'bao list lgtm/metadata/server/notifications'
    check "$V" "a neighboring key is outside the grant" forbidden 'bao write lgtm/data/server/notifications/smtp-other value_b64=bWFpbA=='
    check "$V" "a nested key is outside the grant" forbidden "bao write $data/extra value_b64=bWFpbA=="
    check "$V" "the role deletes the key and its versions" as_server "bao delete $metadata"
    check "$V" "the deleted key reads as absent" absent
fi

finish
