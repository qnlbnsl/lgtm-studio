package userkey

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestProtectedBlobWindowsRejectsDamagedCiphertext(t *testing.T) {
	t.Parallel()
	for _, sealed := range [][]byte{nil, []byte("truncated synthetic ciphertext")} {
		dir := t.TempDir()
		path := filepath.Join(dir, blobName)
		if err := os.WriteFile(path, sealed, 0600); err != nil {
			t.Fatal(err)
		}
		want := ErrBlob
		if len(sealed) != 0 {
			want = errWindowsKey
		}
		if key, err := Load(t.Context(), dir, testID); err != want || key != nil {
			t.Fatalf("Load returned %v, want %v and no key", err, want)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, sealed) {
			t.Fatal("The provider changed a damaged protected file.")
		}
	}
}
