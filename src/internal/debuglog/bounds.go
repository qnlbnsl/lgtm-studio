// Package debuglog screens and ships temporary development diagnostics without a product dependency.
package debuglog

import (
	"encoding/hex"
	"os"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

const RecordLimit = 16 << 10
const BatchBytes = 256 << 10
const BatchRecords = 64
const QueueBytes = 8 << 20
const QueueRecords = 10000
const InputBytes = 256 << 10

// ValidID reports whether s is an identifier of a session, a process or a message.
func ValidID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, e := hex.DecodeString(s)
	return e == nil && s == strings.ToLower(s)
}

// WritePrivate creates a file that only its owner can read, and never replaces one.
func WritePrivate(path string, data []byte) error {
	f, e := platform.Open(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	return ce
}
