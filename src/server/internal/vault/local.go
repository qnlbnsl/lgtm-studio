package vault

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sync"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/userkey"
)

var (
	ErrLocalLocked  = errors.New("Unlock the operating system's secret store for this user and retry opening the local server secrets.")
	ErrLocalDamaged = errors.New("The server could not access or verify its local secrets. Check permissions and restore the original protected data if needed.")
)

// Local holds the unlocked key until Close. The server holds its exclusive
// database lock throughout initialization and is the only writer.
type Local struct {
	mu      sync.Mutex
	root    *os.Root
	id      string
	key     [32]byte
	created bool
}

const (
	localHeader  = "vault-v1"
	localPending = ".initializing-v1"
	localIDBytes = 16
	// The header stores a public locator and an encrypted signing seed.
	localGCMOverhead = 12 + 16 // A random nonce and an authentication tag.
	localHeaderBytes = localIDBytes + 32 + localGCMOverhead
	maxLocalValue    = 1 << 20
)

// OpenLocal initializes only an empty installation with permission to do so.
// A pinned server and the join-token command always pass false.
func OpenLocal(ctx context.Context, dir string, keys UserKeys, initialize bool) (*Local, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if keys == nil {
		return nil, ErrLocalLocked
	}
	root, err := openLocalDir(dir, initialize)
	if err != nil {
		return nil, err
	}
	l := &Local{root: root}
	if err := l.unlock(ctx, keys, initialize); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func (l *Local) unlock(ctx context.Context, keys UserKeys, initialize bool) error {
	header, found, err := l.readFile(localHeader, localHeaderBytes)
	if err != nil {
		return err
	}
	if found {
		return l.loadHeader(ctx, keys, header, false)
	}
	if !initialize {
		return ErrLocalDamaged
	}

	// Only the server holding the startup lock without a database pin
	// may resume a first installation. A saved key must authenticate the
	// original staged header before it can be published.
	header, pending, err := l.readFile(localPending, localHeaderBytes)
	if err != nil {
		return err
	}
	if pending {
		err = l.loadHeader(ctx, keys, header, true)
		switch err {
		case nil:
			return l.publishHeader()
		case os.ErrNotExist, userkey.ErrBlobStaged:
			// A crash before Save left an unpublished candidate. Never
			// remove it beside an account, protected key or unknown file.
			if err == userkey.ErrBlobStaged {
				// Windows may have stopped while flushing a private
				// staging file, before linking it to the final name.
				stage := userkey.BlobStageName(l.id)
				if !l.onlyPending(header, stage) || l.root.Remove(stage) != nil {
					return ErrLocalDamaged
				}
			}
			if !l.onlyPending(header, "") || l.root.Remove(localPending) != nil {
				return ErrLocalDamaged
			}
			if err := l.syncDir(); err != nil {
				return err
			}
		default:
			return err
		}
	}
	if !l.emptyDir() {
		return ErrLocalDamaged
	}
	header, err = l.stage(ctx, keys)
	if err != nil {
		return err
	}
	l.created = true
	// Always reread the key. Do not retry a failed save in this launch.
	if err := l.loadHeader(ctx, keys, header, false); err != nil {
		return err
	}
	return l.publishHeader()
}

func (l *Local) publishHeader() error {
	// Link publishes the synced header without replacing any prior identity.
	if l.root.Link(localPending, localHeader) != nil || l.root.Remove(localPending) != nil {
		return ErrLocalDamaged
	}
	return l.syncDir()
}

// A missing key is distinct from a locked provider, a failed read or a
// corrupt header. Only the first case can be a crash before saving the key.
func (l *Local) loadHeader(ctx context.Context, keys UserKeys, header []byte, pending bool) error {
	if len(header) != localHeaderBytes {
		return ErrLocalDamaged
	}
	l.id = hex.EncodeToString(header[:localIDBytes])
	key, err := keys.Load(ctx, l.root.Name(), l.id)
	defer clear(key)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if pending && len(key) == 0 && (err == os.ErrNotExist || err == userkey.ErrBlobStaged) {
		return err
	}
	if errors.Is(err, userkey.ErrBlob) || errors.Is(err, userkey.ErrBlobStaged) {
		return ErrLocalDamaged
	}
	if err != nil || len(key) != len(l.key) {
		return ErrLocalLocked
	}
	copy(l.key[:], key)
	seed, err := l.decrypt("", header[localIDBytes:])
	clear(seed)
	if err != nil {
		return err
	}
	return ctx.Err()
}

func (l *Local) stage(ctx context.Context, keys UserKeys) ([]byte, error) {
	var id [localIDBytes]byte
	var seed [32]byte
	defer clear(seed[:])
	defer clear(l.key[:])
	rand.Read(id[:])
	rand.Read(seed[:])
	rand.Read(l.key[:])
	l.id = hex.EncodeToString(id[:])
	header := append(id[:], l.encrypt("", seed[:])...)
	if err := l.writeNew(localPending, header); err != nil {
		return nil, err
	}
	if err := l.syncDir(); err != nil {
		_ = l.root.Remove(localPending)
		return nil, err
	}
	if err := keys.Save(ctx, l.root.Name(), l.id, l.key[:]); err != nil {
		// An ambiguous Save may already have installed the Windows key.
		// Keep its only locator so a retry can verify that same key.
		if l.onlyPending(header, "") {
			_ = l.root.Remove(localPending)
			_ = l.syncDir()
		}
		if errors.Is(err, userkey.ErrBlob) {
			return nil, ErrLocalDamaged
		}
		return nil, ErrLocalLocked
	}
	return header, nil
}

// Separate the filename and encryption keys. A different installation,
// record name or purpose changes the result. Only the header uses an empty name.
func (l *Local) derive(purpose, name string) []byte {
	mac := hmac.New(sha256.New, l.key[:])
	mac.Write([]byte(localHeader + "/" + l.id + "/" + purpose + "/" + name))
	return mac.Sum(nil)
}

func (l *Local) record(name string) string {
	return hex.EncodeToString(l.derive("file", name))
}

func (l *Local) cipher(name string) cipher.AEAD {
	key := l.derive("value", name)
	defer clear(key)
	// SHA-256 always supplies an AES-256 key, and AES supports GCM.
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCMWithRandomNonce(block)
	return aead
}

func (l *Local) encrypt(name string, value []byte) []byte {
	return l.cipher(name).Seal(nil, nil, value, nil)
}

func (l *Local) decrypt(name string, data []byte) ([]byte, error) {
	value, err := l.cipher(name).Open(nil, nil, data, nil)
	if err != nil {
		return nil, ErrLocalDamaged
	}
	return value, nil
}

func (l *Local) signingSeed(ctx context.Context, initialize bool) (seed [32]byte, created bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	value, err := l.readSeed(ctx)
	if err != nil {
		return seed, false, err
	}
	copy(seed[:], value)
	clear(value)
	created = l.created && initialize
	l.created = false
	return seed, created, nil
}

func (l *Local) readSeed(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if l.root == nil {
		return nil, ErrLocalLocked
	}
	// A renamed directory stays accessible through its open handle. Refuse
	// writes that would disappear from the configured path on the next start.
	info, err := os.Lstat(l.root.Name())
	if err != nil || !sameLocalDir(l.root, info) || !privateLocalDir(l.root.Name(), info) {
		return nil, ErrLocalDamaged
	}
	header, _, err := l.readFile(localHeader, localHeaderBytes)
	if err != nil || len(header) != localHeaderBytes || hex.EncodeToString(header[:localIDBytes]) != l.id {
		return nil, ErrLocalDamaged
	}
	return l.decrypt("", header[localIDBytes:])
}

// Probe authenticates the on-disk identity with the current unlocked key.
// Health polling never prompts the user to unlock their session again.
func (l *Local) Probe(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.check(ctx)
}

func (l *Local) check(ctx context.Context) error {
	seed, err := l.readSeed(ctx)
	clear(seed)
	return err
}

func (l *Local) ReadSecret(ctx context.Context, name string) ([]byte, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validSecretName(name) {
		return nil, false, ErrSecretName
	}
	if err := l.check(ctx); err != nil {
		return nil, false, err
	}
	return l.readSecret(name)
}

func (l *Local) readSecret(name string) ([]byte, bool, error) {
	data, found, err := l.readFile(l.record(name), maxLocalValue+localGCMOverhead)
	if err != nil || !found {
		return nil, false, err
	}
	value, err := l.decrypt(name, data)
	return value, err == nil, err
}

// Before replacing or deleting an existing record authenticate the old value.
// Corruption cannot turn into a silent reset of an account.
func (l *Local) change(ctx context.Context, name string, value []byte, remove bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validSecretName(name) {
		return ErrSecretName
	}
	if err := l.check(ctx); err != nil {
		return err
	}
	old, found, err := l.readSecret(name)
	clear(old)
	if err != nil {
		return err
	}
	path := l.record(name)
	if remove {
		if !found {
			return nil
		}
		if l.root.Remove(path) != nil {
			return ErrLocalDamaged
		}
	} else {
		if len(value) > maxLocalValue {
			return ErrLocalDamaged
		}
		temp := ".write-" + rand.Text()
		if err := l.writeNew(temp, l.encrypt(name, value)); err != nil {
			return err
		}
		if l.root.Rename(temp, path) != nil {
			_ = l.root.Remove(temp)
			return ErrLocalDamaged
		}
	}
	return l.syncDir()
}

func (l *Local) WriteSecret(ctx context.Context, name string, value []byte) error {
	return l.change(ctx, name, value, false)
}

func (l *Local) DeleteSecret(ctx context.Context, name string) error {
	return l.change(ctx, name, nil, true)
}

// Close forgets the key and permanently disables this handle.
func (l *Local) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	clear(l.key[:])
	if l.root != nil {
		_ = l.root.Close()
		l.root = nil
	}
}
