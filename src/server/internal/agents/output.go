package agents

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	threadTopic      = "agent_thread"
	threadRefreshKey = "!refresh"
	maxOutputPiece   = 16384
	maxOutputText    = 32768
	maxToolTitle     = 512
	maxToolPreview   = 2048
	maxToolOutput    = 1048576
	maxNoteSubject   = 1024
)

// errThreadItemsFull refuses output that needs an item number after the largest one.
var errThreadItemsFull = store.NewDomainError("The agent's thread has no free item number.")

type savedOutput struct {
	number       int64
	beganAt      *time.Time
	text         *string
	toolTitle    *string
	toolStatus   *int32
	toolRevision *int64
	toolKind     int32
	toolPreview  string
	toolBytes    int
	toolCut      bool
	noteKind     *int32
	noteSubject  *string
}

type transcriptWriter struct {
	lastNumber   int64
	lastOutputAt *time.Time
	mode         webv1.RunMode
	activeTurn   *int64
}

// lockTranscriptWriter serializes the report with recovery on another machine. A delayed
// piece can complete an earlier turn of the same start, even after a disconnect. Once a
// destination claims the session, no buffered piece may change the source conversation.
func lockTranscriptWriter(ctx context.Context, tx *store.Tx, machine, agent, start, run string, turn int64) (*transcriptWriter, error) {
	var writer transcriptWriter
	var session *string
	// A manual compaction opens its active turn with a note, which has no start identifier.
	err := tx.QueryRow(ctx, `
SELECT a.last_item_number, a.last_output_at, a.start_mode, a.active_turn,
       CASE WHEN a.state IN ('failed', 'stopped') THEN a.session_id END
FROM agents a
WHERE a.id = $1 AND a.machine_id = $2 AND a.start_id = $3 AND a.run_id = $4 AND NOT a.writer_closed
    AND ($5::bigint = 0 OR EXISTS (
        SELECT FROM thread_items i WHERE i.agent_id = a.id AND i.user_turn = $5 AND $5 > coalesce(a.promotion_source_last_item, 0)
            AND (i.start_id = a.start_id OR (i.kind = 'note' AND a.active_turn = $5))))
FOR UPDATE OF a`, agent, machine, start, run, turn).Scan(&writer.lastNumber, &writer.lastOutputAt, &writer.mode, &writer.activeTurn, &session)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if session != nil {
		claimed, err := sessionClaimed(ctx, tx, agent, *session)
		if err != nil || claimed {
			return nil, err
		}
	}
	return &writer, nil
}

// ApplyThreadOutput saves output for the bound start, run and turn under the caller's machine lock.
func (s *Service) ApplyThreadOutput(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.ThreadOutput) error {
	if !validLeadReportIDs(report.GetAgentId(), report.GetStartId(), report.GetRunId()) ||
		!threadIDPattern.MatchString(report.GetItemId()) || report.GetTurn() > math.MaxInt64 ||
		report.TerminalTurnId != nil && (report.GetTurn() != 0 || !threadIDPattern.MatchString(report.GetTerminalTurnId())) {
		return nil
	}
	agentID, startID, runID, turn := report.GetAgentId(), report.GetStartId(), report.GetRunId(), int64(report.GetTurn())
	writer, err := lockTranscriptWriter(ctx, tx, machineID, agentID, startID, runID, turn)
	if err != nil || writer == nil || turn == 0 && writer.mode != modeInteractive {
		return err
	}
	if text := report.GetOwnerPrompt(); text != "" {
		if report.TerminalTurnId == nil || !validMessageText(text) {
			return nil
		}
		return s.openTerminalTurn(ctx, tx, machineID, report)
	}
	if report.TerminalTurnId != nil {
		turn, err = terminalThreadTurn(ctx, tx, machineID, agentID, startID, runID, report.TerminalTurnId)
		if err != nil || turn == 0 {
			return err
		}
	}
	if report.GetInteractiveProgress() && (writer.mode != modeInteractive ||
		turn != 0 && (writer.activeTurn == nil || *writer.activeTurn != turn)) {
		return nil
	}
	if report.ObservedSelection != nil || report.ObservedModelId != nil || report.ObservedEffortId != nil {
		if err := s.observeModelReport(ctx, tx, machineID, report.AgentId, report.StartId, report.RunId, report.ObservedSelection); err != nil {
			return err
		}
	}
	if report.GetInteractiveProgress() {
		return applyTerminalProgress(ctx, tx, machineID, report, turn)
	}
	kind := validOutputKind(report)
	if kind == "" {
		return nil
	}
	toolPiece := report.GetToolOutput()
	standalone := turn == 0 && report.TerminalTurnId == nil && report.GetNote().GetKind() == linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED
	if turn == 0 && !standalone {
		return nil
	}
	lastNumber := writer.lastNumber

	var item savedOutput
	var boundKind, boundStart, boundRun string
	var boundTurn int64
	var outputGap bool
	err = tx.QueryRow(ctx, `
SELECT b.item_number, b.began_at, b.start_id, b.run_id, b.turn, b.kind, b.output_gap,
       i.text, i.tool_title, i.tool_status, i.tool_revision, i.note_kind, i.note_subject,
       coalesce(i.tool_kind, 0), coalesce(i.tool_preview, ''),
       coalesce(i.tool_output_bytes, 0), coalesce(i.tool_output_cut, false)
FROM thread_output_items AS b
LEFT JOIN thread_items AS i ON i.agent_id = b.agent_id AND i.number = b.item_number
WHERE b.agent_id = $1 AND b.item_id = $2`, agentID, report.GetItemId()).Scan(
		&item.number, &item.beganAt, &boundStart, &boundRun, &boundTurn, &boundKind, &outputGap,
		&item.text, &item.toolTitle, &item.toolStatus, &item.toolRevision, &item.noteKind, &item.noteSubject,
		&item.toolKind, &item.toolPreview, &item.toolBytes, &item.toolCut)
	switch {
	case errors.Is(err, pgx.ErrNoRows) && toolPiece != nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		if lastNumber, err = nextItemNumber(lastNumber); err != nil {
			return err
		}
		item.number = lastNumber
		if standalone {
			turn = item.number
		}
		err = tx.QueryRow(ctx, `
INSERT INTO thread_output_items (agent_id, item_id, start_id, run_id, turn, kind, item_number, began_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp())
RETURNING began_at`, agentID, report.GetItemId(), startID, runID, turn, kind, item.number).Scan(&item.beganAt)
		if err != nil {
			return err
		}
	case err != nil:
		return err
	case standalone:
		// A standalone note has a stable item identifier and no revisions.
		return nil
	case boundStart != startID || boundRun != runID || boundTurn != turn || boundKind != kind:
		return nil
	}

	var gap bool
	switch kind {
	case "agent":
		var save bool
		save, gap = item.applyText(report.GetText())
		if !save && !gap {
			return nil
		}
	case "tools":
		if toolPiece != nil {
			if item.toolRevision == nil {
				return nil
			}
			var save bool
			save, gap, err = item.applyToolOutput(ctx, tx, agentID, toolPiece)
			if err != nil || (!save && !gap) {
				return err
			}
			if gap {
				// The stored output never grows past a lost piece, so every later piece is a gap too.
				// One note for each tool call says that its output is missing.
				if outputGap {
					return nil
				}
				if _, err := tx.Exec(ctx, `
UPDATE thread_output_items SET output_gap = true WHERE agent_id = $1 AND item_id = $2`,
					agentID, report.GetItemId()); err != nil {
					return err
				}
			}
		} else if !item.applyTool(ctx, report.GetTool()) {
			return nil
		}
	case "note":
		if !item.applyNote(ctx, report.GetNote()) {
			return nil
		}
	}
	if gap {
		if lastNumber, err = nextItemNumber(lastNumber); err != nil {
			return err
		}
		noteKind := int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING)
		item = savedOutput{number: lastNumber, noteKind: &noteKind}
		kind = "note"
	}
	if err := saveThreadOutput(ctx, tx, agentID, turn, lastNumber, writer.lastOutputAt, kind, item); err != nil || kind != "tools" || toolPiece != nil {
		return err
	}
	if err := s.outputWorked(ctx, tx, agentID, turn, item); err != nil {
		return err
	}
	switch report.GetTool().GetStatus() {
	case linkv1.ToolStatus_TOOL_STATUS_COMPLETED, linkv1.ToolStatus_TOOL_STATUS_FAILED:
		return s.advanceHarnessRestarts(ctx, tx, machineID, agentID, false)
	}
	return nil
}

// nextItemNumber reserves the number after last, and refuses before the counter would wrap.
func nextItemNumber(last int64) (int64, error) {
	if last == math.MaxInt64 {
		return 0, errThreadItemsFull
	}
	return last + 1, nil
}

func validOutputKind(report *linkv1.ThreadOutput) string {
	switch report.GetKind() {
	case linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT:
		text := report.GetText()
		if text != nil && text.GetText() != "" && validOutputText(text.GetText(), maxOutputPiece) &&
			text.GetPosition() <= maxOutputText {
			return "agent"
		}
	case linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS:
		tool := report.GetTool()
		if tool != nil && tool.GetRevision() > 0 && tool.GetRevision() <= math.MaxInt64 &&
			tool.GetStatus() >= linkv1.ToolStatus_TOOL_STATUS_PENDING && tool.GetStatus() <= linkv1.ToolStatus_TOOL_STATUS_FAILED &&
			tool.GetKind() >= linkv1.ToolKind_TOOL_KIND_UNSPECIFIED && tool.GetKind() <= linkv1.ToolKind_TOOL_KIND_OTHER &&
			tool.GetOutputBytes() <= maxToolOutput && validOutputText(tool.GetPreview(), maxToolPreview) &&
			validOutputText(tool.GetTitle(), maxToolTitle) {
			return "tools"
		}
	case linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT:
		piece := report.GetToolOutput()
		if piece != nil && piece.GetText() != "" && validOutputText(piece.GetText(), maxOutputPiece) &&
			piece.GetPosition() <= uint32(maxToolOutput-len(piece.GetText())) {
			return "tools"
		}
	case linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE:
		note := report.GetNote()
		if threadNoteKind(note.GetKind()) != webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED &&
			validOutputText(note.GetSubject(), maxNoteSubject) {
			return "note"
		}
	}
	return ""
}

func validOutputText(text string, maxBytes int) bool {
	return len(text) <= maxBytes && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func (item *savedOutput) applyText(piece *linkv1.OutputText) (save, gap bool) {
	var text string
	if item.text != nil {
		text = *item.text
	}
	offset, value := int(piece.GetPosition()), piece.GetText()
	if offset == len(text) {
		if len(value) > maxOutputText-offset {
			return false, false
		}
		text += value
		item.text = &text
		return true, false
	}
	if offset < len(text) && len(value) <= len(text)-offset && text[offset:offset+len(value)] == value {
		return false, false
	}
	return false, true
}

func (item *savedOutput) applyTool(ctx context.Context, tool *linkv1.OutputTool) bool {
	revision, title, status := int64(tool.GetRevision()), tool.GetTitle(), int32(tool.GetStatus())
	kind, preview, cut := int32(tool.GetKind()), tool.GetPreview(), tool.GetOutputCut()
	if item.toolRevision != nil && revision <= *item.toolRevision {
		if revision == *item.toolRevision && (title != *item.toolTitle || status != *item.toolStatus ||
			kind != item.toolKind || preview != item.toolPreview || cut != item.toolCut) {
			slog.WarnContext(ctx, "A tool update conflicts with the saved revision.")
		}
		return false
	}
	// A later revision can correct a completion to a failure. A stale
	// in-progress update cannot reopen the call or erase a failure.
	if item.toolStatus != nil {
		previous, next := linkv1.ToolStatus(*item.toolStatus), tool.GetStatus()
		if previous == linkv1.ToolStatus_TOOL_STATUS_FAILED && next != previous ||
			previous == linkv1.ToolStatus_TOOL_STATUS_COMPLETED && next != previous && next != linkv1.ToolStatus_TOOL_STATUS_FAILED {
			return false
		}
	}
	item.toolRevision, item.toolTitle, item.toolStatus = &revision, &title, &status
	// The public byte count comes from the accepted pieces.
	item.toolKind, item.toolPreview, item.toolCut = kind, preview, cut
	return true
}

func (item *savedOutput) applyToolOutput(ctx context.Context, tx *store.Tx, agentID string, piece *linkv1.OutputToolOutput) (save, gap bool, err error) {
	offset, value := int(piece.GetPosition()), piece.GetText()
	if offset == item.toolBytes {
		_, err := tx.Exec(ctx, `
INSERT INTO thread_tool_outputs (agent_id, item_number, output)
VALUES ($1, $2, $3)
ON CONFLICT (agent_id, item_number) DO UPDATE SET
    output = thread_tool_outputs.output || EXCLUDED.output`, agentID, item.number, value)
		if err != nil {
			return false, false, err
		}
		item.toolBytes += len(value)
		return true, false, nil
	}
	if offset+len(value) > item.toolBytes {
		return false, true, nil
	}
	var output string
	err = tx.QueryRow(ctx, `
SELECT output FROM thread_tool_outputs WHERE agent_id = $1 AND item_number = $2`, agentID, item.number).Scan(&output)
	if err != nil {
		return false, false, err
	}
	end := offset + len(value)
	return false, end > len(output) || output[offset:end] != value, nil
}

// threadNoteKind returns the thread's note for a note of the runner: "permission refused", "mode
// set back" when the runner set back a mode above the agent's level, and a compaction that ended or
// failed (stage 2, part 8). Any other kind has no note.
func threadNoteKind(kind linkv1.OutputNoteKind) webv1.ThreadNoteKind {
	switch kind {
	case linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED
	case linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_MODE_SET_BACK:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_MODE_SET_BACK
	case linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED
	case linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_FAILED
	default:
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED
	}
}

// applyNote saves a note of the runner once. A repeated note of the same item changes nothing.
func (item *savedOutput) applyNote(ctx context.Context, note *linkv1.OutputNote) bool {
	subject := note.Subject
	if item.noteKind != nil {
		if (item.noteSubject == nil) != (subject == nil) ||
			(item.noteSubject != nil && subject != nil && *item.noteSubject != *subject) {
			slog.WarnContext(ctx, "A note of the runner conflicts with the saved note.")
		}
		return false
	}
	kind := int32(threadNoteKind(note.GetKind()))
	item.noteKind, item.noteSubject = &kind, subject
	return true
}

func saveThreadOutput(ctx context.Context, tx *store.Tx, agentID string, turn, lastNumber int64, lastOutputAt *time.Time, kind string, item savedOutput) error {
	var revision int64
	// A late result still belongs in history. Only the active turn can advance
	// its silence clock. While idle, record the time of any stored output.
	var progressAt *time.Time
	err := tx.QueryRow(ctx, `
UPDATE agents
SET last_item_number = $2, thread_revision = thread_revision + 1,
    last_output_at = CASE WHEN active_turn IS NULL OR active_turn = $3 THEN clock_timestamp() ELSE last_output_at END
WHERE id = $1
RETURNING thread_revision, last_output_at`, agentID, lastNumber, turn).Scan(&revision, &progressAt)
	if err != nil {
		return err
	}

	_, err = tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind,
    text, tool_title, tool_status, tool_revision, note_kind, note_subject,
    tool_kind, tool_preview, tool_output_bytes, tool_output_cut)
VALUES ($1, $2, $3, coalesce($4, clock_timestamp()), $5, $6, $7, $8, $9, $10, $11, $12,
    $13, $14, $15, $16)
ON CONFLICT (agent_id, number) DO UPDATE SET
    revision = EXCLUDED.revision, text = EXCLUDED.text, tool_title = EXCLUDED.tool_title,
    tool_status = EXCLUDED.tool_status, tool_revision = EXCLUDED.tool_revision,
    tool_kind = EXCLUDED.tool_kind, tool_preview = EXCLUDED.tool_preview,
    tool_output_bytes = EXCLUDED.tool_output_bytes, tool_output_cut = EXCLUDED.tool_output_cut`,
		agentID, item.number, turn, item.beganAt, revision, kind, item.text, item.toolTitle,
		item.toolStatus, item.toolRevision, item.noteKind, item.noteSubject,
		item.toolKind, item.toolPreview, item.toolBytes, item.toolCut)
	if err != nil {
		return err
	}

	threadChange := store.ChangeRef{Topic: threadTopic, Scope: agentID, Change: store.Saved,
		Key: strconv.FormatInt(item.number, 10) + "/" + strconv.FormatInt(revision, 10)}
	agentChange := store.ChangeRef{Topic: "agents", Key: agentID, Change: store.Saved}
	if link.UseFeedRefresh(ctx) {
		threadChange.Scope, threadChange.Key = "", threadRefreshKey
		agentChange.Key = threadRefreshKey
	}
	if err := tx.RecordOnce(threadChange); err != nil {
		return err
	}
	if progressAt != nil && (lastOutputAt == nil || !progressAt.Equal(*lastOutputAt)) {
		return tx.RecordOnce(agentChange)
	}
	return nil
}

// openTerminalTurn gives an already submitted prompt the same thread number and usage-stage
// binding as a prompt sent by the server. The ordered link may replay the opening.
//
// The owner's prompt may reach the program before a prompt that the server sent. That prompt's
// turn then has no output, and the owner's turn runs in its place. The keeper types the server's
// prompt after the owner's turn (rule 15), so the prompt becomes a message that waits with its
// command: the keeper's MessageDelivered makes its turn the running turn again, or says that the
// message was not delivered.
func (s *Service) openTerminalTurn(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.ThreadOutput) error {
	var turn, revision int64
	var displaced *int64
	err := tx.QueryRow(ctx, `
WITH held AS (SELECT id, active_turn FROM agents WHERE id = $1 FOR UPDATE)
UPDATE agents AS a SET last_item_number = last_item_number + 1, last_turn = last_item_number + 1,
    active_turn = last_item_number + 1, state = 'working', thread_revision = thread_revision + 1,
    chat_idle_since = NULL, state_thread_revision = thread_revision + 1, last_output_at = clock_timestamp()
FROM held
WHERE a.id = held.id AND a.id = $1 AND a.machine_id = $2 AND a.start_id = $3 AND a.run_id = $4
    AND a.start_mode = $5 AND a.state IN ('idle', 'working')
    AND NOT EXISTS (SELECT FROM thread_items i WHERE i.agent_id = a.id AND i.start_id = a.start_id AND i.terminal_turn_id = $6)
    AND (a.active_turn IS NULL OR NOT EXISTS (
        SELECT FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.active_turn
            AND (i.terminal_turn_id IS NOT NULL OR i.kind IN ('agent', 'tools') OR i.delivery = 'began_turn')))
RETURNING a.last_turn, a.thread_revision, held.active_turn`, report.GetAgentId(), machineID, report.GetStartId(), report.GetRunId(),
		modeInteractive, report.GetTerminalTurnId()).Scan(&turn, &revision, &displaced)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	agent, start := report.GetAgentId(), report.GetStartId()
	if displaced != nil {
		if _, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_messages (agent_id, item, start_id, dispatched, sends)
SELECT agent_id, number, $3, true, 1 FROM thread_items
WHERE agent_id = $1 AND number = $2 AND start_id = $3 AND kind = 'user'
ON CONFLICT (agent_id, item) DO UPDATE SET dispatched = true, sends = greatest(agent_waiting_messages.sends, 1)`, agent, *displaced, start); err != nil {
			return err
		}
	}
	if err := insertMessageItem(ctx, tx, agent, start, turn, turn, revision,
		MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER}, report.GetOwnerPrompt()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE thread_items SET terminal_turn_id = $3 WHERE agent_id = $1 AND number = $2`,
		agent, turn, report.GetTerminalTurnId()); err != nil {
		return err
	}
	if err := s.openedTurn(ctx, tx, agent, start, turn); err != nil {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agent)
}

// terminalThreadTurn resolves a terminal prompt to its server turn number.
func terminalThreadTurn(ctx context.Context, tx *store.Tx, machine, agent, start, run string, terminal *string) (int64, error) {
	var turn int64
	err := tx.QueryRow(ctx, `
SELECT coalesce(i.number, 0)
FROM agents a
LEFT JOIN thread_items i ON i.agent_id = a.id AND i.start_id = a.start_id AND i.terminal_turn_id = $6
WHERE a.id = $1 AND a.machine_id = $2 AND a.start_id = $3 AND a.run_id = $4 AND a.start_mode = $5`,
		agent, machine, start, run, modeInteractive, terminal).Scan(&turn)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return turn, err
}

// ResolveTerminalTurn returns the server's number of a turn that the owner typed in the terminal
// of an interactive agent, or 0 when the identifier opened no turn of the start.
func ResolveTerminalTurn(ctx context.Context, tx *store.Tx, machineID, agentID, startID, runID, terminal string) (int64, error) {
	if !threadIDPattern.MatchString(terminal) {
		return 0, nil
	}
	return terminalThreadTurn(ctx, tx, machineID, agentID, startID, runID, &terminal)
}

// ResolveTerminalTurnEnded gives the usage observer and the agent-state writer the same canonical
// turn number. A terminal identifier that never opened a turn has no effect.
func ResolveTerminalTurnEnded(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.TurnEnded) (*linkv1.TurnEnded, error) {
	if report == nil || report.TerminalTurnId == nil {
		return report, nil
	}
	if report.GetTurn() != 0 || !threadIDPattern.MatchString(report.GetTerminalTurnId()) {
		return nil, nil
	}
	turn, err := terminalThreadTurn(ctx, tx, machineID, report.GetAgentId(), report.GetStartId(), report.GetRunId(), report.TerminalTurnId)
	if err != nil || turn == 0 {
		return nil, err
	}
	resolved := proto.CloneOf(report)
	resolved.Turn, resolved.TerminalTurnId = uint64(turn), nil
	return resolved, nil
}

// applyTerminalProgress refreshes the stall clock only for the active turn. Settings can change
// while the terminal is idle, when an observation changes the agent without moving that clock.
//
// A model or an effort that the keeper read back is an observation of the start: it is saved
// beside the chosen value, which every start of the agent carries. It also becomes the chosen
// value when the description of the agent's harness offers it, as SetAgentChoices requires of a
// choice, so that it survives a change to the ACP mode. The mode of the program is saved as it
// is, because no start carries it.
func applyTerminalProgress(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.ThreadOutput, turn int64) error {
	agent, start, run := report.GetAgentId(), report.GetStartId(), report.GetRunId()
	for _, value := range []*string{report.ObservedModelId, report.ObservedEffortId, report.ObservedModeId} {
		if !validOptionalLeadReportText(value, 128) {
			return nil
		}
	}
	model, effort, err := offeredObservation(ctx, tx, machineID, report)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
UPDATE agents SET last_output_at = CASE WHEN active_turn = $6 THEN clock_timestamp() ELSE last_output_at END,
    observed_model_id = coalesce($7, observed_model_id), observed_effort_id = coalesce($8, observed_effort_id),
    mode_id = coalesce($9, mode_id), model_id = coalesce($10, model_id), effort_id = coalesce($11, effort_id)
WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND run_id = $4 AND start_mode = $5
    AND state IN ('idle', 'working')
    AND (active_turn = $6 OR ($7::text IS NOT NULL AND observed_model_id IS DISTINCT FROM $7)
        OR ($8::text IS NOT NULL AND observed_effort_id IS DISTINCT FROM $8) OR ($9::text IS NOT NULL AND mode_id IS DISTINCT FROM $9)
        OR ($10::text IS NOT NULL AND model_id IS DISTINCT FROM $10) OR ($11::text IS NOT NULL AND effort_id IS DISTINCT FROM $11))`,
		agent, machineID, start, run, modeInteractive, turn, report.ObservedModelId, report.ObservedEffortId, report.ObservedModeId,
		model, effort)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agent)
}

// offeredObservation returns the observed model and effort of a progress report that become the
// agent's chosen values: those with which the agent's choice stays one that its harness offers.
// An observed pair is taken whole when it is offered. Otherwise each observed value is taken alone
// when it is offered beside the chosen other one.
func offeredObservation(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.ThreadOutput) (model, effort *string, err error) {
	var governed bool
	if err := tx.QueryRow(ctx, "SELECT model_selection IS NOT NULL FROM agents WHERE id=$1", report.AgentId).Scan(&governed); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	if governed {
		return nil, nil, nil
	}
	if report.ObservedModelId == nil && report.ObservedEffortId == nil {
		return nil, nil, nil
	}
	var harness, signIn string
	var chosenModel, chosenEffort *string
	err = tx.QueryRow(ctx, `
SELECT harness, coalesce(sign_in_id, ''), model_id, effort_id FROM agents
WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND run_id = $4 AND start_mode = $5
    AND state IN ('idle', 'working') FOR UPDATE`,
		report.GetAgentId(), machineID, report.GetStartId(), report.GetRunId(), modeInteractive).Scan(
		&harness, &signIn, &chosenModel, &chosenEffort)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	description, err := readStartHarnessDescription(ctx, tx, machineID, harness, signIn)
	if err != nil {
		return nil, nil, err
	}
	offered := func(model, effort *string) bool {
		return supportsLeadSelection(harness, description, deref(model), deref(effort))
	}
	switch {
	case offered(cmp.Or(report.ObservedModelId, chosenModel), cmp.Or(report.ObservedEffortId, chosenEffort)):
		return report.ObservedModelId, report.ObservedEffortId, nil
	case report.ObservedEffortId != nil && offered(chosenModel, report.ObservedEffortId):
		return nil, report.ObservedEffortId, nil
	case report.ObservedModelId != nil && offered(report.ObservedModelId, chosenEffort):
		return report.ObservedModelId, nil, nil
	}
	return nil, nil, nil
}
