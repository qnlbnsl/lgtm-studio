package checkout

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestMergeRefWithoutConfiguredIdentity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := newFixture(t)
	for _, side := range []struct{ path, file string }{
		{f.main, "fix.txt"}, {f.worktree, "project.txt"},
	} {
		run(t, side.path, "commit", "--allow-empty", "-qm", side.file)
	}
	head := run(t, f.main, "rev-parse", "HEAD")
	projectHead := run(t, f.worktree, "rev-parse", "HEAD")
	run(t, f.main, "config", "--unset", "user.name")
	run(t, f.main, "config", "--unset", "user.email")
	run(t, f.main, "config", "user.useConfigOnly", "true")
	result, err := f.open(t, f.worktree).MergeRef(t.Context(), &linkv1.GitMergeRef{Ref: head, NoFastForward: true})
	if err != nil || result.GetOutcome() != linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED {
		t.Fatalf("Merging the tested commit without a configured identity returned %v, %v.", result, err)
	}
	if parents := run(t, f.worktree, "show", "-s", "--format=%P", "HEAD"); parents != projectHead+" "+head {
		t.Errorf("The merge has parents %q, want %s followed by %s.", parents, projectHead, head)
	}
	if author := run(t, f.worktree, "show", "-s", "--format=%an <%ae>", "HEAD"); author != "LGTM Studio <lgtm-studio@localhost>" {
		t.Errorf("The automatic merge has author %q.", author)
	}
}
