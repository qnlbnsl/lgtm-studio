package checkout

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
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
			if !root.TestsPartial || !clients.TestsPartial || root.ScreensPartial || clients.ScreensPartial || len(clients.Subpaths) != 2 ||
				clients.Subpaths[0].TestsPartial || !clients.Subpaths[1].TestsPartial {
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
	for i := range scanFileLimit {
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
	if last.Name != "tail" || last.Files != 1 || last.Tests != 0 || !last.TestsPartial || last.ScreensPartial {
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

// The starting inventory names every component of a large tree of screens, as the opening scan does. The
// server asks for single paths at the same commit, which tells a new screen file from a tracked one.
func TestImportSnapshotKeepsComponentsAmongManyScreens(t *testing.T) {
	t.Parallel()
	for _, files := range []int{5600, 15000} {
		t.Run(fmt.Sprint(files), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			c := f.open(t, f.main)
			blob := scanObject(t, c, "export const View = () => <main />;\n", "hash-object", "-w", "--stdin")
			var want []string
			var root strings.Builder
			for d := range 80 {
				name := fmt.Sprintf("customer-workspace-with-a-long-descriptive-name-%02d", d)
				var tree strings.Builder
				for i := d; i < files; i += 80 {
					fmt.Fprintf(&tree, "100644 blob %s\tAccountOverviewScreenWithALongNameThatFillsTheExamplesOfItsComponent%05d.tsx\n", blob, i)
				}
				fmt.Fprintf(&root, "040000 tree %s\t%s\n", scanObject(t, c, tree.String(), "mktree"), name)
				want = append(want, name)
			}
			head := installScanTree(t, c, scanObject(t, c, root.String(), "mktree"))
			names := func(scan func(context.Context) (*web.RepositoryInventory, error)) (names []string) {
				t.Helper()
				inv, err := scan(t.Context())
				if err != nil || inv.Head != head || inv.Files != uint32(files) {
					t.Fatalf("The scan of %d files got %d files: %v", files, inv.GetFiles(), err)
				}
				for _, one := range inv.Components {
					names = append(names, one.Name)
				}
				return names
			}
			if got := names(c.ImportSnapshot); !slices.Equal(got, want) {
				t.Errorf("The snapshot of %d files names %d of %d components.", files, len(got), len(want))
			}
			if got := names(c.RepositoryScan); !slices.Equal(got, want) {
				t.Errorf("The opening scan of %d files names %d of %d components.", files, len(got), len(want))
			}
			last := want[(files-1)%80] + fmt.Sprintf("/AccountOverviewScreenWithALongNameThatFillsTheExamplesOfItsComponent%05d.tsx", files-1)
			found, err := c.ResolveObjects(t.Context(), &linkv1.ResolveObjects{Commit: head, Paths: []string{want[79] + "/BrandNew.tsx", last}})
			if err != nil || !slices.Equal(found.Objects, []string{"", blob}) {
				t.Errorf("Among %d files, the new and the tracked screen resolve to %q (%v).", files, found.GetObjects(), err)
			}
		})
	}
}

func TestPreviewWorkspaceSnapshot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	for file, body := range map[string]string{
		"pnpm-workspace.yaml":        "packages:\n  - 'clients/*'\n  - '!clients/admin'\n",
		"pnpm-lock.yaml":             "lockfileVersion: '9.0'\nimporters:\n  clients/web: {}\n",
		"clients/web/package.json":   `{"name":"site","version":"1.0.0"}`,
		"clients/web/page.tsx":       "export const Page = () => null",
		"clients/admin/package.json": `{"name":"admin"}`,
		"clients/admin/page.tsx":     "export const Admin = () => null",
	} {
		write(t, f.main+"/"+file, body)
	}
	run(t, f.main, "add", ".")
	run(t, f.main, "commit", "-m", "Preview workspace")
	write(t, f.main+"/pnpm-workspace.yaml", "packages: []\n")
	inv, err := c.ImportSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, group := range inv.Components {
		if group.Name == "clients" && len(group.WorkspaceLockfiles) == 0 {
			t.Error("the parent cell lost the workspace of its screens")
		}
	}
	for _, group := range inv.Components {
		for _, sub := range group.Subpaths {
			switch sub.Name {
			case "clients/web":
				found = slices.Equal(sub.WorkspaceLockfiles, []string{"pnpm-lock.yaml"})
			case "clients/admin":
				if len(sub.WorkspaceLockfiles) != 0 {
					t.Fatal("excluded member", sub)
				}
			}
		}
	}
	if !found {
		t.Fatalf("missing pinned workspace: %v", inv.Components)
	}
}

func TestLargeWorkspaceKeepsAllPackageScopes(t *testing.T) {
	t.Parallel()
	for _, total := range []int{5600, 15000} {
		for _, mode := range []string{"shared", "local"} {
			t.Run(fmt.Sprint(total, "/", mode), func(t *testing.T) {
				t.Parallel()
				f := newFixture(t)
				c := f.open(t, f.main)
				blob := func(s string) string { return scanObject(t, c, s, "hash-object", "-w", "--stdin") }
				screen := blob("export default function Page(){return <main/>}")
				var root, lock strings.Builder
				localLock := blob("lockfileVersion: '9.0'\nimporters:\n  .: {}\n")
				lock.WriteString("lockfileVersion: '9.0'\nimporters:\n  .: {}\n")
				for d := range 80 {
					name := fmt.Sprintf("a%079d", d)
					var tree strings.Builder
					for i := d; i < total; i += 80 {
						fmt.Fprintf(&tree, "100644 blob %s\tAccountOverviewScreenWithALongNameThatFillsTheExamplesOfItsComponent%05d.tsx\n", screen, i)
					}
					fmt.Fprintf(&tree, "100644 blob %s\tpackage.json\n", blob(fmt.Sprintf(`{"name":"site-%d"}`, d)))
					if mode == "local" {
						fmt.Fprintf(&tree, "100644 blob %s\tpnpm-lock.yaml\n", localLock)
					}
					fmt.Fprintf(&root, "040000 tree %s\t%s\n", scanObject(t, c, tree.String(), "mktree"), name)
					fmt.Fprintf(&lock, "  %s: {}\n", name)
				}
				fmt.Fprintf(&root, "100644 blob %s\tpackage.json\n100644 blob %s\tpnpm-workspace.yaml\n100644 blob %s\tpnpm-lock.yaml\n", blob(`{"name":"root","private":true}`), blob("packages: ['a*']\n"), blob(lock.String()))
				installScanTree(t, c, scanObject(t, c, root.String(), "mktree"))
				inv, err := c.ImportSnapshot(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				var shared []string
				if mode == "shared" {
					shared = []string{"pnpm-lock.yaml"}
				}
				locked := 0
				for _, g := range inv.Components {
					if slices.Equal(g.PackageManifests, []string{g.Name + "/package.json"}) && slices.Equal(g.WorkspaceLockfiles, shared) {
						locked++
					}
				}
				t.Logf("%d files, %d components, %d correct package scopes, %d bytes", inv.Files, len(inv.Components), locked, proto.Size(inv))
				if inv.Files != uint32(total) || len(inv.Components) != 80 || locked != 80 || proto.Size(inv) > 58<<10 {
					t.Fatalf("%d files, %d components, %d with lockfiles, %d bytes", inv.Files, len(inv.Components), locked, proto.Size(inv))
				}
			})
		}
	}
}

func TestPackageFreeInterface(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	write(t, f.main+"/pyproject.toml", "[project]\nname='tool'\nversion='1.0'\n")
	write(t, f.main+"/uv.lock", "version = 1\nrevision = 3\nrequires-python = '>=3.12'\n")
	write(t, f.main+"/static/index.html", "<main>Ready</main>")
	run(t, f.main, "add", ".")
	run(t, f.main, "commit", "-m", "Static preview")
	inv, err := f.open(t, f.main).ImportSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range inv.Components {
		if g.Name == "static" {
			if len(g.PackageManifests) != 0 {
				t.Fatal("static page would install", g.PackageManifests)
			}
			return
		}
	}
	t.Fatal("missing static site")
}

func TestPreviewPackagesFollowScreens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for name, data := range map[string]string{
		"package.json":             `{"name":"vite"}`,
		"requirements.txt":         "unrelated==1.0",
		"src/index.tsx":            "export default function Page(){return <main/>}",
		"app/page.tsx":             "export default function Page(){return <main/>}",
		"web/account/package.json": `{"name":"account"}`,
		"web/account/app/page.tsx": "export default function Page(){return <main/>}",
		"web/help/package.json":    `{"name":"help"}`,
		"web/help/app/page.tsx":    "export default function Page(){return <main/>}",
		"web/tools/package.json":   `{"name":"tools"}`,
		"web/widgets/package.json": `{"name":"widgets"}`,
		"web/widgets/Button.tsx":   "export function Button(){return <button/>}",
		"web/tools/build.ts":       "export const version=1",
	} {
		write(t, f.main+"/"+name, data)
	}
	run(t, f.main, "add", ".")
	run(t, f.main, "commit", "-m", "Screen packages")
	inv, err := f.open(t, f.main).ImportSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"src": "package.json", "app": "package.json", "web": "web/account/package.json,web/help/package.json", "web/account/app": "web/account/package.json"}
	check := func(name string, files []string) {
		if expected, ok := want[name]; ok {
			if strings.Join(files, ",") != expected {
				t.Errorf("%s owns %v, want %s", name, files, expected)
			}
			delete(want, name)
		}
	}
	for _, g := range inv.Components {
		check(g.Name, g.PackageManifests)
		for _, sub := range g.Subpaths {
			check(sub.Name, sub.PackageManifests)
		}
	}
	if len(want) > 0 {
		t.Fatal(want)
	}
}
