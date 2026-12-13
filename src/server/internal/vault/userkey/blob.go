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
	MaxBlobSize = 64 << 10
)

// ErrBlob indicates an inaccessible or unverifiable protected file.
// Preserve it and direct the user to the original protected data.
var ErrBlob = errors.New("cannot access the protected Windows key file. Check the original local server folder and its permissions")

// ErrBlobStaged means the final file is absent but the Windows provider
// found its staging name. Only unpublished setup may inspect it for cleanup.
var ErrBlobStaged = errors.New("the protected Windows key was not published")

// BlobStageName binds the disposable staging file to one pending header.
func BlobStageName(id string) string { return "." + blobName + "." + id + ".tmp" }

func writeBlob(dir, id string, sealed []byte) error {
	if len(sealed) == 0 || len(sealed) > MaxBlobSize {
		return ErrBlob
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ErrBlob
	}
	defer root.Close()
	stage := BlobStageName(id)
	f, err := root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrBlob
	}
	defer root.Remove(stage)
	if _, err = f.Write(sealed); err == nil {
		err = f.Sync()
	}
	// As for the vault header, link only the fully flushed file. A
	// concurrently installed key must win even if it cannot be opened.
	if f.Close() != nil || err != nil || root.Link(stage, blobName) != nil {
		return ErrBlob
	}
	return nil
}

func readBlob(dir, id string) ([]byte, error) {
	path := filepath.Join(dir, blobName)
	before, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		_, err = os.Lstat(filepath.Join(dir, BlobStageName(id)))
		switch {
		case err == nil:
			return nil, ErrBlobStaged
		case errors.Is(err, os.ErrNotExist):
			return nil, os.ErrNotExist
		default:
			return nil, ErrBlob
		}
	}
	if err != nil || !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > MaxBlobSize {
		return nil, ErrBlob
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrBlob
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || info.Size() != before.Size() {
		return nil, ErrBlob
	}
	sealed := make([]byte, before.Size())
	if _, err := io.ReadFull(f, sealed); err != nil {
		return nil, ErrBlob
	}
	return sealed, nil
}
