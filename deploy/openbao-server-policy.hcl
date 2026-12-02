path "lgtm/data/server/link/signing-key" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/data/server/github/*" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/metadata/server/github/*" {
  capabilities = ["delete"]
}
