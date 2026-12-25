package checkout

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

func scanObject(t *testing.T, c *Checkout, input string, args ...string) string {
	t.Helper()
	out, err := gitOutput(t.Context(), c.git, c.Path, []byte(input), args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func installScanTree(t *testing.T, c *Checkout, root string) string {
	t.Helper()
	head := run(t, c.Path, "commit-tree", root, "-p", "HEAD", "-m", "Scan fixture")
	run(t, c.Path, "read-tree", "-mu", "HEAD", head)
	run(t, c.Path, "update-ref", "HEAD", head)
	return head
}

// Reuse one subtree under 90 names so Git lists 90,000 paths without
// creating that many files on disk. Only the final test needs a worktree.
func TestImportSnapshotLargeTree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	blob := scanObject(t, c, "func TestLast() {}\n", "hash-object", "-w", "--stdin")
	var leaves, dirs strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&leaves, "100644 blob %s\tdata-file-with-a-long-name-%04d.txt\n", blob, i)
	}
	tree := scanObject(t, c, leaves.String(), "mktree")
	for i := range 90 {
		fmt.Fprintf(&dirs, "040000 tree %s\td%02d\n", tree, i)
	}
	tail := scanObject(t, c, "100755 blob "+blob+"\tlast_test.go\n", "mktree")
	root := scanObject(t, c, dirs.String()+"040000 tree "+tail+"\ttail\n", "mktree")
	run(t, f.main, "sparse-checkout", "set", "--cone", "tail")
	head := installScanTree(t, c, root)

	// Each repeated path takes 40 bytes with its terminator. Even the
	// shortest regular-file metadata adds more than 60 bytes per entry.
	const names = 90000*len("d00/data-file-with-a-long-name-0000.txt\x00") + len("tail/last_test.go\x00")
	if names >= scanPathBudget || names+90000*60 <= scanPathBudget {
		t.Fatal("fixture no longer crosses the limit with metadata alone")
	}
	opened, err := c.RepositoryScan(t.Context())
	if err != nil || opened.Head != head || opened.Changed || opened.Partial || opened.Tests != 1 {
		t.Fatalf("opening scan: %v, %v", opened, err)
	}
	snapshot, err := c.ImportSnapshot(t.Context())
	if err != nil || snapshot.Head != head || snapshot.Partial || snapshot.Files != 1 || snapshot.Tests != 1 {
		t.Fatalf("pinned scan lost the last test: %v, %v", snapshot, err)
	}
}

func TestScanPathBudget(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	blob := scanObject(t, c, "func TestOne() {}\n", "hash-object", "-w", "--stdin")
	file := func(name string) string { return "100644 blob " + blob + "\t" + name + "\n" }
	mobile := scanObject(t, c, file("a_test.go"), "mktree")
	web := scanObject(t, c, file("a_test.go")+file("b_test.go"), "mktree")
	clients := scanObject(t, c, "040000 tree "+mobile+"\tmobile\n040000 tree "+web+"\tweb\n", "mktree")
	root := scanObject(t, c, file("a_test.go")+"040000 tree "+clients+"\trunners\n"+file("z_test.go"), "mktree")
	installScanTree(t, c, root)

	const prefix = "a_test.go\x00clients/mobile/a_test.go\x00clients/web/a_test.go\x00"
	const all = prefix + "clients/web/b_test.go\x00z_test.go\x00"
	for _, committed := range []bool{false, true} {
		full, err := c.scanRepository(t.Context(), committed, len(all))
		if err != nil || full.Partial || full.Tests != 5 {
			t.Fatalf("exact fit (committed %t): %v, %v", committed, full, err)
		}
		for _, limit := range []int{len(prefix), len(prefix + "clients/web/b_test.go")} {
			inv, err := c.scanRepository(t.Context(), committed, limit)
			if err != nil || !inv.Partial || inv.Tests != 3 || inv.Files != 3 || len(inv.Components) != 2 {
				t.Fatalf("budget %d (committed %t): %v, %v", limit, committed, inv, err)
			}
			root, clients := inv.Components[0], inv.Components[1]
			if !root.CountsPartial || !clients.CountsPartial || len(clients.Subpaths) != 2 ||
				clients.Subpaths[0].CountsPartial || !clients.Subpaths[1].CountsPartial {
				t.Fatalf("only Root, clients and clients/web lost files: %v", inv)
			}
		}
	}
}

func TestImportSnapshotBlobLimitKeepsLaterPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	blob := scanObject(t, c, "func TestOne() {}\n", "hash-object", "-w", "--stdin")
	var files strings.Builder
	for i := range dependencyFileLimit + countFileLimit {
		fmt.Fprintf(&files, "100644 blob %s\tf%05d.go\n", blob, i)
	}
	bulk := scanObject(t, c, files.String(), "mktree")
	tail := scanObject(t, c, "100644 blob "+blob+"\tlast_test.go\n", "mktree")
	root := scanObject(t, c, "040000 tree "+bulk+"\tbulk\n040000 tree "+tail+"\ttail\n", "mktree")
	run(t, f.main, "sparse-checkout", "set", "--cone", "tail")
	installScanTree(t, c, root)
	inv, err := c.ImportSnapshot(t.Context())
	if err != nil || !inv.Partial || len(inv.Components) != 2 {
		t.Fatalf("missing later component: %v, %v", inv, err)
	}
	last := inv.Components[1]
	if last.Name != "tail" || last.Files != 1 || last.Tests != 0 || !last.CountsPartial {
		t.Fatalf("unsampled test was dropped or counted from the worktree: %v", last)
	}
}

func TestScanGitRecords(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	var records []string
	visit := func(b []byte) error {
		records = append(records, string(b))
		return nil
	}
	// Use a blob as the stream so the fixture can include an uncheckoutable
	// name and an unterminated entry after a valid one.
	data := strings.Repeat("x", 8192) + "suffix\x00whole\x00truncated"
	blob := scanObject(t, c, data, "hash-object", "-w", "--stdin")
	err := c.scanGitRecords(t.Context(), visit, "cat-file", "blob", blob)
	if err == nil || len(records) != 1 || records[0] != "whole" {
		t.Fatalf("expected only the whole record and an error, got %q, %v", records, err)
	}
	records = nil
	err = c.scanGitRecords(t.Context(), visit, "ls-files", "-z", "--error-unmatch", "--", "README.md", "missing")
	if err == nil || len(records) != 1 || records[0] != "README.md" {
		t.Fatalf("expected Git's failure after valid output, got %q, %v", records, err)
	}
}

// The snapshot covers every tracked file that can draw a screen, also those that the counts leave
// out, so that a path that it lacks is new.
func TestImportSnapshotScreenSources(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	page := "export default function Orders() {\n  return <main>Orders</main>;\n}\n"
	tracked := []string{"apps/web/app/orders/page.js", "apps/web/Toolbar.tsx", "apps/web/large.tsx", "mail/hello.erb",
		"vendor/ui/Card.tsx", "apps/web/line\nbreak.tsx"}
	for _, name := range tracked {
		text := page
		if name == "apps/web/large.tsx" {
			text += strings.Repeat("// filler\n", countFileBytes/10+1)
		}
		write(t, filepath.Join(f.main, name), text)
	}
	other := []string{"apps/web/lib/api.js", "apps/web/Toolbar.test.tsx"}
	for _, name := range other {
		write(t, filepath.Join(f.main, name), page)
	}
	if err := os.Symlink("Toolbar.tsx", filepath.Join(f.main, "apps/web/Linked.tsx")); err != nil {
		t.Fatal(err)
	}
	tracked = append(tracked, "apps/web/Linked.tsx")
	run(t, f.main, "add", "-A")
	run(t, f.main, "-c", "user.name=Studio", "-c", "user.email=studio@example.test", "commit", "-qm", "Screens")
	write(t, filepath.Join(f.main, "apps/web/BrandNew.tsx"), page)
	run(t, f.main, "add", "-A")
	// A scan that runs out of room for the paths of its counts still covers every file.
	for _, budget := range []int{scanPathBudget, 40} {
		inv, err := c.scanRepository(t.Context(), true, budget)
		if err != nil {
			t.Fatal(err)
		}
		if inv.ScreenSources == nil {
			t.Fatalf("With a budget of %d bytes, the snapshot has no screen files.", budget)
		}
		for _, name := range tracked {
			if !importpaths.HasFingerprint(inv.ScreenSources, name) {
				t.Errorf("With a budget of %d bytes, the snapshot lacks %q.", budget, name)
			}
		}
		for _, name := range append(other, "apps/web/BrandNew.tsx") {
			if importpaths.HasFingerprint(inv.ScreenSources, name) {
				t.Errorf("With a budget of %d bytes, the snapshot has %q.", budget, name)
			}
		}
	}
	opened, err := c.RepositoryScan(t.Context())
	if err != nil || opened.ScreenSources != nil {
		t.Errorf("An ordinary scan sends the screen files: %d bytes (%v).", len(opened.GetScreenSources()), err)
	}
}
