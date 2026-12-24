package servertest

import (
	"bytes"
	"context"
	"os"
	"sync"
)

// userKeys stands in for the operating system of a single test user. Only the
// wrapping key lives here. The real local vault still reads and writes its files.
type userKeys struct {
	file   string // A candidate shares one disposable wrapping key with its server child.
	mu     sync.Mutex
	values map[[2]string][]byte
}

func (u *userKeys) Load(_ context.Context, dir, id string) ([]byte, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.file != "" {
		return os.ReadFile(u.file)
	}
	value, ok := u.values[[2]string{dir, id}]
	if !ok {
		return nil, os.ErrNotExist
	}
	return bytes.Clone(value), nil
}

func (u *userKeys) Save(_ context.Context, dir, id string, key []byte) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.file != "" {
		return os.WriteFile(u.file, key, 0600)
	}
	u.values[[2]string{dir, id}] = bytes.Clone(key)
	return nil
}
