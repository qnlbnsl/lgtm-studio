package userkey

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Windows stores only the output of CryptProtectData in the vault directory.
const (
	blobName    = "key-v1.dpapi"
	maxBlobSize = 64 << 10
)

var errBlob = errors.New("cannot access the protected Windows key file. Check the original local server folder and its permissions")

func writeBlob(dir string, sealed []byte) error {
	if len(sealed) == 0 || len(sealed) > maxBlobSize {
		return errBlob
	}
	path := filepath.Join(dir, blobName)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errBlob
	}
	if _, err = f.Write(sealed); err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil {
		_ = os.Remove(path)
		return errBlob
	}
	return nil
}

func readBlob(dir string) ([]byte, error) {
	path := filepath.Join(dir, blobName)
	before, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil || !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > maxBlobSize {
		return nil, errBlob
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errBlob
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) {
		return nil, errBlob
	}
	sealed := make([]byte, before.Size())
	if _, err := io.ReadFull(f, sealed); err != nil {
		return nil, errBlob
	}
	return sealed, nil
}
