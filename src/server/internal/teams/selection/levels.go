package selection

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ErrLevelNotOffered refuses a start or a change of level to a permission level that the agent's
// harness does not offer (issue 272).
var ErrLevelNotOffered = store.NewDomainError("This harness does not offer that permission level.")

// Levels are the permission levels that a harness offers on one machine, in ascending order, as
// the latest description of the harness names them. The client's harness profile is their one
// source: Codex has no setting that asks before every change, so its profile offers no
// "Ask before every change" (issue 272, decision of 2026-12-05). Nil means that no description is
// known yet, and then this rule refuses nothing: the client refuses a level that its profile has
// no mode for when the start reaches it.
type Levels []webv1.PermissionLevel

// Offers reports whether an agent can run at the permission level.
func (l Levels) Offers(level webv1.PermissionLevel) bool {
	if len(l) == 0 {
		return true
	}
	for _, offered := range l {
		if offered == level {
			return true
		}
	}
	return false
}

// AtMost returns the highest offered level at or below level, so that a lowering never leaves an
// agent above the level that its lead asked for. Without an offered level at or below level, it
// returns Read only, the narrowest level.
func (l Levels) AtMost(level webv1.PermissionLevel) webv1.PermissionLevel {
	for level > webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && !l.Offers(level) {
		level--
	}
	return level
}

// LevelsOf returns the levels of the harness's description on the machine, or nil when the server
// holds no description of it.
func LevelsOf(description *webv1.HarnessDescription) Levels {
	return Levels(description.GetLevels())
}

// OfferedLevels reads the levels that the harness offers on the machine from the latest stored
// description. It is nil when none is stored, or when the latest result is a refusal.
func OfferedLevels(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, machineID, harness string) (Levels, error) {
	var data []byte
	err := q.QueryRow(ctx, `
SELECT result FROM harness_choices WHERE machine_id = $1 AND harness = $2 AND present AND result IS NOT NULL`,
		machineID, harness).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var choice webv1.HarnessChoice
	if err := proto.Unmarshal(data, &choice); err != nil {
		return nil, nil
	}
	return LevelsOf(choice.GetDescription()), nil
}
