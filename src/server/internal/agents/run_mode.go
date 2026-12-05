package agents

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func modeStart(start *linkv1.StartAgent, mode webv1.RunMode, fence int64, terminalID *string) {
	start.WriterFence = uint64(fence)
	if mode == modeInteractive {
		start.RunMode = linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE
		start.TerminalId = terminalID
	} else if fence != 0 {
		start.RunMode = linkv1.AgentRunMode_AGENT_RUN_MODE_ACP
	}
}

// leadRunMode is the run mode of a new lead: the requested one, or the saved run mode of the
// harness when none was requested (rule 7). The interactive mode needs a machine whose keeper is
// proven for the harness (rule 8).
func leadRunMode(ctx context.Context, tx *store.Tx, machineID, harness string, requested webv1.RunMode) (webv1.RunMode, error) {
	switch requested {
	case modeACP:
		return modeACP, nil
	case modeInteractive:
		var inventory []byte
		if err := tx.QueryRow(ctx, "SELECT harnesses FROM machines WHERE id = $1", machineID).Scan(&inventory); err != nil {
			return 0, err
		}
		if harnesssettings.Support(harness, inventory) != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE {
			return 0, harnesssettings.ErrInteractiveUnavailable
		}
		return modeInteractive, nil
	default:
		return harnesssettings.DefaultRunMode(ctx, tx, machineID, harness)
	}
}

// saveInitialRunMode records the mode of a new agent. An interactive agent opens with writer fence
// 1 and the terminal named after the agent.
func saveInitialRunMode(ctx context.Context, tx *store.Tx, id string, mode webv1.RunMode) error {
	if mode != modeInteractive {
		return nil
	}
	_, err := tx.Exec(ctx, `
UPDATE agents SET run_mode = $2, start_mode = $2, writer_fence = 1, terminal_id = id
WHERE id = $1`, id, mode)
	return err
}
