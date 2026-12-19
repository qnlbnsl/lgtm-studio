path "lgtm/data/server/link/signing-key" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/data/server/github/*" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/metadata/server/github/*" {
  capabilities = ["delete"]
}

path "lgtm/data/server/sign-ins/+" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/data/server/sign-ins/+/machines/+" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/metadata/server/sign-ins/+" {
  capabilities = ["delete"]
}

path "lgtm/metadata/server/sign-ins/+/machines/+" {
  capabilities = ["delete"]
}

path "lgtm/data/server/notifications/ntfy-token" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/metadata/server/notifications/ntfy-token" {
  capabilities = ["delete"]
}

path "lgtm/data/server/notifications/smtp-credentials" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/metadata/server/notifications/smtp-credentials" {
  capabilities = ["delete"]
}

path "lgtm/data/server/agent-secrets/+" {
  capabilities = ["read", "create", "update"]
}

path "lgtm/metadata/server/agent-secrets/+" {
  capabilities = ["delete"]
}

path "lgtm/data/server/session-backup-keys/+" {
  capabilities = ["read", "create"]
}

path "lgtm/data/server/addons/+" {
  capabilities = ["read", "create"]
}

path "lgtm/metadata/server/addons/+" {
  capabilities = ["delete"]
}
