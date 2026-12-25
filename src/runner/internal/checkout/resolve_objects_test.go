package checkout

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func resolveObjects(t *testing.T, c *Checkout, commit string, paths ...string) ([]string, error) {
	t.Helper()
	found, err := c.ResolveObjects(t.Context(), &linkv1.ResolveObjects{Commit: commit, Paths: paths})
	return found.GetObjects(), err
}

func commitAll(t *testing.T, dir, message string) string {
	t.Helper()
	run(t, dir, "add", "-A")
	run(t, dir, "-c", "user.name=Studio", "-c", "user.email=studio@example.test", "commit", "-qm", message)
	return run(t, dir, "rev-parse", "HEAD")
}

// Each path is read as it is written, and an entry is found whatever its kind.
func TestResolveObjectsReadsLiteralPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	for _, name := range []string{"web/Old.tsx", "web/[id].tsx", "web/line\nbreak.tsx", ":(top)web/Magic.tsx"} {
		write(t, filepath.Join(f.main, name), "export const View = () => <main>"+name+"</main>;\n")
	}
	commit := commitAll(t, f.main, "Screens")
	object := func(name string) string { return run(t, f.main, "rev-parse", commit+":"+name) }
	paths := []string{"web", "web/Old.tsx", "web/[id].tsx", "web/i.tsx", "web/*.tsx", "web/line\nbreak.tsx", ":(top)web/Magic.tsx", ":(top)web/Old.tsx",
		"web/Old.tsx/below", "web/New.tsx", "absent/New.tsx", "web/Old.tsx"}
	want := []string{object("web"), object("web/Old.tsx"), object("web/[id].tsx"), "", "", object("web/line\nbreak.tsx"), object(":(top)web/Magic.tsx"), "",
		"", "", "", object("web/Old.tsx")}
	if got, err := resolveObjects(t, c, commit, paths...); err != nil || !slices.Equal(got, want) {
		t.Fatalf("The paths resolve to %q (%v), want %q.", got, err, want)
	}
}

// A partial clone lacks the content of a file that changed since. The tree of the commit still names
// it, so the file is not missing.
func TestResolveObjectsInAPartialClone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	page := filepath.Join(f.main, "web/Old.tsx")
	write(t, page, "export const View = () => <main>First</main>;\n")
	commit := commitAll(t, f.main, "First")
	object := run(t, f.main, "rev-parse", commit+":web/Old.tsx")
	write(t, page, "export const View = () => <main>Second</main>;\n")
	commitAll(t, f.main, "Second")
	run(t, f.main, "config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(f.workspace, "partial")
	run(t, f.main, "clone", "-qn", "--filter=blob:none", "file://"+f.main, clone)
	c := f.open(t, clone)
	if _, err := c.gitRead(t.Context(), "cat-file", "-e", object); err == nil {
		t.Fatal("The clone holds the content of the first version.")
	}
	if got, err := resolveObjects(t, c, commit, "web/Old.tsx", "web/New.tsx"); err != nil || !slices.Equal(got, []string{object, ""}) {
		t.Fatalf("The old and the new screen resolve to %q (%v), want %q and nothing.", got, err, object)
	}
}

// A tree that cannot be read proves nothing about the paths below it.
func TestResolveObjectsWithoutATree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	write(t, filepath.Join(f.main, "web/Old.tsx"), "export const View = () => <main />;\n")
	commit := commitAll(t, f.main, "Screens")
	for _, name := range []string{"web", ""} {
		tree := run(t, f.main, "rev-parse", commit+":"+name)
		if err := os.Remove(filepath.Join(f.main, ".git", "objects", tree[:2], tree[2:])); err != nil {
			t.Fatal(err)
		}
		if got, err := resolveObjects(t, c, commit, "web/New.tsx"); err == nil {
			t.Errorf("Without the tree of %q, the path resolves to %q.", name, got)
		}
	}
}

// A replacement of the commit in the checkout does not change what the commit held.
func TestResolveObjectsIgnoresAReplacedCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	old := filepath.Join(f.main, "web/Old.tsx")
	write(t, old, "export const View = () => <main>Old</main>;\n")
	commit := commitAll(t, f.main, "First")
	object := run(t, f.main, "rev-parse", commit+":web/Old.tsx")
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.main, "web/New.tsx"), "export const View = () => <main>New</main>;\n")
	run(t, f.main, "replace", commit, commitAll(t, f.main, "Second"))
	if got, err := resolveObjects(t, c, commit, "web/Old.tsx", "web/New.tsx"); err != nil || !slices.Equal(got, []string{object, ""}) {
		t.Fatalf("The old and the new screen resolve to %q (%v), want %q and nothing.", got, err, object)
	}
}
