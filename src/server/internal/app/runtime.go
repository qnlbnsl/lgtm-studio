package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/userkey"
)

type systemKeys struct{}

func (systemKeys) Save(ctx context.Context, dir, id string, key []byte) error {
	return userkey.Save(ctx, dir, id, key)
}

func (systemKeys) Load(ctx context.Context, dir, id string) ([]byte, error) {
	return userkey.Load(ctx, dir, id)
}

var (
	errLocalWorkspace = errors.New("Use a private local data folder owned by the current user.")
	errLocalDatabase  = errors.New("The server could not open its local SQLite database.")
	errLocalLockLost  = errors.New("The server lost its local database lock.")
)

// A token issuer may open an existing installation but never create one. Avoid
// silently starting a new database beside an existing installation's secrets.
func openLocalStore(ctx context.Context, dir string, initialize bool) (*store.Store, error) {
	dir = filepath.Clean(dir)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) && initialize {
		if err := makeWorkspace(dir); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errLocalWorkspace
		}
		info, err = os.Lstat(dir)
	}
	if err != nil || !info.IsDir() || !privateWorkspace(dir, info) {
		return nil, errLocalWorkspace
	}
	path := filepath.Join(dir, "studio.sqlite")
	file, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) && initialize {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			return nil, errLocalDatabase
		}
	} else if err != nil || !file.Mode().IsRegular() || !privateWorkspace(path, file) {
		return nil, errLocalDatabase
	}
	s, err := store.OpenSQLite(ctx, path)
	if err != nil {
		return nil, errLocalDatabase
	}
	return s, nil
}

func localIdentity(ctx context.Context, s *store.Store, dir string, keys vault.UserKeys, initialize bool) (*vault.Local, vault.LinkIdentity, error) {
	if keys == nil {
		keys = systemKeys{}
	} else if !testing.Testing() {
		// Synthetic keys are available only in binaries built by go test.
		return nil, vault.LinkIdentity{}, vault.ErrLocalLocked
	}
	return vault.OpenLocalIdentity(ctx, s, filepath.Join(dir, "secrets"), keys, initialize)
}

// CreateLocalJoinToken issues a one-use token for the direct machine listener,
// which can differ from the port that serves the desktop website.
func CreateLocalJoinToken(ctx context.Context, cfg config.Config, keys vault.UserKeys, hostsServer bool) (string, error) {
	if cfg.Profile != config.Local || cfg.ValidateProfile() != nil || !validListenAddr(cfg.ListenAddr, false) {
		return "", config.ErrProfile
	}
	s, err := openLocalStore(ctx, cfg.DataFolder, false)
	if err != nil {
		return "", err
	}
	defer s.Close()
	local, identity, err := localIdentity(ctx, s, cfg.DataFolder, keys, false)
	if err != nil {
		return "", errors.New(localVaultLine(err))
	}
	defer local.Close()
	defer clear(identity.SigningKey)
	tokens := machines.NewTokens(s, machines.NewRegistry(), machines.Issuer{
		PublicURL: "http://" + cfg.ListenAddr,
		ServerKey: identity.SigningKey.Public().(ed25519.PublicKey),
	})
	token, err := tokens.Create(ctx, machines.TokenOptions{HostsServer: hostsServer})
	if err != nil {
		return "", errors.New("Could not create a local join token.")
	}
	return token.Text, nil
}

func localVaultLine(err error) string {
	if errors.Is(err, vault.ErrLocalLocked) {
		switch runtime.GOOS {
		case "linux":
			return "To open local server secrets, install secret-tool and unlock the original user's Secret Service keyring, then retry."
		case "darwin":
			return "To open local server secrets, unlock the original user's login Keychain and retry."
		case "windows":
			return "To open local server secrets, sign in with the original Windows account on this computer and retry."
		}
	}
	for _, known := range []error{vault.ErrLocalPin, vault.ErrLocalMismatch, vault.ErrNoPin, vault.ErrLocalLocked} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return vault.ErrLocalDamaged.Error()
}
