// Package sessionbackup defines which native session files Studio can transport.
package sessionbackup

import (
	"regexp"
	"strings"
	"time"
)

const MaxBytes = 16 << 20
const ChunkBytes = 32 << 10
const PageSize = 32

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidID(id string) bool { return uuid.MatchString(id) }

// RelativeDir returns the native session folder. Claude's project directory
// is chosen on the destination from its checkout, never supplied by the sender.
func RelativeDir(harness, id, name string) (string, bool) {
	if !ValidID(id) {
		return "", false
	}
	switch harness {
	case "claude":
		return "projects", name == id+".jsonl"
	case "codex":
		stamp, ok := strings.CutPrefix(name, "rollout-")
		if !ok {
			return "", false
		}
		stamp, ok = strings.CutSuffix(stamp, "-"+id+".jsonl")
		if !ok {
			return "", false
		}
		date, err := time.Parse("2006-01-02T15-04-05", stamp)
		if err != nil {
			return "", false
		}
		return date.Format("sessions/2006/01/02"), true
	}
	return "", false
}
