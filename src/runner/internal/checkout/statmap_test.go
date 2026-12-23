package checkout

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// G4, the client's half: the map's state comes from floorplan/index.html and the counts from
// floorplan/graph.json. A symbolic link in place of the page counts as no map.
func TestStatMapReadsThePageAndTheGraph(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	opened := f.open(t, f.worktree)

	stat, err := opened.StatMap()
	if err != nil || stat.GetExists() || stat.Counts != nil {
		t.Fatalf("no map yet: %v, %v", stat, err)
	}

	page := filepath.Join(f.worktree, "floorplan", "index.html")
	write(t, page, "<html>map</html>")
	write(t, filepath.Join(f.worktree, "floorplan", "graph.json"),
		`{"meta":{"generatedAt":"2026-12-02T10:00:00Z","counts":{"files":120,"loc":45000}},"nodes":[{},{},{}],"links":[{},{}]}`)
	stat, err = opened.StatMap()
	if err != nil || !stat.GetExists() || stat.GetSize() != uint64(len("<html>map</html>")) || stat.GetModifiedAt() == nil {
		t.Fatalf("map %v, %v", stat, err)
	}
	counts := stat.GetCounts()
	if counts.GetFiles() != 120 || counts.GetLines() != 45000 || counts.GetParts() != 3 || counts.GetLinks() != 2 ||
		!counts.GetGeneratedAt().AsTime().Equal(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("counts %v", counts)
	}

	// A graph that is not valid leaves the counts out, and the page still counts.
	write(t, filepath.Join(f.worktree, "floorplan", "graph.json"), "not json")
	if stat, err = opened.StatMap(); err != nil || !stat.GetExists() || stat.Counts != nil {
		t.Fatalf("a broken graph: %v, %v", stat, err)
	}

	// A symbolic link in place of the page, even to a file inside the checkout, is no map.
	if err := os.Remove(page); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.worktree, "README.md"), page); err != nil {
		t.Fatal(err)
	}
	if stat, err = opened.StatMap(); err != nil || stat.GetExists() {
		t.Fatalf("a link in place of the page: %v, %v", stat, err)
	}

	// A folder floorplan that is a link to another folder is no map either.
	if err := os.RemoveAll(filepath.Join(f.worktree, "floorplan")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.worktree, "elsewhere", "index.html"), "<html>other</html>")
	if err := os.Symlink("elsewhere", filepath.Join(f.worktree, "floorplan")); err != nil {
		t.Fatal(err)
	}
	if stat, err = opened.StatMap(); err != nil || stat.GetExists() {
		t.Fatalf("a linked folder: %v, %v", stat, err)
	}
}
