package link

import (
	"bytes"
	"context"
	"testing"
)

type backupTestKeys map[string][]byte

func (k backupTestKeys) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	b, ok := k[name]
	return bytes.Clone(b), ok, nil
}
func (k backupTestKeys) WriteSecret(_ context.Context, name string, data []byte) error {
	k[name] = bytes.Clone(data)
	return nil
}
func TestNativeBackupKeyAndSnapshotBinding(t *testing.T) {
	ctx := t.Context()
	s := &Service{backupKeys: backupTestKeys{}}
	first, err := s.sessionCipher(ctx, "first", true)
	if err != nil {
		t.Fatal(err)
	}
	record := first.Seal(nil, nil, []byte("session"), []byte("snapshot"))
	same, err := s.sessionCipher(ctx, "first", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := same.Open(nil, nil, record, []byte("snapshot")); err != nil {
		t.Fatal(err)
	}
	if _, err := same.Open(nil, nil, record, []byte("unrelated")); err == nil {
		t.Fatal("snapshot substitution accepted")
	}
	if _, err := s.sessionCipher(ctx, "other", false); err == nil {
		t.Fatal("missing key recreated on read")
	}
	other, err := s.sessionCipher(ctx, "other", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(nil, nil, record, []byte("snapshot")); err == nil {
		t.Fatal("another agent decrypted session")
	}
}
