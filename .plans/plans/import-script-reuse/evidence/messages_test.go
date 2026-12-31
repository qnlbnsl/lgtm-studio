package mockups

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
)

// Use a fresh saved page frame, the review browser and real served file
// evidence. No active project, paid agent or recorded verdict is needed.
func TestSavedStudioMessages(t *testing.T) {
	address := reviewBrowserAddress(t)
	const root = "../../../../src/frontend/mockups/site"
	const name = "assets/shared/chunks/website.messages.mjs"
	original, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(original, []byte("Merge {branch} into {target}"), []byte("Combine {branch} into {target}"), 1)
	if bytes.Equal(original, changed) {
		t.Fatal("Missing title")
	}
	next := reviewCatalogs{name: parseMessages(changed)}
	if next[name] == nil {
		t.Fatal("Unsupported translation module")
	}
	listener := display.New(display.Options{Ports: []int{0}, BindHost: "127.0.0.1"})
	defer listener.Close()
	s := New(Options{Display: listener, ReviewBrowserURL: address})
	files, err := filepath.Glob(root + "/shared-git*.html")
	if err != nil || len(files) != 11 {
		t.Fatal(files, err)
	}
	kept := 0
	for _, file := range files {
		p := &previewInputs{commit: strings.Repeat("a", 40), entry: filepath.Base(file)}
		var suffix string
		p.page, suffix = mockPage(p.entry, func(ctx context.Context, path string) ([]byte, error) {
			if !filepath.IsLocal(path) {
				return nil, errNotFound
			}
			data, err := os.ReadFile(filepath.Join(root, path))
			if err != nil {
				return nil, errNotFound
			}
			p.add(path, data)
			return data, nil
		})
		report, err := s.inspectFrame(t.Context(), target{}, p, suffix, &link.ReadDesignRecordRequest{})
		verdict := previewOutcome(report, 0, "", false)
		if err != nil || verdict != "viewed" && verdict != "interactive" {
			t.Fatalf("%s %s %v", file, verdict, err)
		}
		var input struct{ Catalogs map[string]board.CatalogRead }
		if json.Unmarshal(p.snapshot(), &input) != nil || input.Catalogs[name].Digest == "" {
			t.Fatalf("No complete message trace for %s", file)
		}
		match := next.matches(name, input.Catalogs[name])
		if match == (p.entry == "shared-git-merge-review-dialog.html") {
			t.Fatalf("Wrong selection for %s", p.entry)
		}
		if match {
			kept++
		}
	}
	t.Logf("%d of %d observations still match. The merge dialog requires fresh review.", kept, len(files))
}
