package sysinfo

import (
	"bytes"
	"testing"
)

func TestHostKeyKeepsTheIdentifierPrivateAndRefusesAnEmptyOne(t *testing.T) {
	t.Parallel()
	const id = "4c4c4544-0042-3510-8054-b7c04f4a3633"
	key := hostKey(id + "\n")
	if len(key) != 32 || bytes.Contains(key, []byte(id)) {
		t.Fatalf("the key is %x", key)
	}
	if !bytes.Equal(key, hostKey("4C4C4544-0042-3510-8054-B7C04F4A3633")) {
		t.Error("the letter case of the identifier changes the key")
	}
	if bytes.Equal(key, hostKey("4c4c4544-0042-3510-8054-b7c04f4a3634")) {
		t.Error("two computers have one key")
	}
	for _, none := range []string{"", "uninitialized", "00000000000000000000000000000000", "00000000-0000-0000-0000-000000000000"} {
		if key := hostKey(none); key != nil {
			t.Errorf("hostKey(%q) = %x, want none", none, key)
		}
	}
}
