package enroll

import (
	"bytes"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

// The tests of this file close the findings of issue 1644 that belong to the machine key.

// A key that is placed but whose folder sync failed is reported with ErrPlacedNotSynced and no
// credential, and the placed file holds a key that loads.
func TestCreateReportsPlacedNotSynced(t *testing.T) {
	// Serial. This case installs a process-wide state hook.
	path := filepath.Join(privateDir(t), "machine.key")
	restore := state.SetSyncFolderForTest(func(string) error { return errors.New("injected folder sync failure") })
	c, err := Create(path)
	restore()
	if !errors.Is(err, state.ErrPlacedNotSynced) || c != nil {
		t.Fatalf("Create with a failing folder sync gave %v, %v; want no credential and ErrPlacedNotSynced", c, err)
	}
	if _, err := Load(path); err != nil {
		t.Errorf("the placed key does not load: %v", err)
	}
}

// Load reads no more than the size limit of a key file, also when the file is far larger.
func TestLoadReadsAtMostTheKeyLimit(t *testing.T) {
	t.Parallel()
	_, goodPath := mustCreate(t)
	good, err := os.ReadFile(goodPath)
	if err != nil {
		t.Fatal(err)
	}
	const size = 10 << 20
	huge := filepath.Join(filepath.Dir(goodPath), "huge.key")
	if err := os.WriteFile(huge, append(bytes.Clone(good), bytes.Repeat([]byte("A"), size)...), 0o600); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	c, err := Load(huge)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrKeyInvalid) || c != nil {
		t.Errorf("Load of a 10 MiB key file gave %v, %v; want ErrKeyInvalid", c, err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 1<<20 {
		t.Errorf("Load of a 10 MiB key file allocated %d bytes, want far less than the file", allocated)
	}
}

// Only the one form of the key file loads: line feeds only, no headers, nothing inside the block
// after the encoded key.
func TestLoadRefusesOtherKeyForms(t *testing.T) {
	t.Parallel()
	_, goodPath := mustCreate(t)
	good, err := os.ReadFile(goodPath)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(good)
	if block == nil {
		t.Fatal("the created key is not a block")
	}
	withHeader := pem.EncodeToMemory(&pem.Block{Type: block.Type, Headers: map[string]string{"X-Note": "hi"}, Bytes: block.Bytes})
	longer := pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: append(bytes.Clone(block.Bytes), 0)})
	variants := map[string][]byte{
		"carriage returns":          []byte(strings.ReplaceAll(string(good), "\n", "\r\n")),
		"one carriage return after": append(bytes.Clone(bytes.TrimSuffix(good, []byte("\n"))), '\r', '\n'),
		"header":                    withHeader,
		"byte inside DER":           longer,
	}
	dir := filepath.Dir(goodPath)
	for name, content := range variants {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "_"))
		if err := os.WriteFile(p, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if c, err := Load(p); !errors.Is(err, ErrKeyInvalid) || c != nil {
			t.Errorf("%s: Load gave %v, %v; want ErrKeyInvalid", name, c, err)
		}
	}
	bare := filepath.Join(dir, "no_line_feed_after")
	if err := os.WriteFile(bare, bytes.TrimSuffix(good, []byte("\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bare); err != nil {
		t.Errorf("a key without a line feed after its block must load: %v", err)
	}
}
