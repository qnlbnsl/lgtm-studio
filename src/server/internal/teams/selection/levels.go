package selection

import (
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ErrLevelNotOffered refuses a start or a change of level to a permission level that the agent's
// harness does not offer (issue 272).
var ErrLevelNotOffered = store.NewDomainError("This harness does not offer that permission level.")

// OffersLevel reports whether an agent of the harness can run at the permission level. Codex has
// no setting that asks before every change, so the owner decided on 2026-12-05 that Codex does not
// offer "Ask before every change" (issue 272). Every other harness offers the five levels. The
// client's harness profile names no mode for that level of Codex, and the website's level menus
// leave it out for Codex.
func OffersLevel(harness string, level webv1.PermissionLevel) bool {
	return harness != "codex" || level != webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
}

// OfferedLevelAtMost returns the highest level that the harness offers at or below level, so that a
// lowering never leaves an agent above the level that its lead asked for. Read only is offered by
// every harness.
func OfferedLevelAtMost(harness string, level webv1.PermissionLevel) webv1.PermissionLevel {
	for level > webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && !OffersLevel(harness, level) {
		level--
	}
	return level
}
