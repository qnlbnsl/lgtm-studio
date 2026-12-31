package checkout

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSavedStudioComposer(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.worktree)
	source := "src/client/ui/src/ui.tsx"
	var d setupDocument
	// The original source tree predates the separate message catalog.
	data := run(t, "../../../../", "show", "213aec5ad0a32f5bd11bd72822caa71246cf774b:.lgtm/studio.json")
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	// Only the fixture borrows Git objects. Restore the complete original tree
	// to its own temporary worktree before asking the current writer to save it.
	objects := run(t, "../../../../", "rev-parse", "--path-format=absolute", "--git-path", "objects")
	write(t, filepath.Join(f.main, ".git/objects/info/alternates"), objects+"\n")
	run(t, f.worktree, "restore", "--source", d.Source, "--staged", "--worktree", "--", ".")
	run(t, f.worktree, "commit", "-qm", "Saved sources")
	base := run(t, f.worktree, "rev-parse", "HEAD")
	paths := slices.Sorted(maps.Keys(d.Objects))
	paths = slices.DeleteFunc(paths, func(p string) bool { return p == guideFile })
	start := time.Now()
	_, err := c.CommitSetup(t.Context(), &link.CommitSetup{Head: base, Summary: d.Summary, ImportBranch: "lead", RequireGuide: true, Design: d.Design, Screens: d.Screens, AssetPaths: paths, AssetIndex: d.Index})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("Setup writer", time.Since(start))
	var recorded setupDocument
	recordedBytes, err := os.ReadFile(filepath.Join(f.worktree, setupPath))
	if err != nil || json.Unmarshal(recordedBytes, &recorded) != nil || len(recorded.Loads) == 0 {
		t.Fatal("missing loads", err)
	}
	t.Logf("Saved %d objects, %d parents with loaded dependencies", len(recorded.Objects), len(recorded.Loads))
	src, err := os.ReadFile(filepath.Join(f.worktree, source))
	if err != nil {
		t.Fatal(err)
	}
	next := strings.Replace(string(src), "'thread:' + agentId", "'changed:' + agentId", 1)
	if next == string(src) {
		t.Fatal("No edit")
	}
	write(t, filepath.Join(f.worktree, source), next)
	head := commitAll(t, f.worktree, "Change only Composer")
	start = time.Now()
	inv, err := c.SetupAt(t.Context(), head)
	if err != nil || inv.Invalid {
		t.Fatal("invalid setup", err)
	}
	t.Logf("Surviving screens %d of %d in %v", len(inv.Screens), len(d.Screens), time.Since(start))
	var index portableAssets
	if err := json.Unmarshal(d.Index, &index); err != nil {
		t.Fatal(err)
	}
	var removed []string
	for _, c := range index.Mockups.Components {
		if c.Name == "Composer" {
			removed = c.ScreenIds
		}
	}
	if len(inv.Screens) != 43 || len(removed) != 43 {
		t.Fail()
	}
	for _, s := range index.Mockups.Screens {
		if slices.Contains(removed, s.Id) == slices.Contains(inv.Screens, s.Path) {
			t.Errorf("wrong screen %s", s.Id)
		}
	}
}
