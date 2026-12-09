package signing

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The machine's SSH signing key, as the owner decided on 2026-12-07 that Studio's commits are
// signed. It lives in the folder signing of the client's state folder, readable only by the
// client's user, and its public half is registered on the person's GitHub account by the server.
const (
	keyFolder = "signing"
	keyName   = "id_ed25519"
	// KeyComment is the comment of the key in its files. The public key that the link reports has
	// no comment.
	KeyComment = "lgtm-studio"
	// maxPublicKeyBytes is the limit of SigningKeyMade.public_key.
	maxPublicKeyBytes = 1024
	// keygenLimit bounds one run of ssh-keygen, within the 20 seconds of MakeSigningKey.
	keygenLimit = 10 * time.Second
)

// makeKey keeps two commands of one client from making two keys at once.
var makeKey sync.Mutex

// KeyPath returns the path of the private half of the machine's signing key in the state folder.
func KeyPath(stateDir string) string { return filepath.Join(stateDir, keyFolder, keyName) }

// ReadyKey returns the path of the machine's signing key when it exists as a regular file of the
// client's user that only that user can read, and an empty string otherwise.
func ReadyKey(stateDir string) string {
	if !filepath.IsAbs(stateDir) {
		return ""
	}
	path := KeyPath(stateDir)
	if !privateFile(path) {
		return ""
	}
	return path
}

// privateFile reports a regular file, not a link, that belongs to the client's user and has the
// mode 0600 or less.
func privateFile(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

// MakeKey returns the public half of the machine's signing key in the OpenSSH form
// "ssh-ed25519 <base64>", without a comment. It makes an Ed25519 key without a passphrase, with the
// comment KeyComment, once: a later call reads the same key. The private half has the mode 0600 in
// a folder of mode 0700 and never leaves the machine.
//
// The refusal is NOT_WRITABLE when the folder or the key cannot be written, NOT_READABLE when the
// key in the folder cannot be read or is not an Ed25519 key, and FAILED otherwise, for example
// without ssh-keygen.
func MakeKey(ctx context.Context, stateDir string) (string, linkv1.SigningKeyRefusal) {
	const (
		none        = linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_UNSPECIFIED
		notWritable = linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_WRITABLE
		notReadable = linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_READABLE
		failed      = linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_FAILED
	)
	if !filepath.IsAbs(stateDir) {
		return "", failed
	}
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		return "", failed
	}
	makeKey.Lock()
	defer makeKey.Unlock()
	folder := filepath.Join(stateDir, keyFolder)
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", notWritable
	}
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
		return "", notWritable
	} else if info.Mode().Perm() != 0o700 && os.Chmod(folder, 0o700) != nil {
		return "", notWritable
	}
	path := KeyPath(stateDir)
	switch _, err := os.Lstat(path); {
	case err == nil:
		if !privateFile(path) {
			return "", notReadable
		}
		return publicKey(ctx, keygen, path)
	case !errors.Is(err, fs.ErrNotExist):
		return "", notReadable
	}

	// ssh-keygen writes a new key under a temporary name, which then takes the key's name without
	// replacing one that appeared meanwhile.
	temporary := filepath.Join(folder, ".new-"+rand.Text())
	defer func() { _ = os.Remove(temporary); _ = os.Remove(temporary + ".pub") }()
	if _, err := runKeygen(ctx, keygen, "-q", "-t", "ed25519", "-N", "", "-C", KeyComment, "-f", temporary); err != nil {
		if ctx.Err() == nil && os.WriteFile(temporary, nil, 0o600) != nil {
			return "", notWritable
		}
		return "", failed
	}
	if err := os.Chmod(temporary, 0o600); err != nil {
		return "", notWritable
	}
	if err := os.Link(temporary, path); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", notWritable
	}
	_ = os.Rename(temporary+".pub", path+".pub")
	if dir, err := os.Open(folder); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	if !privateFile(path) {
		return "", notReadable
	}
	return publicKey(ctx, keygen, path)
}

// publicKey derives the public half from the private key with ssh-keygen -y, and keeps its type and
// key without the comment.
func publicKey(ctx context.Context, keygen, path string) (string, linkv1.SigningKeyRefusal) {
	out, err := runKeygen(ctx, keygen, "-y", "-f", path)
	if err != nil {
		return "", linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_READABLE
	}
	fields := strings.Fields(string(out))
	if len(fields) < 2 || fields[0] != "ssh-ed25519" {
		return "", linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_READABLE
	}
	key := fields[0] + " " + fields[1]
	if len(key) > maxPublicKeyBytes {
		return "", linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_READABLE
	}
	return key, linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_UNSPECIFIED
}

// runKeygen runs ssh-keygen without a terminal and without an askpass program, so that it never
// asks a question.
func runKeygen(ctx context.Context, keygen string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, keygenLimit)
	defer cancel()
	cmd := Command(ctx, keygen, args...)
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if name == "SSH_ASKPASS" || name == "SSH_ASKPASS_REQUIRE" || name == "DISPLAY" || name == "WAYLAND_DISPLAY" {
			continue
		}
		env = append(env, entry)
	}
	cmd.Env = append(env, "SSH_ASKPASS_REQUIRE=never")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	return stdout.Bytes(), err
}
