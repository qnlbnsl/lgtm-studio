package workflow

import (
	"google.golang.org/protobuf/proto"
	"strings"
	"testing"
)

func TestImportContext(t *testing.T) {
	team := shippedProfile("import-team-lead").GetPrompt()
	full := shippedProfile("team-lead").GetPrompt()
	if len(team)*100 > len(full)*83 {
		t.Fatalf("import still repeats ordinary work: %d of %d bytes", len(team), len(full))
	}
	t.Logf("team prompt %d of %d bytes", len(team), len(full))
	for _, word := range []string{"status_only", "list_queued", "next_cursor", "cancel", "started", "failed", "waiting", "Protect shared Git worktrees", "Import verification"} {
		if !strings.Contains(team, word) {
			t.Errorf("missing %q", word)
		}
	}
	if !strings.Contains(shippedProfile("import-builder").GetPrompt(), "open one") || !strings.Contains(shippedProfile("import-reviewer").GetPrompt(), "preview_review") {
		t.Fatal("split review instructions missing")
	}
	a := Assignment{Profile: proto.CloneOf(shippedProfile("import-team-lead")), profileScope: "shipped", run: run{workflowID: "repository-import", scope: "shipped"}}
	a.Profile.Prompt = "old"
	if got := a.launchPrompt(); got != team {
		t.Fatal("old running import did not receive the current instructions")
	}
	a.profileScope = "repository"
	if got := a.launchPrompt(); got != "old" {
		t.Fatal("replaced repository instructions")
	}
}
