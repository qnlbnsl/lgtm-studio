package vault

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/userkey"
)

// A crash leaves the synced header, but the key store never saw Save.
// Use the same header bytes a real launch wrote, without touching a user account.
func interruptedFirstSave(t *testing.T) (string, []byte) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "vault")
	keys := &localTestKeys{failLoad: true}
	if _, err := OpenLocal(t.Context(), dir, keys, true); err != ErrLocalLocked {
		t.Fatal("Expected the publishing step to stop before the header was installed.")
	}
	return dir, readLocalFile(t, filepath.Join(dir, localPending))
}

type missingFirstKey struct{ localTestKeys }

func (k *missingFirstKey) Load(ctx context.Context, dir, id string) ([]byte, error) {
	if k.key == nil {
		return nil, os.ErrNotExist
	}
	return k.localTestKeys.Load(ctx, dir, id)
}

func TestLocalInterruptedBeforeKeySave(t *testing.T) {
	t.Parallel()
	dir, old := interruptedFirstSave(t)
	keys := new(missingFirstKey)
	local, err := OpenLocal(t.Context(), dir, keys, true)
	if err != nil {
		t.Fatal(err)
	}
	seed, created, err := local.signingSeed(t.Context(), true)
	local.Close()
	if err != nil || !created || keys.saves != 1 || bytes.Equal(old, readLocalFile(t, filepath.Join(dir, localHeader))) {
		t.Fatal("The incomplete installation did not establish a protected identity.")
	}
	again, err := OpenLocal(t.Context(), dir, keys, false)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got, _, err := again.signingSeed(t.Context(), false); err != nil || got != seed || keys.saves != 1 {
		t.Fatal("The recovered identity changed on restart.")
	}
}

func TestLocalInterruptedSetupRefusesOtherData(t *testing.T) {
	t.Parallel()
	for _, extra := range []string{"account-record", "key-v1.dpapi", localHeader} {
		t.Run(extra, func(t *testing.T) {
			t.Parallel()
			dir, before := interruptedFirstSave(t)
			path := filepath.Join(dir, extra)
			data := []byte("existing data")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			keys := new(missingFirstKey)
			if l, err := OpenLocal(t.Context(), dir, keys, true); !errors.Is(err, ErrLocalDamaged) || l != nil || keys.saves != 0 {
				t.Fatalf("Unexpected recovery with existing data: %v", err)
			}
			if !bytes.Equal(before, readLocalFile(t, filepath.Join(dir, localPending))) ||
				!bytes.Equal(data, readLocalFile(t, path)) {
				t.Fatal("Recovery modified existing data.")
			}
		})
	}
}

func TestLocalInterruptedSetupPreservesLockedKey(t *testing.T) {
	t.Parallel()
	dir, before := interruptedFirstSave(t)
	keys := &localTestKeys{failLoad: true}
	if l, err := OpenLocal(t.Context(), dir, keys, true); err != ErrLocalLocked || l != nil || keys.saves != 0 {
		t.Fatal("A failed unlock started setup again.")
	}
	if !bytes.Equal(before, readLocalFile(t, filepath.Join(dir, localPending))) {
		t.Fatal("The staged header changed while locked.")
	}
}

// A lost Save reply must not strand a durable Windows key without its header.
type lostSaveReply struct{ localTestKeys }

func (k *lostSaveReply) Save(ctx context.Context, dir, id string, key []byte) error {
	if err := k.localTestKeys.Save(ctx, dir, id, key); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "key-v1.dpapi"), []byte("synthetic sealed key"), 0600); err != nil {
		return err
	}
	return errors.New("synthetic lost reply")
}

func TestLocalInterruptedAfterKeySave(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "vault")
	keys := new(lostSaveReply)
	if l, err := OpenLocal(t.Context(), dir, keys, true); err != ErrLocalLocked || l != nil {
		t.Fatal("An ambiguous Save published an identity.")
	}
	pending := readLocalFile(t, filepath.Join(dir, localPending))
	l, err := OpenLocal(t.Context(), dir, keys, true)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if keys.saves != 1 || !bytes.Equal(pending, readLocalFile(t, filepath.Join(dir, localHeader))) {
		t.Fatal("The retry replaced the staged identity.")
	}
}

func TestLocalMissingKeyNeverReplacesPublishedIdentity(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "vault")
	openTestLocal(t, dir, new(localTestKeys), true).Close()
	path := filepath.Join(dir, localHeader)
	before := readLocalFile(t, path)
	keys := new(missingFirstKey)
	for _, initialize := range []bool{false, true} {
		if l, err := OpenLocal(t.Context(), dir, keys, initialize); err != ErrLocalLocked || l != nil || keys.saves != 0 {
			t.Fatal("A missing key caused reinitialization.")
		}
	}
	if !bytes.Equal(before, readLocalFile(t, path)) {
		t.Fatal("The original identity changed.")
	}
}

func TestLocalInterruptedSetupRespectsDatabasePin(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir, pending := interruptedFirstSave(t)
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "studio.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lock, err := db.AcquireServerInstance(ctx, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close(context.Background())
	if err := db.Migrate(ctx, Migrations()); err != nil {
		t.Fatal(err)
	}
	keys := new(missingFirstKey)
	if l, _, err := OpenLocalIdentity(ctx, db, dir, keys, false); err != ErrNoPin || l != nil || keys.saves != 0 {
		t.Fatal("A join command tried to initialize an interrupted installation.")
	}
	fingerprint := strings.Repeat("a", 64)
	if err := writePin(ctx, db, fingerprint); err != nil {
		t.Fatal(err)
	}
	if l, _, err := OpenLocalIdentity(ctx, db, dir, keys, true); err != ErrLocalDamaged || l != nil || keys.saves != 0 {
		t.Fatal("Startup retried initialization for a pinned workspace.")
	}
	if got, pinned, err := readPin(ctx, db); err != nil || !pinned || got != fingerprint ||
		!bytes.Equal(pending, readLocalFile(t, filepath.Join(dir, localPending))) {
		t.Fatal("The established pin or staged bytes changed.")
	}
}

type unreadableBlob struct{ localTestKeys }

func (k *unreadableBlob) Load(context.Context, string, string) ([]byte, error) {
	return nil, userkey.ErrBlob
}

func TestLocalInterruptedSetupPreservesDamagedBlob(t *testing.T) {
	t.Parallel()
	for _, contents := range []string{"", "truncated"} {
		dir, before := interruptedFirstSave(t)
		path := filepath.Join(dir, "key-v1.dpapi")
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		keys := new(unreadableBlob)
		if l, err := OpenLocal(t.Context(), dir, keys, true); err != ErrLocalDamaged || l != nil || keys.saves != 0 {
			t.Fatalf("A damaged protected file needs recovery guidance. Got %v", err)
		}
		if !bytes.Equal(before, readLocalFile(t, filepath.Join(dir, localPending))) || string(readLocalFile(t, path)) != contents {
			t.Fatal("The original files changed.")
		}
	}
}

type stagedBlob struct{ localTestKeys }

func (k *stagedBlob) Load(ctx context.Context, dir, id string) ([]byte, error) {
	if k.key == nil {
		return nil, userkey.ErrBlobStaged
	}
	return k.localTestKeys.Load(ctx, dir, id)
}

func TestLocalInterruptedBlobStaging(t *testing.T) {
	t.Parallel()
	for _, extra := range []string{"", "account-record", "key-v1.dpapi", "unrelated.tmp"} {
		t.Run("beside-"+extra, func(t *testing.T) {
			t.Parallel()
			dir, before := interruptedFirstSave(t)
			stage := filepath.Join(dir, userkey.BlobStageName(hex.EncodeToString(before[:localIDBytes])))
			if err := os.WriteFile(stage, []byte("partial"), 0600); err != nil {
				t.Fatal(err)
			}
			if extra != "" {
				if err := os.WriteFile(filepath.Join(dir, extra), []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			keys := new(stagedBlob)
			l, err := OpenLocal(t.Context(), dir, keys, true)
			if extra == "" {
				if err != nil {
					t.Fatal(err)
				}
				l.Close()
				if _, err := os.Lstat(stage); !errors.Is(err, os.ErrNotExist) || keys.saves != 1 {
					t.Fatal("The interrupted save was not retried.")
				}
				return
			}
			if l != nil || err != ErrLocalDamaged || keys.saves != 0 ||
				string(readLocalFile(t, stage)) != "partial" ||
				string(readLocalFile(t, filepath.Join(dir, extra))) != "existing" ||
				!bytes.Equal(before, readLocalFile(t, filepath.Join(dir, localPending))) {
				t.Fatal("Setup modified a workspace containing other data.")
			}
		})
	}
}

func TestLocalBlobCleanupRequiresWindowsStageAndMatchingID(t *testing.T) {
	t.Parallel()
	for _, match := range []bool{true, false} {
		dir, header := interruptedFirstSave(t)
		id := hex.EncodeToString(header[:localIDBytes])
		var keys UserKeys = new(missingFirstKey)
		if !match {
			id = strings.Repeat("b", len(id))
			keys = new(stagedBlob)
		}
		path := filepath.Join(dir, userkey.BlobStageName(id))
		if err := os.WriteFile(path, []byte("other data"), 0600); err != nil {
			t.Fatal(err)
		}
		if l, err := OpenLocal(t.Context(), dir, keys, true); err != ErrLocalDamaged || l != nil ||
			string(readLocalFile(t, path)) != "other data" || !bytes.Equal(header, readLocalFile(t, filepath.Join(dir, localPending))) {
			t.Fatal("An unrecognized staging file allowed setup to start over.")
		}
	}
}

func TestLocalBlobCleanupRejectsLinkedStage(t *testing.T) {
	t.Parallel()
	dir, header := interruptedFirstSave(t)
	stage := filepath.Join(dir, userkey.BlobStageName(hex.EncodeToString(header[:localIDBytes])))
	target := filepath.Join(t.TempDir(), "existing")
	if err := os.WriteFile(target, []byte("other data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, stage); err != nil {
		t.Skipf("Symlinks unavailable: %v", err)
	}
	keys := new(stagedBlob)
	if l, err := OpenLocal(t.Context(), dir, keys, true); err != ErrLocalDamaged || l != nil || keys.saves != 0 ||
		string(readLocalFile(t, stage)) != "other data" || !bytes.Equal(header, readLocalFile(t, filepath.Join(dir, localPending))) {
		t.Fatal("Setup followed or replaced a staging symlink.")
	}
}
