package checkout

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestStudioImportRoundTrip(t *testing.T) {
	f := newFixture(t)
	run(t, f.main, "config", "user.name", "Studio")
	run(t, f.main, "config", "user.email", "studio@example.test")
	write(t, filepath.Join(f.main, "src", "api", "index.ts"), "import {read} from '../data/read.js'\n")
	write(t, filepath.Join(f.main, "src", "data", "read.ts"), "export const read = 1\n")
	write(t, filepath.Join(f.main, "screens", "home.html"), "<p>Demo</p>")
	run(t, f.main, "add", "src", "screens")
	run(t, f.main, "commit", "-m", "Add source")
	c := f.open(t, f.main)
	ctx := t.Context()
	inv, err := c.RepositoryScan(ctx)
	if err != nil || inv.Head == "" || len(inv.Mockups) == 0 || !strings.Contains(inv.String(), "dependencies:\"src/data\"") {
		t.Fatalf("scan %v %v", inv, err)
	}
	write(t, filepath.Join(f.main, "unrelated.txt"), "private")
	run(t, f.main, "add", "unrelated.txt")
	req := &link.CommitSetup{Head: inv.Head, Summary: "The API reads data.", Screens: inv.Mockups}
	saved, err := c.CommitSetup(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !c.SetupCommit(ctx, saved.Commit, inv.Head) || c.SetupCommit(ctx, saved.Commit, saved.Commit) {
		t.Fatal("incorrect publication guard")
	}
	if run(t, f.main, "diff", "--cached", "--name-only") != "unrelated.txt" {
		t.Fatal("staged work changed")
	}
	if _, err := c.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted stale head")
	}
	run(t, f.workspace, "clone", "--no-local", f.main, "imported")
	other := f.open(t, filepath.Join(f.workspace, "imported"))
	got, err := other.RepositoryScan(ctx)
	if err != nil || got.Summary != req.Summary || got.Source != inv.Head || len(got.Screens) != len(req.Screens) {
		t.Fatalf("restore %v %v", got, err)
	}
}

func TestStudioImportMoreThan32Screens(t *testing.T) {
	d := setupDocument{Version: 1, Source: strings.Repeat("b", 40), Summary: "Sample screens"}
	for i := 0; i < 64; i++ {
		d.Screens = append(d.Screens, fmt.Sprintf("mockups/%d.html", i))
	}
	if !validSetup(d) {
		t.Fatal("valid recorded screens cannot round trip")
	}
	d.Screens = append(d.Screens, "overflow.html")
	if validSetup(d) {
		t.Fatal("accepted more screens than record_mocks supports")
	}
}
