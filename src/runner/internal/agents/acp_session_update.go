package agents

import (
	"bufio"
	"context"
)

// acpSessionStateUpdate reports whether the session/update frame at the front of reader changes
// only the session's own state, without consuming it. Such an update is no output of a turn, and
// an adapter sends it apart from the turn's stream. The pinned Claude Code adapter 0.113.0 asks
// for a session title when it queues the first prompt and sends it as a session_info_update when
// a small model answers; its list of commands, its mode, its choices and its usage arrive the same
// way. Before the start report proves a turn, such an update is dropped as it is outside a turn,
// so that it does not end the turn with folder changed (issue 1853). The adapter also sends the
// session's task list as a plan before it queues a prompt (issue 2954). An update of any other kind,
// and a frame whose kind is not inside the reader's buffer, gives false.
func acpSessionStateUpdate(ctx context.Context, reader *bufio.Reader) bool {
	switch acpUpdateKind(ctx, reader) {
	case "session_info_update", "available_commands_update", "current_mode_update",
		"config_option_update", "usage_update", "plan":
		return true
	}
	return false
}
