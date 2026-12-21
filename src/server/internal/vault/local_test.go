package vault

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

type localTestKeys struct {
	dir, id            string
	key                []byte
	saves, loads       int
	failLoad, failSave bool
}

func (k *localTestKeys) Load(_ context.Context, dir, id string) ([]byte, error) {
	k.loads++
	if k.failLoad || dir != k.dir || id != k.id {
		return nil, errors.New("sensitive provider diagnostic")
	}
	return bytes.Clone(k.key), nil
}

func (k *localTestKeys) Save(_ context.Context, dir, id string, key []byte) error {
	k.saves++
	if k.failSave {
		return errors.New("sensitive provider diagnostic")
	}
	k.dir, k.id, k.key = dir, id, bytes.Clone(key)
	return nil
}

func openTestLocal(t *testing.T, dir string, keys *localTestKeys, initialize bool) *Local {
	t.Helper()
	l, err := OpenLocal(t.Context(), dir, keys, initialize)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

func readLocalFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLocalRestartAndPrivateRecords(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "vault")
	keys := new(localTestKeys)
	l := openTestLocal(t, dir, keys, true)
	seed, created, err := l.signingSeed(ctx, true)
	if err != nil || !created || seed == [32]byte{} {
		t.Fatal("The server failed to establish a new signing seed.")
	}
	if id, err := hex.DecodeString(keys.id); err != nil || len(id) != 16 || len(keys.key) != 32 || keys.dir != dir {
		t.Fatal("The server did not save a random installation identifier and key.")
	}
	const name = "account/confidential-login"
	value := []byte("synthetic-secret-value")
	for _, record := range []string{name, "account/other"} {
		if err := l.WriteSecret(ctx, record, value); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, l.record(name))
	before := readLocalFile(t, path)
	if err := l.WriteSecret(ctx, name, value); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(before, readLocalFile(t, path)) {
		t.Fatal("The server reused the previous ciphertext.")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatal("Expected an installation header and two records.")
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
			t.Fatal("A file has unsafe permissions.")
		}
		raw := readLocalFile(t, filepath.Join(dir, entry.Name()))
		for _, private := range [][]byte{seed[:], keys.key, value, []byte("confidential-login"), []byte("account")} {
			if bytes.Contains(raw, private) || strings.Contains(entry.Name(), string(private)) {
				t.Fatal("A file disclosed private information.")
			}
		}
	}
	l.Close()
	if l.key != [32]byte{} || l.Probe(ctx) != ErrLocalLocked {
		t.Fatal("Closing the vault left the key available.")
	}

	l = openTestLocal(t, dir, keys, false)
	if got, created, err := l.signingSeed(ctx, false); err != nil || created || got != seed || keys.saves != 1 {
		t.Fatal("The reopened server changed the signing identity.")
	}
	if l.Probe(ctx) != nil || keys.loads != 2 {
		t.Fatal("Health checks should authenticate without another user prompt.")
	}
	if err := l.WriteSecret(ctx, name, nil); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := l.ReadSecret(ctx, name); err != nil || !ok || len(got) != 0 {
		t.Fatal("An empty secret must be distinct from a deleted secret.")
	}
	if l.DeleteSecret(ctx, name) != nil || l.DeleteSecret(ctx, name) != nil {
		t.Fatal("Deletion should be idempotent.")
	}
	l.Close()
	l = openTestLocal(t, dir, keys, false)
	if _, ok, err := l.ReadSecret(ctx, name); err != nil || ok {
		t.Fatal("The server lost the deletion on restart.")
	}
	if got, ok, err := l.ReadSecret(ctx, "account/other"); err != nil || !ok || !bytes.Equal(got, value) {
		t.Fatal("The second account changed.")
	}
}

func TestLocalFailedUnlockNeverReplacesData(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "vault")
	keys := new(localTestKeys)
	if l, err := OpenLocal(ctx, dir, keys, false); err != ErrLocalDamaged || l != nil || keys.saves != 0 {
		t.Fatal("A read-only open initialized a new installation.")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("A read-only open created the directory.")
	}
	keys.failSave = true
	if _, err := OpenLocal(ctx, dir, keys, true); err != ErrLocalLocked {
		t.Fatal("The provider's failure was not sanitized.")
	}
	keys.failSave, keys.failLoad = false, true
	if _, err := OpenLocal(ctx, dir, keys, true); err != ErrLocalLocked {
		t.Fatal("The first start used a key that could not be reloaded.")
	}
	pending := readLocalFile(t, filepath.Join(dir, localPending))
	if _, err := OpenLocal(ctx, dir, keys, false); err != ErrLocalDamaged {
		t.Fatal("A read-only open published an uncommitted identity.")
	}
	keys.failLoad = false
	l := openTestLocal(t, dir, keys, true)
	if err := l.WriteSecret(ctx, "one", []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	l.Close()
	header := filepath.Join(dir, localHeader)
	if !bytes.Equal(pending, readLocalFile(t, header)) || keys.saves != 2 {
		t.Fatal("A retry replaced the staged identity.")
	}
	keys.failLoad = true
	if _, err := OpenLocal(ctx, dir, keys, true); err != ErrLocalLocked {
		t.Fatal("Opening a locked store should fail.")
	}
	keys.failLoad = false
	keys.key[0] ^= 1
	if _, err := OpenLocal(ctx, dir, keys, true); err != ErrLocalDamaged {
		t.Fatal("Opening with a different key should fail authentication.")
	}
	if keys.saves != 2 || !bytes.Equal(pending, readLocalFile(t, header)) {
		t.Fatal("The server replaced the key or header on a failed unlock.")
	}
	if err := os.Remove(header); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenLocal(ctx, dir, keys, true); err != ErrLocalDamaged || keys.saves != 2 {
		t.Fatal("A nonempty folder without a header should never initialize.")
	}
}

func TestLocalTamperAndAccountIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "vault")
	keys := new(localTestKeys)
	l := openTestLocal(t, dir, keys, true)
	for _, name := range []string{"a", "b"} {
		if err := l.WriteSecret(ctx, name, []byte("synthetic-"+name)); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, l.record("a"))
	swap := readLocalFile(t, filepath.Join(dir, l.record("b")))
	for _, bad := range [][]byte{swap, nil, swap[:len(swap)-1], make([]byte, maxLocalValue+localGCMOverhead+1)} {
		if err := os.WriteFile(path, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if value, ok, err := l.ReadSecret(ctx, "a"); err != ErrLocalDamaged || ok || value != nil {
			t.Fatal("A swapped or damaged record was read.")
		}
		if l.WriteSecret(ctx, "a", nil) != ErrLocalDamaged || l.DeleteSecret(ctx, "a") != ErrLocalDamaged ||
			!bytes.Equal(bad, readLocalFile(t, path)) {
			t.Fatal("A damaged secret was silently reset.")
		}
	}
	header := filepath.Join(dir, localHeader)
	bad := readLocalFile(t, header)
	bad[len(bad)-1] ^= 1
	if err := os.WriteFile(header, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if l.Probe(ctx) != ErrLocalDamaged || l.WriteSecret(ctx, "b", nil) != ErrLocalDamaged {
		t.Fatal("A damaged header left the vault operational.")
	}
	if _, _, err := l.signingSeed(ctx, true); err != ErrLocalDamaged {
		t.Fatal("The vault replaced its damaged seed.")
	}
	l.Close()
	if _, err := OpenLocal(ctx, dir, keys, true); err != ErrLocalDamaged || keys.saves != 1 {
		t.Fatal("A damaged vault initialized a second time.")
	}
}

func TestLocalNamesAndCancellation(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "vault")
	l := openTestLocal(t, dir, new(localTestKeys), true)
	ctx := t.Context()
	for _, name := range []string{"", "link", "link/signing-key", "..", "/a", "a//b", "A", strings.Repeat("a", maxSecretNameBytes+1)} {
		if _, _, err := l.ReadSecret(ctx, name); err != ErrSecretName ||
			l.WriteSecret(ctx, name, nil) != ErrSecretName || l.DeleteSecret(ctx, name) != ErrSecretName {
			t.Fatal("The local and dedicated providers must restrict the same names.")
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if l.WriteSecret(canceled, "a", nil) != context.Canceled || l.Probe(canceled) != context.Canceled {
		t.Fatal("The vault ignored cancellation.")
	}
	if _, ok, err := l.ReadSecret(ctx, "a"); err != nil || ok {
		t.Fatal("A canceled write persisted.")
	}
}

func TestLocalPrivateDirectoryAndLinks(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The fixture requires Unix permissions and symbolic links.")
	}
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "vault")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keys := new(localTestKeys)
	if _, err := OpenLocal(ctx, dir, keys, true); err != ErrLocalDamaged || keys.saves != 0 {
		t.Fatal("The vault accepted a public directory.")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenLocal(ctx, link, keys, true); err != ErrLocalDamaged || keys.saves != 0 {
		t.Fatal("The vault followed a directory link.")
	}
	l := openTestLocal(t, dir, keys, true)
	path := filepath.Join(dir, l.record("one"))
	if err := os.Symlink("missing", path); err != nil {
		t.Fatal(err)
	}
	if l.WriteSecret(ctx, "one", nil) != ErrLocalDamaged || l.DeleteSecret(ctx, "one") != ErrLocalDamaged {
		t.Fatal("A symbolic link appeared to be a missing record.")
	}
	if err := os.Chmod(filepath.Join(dir, localHeader), 0o644); err != nil {
		t.Fatal(err)
	}
	if l.Probe(ctx) != ErrLocalDamaged {
		t.Fatal("An exposed header remained healthy.")
	}
	if err := os.Chmod(filepath.Join(dir, localHeader), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	if l.Probe(ctx) != ErrLocalDamaged || l.WriteSecret(ctx, "two", nil) != ErrLocalDamaged {
		t.Fatal("The server kept writing to a moved directory.")
	}
}

func TestLocalConcurrentAccessAndClose(t *testing.T) {
	t.Parallel()
	l := openTestLocal(t, filepath.Join(t.TempDir(), "vault"), new(localTestKeys), true)
	var group sync.WaitGroup
	for i := range 16 {
		group.Go(func() {
			ctx := t.Context()
			if err := l.WriteSecret(ctx, "a", bytes.Repeat([]byte{byte(i)}, 96)); err != nil && err != ErrLocalLocked {
				t.Error(err)
			}
			got, ok, err := l.ReadSecret(ctx, "a")
			if err != ErrLocalLocked && (err != nil || !ok || len(got) != 96 || !bytes.Equal(got, bytes.Repeat(got[:1], 96))) {
				t.Error("A concurrent read saw a partial value.")
			}
		})
	}
	group.Go(l.Close)
	group.Wait()
}
