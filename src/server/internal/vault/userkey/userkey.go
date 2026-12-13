// Package userkey protects a local server's encryption key for the signed-in user.
package userkey

import (
	"context"
	"encoding/hex"
	"errors"
)

const (
	keySize = 32
	service = "lgtm-studio.local-server.v1"
)

var errInvalid = errors.New("invalid local secret key or installation identifier")

// Load only retrieves an existing key. A failed unlock must never trigger setup.
func Load(ctx context.Context, dir, id string) ([]byte, error) {
	if err := validate(ctx, dir, id); err != nil {
		return nil, err
	}
	key, err := load(ctx, dir, id)
	if err == nil && len(key) != keySize {
		err = errInvalid
	}
	if err != nil {
		clear(key)
		return nil, err
	}
	return key, nil
}

// Save is for first setup only. The caller supplies a private directory and a
// fresh random installation identifier. Secret Service updates matching items.
func Save(ctx context.Context, dir, id string, key []byte) error {
	if err := validate(ctx, dir, id); err != nil {
		return err
	}
	if len(key) != keySize {
		return errInvalid
	}
	return save(ctx, dir, id, key)
}

func validate(ctx context.Context, dir, id string) error {
	// The identifier is also a token in a Keychain command on macOS.
	if dir == "" || len(id) != 32 {
		return errInvalid
	}
	if _, err := hex.DecodeString(id); err != nil {
		return errInvalid
	}
	return ctx.Err()
}
