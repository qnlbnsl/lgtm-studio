package selection

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestOffersLevel holds issue 272: Codex does not offer "Ask before every change", every other
// harness offers the five levels, and a lowering takes the next lower level that a harness offers.
func TestOffersLevel(t *testing.T) {
	ask := webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	for _, harness := range []string{"claude", "codex", "antigravity", "cursor"} {
		for level := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY; level <= webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS; level++ {
			want := harness != "codex" || level != ask
			if got := OffersLevel(harness, level); got != want {
				t.Errorf("OffersLevel(%s, %v) = %v, want %v", harness, level, got, want)
			}
		}
	}
	if got := OfferedLevelAtMost("codex", ask); got != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Errorf("Codex lowered to Ask before every change takes %v, want Read only", got)
	}
	if got := OfferedLevelAtMost("claude", ask); got != ask {
		t.Errorf("Claude Code lowered to Ask before every change takes %v", got)
	}
	if got := OfferedLevelAtMost("codex", webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING); got != webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING {
		t.Errorf("Codex lowered to Edit files without asking takes %v", got)
	}
}
