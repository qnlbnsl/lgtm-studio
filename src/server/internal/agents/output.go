package agents

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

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

// ApplyThreadOutput saves output for the bound start, run and turn under the caller's machine lock.
func (s *Service) ApplyThreadOutput(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.ThreadOutput) error {
	kind := validOutputKind(report)
	if kind == "" || !threadIDPattern.MatchString(report.GetItemId()) || report.GetTurn() == 0 || report.GetTurn() > math.MaxInt64 {
		return nil
	}
	toolPiece := report.GetToolOutput()
	agentID, startID, runID, turn := report.GetAgentId(), report.GetStartId(), report.GetRunId(), int64(report.GetTurn())
	var lastNumber int64
	var lastOutputAt *time.Time
	err := tx.QueryRow(ctx, `
SELECT a.last_item_number, a.last_output_at
FROM agents AS a
WHERE a.id = $1 AND a.machine_id = $2 AND a.start_id = $3 AND a.run_id = $4
    AND EXISTS (SELECT FROM thread_items WHERE agent_id = a.id AND user_turn = $5)
FOR UPDATE OF a`, agentID, machineID, startID, runID, turn).Scan(&lastNumber, &lastOutputAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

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
		err = tx.QueryRow(ctx, `
INSERT INTO thread_output_items (agent_id, item_id, start_id, run_id, turn, kind, item_number, began_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp())
RETURNING began_at`, agentID, report.GetItemId(), startID, runID, turn, kind, item.number).Scan(&item.beganAt)
		if err != nil {
			return err
		}
	case err != nil:
		return err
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
	return saveThreadOutput(ctx, tx, agentID, turn, lastNumber, lastOutputAt, kind, item)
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
	var savedAt time.Time
	err := tx.QueryRow(ctx, `
UPDATE agents
SET last_item_number = $2, thread_revision = thread_revision + 1, last_output_at = clock_timestamp()
WHERE id = $1
RETURNING thread_revision, last_output_at`, agentID, lastNumber).Scan(&revision, &savedAt)
	if err != nil {
		return err
	}

	_, err = tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind,
    text, tool_title, tool_status, tool_revision, note_kind, note_subject,
    tool_kind, tool_preview, tool_output_bytes, tool_output_cut)
VALUES ($1, $2, $3, coalesce($4, $5::timestamptz), $6, $7, $8, $9, $10, $11, $12, $13,
    $14, $15, $16, $17)
ON CONFLICT (agent_id, number) DO UPDATE SET
    revision = EXCLUDED.revision, text = EXCLUDED.text, tool_title = EXCLUDED.tool_title,
    tool_status = EXCLUDED.tool_status, tool_revision = EXCLUDED.tool_revision,
    tool_kind = EXCLUDED.tool_kind, tool_preview = EXCLUDED.tool_preview,
    tool_output_bytes = EXCLUDED.tool_output_bytes, tool_output_cut = EXCLUDED.tool_output_cut`,
		agentID, item.number, turn, item.beganAt, savedAt, revision, kind, item.text, item.toolTitle,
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
	if lastOutputAt == nil || !savedAt.Equal(*lastOutputAt) {
		return tx.RecordOnce(agentChange)
	}
	return nil
}
