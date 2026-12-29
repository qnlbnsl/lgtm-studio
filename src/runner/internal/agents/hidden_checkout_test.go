package agents

import (
	"strings"
	"testing"
)

// An agent in a linked worktree reads that its sandbox hides the main checkout. An agent in the main
// checkout, and one without a sandbox, read nothing about it.
func TestInstructionsNameTheHiddenCheckout(t *testing.T) {
	t.Parallel()
	linked := withHiddenCheckout("Role.", &sandboxLaunch{AgentFolder: "/work/tree", GitFolder: "/work/main/.git"})
	if !strings.HasPrefix(linked, "Role.\n\n# The main checkout\n\n") || !strings.Contains(linked, "`/work/main`, from you. Its files are not deleted.") {
		t.Errorf("the instructions of a linked worktree are %q", linked)
	}
	for name, box := range map[string]*sandboxLaunch{
		"no sandbox":    nil,
		"main checkout": {AgentFolder: "/work/main", GitFolder: "/work/main/.git"},
		"no repository": {AgentFolder: "/work/folder"},
	} {
		if got := withHiddenCheckout("Role.", box); got != "Role." {
			t.Errorf("%s: the instructions are %q", name, got)
		}
	}
}
