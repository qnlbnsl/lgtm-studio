package userkey

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestProtectedBlobWindowsRejectsDamagedCiphertext(t *testing.T) {
	for _, sealed := range [][]byte{nil, []byte("truncated synthetic ciphertext")} {
		dir := t.TempDir()
		path := filepath.Join(dir, blobName)
		if err := os.WriteFile(path, sealed, 0600); err != nil {
			t.Fatal(err)
		}
		if key, err := Load(t.Context(), dir, testID); err != ErrBlob || key != nil {
			t.Fatal("The provider did not report a damaged protected file.")
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, sealed) {
			t.Fatal("The provider changed a damaged protected file.")
		}
	}
}
