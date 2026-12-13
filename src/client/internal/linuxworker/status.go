package linuxworker

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"strings"
)

type Status struct {
	MachineID string `json:"machineId,omitempty"`
	Address   string `json:"address,omitempty"`
	State     string `json:"state"`
	Enrolled  bool   `json:"enrolled"`
	Message   string `json:"message"`
}

const (
	ready         = "ready"
	setupRequired = "setup_required"
	unavailable   = "unavailable"
)

func verifyBundle(image, checksum io.Reader) error {
	failure := errors.New("the Linux worker image does not match its packaged checksum")
	raw, err := io.ReadAll(io.LimitReader(checksum, 513))
	if err != nil || len(raw) > 512 {
		return failure
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 || len(fields) > 2 {
		return failure
	}
	want, err := hex.DecodeString(fields[0])
	if err != nil || len(want) != sha256.Size {
		return failure
	}
	h := sha256.New()
	if n, err := io.Copy(h, image); err != nil || n == 0 || subtle.ConstantTimeCompare(h.Sum(nil), want) != 1 {
		return failure
	}
	return nil
}
