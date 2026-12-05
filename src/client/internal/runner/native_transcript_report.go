package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *nativeSession) openTranscriptTurn(turn *nativeTurn) {
	if turn.t.number != 0 {
		return
	}
	turn.transcript.terminalID = newOutputItem()
	report := s.transcriptOutput(turn, newOutputItem(), linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_UNSPECIFIED)
	text := s.transcriptSender(turn).display(turn.text, maxOutputItem)
	if strings.TrimSpace(text) == "" {
		text = keeperRedacted
	}
	report.Part = &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: text}
	s.emit(nativeTranscriptEvent(report))
}

func (s *nativeSession) transcriptOutput(turn *nativeTurn, item string, kind linkv1.ThreadOutputKind) *linkv1.ThreadOutput {
	report := &linkv1.ThreadOutput{AgentId: s.l.agent, StartId: s.l.id, RunId: s.l.run, ItemId: item, Kind: kind}
	if turn != nil {
		report.Turn = turn.t.number
		if id := turn.transcript.terminalID; id != "" {
			report.TerminalTurnId = proto.String(id)
		}
	}
	return report
}

func nativeTranscriptEvent(report *linkv1.ThreadOutput) *linkv1.Event {
	return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ThreadOutput{ThreadOutput: report}}
}

func (s *nativeSession) transcriptSender(turn *nativeTurn) *outputSender {
	if sender := turn.transcript.sender; sender != nil {
		return sender
	}
	opts := OutputOptions{AgentID: s.l.agent, StartID: s.l.id, RunID: s.l.run,
		Turn: turn.t.number, Filter: s.r.opts.Filter, Refresh: s.r.opts.Refresh}
	opts.TryEmit = func(ctx context.Context, event *linkv1.Event) (bool, error) {
		if id := turn.transcript.terminalID; id != "" {
			event.GetThreadOutput().TerminalTurnId = proto.String(id)
		}
		return s.emitTranscriptPiece(ctx, event)
	}
	sender := &outputSender{ctx: s.r.ctx, opts: opts, credit: outputWorkspace}
	if opts.Filter.NewText != nil {
		sender.stream = opts.Filter.NewText()
	}
	turn.transcript.sender = sender
	return sender
}

// emitTranscriptPiece lets the shared output sender re-screen the uncommitted bytes after a
// credential change. It uses the same keeper queue and keeps other session reports in order.
func (s *nativeSession) emitTranscriptPiece(ctx context.Context, event *linkv1.Event) (bool, error) {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	select {
	case <-s.l.startNumber:
	case <-s.l.startAbort:
		return false, errOutputSend
	case <-ctx.Done():
		return false, ctx.Err()
	}
	for ctx.Err() == nil {
		var ready <-chan struct{}
		if s.r.opts.SpaceAvailable != nil {
			ready = s.r.opts.SpaceAvailable()
		}
		number, err := s.r.opts.Emit(ctx, event)
		switch {
		case number != 0:
			return true, nil
		case errors.Is(err, ErrScreeningUnavailable):
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(nativeHookPoll):
			}
		case err != nil:
			return false, err
		case ready == nil:
			return false, errOutputSend
		default:
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-ready:
			}
		}
	}
	return false, ctx.Err()
}

func (s *nativeSession) sendTranscriptOutput(send func() (bool, error)) {
	for {
		more, err := send()
		if err != nil && s.r.ctx.Err() == nil {
			s.endAgent(reasonOther)
		}
		if err != nil || !more {
			return
		}
	}
}

func (s *nativeSession) transcriptText(turn *nativeTurn, text string) {
	if text == "" {
		return
	}
	sender := s.transcriptSender(turn)
	capacity := cap(sender.raw)
	sender.raw = append(sender.raw, strings.ReplaceAll(text, "\x00", "�")...)
	sender.credit += cap(sender.raw) - capacity
	s.sendTranscriptOutput(func() (bool, error) { return sender.sendText(false) })
}

func (s *nativeSession) flushTranscriptText(turn *nativeTurn) {
	sender := turn.transcript.sender
	if sender == nil {
		return
	}
	s.sendTranscriptOutput(func() (bool, error) { return sender.sendText(true) })
	sender.item, sender.position = "", 0
}

func (s *nativeSession) transcriptTool(turn *nativeTurn, block nativeContent) {
	s.flushTranscriptText(turn)
	sender := s.transcriptSender(turn)
	if block.ID == "" || sender.opts.Filter.SafeKey != nil && !sender.opts.Filter.SafeKey(block.ID) {
		return
	}
	key := sha256.Sum256([]byte(block.ID))
	if _, exists := sender.tools[key]; exists {
		return
	}
	kind := "other"
	switch block.Name {
	case "Read":
		kind = "read"
	case "Edit", "Write", "NotebookEdit":
		kind = "edit"
	case "Glob", "Grep", "WebSearch":
		kind = "search"
	case "Bash":
		kind = "execute"
	case "WebFetch":
		kind = "fetch"
	}
	s.transcriptToolRevision(sender, &visibleOutput{toolKey: key, title: block.Name, hasTitle: true,
		status: linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS, details: &toolDetails{kind: toolKindOf(kind), text: true}})

}

func (s *nativeSession) transcriptToolResult(turn *nativeTurn, block nativeContent) {
	s.flushTranscriptText(turn)
	sender := s.transcriptSender(turn)
	key := sha256.Sum256([]byte(block.CallID))
	entry, exists := sender.tools[key]
	if !exists || entry.terminal {
		return
	}
	output := nativeContentText(nativeContentBlocks(block.Output))
	if output != "" {
		body := []byte(strings.ReplaceAll(output, "\x00", "�"))
		sender.tool = toolStream{key: key, kind: entry.kind, active: true, final: true, raw: body}
		sender.credit += cap(body)
		s.sendTranscriptOutput(sender.sendToolStream)
	}
	status := linkv1.ToolStatus_TOOL_STATUS_COMPLETED
	if block.Failed {
		status = linkv1.ToolStatus_TOOL_STATUS_FAILED
	}
	s.transcriptToolRevision(sender, &visibleOutput{toolKey: key, status: status, update: true})
}

func (s *nativeSession) transcriptToolRevision(sender *outputSender, revision *visibleOutput) {
	if _, _, err := sender.toolRevision(revision); err != nil && s.r.ctx.Err() == nil {
		s.endAgent(reasonOther)
	}
}

func (s *nativeSession) transcriptNote(turn *nativeTurn, note linkv1.OutputNoteKind) {
	if turn != nil {
		s.flushTranscriptText(turn)
	}
	report := s.transcriptOutput(turn, newOutputItem(), linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE)
	report.Part = &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{Kind: note}}
	s.emit(nativeTranscriptEvent(report))
}

func (s *nativeSession) transcriptTurnEnd(turn *nativeTurn, outcome linkv1.TurnOutcome) *linkv1.TurnEnded {
	report := &linkv1.TurnEnded{AgentId: s.l.agent, StartId: s.l.id, RunId: s.l.run,
		Turn: turn.t.number, Outcome: outcome}
	if turn.transcript.terminalID != "" {
		report.TerminalTurnId = proto.String(turn.transcript.terminalID)
	}
	rows := make([]usageTurnRow, 0, len(turn.transcript.used))
	for _, key := range slices.Sorted(maps.Keys(turn.transcript.used)) {
		rows = append(rows, turn.transcript.used[key])
	}
	report.Usage = normalizeTurnUsage(rows, s.r.opts.Filter.SafeKey)
	if outcome == linkv1.TurnOutcome_TURN_OUTCOME_FAILED ||
		outcome == linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT || outcome == linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT {
		report.ErrorMessage = s.transcriptSender(turn).display(turn.transcript.failure, outputSubjectLimit)
	}
	return report
}
