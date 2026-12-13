package userkey

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testID = "0123456789abcdef0123456789abcdef"

func TestRejectInvalidRequestsBeforeAccess(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := t.TempDir()
	for _, id := range []string{"", testID + "0", testID[:31], testID[:31] + "\n", strings.Repeat("z", 32)} {
		if validate(t.Context(), dir, id) != errInvalid {
			t.Error("accepted an invalid installation identifier")
		}
	}
	if key, err := Load(ctx, dir, testID); key != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Load returned %v", err)
	}
	if err := Save(ctx, dir, testID, make([]byte, keySize)); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Save returned %v", err)
	}
	for _, n := range []int{0, keySize - 1, keySize + 1} {
		if err := Save(t.Context(), dir, testID, make([]byte, n)); err != errInvalid {
			t.Errorf("Save accepted a %d byte key", n)
		}
	}
}

func TestProtectedBlobIsCreateOnly(t *testing.T) {
	dir := t.TempDir()
	if _, err := readBlob(dir); err != os.ErrNotExist {
		t.Fatal("missing protected key was not reported as absent")
	}
	sealed := []byte("synthetic protected data")
	if err := writeBlob(dir, sealed); err != nil {
		t.Fatal(err)
	}
	if err := writeBlob(dir, []byte("replacement")); err == nil {
		t.Fatal("overwrote an existing protected key")
	}
	got, err := readBlob(dir)
	if err != nil || !bytes.Equal(got, sealed) {
		t.Fatal("failed to reopen the original protected key")
	}
	for _, n := range []int{0, maxBlobSize + 1} {
		if err := os.WriteFile(filepath.Join(dir, blobName), make([]byte, n), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readBlob(dir); err != errBlob {
			t.Fatalf("accepted a %d byte protected key file", n)
		}
	}
}

func TestProtectedBlobRejectsLinks(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	if err := writeBlob(other, []byte("synthetic protected data")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, blobName), filepath.Join(dir, blobName)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := readBlob(dir); err != errBlob {
		t.Fatal("followed a symlink on read")
	}
	if err := writeBlob(dir, []byte("replacement")); err == nil {
		t.Fatal("followed a symlink on write")
	}
}
