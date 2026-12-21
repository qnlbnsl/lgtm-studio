package selection

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestOffersLevel holds issue 272: the levels come from the harness's description, a harness
// whose description is not known is refused nothing by this rule, and a lowering takes the next
// lower level that the harness offers.
func TestOffersLevel(t *testing.T) {
	t.Parallel()
	ask := webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	edit := webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
	codex := LevelsOf(&webv1.HarnessDescription{Levels: []webv1.PermissionLevel{1, 3, 4, 5}})
	all := LevelsOf(&webv1.HarnessDescription{Levels: []webv1.PermissionLevel{1, 2, 3, 4, 5}})
	for level := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY; level <= webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS; level++ {
		if got, want := codex.Offers(level), level != ask; got != want {
			t.Errorf("a description without Ask before every change offers %v: %v, want %v", level, got, want)
		}
		if !all.Offers(level) || !LevelsOf(nil).Offers(level) {
			t.Errorf("the level %v is refused by a description with all five levels or by no description", level)
		}
	}
	if got := codex.AtMost(ask); got != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Errorf("Codex lowered to Ask before every change takes %v, want Read only", got)
	}
	if got := all.AtMost(ask); got != ask {
		t.Errorf("Claude Code lowered to Ask before every change takes %v", got)
	}
	if got := codex.AtMost(edit); got != edit {
		t.Errorf("Codex lowered to Edit files without asking takes %v", got)
	}
}
