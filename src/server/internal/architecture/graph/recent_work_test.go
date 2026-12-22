package graph

import (
	"maps"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The commits of the recent work fixture.
var workC0, workC1, workC2, workC3 = strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("8", 40)

// recentWorkGraph builds the shop with recent changes since the previous scan: a changed store, a
// new worker file, a deleted read-me, a rename and two web files. The scan lists its commits since
// the commit since, and the saved notes apply.
func recentWorkGraph(t *testing.T, since string, notes []ChangeNote) *Graph {
	t.Helper()
	c0, c1, c2, c3 := workC0, workC1, workC2, workC3
	previous := shopScan()
	previous.Revision = strings.Repeat("e", 40)
	scan := shopScan()
	scan.Revision = strings.Repeat("f", 40)
	var kept []*linkv1.ArchitectureScanFile
	for _, f := range scan.GetFiles() {
		switch f.GetPath() {
		case "server/orders/store.go":
			f.Hash = "h-changed"
		case "docs/README.md":
			continue
		case "orphan/util.go":
			f.Path = "orphan/moved.go"
		}
		kept = append(kept, f)
	}
	scan.Files = append(kept, scanFile("worker/retry.go", catCode, "go", "worker", 10), scanFile("web/src/new.tsx", catCode, "tsx", "web", 10))
	scan.Dirty, scan.DirtyPaths = true, []string{"web/src/main.tsx"}
	scan.CommitsSince = since
	scan.Commits = []*linkv1.ArchitectureScanCommit{
		{Hash: c3, Paths: []string{"web/src/new.tsx"}},
		{Hash: c2, Paths: []string{"worker/retry.go", "server/orders/store.go"}},
		{Hash: c1, Paths: []string{"server/orders/store.go", "docs/README.md", "web/src/main.tsx", "web/src/new.tsx"}},
		{Hash: c0, Paths: []string{"orphan/util.go", "orphan/moved.go"}},
	}
	work := []Work{
		{TaskID: "task-older", Label: "1.1", Title: "Store orders", Asked: "Orders are kept.", Done: "The store keeps orders.", Commits: []string{c1}},
		{TaskID: "task-newer", Label: "1.2", Title: "Retry shipping", Asked: "Shipping retries.", Done: "The worker retries.",
			Goal:    "Make the shop recover from failed shipments without anyone stepping in.",
			Summary: "The worker retries failed shipments three times and records each attempt in the order store.",
			Commits: []string{c2, strings.Repeat("d", 40)}},
		{TaskID: "task-unlisted", Label: "2.1", Title: "Not between the scans", Done: "Elsewhere.", Commits: []string{strings.Repeat("9", 40)}},
	}
	g, err := Build(Input{Scan: scan, Plan: shopPlan(), Previous: previous, Work: work, Notes: notes})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestRecentWorkGroupsChangesUnderTheirTask checks that a recent change belongs to the task whose
// recorded commit the scan lists between the two scans, that the newest such commit decides, that
// a change that no listed commit of a task touched stays without a task, and that each area names the
// newest task that changed something inside it.
func TestRecentWorkGroupsChangesUnderTheirTask(t *testing.T) {
	t.Parallel()
	c1, c2 := workC1, workC2
	build := func(since string) *Graph { return recentWorkGraph(t, since, nil) }

	g := build(strings.Repeat("e", 40))
	got := map[string]string{}
	for _, c := range g.Summary().GetRecentChanges() {
		got[c.GetPath()] = c.GetTaskId()
	}
	want := map[string]string{
		// The newest commit that touched the file decides.
		"server/orders/store.go": "task-newer",
		"worker/retry.go":        "task-newer",
		"docs/README.md":         "task-older",
		// No task recorded the commit of the rename, and an uncommitted change has no commit.
		"orphan/moved.go":  "",
		"web/src/main.tsx": "",
		// The newest commit that touched it belongs to no task, although an older one of a task did.
		"web/src/new.tsx": "",
	}
	if !maps.Equal(got, want) {
		t.Errorf("the tasks of the changes = %v, want %v", got, want)
	}
	work := g.Summary().GetRecentWork()
	if len(work) != 2 || work[0].GetTaskId() != "task-newer" || work[1].GetTaskId() != "task-older" {
		t.Fatalf("recent work = %v", work)
	}
	if work[0].GetChanges() != 2 || !slices.Equal(work[0].GetCommits(), []string{c2}) || work[0].GetAsked() != "Shipping retries." ||
		work[0].GetDone() != "The worker retries." || work[0].GetTitle() != "Retry shipping" || work[0].GetLabel() != "1.2" {
		t.Errorf("the newer task = %v", work[0])
	}
	if work[1].GetChanges() != 1 || !slices.Equal(work[1].GetCommits(), []string{c1}) {
		t.Errorf("the older task = %v", work[1])
	}
	b, _ := g.Board("", 0, nil, nil)
	notes := map[string]string{}
	for _, c := range b.GetCards() {
		notes[c.GetId()] = c.GetChangeNote() + "|" + c.GetChangeTaskId()
	}
	for id, note := range map[string]string{
		// An area names the newest task inside it and carries no note, and no card falls back to the
		// task's own words.
		"a:server": "|task-newer", "a:worker": "|task-newer",
		"a:docs": "|task-older", "a:web": "|", "a:~unmapped": "|",
	} {
		if notes[id] != note {
			t.Errorf("the note of %s = %q, want %q", id, notes[id], note)
		}
	}

	// A list of commits that does not start at the previous scan proves nothing about the range.
	g = build(strings.Repeat("0", 40))
	for _, c := range g.Summary().GetRecentChanges() {
		if c.GetTaskId() != "" {
			t.Errorf("%s belongs to %s without a list from the previous scan", c.GetPath(), c.GetTaskId())
		}
	}
	if len(g.Summary().GetRecentWork()) != 0 {
		t.Errorf("recent work without a list = %v", g.Summary().GetRecentWork())
	}
}
