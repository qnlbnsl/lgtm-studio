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
	UpgradeID string `json:"upgradeId,omitempty"`
}

const (
	ready         = "ready"
	setupRequired = "setup_required"
	unavailable   = "unavailable"
)

var errBundleChecksum = errors.New("the Linux worker image does not match its packaged checksum")

func expectedBundleDigest(checksum io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(checksum, 513))
	if err != nil || len(raw) > 512 {
		return nil, errBundleChecksum
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 || len(fields) > 2 || len(fields) == 2 && fields[1] != "rootfs.tar" {
		return nil, errBundleChecksum
	}
	want, err := hex.DecodeString(fields[0])
	if err != nil || len(want) != sha256.Size {
		return nil, errBundleChecksum
	}
	return want, nil
}

func verifyBundle(image, checksum io.Reader) error {
	want, err := expectedBundleDigest(checksum)
	if err != nil {
		return err
	}
	h := sha256.New()
	if n, err := io.Copy(h, image); err != nil || n == 0 || subtle.ConstantTimeCompare(h.Sum(nil), want) != 1 {
		return errBundleChecksum
	}
	return nil
}
