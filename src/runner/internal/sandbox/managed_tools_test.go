package sandbox

import (
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestManagedToolsAreReadOnlyWithoutTheRestOfState(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The runner runs development tools inside the Linux worker on Windows.")
	}
	l := newLayout(t)
	tools := filepath.Join(l.state, "tools")
	selected := filepath.Join(tools, "node", "26.14.2")
	other := filepath.Join(tools, "go", "1.26.11")
	secret := filepath.Join(l.state, "sign-ins")
	for _, dir := range []string{selected, other} {
		mustMkdir(t, dir)
	}
	l.spec.ToolFolders = []string{selected}
	l.spec.ReadOnlyFolders = []string{other}
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if row, ok := rowAt(plan, selected); !ok || row.Kind != RowBindFD || row.Writable {
		t.Errorf("managed tool is not shown read-only: %+v, %t", row, ok)
	}
	if !slices.Contains(plan.Refused, other) {
		t.Errorf("a checkout can request an unselected managed tool: %v", plan.Refused)
	}
	for _, dir := range []string{l.state, tools, other, secret} {
		if row, ok := rowAt(plan, dir); ok && (row.Kind == RowBind || row.Kind == RowBindFD) {
			t.Errorf("private folder is mounted: %+v", row)
		}
	}
	writable := []string{l.worktree}
	if _, err := WrapJob("/usr/bin/sandbox", l.state, writable, []string{selected}, "", false, []string{"/bin/sh"}); err != nil {
		t.Errorf("job cannot use the selected tool: %v", err)
	}
	if _, err := WrapJob("/usr/bin/sandbox", l.state, writable, []string{tools}, "", false, []string{"/bin/sh"}); err == nil {
		t.Error("job can access the entire tools folder")
	}
}
