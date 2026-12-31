package designroom

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
)

func (f *fixture) importFile() func() error {
	f.t.Helper()
	read, err := f.opened.ReadDesign("shop.fig")
	if err != nil {
		f.t.Fatal(err)
	}
	// Stand in for a capture that leaves the existing pages intact.
	data := append(bytes.Clone(read.Data), 0)
	return func() error {
		_, err := f.WriteFile(f.t.Context(), f.opened, &linkv1.WriteFile{Path: "shop.fig", BaseSha256: read.Info.Sha256, DesignFile: true, Size: uint64(len(data))}, data)
		return err
	}
}

func TestImportWriteOverAcceptedEdit(t *testing.T) {
	f := start(t)
	p, _, _ := f.join(1)
	base, _ := f.tool("list_pages", nil)
	write := f.importFile()
	f.tool("create_page", base)
	if err := write(); err == nil || checkout.AsCallError(err).GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		t.Fatalf("stale capture: %v", err)
	}
	if err := f.importFile()(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("old room still open")
	}
	_, _, _, err := f.Prepare(t.Context(), f.opened, &linkv1.PrepareDesign{Path: "shop.fig", Actor: "Agent", Save: true})
	if err == nil || checkout.AsCallError(err).GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		t.Fatal("confirmed the replaced drawing", err)
	}
	if _, pages := f.tool("list_pages", nil); !strings.Contains(pages, "New page") {
		t.Fatal("capture lost the accepted edit", pages)
	}
}

func TestImportWithoutRoom(t *testing.T) {
	t.Setenv("LGTM_TEST_OPENPENCIL_WORKER", t.TempDir()+"/missing")
	f := start(t)
	if err := f.importFile()(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.root); !os.IsNotExist(err) {
		t.Fatal("import created room state", err)
	}
}

// Each capture starts with an older file. Keep sending edits while the
// exporter runs and while the importer builds the replacement.
func TestImportDuringSteadyEditing(t *testing.T) {
	f := start(t)
	for turn := 1; turn <= 3; turn++ {
		p, _, _ := f.join(turn)
		stale := f.importFile()
		base, _ := f.tool("list_pages", nil)
		f.tool("create_page", base)
		// Use a distinct editor clock for each turn.
		send := func(n uint64) error {
			frame := edit()
			frame.GetEdit().Number = n
			frame.GetEdit().Data[3] += byte(turn*10 + int(n%10))
			return p.Send(t.Context(), frame)
		}
		if err := send(1); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			for n := uint64(2); ; n++ {
				if err := send(n); err != nil {
					done <- err
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		if err := stale(); err != changed {
			t.Fatal("expected a fresh read", err)
		}
		retry := f.importFile()
		time.Sleep(50 * time.Millisecond)
		if err := retry(); err != nil {
			t.Fatal("retry starved", err)
		}
		if err := <-done; err != context.Canceled {
			t.Fatal(err)
		}
		if _, pages := f.tool("list_pages", nil); strings.Count(pages, "New page") != turn {
			t.Fatal("missing edits", turn, pages)
		}
	}
}
