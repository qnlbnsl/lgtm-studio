package runner

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const nativeTranscriptSettle = 300 * time.Millisecond
const nativeTranscriptFlushLimit = 2 * time.Second
const nativeTranscriptPromptHold = 2 * time.Second

// nativeTranscript belongs to the holder of the session's transcriptMu: a hook, the poll of the
// transcript and the screen, and a cancellation's drain.
type nativeTranscript struct {
	tail       nativeTranscriptTail
	session    string
	sessions   map[string]bool
	started    time.Time
	status     string
	model      string
	effort     string
	mode       string
	context    contextReading
	statusHash [sha256.Size]byte
	end        *nativeTranscriptEnd
	nextPrompt string
	heldPrompt [sha256.Size]byte
	heldSince  time.Time
	lateAnswer string
	shellID    string
	shellText  string
	shellReady bool
	// An interrupted local command writes a result without a command name.
	compactCommand bool
}

type nativeTranscriptEnd struct {
	at     time.Time
	hook   nativeTranscriptHook
	signal nativeSignal
}

type nativeTranscriptTurn struct {
	terminalID string
	promptSeen bool
	lastAnswer string
	used       map[string]usageTurnRow
	blocks     map[[sha256.Size]byte]struct{}
	sender     *outputSender
	failure    string
	outcome    linkv1.TurnOutcome
}

func prepareClaudeTranscript(plan *nativePlan) *nativeTranscript {
	t := &nativeTranscript{
		tail: nativeTranscriptTail{home: plan.home, path: claudeTranscriptPath(plan.checkout, plan.session)}, session: plan.session,
		started: time.Now(), status: nativeStatusPath(plan.home),
	}
	t.tail.read(func(nativeTranscriptRecord) {})
	_ = os.Remove(t.status)
	return t
}

type nativeTranscriptHook struct {
	Path       string `json:"transcript_path"`
	Model      string `json:"model"`
	Mode       string `json:"permission_mode"`
	Failure    string `json:"error"`
	Detail     string `json:"error_details"`
	LastAnswer string `json:"last_assistant_message"`
	Effort     struct {
		Level string `json:"level"`
	} `json:"effort"`
}

// readTranscriptHook orders the program's hooks and its transcript, which arrive independently. A
// Stop can arrive before the last transcript write. A later prompt is a boundary even if its hook
// arrives before the end of the earlier turn was reported. Its caller holds transcriptMu.
func (s *nativeSession) readTranscriptHook(line []byte, signal nativeSignal) {
	t := s.transcript
	if t == nil {
		s.observe(signal)
		return
	}
	var hook nativeTranscriptHook
	if json.Unmarshal(line, &hook) != nil {
		return
	}
	session := cmp.Or(t.session, s.id)
	if signal.kind == nativeSignalReady && signal.source == "clear" && validUUID(signal.session) && signal.session != session {
		if signal.session == s.id || t.sessions[signal.session] {
			return
		}
		tail := nativeTranscriptTail{home: t.tail.home}
		if !tail.useHookPath(hook.Path, signal.session) {
			return
		}
		s.flushTranscriptEnd(true)
		s.drainTranscript(s.currentTranscriptTurn())
		// The clear retires the old session's receipts before the transcript switches: its running
		// turn ends as cancelled, and every delivery of the keeper that the old session took and did
		// not show to have used stays with the server (finding 5 of the review of x8). Nothing that
		// it queued opens a turn.
		s.endForClear()
		if hooks := s.r.hookStateOf(s.l.id); hooks != nil {
			hooks.turnChanged(true)
		}
		tail.seen = t.tail.seen
		report := &linkv1.AgentStarted{AgentId: s.l.agent, StartId: s.l.id, RunId: s.l.run, SessionId: signal.session, ObservedSelection: s.modelObservation()}
		s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentStarted{AgentStarted: report}})
		if t.sessions == nil {
			t.sessions = make(map[string]bool)
		}
		t.sessions[session] = true
		t.tail, t.session = tail, signal.session
		t.context = contextReading{}
		t.heldSince, t.lateAnswer = time.Time{}, ""
		t.compactCommand = false
		t.clearShell()
	}
	if t.sessions[signal.session] {
		// A late hook of a session that a clear retired changes nothing.
		return
	}
	if signal.session == cmp.Or(t.session, s.id) {
		t.tail.useHookPath(hook.Path, signal.session)
	}
	if signal.kind == nativeSignalPrompt {
		t.nextPrompt = signal.prompt
		t.clearShell()
		if turn := s.currentTranscriptTurn(); turn != nil && turn.compact {
			s.drainTranscript(turn)
		}
	}
	if signal.kind == nativeSignalPrompt || signal.kind == nativeSignalEnding {
		s.flushTranscriptEnd(true)
	}
	switch signal.kind {
	case nativeSignalIdle, nativeSignalFailed:
		if t.end != nil {
			// A turn that the program queued ends right after the turn before it (x7a).
			s.flushTranscriptEnd(true)
		}
		if !s.stopNamesTurn(signal.promptID) {
			// A late Stop of a turn that ended, or of another turn, ends nothing (stopNamesTurn).
			return
		}
		// The stop's last answer is available even if the asynchronous transcript lags.
		t.end = &nativeTranscriptEnd{at: time.Now(), hook: hook, signal: signal}
	default:
		s.observe(signal)
	}
	t.nextPrompt = ""
	turn := s.currentTranscriptTurn()
	s.transcriptProgress(turn, hook.Model, hook.Effort.Level, hook.Mode, true)
	if signal.kind == nativeSignalPrompt || signal.kind == nativeSignalIdle || signal.kind == nativeSignalFailed {
		s.drainTranscript(turn)
	}
}

// retiredSession says whether a hook names a session that a clear of the owner retired.
func (s *nativeSession) retiredSession(session string) bool {
	s.transcriptMu.Lock()
	defer s.transcriptMu.Unlock()
	return session != "" && s.transcript != nil && s.transcript.sessions[session]
}

// endForClear ends the running turn as cancelled when the owner clears the conversation, with the
// program's queue: a prompt that the old session queued opens no turn, and a delivery of the keeper
// that it took and did not show to have used stays with the server. A delivery of the keeper that
// waits behind the turn and was not typed is typed into the new session. The new session names its
// prompts afresh and may reuse an identifier of the old one, so the clear forgets the identifiers of
// ended prompts, also at idle; a late Stop of the old session is dropped as a hook of a retired
// session (issue 2009). Its caller holds transcriptMu.
func (s *nativeSession) endForClear() {
	r := s.r
	r.mu.Lock()
	ended := s.turn
	if ended == nil || !ended.submitted {
		s.endedIDs = nil
		r.mu.Unlock()
		return
	}
	ended.cancelled = true
	s.endTurnLocked(true)
	s.endedIDs = nil
	s.screenState.hook = nativeIdle
	r.mu.Unlock()
	s.finishTurn(ended, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
	s.flushQueue()
	if ended.cancelDone != nil {
		close(ended.cancelDone)
	}
}

func (s *nativeSession) pollTranscript() {
	if s.transcript == nil {
		return
	}
	s.drainTranscript(s.currentTranscriptTurn())
	s.expireNativeCompact(false)
	s.readTranscriptStatus()
	s.flushTranscriptEnd(false)
}

func (s *nativeSession) currentTranscriptTurn() *nativeTurn {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	if s.turn != nil && s.turn.submitted {
		return s.turn
	}
	return nil
}

// drainTranscript reports whether a possible turn boundary is still being held.
func (s *nativeSession) drainTranscript(turn *nativeTurn) bool {
	t := s.transcript
	if t == nil {
		return false
	}
	found, interrupted, held := false, false, false
	t.tail.scan(func(record nativeTranscriptRecord) bool {
		session := cmp.Or(record.Session, record.SessionAlt)
		if record.Sidechain || session != "" && session != cmp.Or(t.session, s.id) ||
			!record.At.IsZero() && record.At.Before(t.started) {
			return true
		}
		blocks := nativeContentBlocks(record.Message.Content)
		if !s.currentToolRecord(turn, record, blocks) {
			return true
		}
		if record.Kind == "user" && record.RowSource == "local" {
			t.readShell(record.PromptID, nativeContentText(blocks))
		}
		if turn == nil && t.shellReady && t.nextPrompt == "" {
			turn = s.openShellTurn()
		}
		if record.Kind == "attachment" && record.Attachment.Type == "queued_command" && turn != nil {
			// A queued prompt that the program delivered inside the running turn.
			if turn == s.currentTranscriptTurn() && !slices.Contains(s.endedIDs, record.PromptID) {
				s.reportUse(s.absorbQueued(record.Attachment.Prompt))
			}
			return true
		}
		if prompt := record.prompt(blocks); prompt != "" &&
			!s.acceptPrompt(turn, prompt, record) {
			held = true
			return false
		}
		if t.lateAnswer != "" && record.Kind == "assistant" &&
			strings.TrimSpace(nativeContentText(blocks)) == t.lateAnswer {
			// The Stop hook already supplied this answer. A later prompt hook can
			// arrive before the late record has been read from the previous turn.
			t.lateAnswer = ""
			return true
		}
		found = true
		model := ""
		if record.Kind == "assistant" && !record.APIError {
			model = record.Message.Model
		}
		s.transcriptProgress(turn, model, "", record.Mode, false)
		if record.Kind == "system" && record.Subtype == "compact_boundary" {
			const compacted = linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED
			if record.CompactMetadata.Trigger == "manual" {
				t.compactCommand = false
				if compact := s.takeNativeCompact(record.At); compact != nil {
					s.finishNativeCompact(compact, compacted)
					turn = s.currentTranscriptTurn()
				} else {
					s.transcriptNote(nil, compacted)
				}
			} else if turn != nil && turn.compact {
				s.transcriptNote(nil, compacted)
			} else {
				s.transcriptNote(turn, compacted)
			}
		}
		if t.compactFailed(record, blocks) {
			if failed := s.takeNativeCompact(record.At); failed != nil {
				s.finishNativeCompact(failed, linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED)
				turn = s.currentTranscriptTurn()
			}
		}
		if turn != nil && !turn.compact {
			s.transcriptContent(turn, record, blocks)
			if record.Kind == "user" && !record.Meta && !record.Summary {
				switch nativeContentText(blocks) {
				case "[Request interrupted by user]", "[Request interrupted by user for tool use]":
					interrupted = true
				}
			}
		}
		return true
	})
	if found && turn != nil {
		s.transcriptProgress(turn, "", "", "", true)
	}
	if interrupted {
		s.r.mu.Lock()
		current := s.turn == turn
		if current {
			turn.cancelled = true
		}
		s.r.mu.Unlock()
		if current && t.end == nil {
			s.observe(nativeSignal{kind: nativeSignalIdle, session: s.id})
		}
	}
	return held
}

// A tool result belongs to a call that is still open in this turn. Ignore other
// results before they can flush the answer or restart the progress timer.
func (s *nativeSession) currentToolRecord(turn *nativeTurn, record nativeTranscriptRecord, blocks []nativeContent) bool {
	// A cancellation can drain the ended turn after the next one opens.
	matches := func() bool {
		return record.PromptID == "" || turn != nil && turn.promptID == record.PromptID || s.stopNamesTurn(record.PromptID)
	}
	result := record.Kind == "user" && len(record.ToolResult) != 0 && string(record.ToolResult) != "null"
	for _, block := range blocks {
		if record.Kind == "assistant" && block.Kind == "tool_use" {
			return matches()
		}
		if record.Kind != "user" || block.Kind != "tool_result" {
			continue
		}
		result = true
		if turn == nil || turn.transcript.sender == nil {
			continue
		}
		call, exists := turn.transcript.sender.tools[sha256.Sum256([]byte(block.CallID))]
		if exists && !call.terminal {
			return matches()
		}
	}
	return !result
}

// compactFailed recognizes the result of a local Compact. The pinned program
// omits commandRun on an interruption, so its generic result needs the input row.
func (t *nativeTranscript) compactFailed(record nativeTranscriptRecord, blocks []nativeContent) bool {
	if record.Kind == "user" {
		if text := nativeContentText(blocks); strings.HasPrefix(text, "<command-name>") {
			t.compactCommand = strings.HasPrefix(text, "<command-name>"+nativeCompactCommand+"</command-name>")
		}
	}
	if record.Kind != "system" || record.Subtype != "local_command" {
		return false
	}
	compact := t.compactCommand
	t.compactCommand = false
	if command := record.CommandRun.Command; command != "" {
		return command == "compact"
	}
	var content string
	_ = json.Unmarshal(record.Content, &content)
	switch content {
	case "<local-command-stdout>Compaction canceled.</local-command-stdout>":
		return true
	case "<local-command-stdout>Interrupted</local-command-stdout>":
		return compact
	}
	return false
}

// The program writes a local input record and a local output record before starting the model.
// Its combined copy of those records is context for the model and has no local row source.
func (t *nativeTranscript) readShell(id, text string) {
	if id == "" {
		return
	}
	if input, ok := strings.CutPrefix(text, "<bash-input>"); ok {
		if command, ok := strings.CutSuffix(input, "</bash-input>"); ok && strings.TrimSpace(command) != "" {
			t.shellID, t.shellText, t.shellReady = id, command, false
		}
	}
	if id == t.shellID && strings.HasPrefix(text, "<bash-stdout>") {
		t.shellReady = true
	}
}

func (t *nativeTranscript) clearShell() {
	t.shellID, t.shellText, t.shellReady = "", "", false
}

func (s *nativeSession) openShellTurn() *nativeTurn {
	t := s.transcript
	prompt := "!" + t.shellText
	t.clearShell()
	if hooks := s.r.hookStateOf(s.l.id); hooks != nil {
		hooks.turnChanged(true)
	}
	var revision uint64
	if s.host != nil {
		revision, _ = s.host.OwnerInput()
	}
	s.r.mu.Lock()
	turn := s.ownerPromptLocked(prompt, "", revision)
	s.screenState.hook = nativeWorking
	s.r.mu.Unlock()
	if turn != nil {
		turn.transcript.promptSeen = true
		s.openTranscriptTurn(turn)
	}
	s.observeScreen()
	return turn
}

// acceptPrompt says whether the transcript's record of a prompt belongs to the open turn's output.
// The record of the open turn's own prompt does: a delivery of the keeper by its text, and a
// prompt of the owner by the program's identifier of the prompt when the turn and the record both
// carry one, or else by its exact text. The record of another prompt that the program took into the
// same turn belongs to it too. The record of a prompt that still waits in the program's queue
// belongs to its own turn, so it waits until that turn opens, however long the earlier turn's end
// takes; a record with the running turn's identifier is never such a record. Any other record of a
// prompt can be a boundary whose hook has not arrived yet, and it progresses after the hold.
//
// A record of a queued delivery of the keeper corroborates the queued prompt's hook, which named
// the delivery while another turn ran (finding 3 of the review of x8). The pinned program runs no
// second hook when it takes the prompt from its queue, and the record is its evidence then: a record
// of a user's prompt, from the program's queue, under an identifier of its own that is not the one
// the hook named, whose text is the delivery's. Two prompts with the same text that wait in the
// program's queue are named in the order of the queue, as the program takes them. The record binds
// the delivery to that identifier, and the delivery is used: it began the turn when it opens it, and
// else it was steered into it.
func (s *nativeSession) acceptPrompt(turn *nativeTurn, prompt string, record nativeTranscriptRecord) bool {
	t := s.transcript
	s.r.mu.Lock()
	own := turn != nil && !turn.transcript.promptSeen && turn.namesPromptRecord(prompt, record.PromptID) &&
		(!turn.fromQueue || turn.owned() || queuedRecord(turn, record))
	var use *nativeUse
	accepted := own
	switch {
	case own:
		turn.transcript.promptSeen = true
		if turn.promptID == "" {
			turn.promptID = record.PromptID
		}
		use = s.useLocked(turn)
	case turn != nil:
		for _, taken := range s.delivered {
			if !taken.transcript.promptSeen && taken.fromQueue && taken.namesPrompt(prompt) && (taken.owned() || queuedRecord(taken, record)) {
				taken.transcript.promptSeen, taken.promptID = true, record.PromptID
				use, accepted = s.useLocked(taken), true
				break
			}
		}
	}
	queued := false
	running := ""
	if turn != nil {
		running = turn.promptID
	}
	for _, waiting := range s.pending {
		queued = queued || waiting != turn && waiting.namesPrompt(prompt) && (running == "" || record.PromptID != running)
	}
	s.r.mu.Unlock()
	s.reportUse(use)
	if accepted {
		t.heldSince, t.lateAnswer = time.Time{}, ""
		return true
	}
	if queued || t.nextPrompt != "" && t.nextPrompt == prompt {
		return false
	}
	if t.heldSince.IsZero() || t.heldPrompt != record.fingerprint {
		t.heldPrompt, t.heldSince = record.fingerprint, time.Now()
	}
	return time.Since(t.heldSince) >= nativeTranscriptPromptHold
}

// queuedRecord says whether a transcript record is the program's record of a queued delivery of the
// keeper that the delivery's hook named: a prompt from the program's queue under an identifier of its
// own, not the running turn's that the hook named.
func queuedRecord(t *nativeTurn, record nativeTranscriptRecord) bool {
	return record.PromptSource == "queued" && record.PromptID != "" && record.PromptID != t.queuedUnder
}

func (s *nativeSession) flushTranscriptEnd(force bool) {
	t := s.transcript
	if t == nil || t.end == nil {
		return
	}
	end, turn := t.end, s.currentTranscriptTurn()
	if turn != nil && turn.compact {
		// The Stop belongs to the prompt behind Compact. Keep it until that
		// prompt can open. A new turn boundary needs the saved Stop applied now.
		if !force {
			return
		}
		s.drainTranscript(turn)
		s.expireNativeCompact(true)
		turn = s.currentTranscriptTurn()
		if turn != nil && turn.compact {
			return
		}
	}
	if turn != nil && s.drainTranscript(turn) && !force {
		return
	}
	if !force && time.Since(end.at) < nativeTranscriptSettle {
		return
	}
	answer := strings.TrimSpace(end.hook.LastAnswer)
	if turn != nil && end.signal.kind == nativeSignalIdle && answer != "" &&
		!strings.HasSuffix(strings.TrimSpace(turn.transcript.lastAnswer), answer) {
		if !force && time.Since(end.at) < nativeTranscriptFlushLimit {
			return
		}
		t.lateAnswer = answer
		// Keep any beginning that the transcript already supplied. Other
		// assistant text, such as a preamble before a tool call, is separate.
		remainder := answer
		if sender := turn.transcript.sender; sender != nil && (sender.item != "" || len(sender.raw) != 0) {
			remainder = strings.TrimPrefix(answer, strings.TrimSpace(turn.transcript.lastAnswer))
		}
		s.transcriptText(turn, remainder)
	}
	if turn != nil && end.signal.kind == nativeSignalFailed {
		if end.hook.Detail != "" {
			turn.transcript.failure = end.hook.Detail
		} else if answer != "" {
			turn.transcript.failure = answer
		}
		if end.hook.Failure == "authentication_failed" {
			turn.transcript.outcome = linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT
		}
	}
	t.end = nil
	s.observe(end.signal)
}

func (s *nativeSession) transcriptProgress(turn *nativeTurn, model, effort, mode string, activity bool) {
	t := s.transcript
	if t == nil {
		return
	}
	if s.recordModelPolicy(model, effort) != nil {
		s.endAgent(linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
	}
	changed := func(current *string, value string) *string {
		if value == *current {
			return nil
		}
		key := s.r.optionalKey(value, 128)
		if key != nil {
			*current = value
		}
		return key
	}
	modelID, effortID, modeID := changed(&t.model, model), changed(&t.effort, effort), changed(&t.mode, mode)
	if !(activity && turn != nil) && modelID == nil && effortID == nil && modeID == nil {
		return
	}
	if s.policy != nil {
		select {
		case <-s.l.startNumber:
		default:
			return
		}
	}
	report := s.transcriptOutput(turn, newOutputItem(), linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_UNSPECIFIED)
	report.ObservedModelId, report.ObservedEffortId, report.ObservedModeId = modelID, effortID, modeID
	report.Part = &linkv1.ThreadOutput_InteractiveProgress{InteractiveProgress: true}
	s.emit(nativeTranscriptEvent(report))
}

// nativeStatusPath is the status file of a start. It lies directly in the agent's harness folder,
// which the reader opens as its root.
func nativeStatusPath(home string) string {
	return filepath.Join(home, nativeStatusName)
}

func nativeTranscriptStatusSetting(status string) map[string]string {
	// The observational callback publishes one complete reading without writing to the terminal.
	return map[string]string{"type": "command", "command": "umask 077; p=" + shellQuote(status) +
		`; /bin/cat > "$p.$$" && /bin/mv -f "$p.$$" "$p"`}
}

func (s *nativeSession) readTranscriptStatus() {
	t := s.transcript
	root, err := os.OpenRoot(t.tail.home)
	if err != nil {
		return
	}
	defer root.Close()
	file, err := root.OpenFile(filepath.Base(t.status), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	defer file.Close()
	var status struct {
		Session string `json:"session_id"`
		Model   struct {
			ID string `json:"id"`
		} `json:"model"`
		Effort struct {
			Level string `json:"level"`
		} `json:"effort"`
		Context struct {
			Input   uint64             `json:"total_input_tokens"`
			Output  uint64             `json:"total_output_tokens"`
			Size    uint64             `json:"context_window_size"`
			Current *nativeTokenCounts `json:"current_usage"`
		} `json:"context_window"`
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	const statusLimit = 32 << 10
	data, err := io.ReadAll(io.LimitReader(file, statusLimit))
	hash := sha256.Sum256(data)
	if err != nil || len(data) == statusLimit || hash == t.statusHash ||
		json.Unmarshal(data, &status) != nil || status.Session != cmp.Or(t.session, s.id) {
		return
	}
	t.statusHash = hash
	s.transcriptProgress(nil, status.Model.ID, status.Effort.Level, "", false)
	window := status.Context.Size
	counts := []*uint64{&status.Context.Input, &status.Context.Output}
	if current := status.Context.Current; current != nil {
		counts = []*uint64{current.Input, current.CacheRead, current.CacheWrite, current.Output}
	}
	var used uint64
	for _, count := range counts {
		if count != nil {
			if !validContextReading(*count, window) {
				return
			}
			used += *count
		}
	}
	if !validContextReading(used, window) {
		return
	}
	reading := contextReading{used: used, window: window}
	if t.context == reading {
		return
	}
	t.context = reading
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ContextObserved{
		ContextObserved: &linkv1.ContextObserved{AgentId: s.l.agent, StartId: s.l.id, RunId: s.l.run,
			UsedTokens: reading.used, WindowTokens: reading.window},
	}})
}

func (s *nativeSession) transcriptContent(turn *nativeTurn, record nativeTranscriptRecord, blocks []nativeContent) {
	if record.APIError {
		if turn.transcript.failure == "" {
			turn.transcript.failure = nativeContentText(blocks)
		}
		return
	}
	if record.Summary || record.Meta && record.Kind != "user" {
		return
	}
	if record.Kind == "assistant" && record.Message.StopReason == "refusal" {
		turn.transcript.outcome = linkv1.TurnOutcome_TURN_OUTCOME_REFUSED
	}
	if message := record.Message; record.Kind == "assistant" && message.Model != "" &&
		(message.Usage.Input != nil || message.Usage.Output != nil ||
			message.Usage.CacheRead != nil || message.Usage.CacheWrite != nil) {
		key := message.ID
		if key == "" {
			key = record.ID
		}
		if turn.transcript.used == nil {
			turn.transcript.used = make(map[string]usageTurnRow)
		}
		tokens := message.Usage
		turn.transcript.used[key] = usageTurnRow{model: message.Model, input: tokens.Input,
			cacheRead: tokens.CacheRead, cacheWrite: tokens.CacheWrite, output: tokens.Output}
	}
	for _, block := range blocks {
		switch {
		case record.Kind == "assistant" && block.Kind == "text" && block.Text != "":
			message := record.Message.ID
			if message == "" {
				message = record.ID
			}
			id := sha256.Sum256(bytes.Join([][]byte{[]byte(message), []byte(block.Text)}, []byte{0}))
			if turn.transcript.blocks == nil {
				turn.transcript.blocks = make(map[[sha256.Size]byte]struct{})
			}
			if _, seen := turn.transcript.blocks[id]; !seen {
				turn.transcript.blocks[id] = struct{}{}
				turn.transcript.lastAnswer = block.Text
				s.transcriptText(turn, block.Text)
			}
		case record.Kind == "assistant" && block.Kind == "tool_use":
			s.transcriptTool(turn, block)
		case record.Kind == "user" && block.Kind == "tool_result":
			s.transcriptToolResult(turn, block)
		}
	}
}

// finishTranscriptOnExit settles accepted output before the program's exit report lets the
// server release the start. An intentional close cancels the turn.
func (s *nativeSession) finishTranscriptOnExit() {
	if s.transcript == nil {
		return
	}
	s.flushTranscriptEnd(true)
	turn := s.currentTranscriptTurn()
	if turn == nil {
		s.drainTranscript(nil)
		return
	}
	s.drainTranscript(turn)
	s.r.mu.Lock()
	if s.turn != turn {
		s.r.mu.Unlock()
		return
	}
	s.endTurnLocked(true)
	outcome := linkv1.TurnOutcome_TURN_OUTCOME_FAILED
	if s.stopping || turn.cancelled {
		outcome = linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED
	}
	s.r.mu.Unlock()
	s.finishTurn(turn, outcome)
	s.flushQueue()
}
