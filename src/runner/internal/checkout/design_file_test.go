package checkout

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A save of the design editor writes any bytes into an existing file, also in the main checkout,
// where a repository's design file lives. A save of Files there is still refused, and a design
// save still needs the content that the editor read.
func TestDesignFileSaveWritesBinaryIntoTheMainCheckout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	main := f.open(t, f.main)
	if !main.ReadOnly {
		t.Fatal("the main checkout opened writable")
	}
	name := "design.fig"
	old := []byte("fig-kiwi\x00\x01old")
	if err := os.WriteFile(filepath.Join(f.main, name), old, 0o644); err != nil {
		t.Fatal(err)
	}
	base := sha256.Sum256(old)
	body := []byte("fig-kiwi\x00\xff\xfenew")
	request := &linkv1.WriteFile{Path: name, BaseSha256: base[:], Size: uint64(len(body))}
	var refusal *Error
	if _, err := main.WriteFile(request, body); !errors.As(err, &refusal) || refusal.Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY {
		t.Fatalf("a save of Files in the main checkout: %v, want it refused as read-only", err)
	}
	request.DesignFile = true
	stale := &linkv1.WriteFile{Path: name, BaseSha256: make([]byte, 32), Size: uint64(len(body)), DesignFile: true}
	if _, err := main.WriteFile(stale, body); !errors.As(err, &refusal) || refusal.Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		t.Fatalf("a design save of other content: %v, want it refused as changed", err)
	}
	reply, err := main.WriteFile(request, body)
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(body)
	if got, _ := os.ReadFile(filepath.Join(f.main, name)); string(got) != string(body) || string(reply.GetSha256()) != string(want[:]) {
		t.Fatalf("the file holds %q, reply %x", got, reply.GetSha256())
	}
	outside := &linkv1.WriteFile{Path: "../design.fig", BaseSha256: base[:], Size: uint64(len(body)), DesignFile: true}
	if _, err := main.WriteFile(outside, body); err == nil {
		t.Fatal("a design save outside the checkout was accepted")
	}
}

func TestDesignFileFirstSaveIsExclusive(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.main)
	req := &linkv1.WriteFile{DesignFile: true, Path: "design.fig", Size: 3}
	req.Path = "notes.txt"
	if _, err := c.WriteFile(req, []byte("one")); err == nil {
		t.Fatal("created non-drawing")
	}
	req.Path = "design/import-interface.fig"
	if _, err := c.WriteFile(req, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteFile(req, []byte("two")); err == nil {
		t.Fatal("overwrote a concurrent creation")
	}
	if body, err := os.ReadFile(filepath.Join(f.main, req.Path)); err != nil || string(body) != "one" {
		t.Fatal(string(body), err)
	}
}
