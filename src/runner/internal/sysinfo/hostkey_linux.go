package sysinfo

import (
	"context"
	"os"
	"strings"
)

func machineIdentifier(context.Context) string {
	// The worker inside Windows starts from one image on every computer, so its identifier is not its own.
	if kernel, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil && strings.Contains(strings.ToLower(string(kernel)), "microsoft") {
		return ""
	}
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if data, err := os.ReadFile(path); err == nil && len(data) <= 256 {
			return string(data)
		}
	}
	return ""
}
