package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPlanHidesLinkedMainCheckoutFromReadOnlyFolders(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	parent := filepath.Join(l.root, "external")
	main := filepath.Join(parent, "checkout")
	ordinary := filepath.Join(main, "ordinary")
	writeFile(t, filepath.Join(ordinary, "private"), "main checkout only")
	git := filepath.Join(main, ".git")
	if err := os.Rename(l.gitFolder, git); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(l.root, "alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Fatal(err)
	}
	aliasedMain := filepath.Join(alias, "checkout")
	l.spec.GitFolder = filepath.Join(aliasedMain, ".git")
	safe := filepath.Join(l.root, "safe")
	writeFile(t, filepath.Join(safe, "shared"), "shared fixture")
	conflicts := []string{parent, aliasedMain, ordinary, alias}
	l.spec.ReadOnlyFolders = append(slices.Clone(conflicts), safe, filepath.Dir(l.worktree))

	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if !slices.Equal(plan.Refused, conflicts) {
		t.Errorf("Refused = %v, want %v", plan.Refused, conflicts)
	}
	gitIndex := slices.IndexFunc(plan.Rows, func(row Row) bool {
		return row.Target == l.spec.GitFolder && row.Kind == RowBind && row.Writable
	})
	for _, path := range []string{aliasedMain, resolvePath(main)} {
		mask := slices.IndexFunc(plan.Rows, func(row Row) bool { return row.Target == path && row.Kind == RowTmpfs })
		remount := slices.IndexFunc(plan.Rows, func(row Row) bool { return row.Target == path && row.Kind == RowRemountRO })
		if mask < 0 || mask >= gitIndex || remount <= gitIndex {
			t.Errorf("Checkout %q is missing a read-only mask around the Git mount: mask %d, Git %d, remount %d.", path, mask, gitIndex, remount)
		}
	}
	for _, path := range []string{safe, filepath.Dir(l.worktree)} {
		if row, ok := rowAt(plan, path); !ok || row.Kind != RowBindFD || row.Writable {
			t.Errorf("Safe folder %q does not have a read-only descriptor mount.", path)
		}
	}
	if row, ok := rowAt(plan, l.worktree); !ok || row.Kind != RowBindFD || !row.Writable {
		t.Error("The linked worktree is not writable.")
	}

	private := filepath.Join(ordinary, "private")
	memberAlias := filepath.Join(l.root, "member")
	if err := os.Symlink(private, memberAlias); err != nil {
		t.Fatal(err)
	}
	withMember := l.spec
	withMember.Members = []string{memberAlias}
	if unsafe, err := NewPlan(withMember); err == nil {
		unsafe.Close()
		t.Error("A launch member exposed the protected checkout through a link.")
	}
	config := filepath.Join(git, "config")
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, config); err != nil {
		t.Fatal(err)
	}
	if unsafe, err := NewPlan(l.spec); err == nil {
		unsafe.Close()
		t.Error("The Git config exposed an ordinary file of the protected checkout through a link.")
	}
}
