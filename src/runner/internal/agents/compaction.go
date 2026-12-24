package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The agent supervisor declares the runner capability session.compaction, and both pinned adapters then
// report a compaction as compaction_update with a status of in_progress, completed, failed or
// cancelled: the Claude Code adapter 0.113.0 for an object (clientSupportsCompactionUpdates), the
// Codex adapter 2.12.1 for any value (clientSupportsCompaction). A completed compaction becomes the
// note "compacted" of the running turn, and a failed one the note "compaction failed". The design
// of the extras of a conversation of 2026-12-02 describes both in "Compaction".
const (
	// acpCompactionMethod names the record of a compaction's note in a turn's output. No adapter
	// sends a frame with this method.
	acpCompactionMethod = "_lgtm/compaction"
	// compactionMemory bounds the compactions whose terminal update a session remembers.
	compactionMemory = 16
	// actionUnsupported is the outcome of a command that the harness cannot run.
	actionUnsupported = linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	// compactionOutsideTurn is the fixed local diagnostic of a compaction outside a turn.
	compactionOutsideTurn = "compaction_outside_turn"
)

// acpCompactions remembers the compactions whose terminal update the session took. The adapters
// can repeat a terminal update, and only the first counts.
type acpCompactions struct {
	mu    sync.Mutex
	taken []string
}

// take reports whether the terminal update of the compaction is its first.
func (c *acpCompactions) take(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if slices.Contains(c.taken, id) {
		return false
	}
	if len(c.taken) == compactionMemory {
		c.taken = c.taken[1:]
	}
	c.taken = append(c.taken, id)
	return true
}

// readCompaction reads an update of a compaction of the session's own session: compaction_update,
// whose first terminal status becomes a note, and compaction_summary_chunk, which is dropped. The
// summary and its pieces are never shown, because they repeat the conversation. It reports false,
// and reads nothing, for an update of another kind.
func (s *acpSession) readCompaction(ctx context.Context, reader *bufio.Reader, pending *acpPending) (bool, error) {
	switch acpUpdateKind(ctx, reader) {
	case "compaction_summary_chunk":
		return true, skipACPLine(reader)
	case "compaction_update":
	default:
		return false, nil
	}
	d := acpDecoder{ctx: ctx, reader: reader, sink: &s.controlCredit, skipRecording: true}
	var version, id, status string
	err := acpReadFields(&d, 0, func(key string) (bool, error) {
		switch key {
		case "jsonrpc":
			return true, d.discriminator(&version, 3)
		case "params":
			return true, acpReadFields(&d, 1, func(key string) (bool, error) {
				if key != "update" {
					return false, nil
				}
				return true, acpReadFields(&d, 2, func(key string) (bool, error) {
					var err error
					switch key {
					case "compactionId":
						id, err = readOptionalString(&d, 3, 256)
					case "status":
						status, err = readOptionalString(&d, 3, 32)
					default:
						return false, nil
					}
					return true, err
				})
			})
		}
		return false, nil
	})
	if err != nil || version != "2.0" || acpFrameEnd(&d) != nil {
		return true, errACPFrame
	}
	if status != "completed" && status != "failed" || id == "" || !s.compactions.take(id) {
		return true, nil
	}
	if status == "completed" {
		s.cursorRoleSent.Store(false)
	}
	return true, s.noteCompaction(pending, status)
}

// noteCompaction leaves the note of a compaction in the output of the running turn. Outside a
// proven turn no note can be numbered, and the compaction is dropped with a fixed local diagnostic.
func (s *acpSession) noteCompaction(pending *acpPending, status string) error {
	s.mu.Lock()
	active := pending != nil && pending.turn != nil && s.pending == pending && pending.proved && pending.output != nil
	session := s.id
	s.mu.Unlock()
	if !active {
		if s.logger != nil {
			s.logger.Warn(compactionOutsideTurn)
		}
		return nil
	}
	record, err := json.Marshal(map[string]any{
		"method": acpCompactionMethod,
		"params": map[string]any{"sessionId": session, "update": map[string]string{"status": status}},
	})
	if err != nil {
		return errACPFrame
	}
	return pending.output.sink.recordWithTitles(record, acpVisibleTitles{})
}

// compactionNoteKind returns the note of a compaction's terminal status.
func compactionNoteKind(status string) linkv1.OutputNoteKind {
	if status == "failed" {
		return linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED
	}
	return linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED
}

// validCompact checks the command Compact as Admit checks it.
func validCompact(request *linkv1.Compact) bool {
	return validTarget(request.GetAgentId(), request.GetStartId()) && request.GetTurn() != 0
}

// admitCompact admits the command Compact: one exact turn whose prompt is the harness's own
// compaction command, by the rules of Prompt. A harness without a compaction command refuses it as
// unsupported.
func (r *Runner) admitCompact(request *linkv1.Compact, canStart func() bool) (action, error) {
	if !validCompact(request) {
		return nil, errRunnerCommand
	}
	return r.admitTurn(request.GetAgentId(), request.GetStartId(), request.GetTurn(), func(session *acpSession) string {
		return harnessCompactionCommand(session.harness)
	}, canStart)
}

const nativeCompactCommand = "/compact"

func (r *Runner) admitNativeCompact(l *lead, request *linkv1.Compact, canStart func() bool) (action, error) {
	if !validCompact(request) {
		return nil, errRunnerCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return nil, errRunnerStopping
	}
	s, number := l.native, request.GetTurn()
	if l.agent != request.GetAgentId() || s == nil || l.preparing || l.endReason != 0 ||
		l.interrupted || s.closing || s.turn != nil || number <= l.latest {
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) { return refusedAction(ctx, canStart) }), nil
	}
	turn := &nativeTurn{t: newRunnerTurn(number), compact: true}
	l.turn, l.latest, s.turn = turn.t, number, turn
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		wait, cancel := context.WithTimeout(ctx, nativeGoalLimit)
		defer cancel()
		err := s.typePrompt(wait, nativeCompactCommand, turn, canStart)
		turn.endHold()
		if err != nil {
			r.mu.Lock()
			if s.turn == turn {
				s.turn = nil
			}
			if s.queued == turn {
				s.queued = nil
			}
			turn.t.finished = true
			r.mu.Unlock()
			return refusedAction(ctx, canStart)
		}
		return actionDone, nil
	}), nil
}

// takeNativeCompact binds a manual boundary or a command failure to the keeper's
// own Return. Manual compaction entered in the terminal has no such turn.
func (s *nativeSession) takeNativeCompact(at time.Time) *nativeTurn {
	s.awaitReturn(nativeCompactCommand)
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	turn := s.turn
	if turn == nil || !turn.compact || !turn.returned || turn.cancelled ||
		!at.IsZero() && at.Before(turn.compactAt) {
		return nil
	}
	s.endTurnLocked(false)
	return turn
}

// expireNativeCompact closes a submitted command whose transcript supplied no result.
// A later hook can force closure when it needs the following turn to settle first.
// Its caller holds transcriptMu.
func (s *nativeSession) expireNativeCompact(force bool) {
	s.r.mu.Lock()
	turn := s.turn
	if turn == nil || !turn.compact || !turn.submitted || turn.cancelled || !force && time.Since(turn.compactAt) < nativeGoalLimit {
		s.r.mu.Unlock()
		return
	}
	s.endTurnLocked(false)
	s.r.mu.Unlock()
	s.finishNativeCompact(turn, linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED)
}

func (s *nativeSession) finishNativeCompact(turn *nativeTurn, note linkv1.OutputNoteKind) {
	s.transcriptNote(turn, note)
	s.finishTurn(turn, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	s.flushQueue()
}
