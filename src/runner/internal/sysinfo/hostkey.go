package sysinfo

import (
	"context"
	"crypto/sha256"
	"strings"
	"time"
)

// HostKey identifies this computer to a Studio server: SHA-256 of "lgtm-host-v1", a zero byte and
// the operating system's own machine identifier. The hash keeps the identifier itself on the
// computer. It is nil when the system has no identifier.
func HostKey(ctx context.Context) []byte {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return hostKey(machineIdentifier(ctx))
}

func hostKey(identifier string) []byte {
	identifier = strings.ToLower(strings.TrimSpace(identifier))
	// systemd writes "uninitialized" into an image that has not booted yet.
	if len(identifier) < 32 || strings.Trim(identifier, "0-") == "" {
		return nil
	}
	sum := sha256.Sum256([]byte("lgtm-host-v1\x00" + identifier))
	return sum[:]
}
