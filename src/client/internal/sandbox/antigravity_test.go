package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAntigravityWorkspaceViewMasksAliasesAndParents(t *testing.T) {
	t.Parallel()
	machine := newLayout(t)
	workspace := filepath.Join(machine.worktree, "cmd", "tool")
	mustMkdir(t, workspace)
	machine.spec.AgentFolder = workspace
	machine.spec.AntigravityPathFilter = true
	parent := filepath.Join(machine.worktree, "AGENTS.md")
	alias := filepath.Join(workspace, "_agent")
	settings := filepath.Join(machine.spec.HarnessFolder, ".gemini", "antigravity-cli", "settings.json")
	writeFile(t, parent, "workspace parent rule")
	writeFile(t, filepath.Join(alias, "mcp_config.json"), "workspace alias server")
	writeFile(t, settings, "managed settings")
	plan, err := NewPlan(machine.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if !slices.Contains(plan.Hidden, parent) || !slices.Contains(plan.Hidden, alias) || !slices.Contains(plan.Protected, settings) {
		t.Fatal("Parent discovery, alias discovery and managed settings must be confined.")
	}
	path := filepath.Join(workspace, ".agents")
	if err := os.Symlink(alias, path); err != nil {
		t.Fatal(err)
	}
	if unsafe, err := NewPlan(machine.spec); err == nil {
		unsafe.Close()
		t.Fatal("A workspace customization symlink must fail closed.")
	}
}
