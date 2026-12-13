package vault

import (
	"context"
	"errors"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	ErrLocalPin      = errors.New("The server could not read or write the signing key fingerprint in SQLite.")
	ErrLocalMismatch = errors.New("The protected signing key does not match this workspace. Restore its original local secrets before restarting.")
)

// OpenLocalIdentity opens the local vault under the server instance lock. The
// join-token command may also read an established identity, with initialize=false.
// Only the absence of a database pin permits the first creation of a vault.
func OpenLocalIdentity(ctx context.Context, s *store.Store, dir string, keys UserKeys, initialize bool) (*Local, LinkIdentity, error) {
	pin, pinned, err := readPin(ctx, s)
	if err != nil {
		return nil, LinkIdentity{}, ErrLocalPin
	}
	if !pinned && !initialize {
		return nil, LinkIdentity{}, ErrNoPin
	}

	local, err := OpenLocal(ctx, dir, keys, !pinned)
	if err != nil {
		return nil, LinkIdentity{}, err
	}
	seed, created, err := local.signingSeed(ctx, !pinned)
	if err != nil {
		local.Close()
		return nil, LinkIdentity{}, err
	}
	key := storedKey{seed: seed, version: 1}
	clear(seed[:])
	id := newIdentity(&key)
	if pinned {
		if pin != id.Fingerprint {
			err = ErrLocalMismatch
		}
	} else {
		id.adopted = !created
		if write := writePin(ctx, s, id.Fingerprint); write != nil {
			err = ErrLocalPin
			if errors.Is(write, ErrReplaced) {
				err = ErrLocalMismatch
			}
		}
	}
	if err != nil {
		clear(id.SigningKey)
		local.Close()
		return nil, LinkIdentity{}, err
	}
	return local, id, nil
}
