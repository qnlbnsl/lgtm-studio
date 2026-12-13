package runner

import "os"

// A credential directory binds cache operations to one open account folder.
// Unverified platforms refuse to open it before handling any credentials.
type credentialDirectory interface {
	Name() string
	Close() error
	ReadDir(int) ([]os.DirEntry, error)
	Sync() error
	read(string, int64) ([]byte, error)
	write(string, []byte) error
	remove(string) error
}

func signInHome(state, harness, id string) (string, error) {
	dir, err := openSignInHome(state, harness, id)
	if err != nil {
		return "", err
	}
	return dir.Name(), dir.Close()
}
