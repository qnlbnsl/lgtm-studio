package board

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The limits of the end result, as the contract states them.
const (
	maxStatementsPerWrite = 128
	maxStatementBytes     = 2048
	maxNextStepsBytes     = 4096
	maxEarlierWordings    = 16
	maxSprintStatements   = 128
)

// statementRow is a statement of an end result as the Board's rules read it.
type statementRow struct {
	Number    int
	Text      string
	Exclusion bool
	Removed   bool
	Revision  int
	Proposed  bool
	Pending   bool
	Dropped   bool
	// Scope is what a statement of a direct import declares, in its stored form.
	Scope string
}

// readStatements returns the statements of a project's end result, by their numbers.
func readStatements(ctx context.Context, q querier, projectID string) (map[int]statementRow, error) {
	rows, err := q.Query(ctx, `
SELECT number, text, exclusion, removed, revision, proposed, pending, dropped_by_owner, scope FROM end_result_statements WHERE project_id = $1`, projectID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[statementRow])
	if err != nil {
		return nil, err
	}
	statements := make(map[int]statementRow, len(list))
	for _, s := range list {
		statements[s.Number] = s
	}
	return statements, nil
}

// WriteEndResult is the project lead's tool write_end_result. While the end result is a draft,
// the lead adds statements, changes or removes them by their numbers, and sets the next steps. A
// new statement gets the next number, which no other statement of the project ever had. A
// statement keeps its number when its text changes, and its earlier text stays with the revision
// that it belonged to. Each draft write makes a new revision. A write of the screen decision
// belongs to the current agreement and leaves its revision intact.
func (b *Board) WriteEndResult(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.WriteEndResultRequest) (*linkv1.WriteEndResultResult, error) {
	caller, p, err := b.callerLead(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	if caller.ID != p.LeadID {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD, "Only the project lead writes the end result.")
	}
	if err := checkEndResultWrite(req); err != nil {
		return nil, err
	}
	stage, found, err := b.stageOrLateEntry(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The project's workflow has no phases of the project.")
	}
	if req.ImportScopeReady {
		if !p.Import || stage.PhaseID != "define" || stage.Agreed || req.ScreensChange != nil {
			return nil, invalid("Only a direct import lead can confirm scope during Define.")
		}
		scope, err := lockImportScope(ctx, tx, p.ID)
		if err != nil {
			return nil, err
		}
		if scope.Direct && scope.ExtrasPending {
			return nil, invalid("The owner must finish Extras before the lead can confirm the final scope.")
		}
		if scope.EnvironmentPending && !scope.Waiting {
			return nil, invalid("The selected previews need an environment decision during Define, even when packages are already installed.")
		}
		if !scope.Direct || scope.Waiting {
			return nil, invalid("Finish discovery and resolve every scope question before confirming the direct import. Replace cancelled questions.")
		}
		if asked, err := importscope.Asked(ctx, tx, p.ID); err != nil {
			return nil, err
		} else if asked {
			return nil, invalid("The owner has not answered your open question. Confirm the final scope after the answer.")
		}
	}
	if req.ScreensChange != nil {
		return b.recordScreensChange(ctx, tx, p, stage, req.GetScreensChange())
	}
	if stage.Agreed && !additionsOnly(req) {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_END_RESULT_AGREED,
			"The owner agreed the end result. Submit only new proposals or ask the owner to reopen it.")
	}
	statements, err := readStatements(ctx, tx, p.ID)
	if err != nil {
		return nil, err
	}
	// Every number is checked before the first change, because a refused call commits.
	named := append([]uint32{}, req.GetRemoveNumbers()...)
	var choice importscope.Choice
	if p.Import {
		if choice, err = importscope.ReadChoice(ctx, tx, p.ID); err != nil {
			return nil, err
		}
	}
	for i, spec := range req.GetStatements() {
		name := "statements[" + strconv.Itoa(i+1) + "]"
		if spec.Number != nil {
			name = "Statement " + strconv.Itoa(int(spec.GetNumber()))
		}
		if refusal := choice.Declaration(name, declared(0, spec)); refusal != "" {
			return nil, invalid(refusal)
		}
	}
	for _, spec := range req.GetStatements() {
		if p.Import {
			if err := checkImportAmendment(spec.Text, spec.Proposed, stage.Agreed, statements); err != nil {
				return nil, err
			}
		}
		if p.Import && !spec.Exclusion && importscope.Cleanup(spec.Text) {
			return nil, invalid("Repository cleanup and file deletion are outside import. Record assets and leave unrelated files untouched.")
		}
		if p.Import && !spec.Exclusion && importscope.TestExecution(spec.Text) {
			return nil, invalid(importscope.HealthCorrection)
		}
		if p.Import && !spec.Exclusion && importscope.Setup(spec.Text) {
			return nil, invalid(importscope.Correction)
		}
		if spec.Number != nil {
			named = append(named, spec.GetNumber())
		}
	}
	for _, number := range named {
		if old, ok := statements[int(number)]; !ok || old.Removed {
			return nil, invalid("Statement " + strconv.Itoa(int(number)) + " is not a statement of the end result.")
		}
	}
	if p.Import && !stage.Agreed {
		for _, n := range req.RemoveNumbers {
			if len(registrationTargets(statements[int(n)].Text)) > 0 {
				return nil, invalid("Keep the recorded asset requirement. If the owner opted out, mark it as an explicit exclusion in the draft.")
			}
		}
		req = proto.Clone(req).(*linkv1.WriteEndResultRequest)
		for _, spec := range req.Statements {
			if spec.Number != nil && !spec.Exclusion {
				spec.Text = preserveRegistration(statements[int(spec.GetNumber())].Text, spec.Text)
				if len(spec.Text) > maxStatementBytes {
					return nil, invalid("Shorten the statement so its design or screen check fits within 2,048 bytes.")
				}
			}
		}
	}
	if p.Import {
		draft := make(map[int]statementRow, len(statements))
		for n, item := range statements {
			draft[n] = item
		}
		for _, n := range req.RemoveNumbers {
			delete(draft, int(n))
		}
		for i, spec := range req.Statements {
			n := int(spec.GetNumber())
			if n == 0 {
				n = -1 - i
			}
			if target := amendmentTarget(spec.Text); target > 0 {
				n = target
			}
			draft[n] = statementRow{Text: spec.Text, Exclusion: spec.Exclusion}
		}
		budget, err := projectInventoryBudget(ctx, tx, p.ID, draft)
		if err != nil {
			return nil, err
		}
		if err := checkImportCapacity(draft, budget); err != nil {
			return nil, err
		}
	}
	if err := checkScopeEdits(ctx, tx, p.ID, statements, req); err != nil {
		return nil, err
	}
	if req.ImportScopeReady {
		requirements, err := requirementsAfter(statements, req)
		if err != nil {
			return nil, err
		}
		if refusal := choice.Incomplete(requirements); refusal != "" {
			return nil, invalid(refusal)
		}
	}
	var revision int
	if err := tx.QueryRow(ctx, `
UPDATE project_stages SET end_result_revision = end_result_revision + 1, next_steps = coalesce($2, next_steps)
WHERE project_id = $1 RETURNING end_result_revision`, p.ID, req.NextSteps).Scan(&revision); err != nil {
		return nil, err
	}

	next := 1
	for number := range statements {
		next = max(next, number+1)
	}
	for _, number := range req.GetRemoveNumbers() {
		if _, err := tx.Exec(ctx, "UPDATE end_result_statements SET removed = true, pending = false WHERE project_id = $1 AND number = $2",
			p.ID, int(number)); err != nil {
			return nil, err
		}
	}
	for _, spec := range req.GetStatements() {
		scope, err := importscope.EncodeScope(spec.Scope)
		if err != nil {
			return nil, err
		}
		if spec.Number != nil {
			if err := changeStatement(ctx, tx, p.ID, statements[int(spec.GetNumber())], spec.GetText(), spec.GetExclusion(), revision); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `
UPDATE end_result_statements SET proposed = $3, pending = $3, failure_prevented = $4, owner_work = $5, can_defer = $6, scope = $7
WHERE project_id = $1 AND number = $2`, p.ID, int(spec.GetNumber()), spec.Proposed, spec.FailurePrevented, spec.OwnerWork, spec.CanDefer, scope); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO end_result_statements (project_id, number, text, exclusion, revision, proposed, pending, failure_prevented, owner_work, can_defer, scope)
VALUES ($1, $2, $3, $4, $5, $6, $6, $7, $8, $9, $10)`,
			p.ID, next, spec.GetText(), spec.GetExclusion(), revision, spec.Proposed, spec.FailurePrevented, spec.OwnerWork, spec.CanDefer, scope); err != nil {
			return nil, err
		}
		next++
	}
	if err := recordScope(ctx, tx, p.ID); err != nil {
		return nil, err
	}
	if p.Import && stage.PhaseID == "define" {
		// Each final draft confirms its own scope. Further edits reopen the decision.
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_scope_ready=$2 WHERE id=$1", p.ID, req.ImportScopeReady); err != nil {
			return nil, err
		}
		if err := importscope.Finalize(ctx, tx, p.ID); err != nil {
			return nil, err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: p.ID, Change: store.Saved}); err != nil {
			return nil, err
		}
	}
	result, err := endResultWriteResult(ctx, tx, p.ID, revision)
	if err != nil || !req.ImportScopeReady {
		return result, err
	}
	result.OwnerDecides, err = b.approveByExtras(ctx, tx, p, revision)
	result.ApprovedByExtras = err == nil && len(result.OwnerDecides) == 0
	return result, err
}

// approveByExtras starts an import whose declared scope lies inside the saved Extras, in the write that
// confirms it. Saving Extras is the owner's approval, so this is the agreement of that approval.
// It returns what the owner still decides, and then nothing starts.
func (b *Board) approveByExtras(ctx context.Context, tx *store.Tx, p project, revision int) ([]string, error) {
	reasons, err := approvalReasons(ctx, tx, p.ID)
	if err != nil || len(reasons) > 0 {
		return reasons, err
	}
	err = tx.Savepoint(ctx, func(inner *store.Tx) error {
		return b.agree(ctx, inner, &webv1.AgreeEndResultRequest{ProjectId: p.ID, Revision: uint32(revision)}, true)
	})
	// An import that cannot start stays with the owner, who gets the same answer from the approval.
	if refused := (ownerError{}); errors.As(err, &refused) {
		return []string{refused.sentence}, nil
	}
	return nil, err
}

// approvalReasons returns what the saved Extras do not approve in the draft of an import.
func approvalReasons(ctx context.Context, q querier, projectID string) ([]string, error) {
	statements, err := readStatements(ctx, q, projectID)
	if err != nil {
		return nil, err
	}
	requirements, err := activeRequirements(statements)
	if err != nil {
		return nil, err
	}
	choice, err := importscope.ReadChoice(ctx, q, projectID)
	return choice.Outside(requirements), err
}

// activeRequirements are the declarations of the statements that still hold, by their numbers.
func activeRequirements(statements map[int]statementRow) ([]importscope.Requirement, error) {
	requirements := make([]importscope.Requirement, 0, len(statements))
	for _, number := range slices.Sorted(maps.Keys(statements)) {
		s := statements[number]
		if s.Removed || s.Dropped {
			continue
		}
		scope, err := importscope.DecodeScope(s.Scope)
		if err != nil {
			return nil, err
		}
		requirements = append(requirements, importscope.Requirement{Number: number, Scope: scope, Exclusion: s.Exclusion, Pending: s.Pending})
	}
	return requirements, nil
}

func declared(number int, spec *linkv1.StatementSpec) importscope.Requirement {
	return importscope.Requirement{Number: number, Scope: spec.Scope, Exclusion: spec.Exclusion, Pending: spec.Proposed}
}

// requirementsAfter are the declarations that a write leaves. A new statement gets the next free number.
func requirementsAfter(statements map[int]statementRow, req *linkv1.WriteEndResultRequest) ([]importscope.Requirement, error) {
	kept := maps.Clone(statements)
	next := 1
	for number := range statements {
		next = max(next, number+1)
	}
	for _, number := range req.RemoveNumbers {
		delete(kept, int(number))
	}
	var changed []importscope.Requirement
	for _, spec := range req.Statements {
		number := int(spec.GetNumber())
		if spec.Number == nil {
			number, next = next, next+1
		}
		delete(kept, number)
		changed = append(changed, declared(number, spec))
	}
	requirements, err := activeRequirements(kept)
	requirements = append(requirements, changed...)
	slices.SortFunc(requirements, func(a, b importscope.Requirement) int { return a.Number - b.Number })
	return requirements, err
}

func endResultWriteResult(ctx context.Context, tx *store.Tx, projectID string, revision int) (*linkv1.WriteEndResultResult, error) {
	rows, err := tx.Query(ctx, `
SELECT number FROM end_result_statements WHERE project_id = $1 AND NOT removed ORDER BY number`, projectID)
	if err != nil {
		return nil, err
	}
	numbers, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil {
		return nil, err
	}
	result := &linkv1.WriteEndResultResult{Revision: uint32(revision), Numbers: make([]uint32, len(numbers))}
	for i, number := range numbers {
		result.Numbers[i] = uint32(number)
	}
	deliverables, err := ImportDeliverables(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	for _, number := range result.Numbers {
		if d := deliverables[number]; d != nil {
			result.Deliverables = append(result.Deliverables, d)
		}
	}
	return result, nil
}

func (b *Board) recordScreensChange(ctx context.Context, tx *store.Tx, p project, stage stageRow, changes bool) (*linkv1.WriteEndResultResult, error) {
	if !stage.Agreed {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
			"Record the answer to Screens change? after the owner agrees the end result.")
	}
	if stage.ScreensChange != nil && *stage.ScreensChange != changes {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
			"Ask the owner to reopen the end result before changing the screen decision.")
	}
	var revision int
	if stage.ScreensChange != nil {
		if err := tx.QueryRow(ctx, "SELECT end_result_revision FROM project_stages WHERE project_id = $1", p.ID).Scan(&revision); err != nil {
			return nil, err
		}
		return endResultWriteResult(ctx, tx, p.ID, revision)
	}

	note := "No screen changes."
	var after *int64
	if changes {
		note = "Screens change: mockups follow."
		// Recording mockups takes the same project row lock.
		if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id = $1 FOR UPDATE", p.ID); err != nil {
			return nil, err
		}
		var latest int64
		if err := tx.QueryRow(ctx, `
SELECT coalesce(max(revision), 0) FROM mockup_revisions WHERE scope = 'project:' || $1`, p.ID).Scan(&latest); err != nil {
			return nil, err
		}
		after = &latest
	}
	if err := tx.QueryRow(ctx, `
UPDATE project_stages SET screens_change = $2, screen_change_after_mockup_revision = $3
WHERE project_id = $1 RETURNING end_result_revision`, p.ID, changes, after).Scan(&revision); err != nil {
		return nil, err
	}
	if err := b.tellProjectLead(ctx, tx, p, note); err != nil {
		return nil, err
	}
	return endResultWriteResult(ctx, tx, p.ID, revision)
}

// checkEndResultWrite returns a refusal when a write of the end result breaks a rule of its
// fields. A number is named at most once in a write.
func checkEndResultWrite(req *linkv1.WriteEndResultRequest) error {
	if req.ScreensChange != nil && (len(req.GetStatements()) > 0 || len(req.GetRemoveNumbers()) > 0 || req.NextSteps != nil) {
		return invalid("Send screens_change on its own.")
	}
	if len(req.GetStatements()) > maxStatementsPerWrite {
		return invalid("A write of the end result holds at most 128 statements.")
	}
	if req.NextSteps != nil && !validText(req.GetNextSteps(), maxNextStepsBytes) {
		return invalid("The next steps must be text of at most 4,096 bytes.")
	}
	named := map[uint32]bool{}
	for _, spec := range req.GetStatements() {
		if !validText(spec.GetText(), maxStatementBytes) || blank(spec.GetText()) {
			return invalid("A statement must be nonblank text of at most 2,048 bytes.")
		}
		if err := checkRationale(spec); err != nil {
			return err
		}
		if spec.Number == nil {
			continue
		}
		if named[spec.GetNumber()] {
			return invalid("A write names statement " + strconv.Itoa(int(spec.GetNumber())) + " twice.")
		}
		named[spec.GetNumber()] = true
	}
	for _, number := range req.GetRemoveNumbers() {
		if named[number] {
			return invalid("A write names statement " + strconv.Itoa(int(number)) + " twice.")
		}
		named[number] = true
	}
	return nil
}

// changeStatement gives a statement a new text and its exclusion mark in a revision. A changed
// text keeps the newest 16 earlier wordings. Imports also retain the original
// wording as the permanent source of a later addition's title. Sprint C's decision about a stuck statement changes a statement this way too.
func changeStatement(ctx context.Context, tx *store.Tx, projectID string, old statementRow, text string, exclusion bool, revision int) error {
	if text == old.Text {
		_, err := tx.Exec(ctx, "UPDATE end_result_statements SET exclusion = $3 WHERE project_id = $1 AND number = $2",
			projectID, old.Number, exclusion)
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO end_result_wordings (project_id, number, revision, text) VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id, number, revision) DO NOTHING`, projectID, old.Number, old.Revision, old.Text); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
DELETE FROM end_result_wordings WHERE project_id = $1 AND number = $2
 AND (NOT EXISTS (SELECT 1 FROM projects WHERE id=$1 AND import_request_id IS NOT NULL)
      OR revision <> (SELECT min(revision) FROM end_result_wordings WHERE project_id=$1 AND number=$2))
 AND revision NOT IN (
    SELECT revision FROM end_result_wordings WHERE project_id = $1 AND number = $2 ORDER BY revision DESC LIMIT $3)`,
		projectID, old.Number, maxEarlierWordings); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
UPDATE end_result_statements SET text = $3, exclusion = $4, revision = $5 WHERE project_id = $1 AND number = $2`,
		projectID, old.Number, text, exclusion, revision)
	return err
}

// Statement returns the text of a statement of a project's end result, and whether it is removed.
// It returns found false when the project has no statement of that number. The Reviews part reads
// it for a finding that names E and a number, and for the text of a stuck statement.
func Statement(ctx context.Context, q querier, projectID string, number int) (text string, removed, found bool, err error) {
	err = q.QueryRow(ctx, "SELECT text, removed FROM end_result_statements WHERE project_id = $1 AND number = $2",
		projectID, number).Scan(&text, &removed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, false, nil
	}
	return text, removed, err == nil, err
}

// DecideStatement applies the owner's decision about a stuck statement of the end result. A change
// gives the statement a new text and keeps its earlier wording; a drop makes it an exclusion. The
// decision makes a new revision of the end result. An agreed end result stays agreed, at the new
// revision, because the owner made the change. The lead hears of the decision from the Reviews
// part, so this function tells no one. A refusal is an owner's error with its code.
func (b *Board) DecideStatement(ctx context.Context, tx *store.Tx, projectID string, number int, drop bool, text string) error {
	statements, err := readStatements(ctx, tx, projectID)
	if err != nil {
		return err
	}
	old, ok := statements[number]
	switch {
	case !ok:
		return ownerError{code: codeNotFound, sentence: "The end result has no statement " + strconv.Itoa(number) + "."}
	case old.Removed:
		return ownerError{code: codeFailedPrecondition, sentence: "Statement " + strconv.Itoa(number) + " was removed from the end result."}
	}
	if drop {
		text = old.Text
	}
	var revision int
	if err := tx.QueryRow(ctx, `
UPDATE project_stages SET end_result_revision = end_result_revision + 1,
    agreed_revision = CASE WHEN end_result_agreed THEN end_result_revision + 1 ELSE agreed_revision END, agreed_by_extras = false,
    screens_change = NULL, screen_change_after_mockup_revision = NULL
WHERE project_id = $1 RETURNING end_result_revision`, projectID).Scan(&revision); err != nil {
		return err
	}
	if drop {
		if _, err := tx.Exec(ctx, "UPDATE end_result_statements SET dropped_by_owner = true, exclusion = true, pending = false WHERE project_id = $1 AND number = $2", projectID, number); err != nil {
			return err
		}
	}
	if err := changeStatement(ctx, tx, projectID, old, text, drop || old.Exclusion, revision); err != nil {
		return err
	}
	return recordScope(ctx, tx, projectID)
}

// AgreeEndResult is the owner's agreement of a project's end result. The owner agrees the newest
// revision only. The agreement meets the gate end_result_agreed, and when the project's phase has
// a move with that gate, the project makes it: in the shipped build loop, from 1 Define to 2 Design
// and teams. The lead hears of the agreement. WorkService calls it in its keyed write, and a
// refusal is an owner's error with its code.
func (b *Board) AgreeEndResult(ctx context.Context, tx *store.Tx, projectID string, revision uint32) error {
	return b.agreeEndResult(ctx, tx, &webv1.AgreeEndResultRequest{ProjectId: projectID, Revision: revision})
}

// Serialize confirmation and approval with importForm, which locks these same rows.
// Read the choices after acquiring the lock so a concurrent question cannot slip through.
func lockImportScope(ctx context.Context, tx *store.Tx, id string) (importscope.Readiness, error) {
	var phase string
	if err := tx.QueryRow(ctx, `SELECT ps.phase_id FROM projects p JOIN project_stages ps ON ps.project_id=p.id WHERE p.id=$1 FOR UPDATE`, id).Scan(&phase); err != nil {
		return importscope.Readiness{}, err
	}
	if phase != "define" {
		return importscope.Readiness{}, ownerError{code: codeFailedPrecondition, sentence: "The import has already left Define."}
	}
	return importscope.Scope(ctx, tx, id)
}

func (b *Board) agreeEndResult(ctx context.Context, tx *store.Tx, req *webv1.AgreeEndResultRequest) error {
	return b.agree(ctx, tx, req, false)
}

// agree is the agreement of both ways: the owner's own decision, and the approval that the saved Extras gave.
func (b *Board) agree(ctx context.Context, tx *store.Tx, req *webv1.AgreeEndResultRequest, byExtras bool) error {
	p, stage, err := b.ownerStage(ctx, tx, req.ProjectId)
	if err != nil {
		return err
	}
	if p.Import && stage.PhaseID == "define" {
		scope, err := lockImportScope(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if scope.Direct && scope.ExtrasPending {
			return ownerError{code: codeFailedPrecondition, sentence: "The import is waiting for the Extras decision."}
		}
		if !scope.Ready() {
			return ownerError{code: codeFailedPrecondition, sentence: "Discovery and scope decisions are still pending."}
		}
	}
	var current int
	if err := tx.QueryRow(ctx, "SELECT end_result_revision FROM project_stages WHERE project_id = $1", p.ID).Scan(&current); err != nil {
		return err
	}
	if int64(req.Revision) != int64(current) {
		return ownerError{code: codeFailedPrecondition,
			sentence: "The end result changed: its newest revision is " + strconv.Itoa(current) + "."}
	}
	if err := decideAdditions(ctx, tx, req, stage.Agreed); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE project_stages SET end_result_agreed = true, agreed_revision = $2, agreed_at = transaction_timestamp(), agreed_by_extras = $4,
    screens_change = CASE WHEN $3 THEN NULL ELSE screens_change END,
    screen_change_after_mockup_revision = CASE WHEN $3 THEN NULL ELSE screen_change_after_mockup_revision END
WHERE project_id = $1`, p.ID, current, len(req.AcceptNumbers) > 0, byExtras); err != nil {
		return err
	}
	if err := recordScope(ctx, tx, p.ID); err != nil {
		return err
	}
	agreed := "The owner agreed revision " + strconv.Itoa(current) + " of the end result" + decisionWords(req)
	if byExtras {
		agreed = "The Extras that the owner saved approve revision " + strconv.Itoa(current) + " of the end result"
	}
	if p.Import {
		assignments, err := b.prepareImportAssignments(ctx, tx, p, stage)
		if err != nil {
			return err
		}
		agreed += ". " + assignments
		if stage.PhaseID == "import" {
			return b.tellProjectLead(ctx, tx, p, agreed)
		}
	}
	if stage.Agreed {
		if len(req.AcceptNumbers) > 0 {
			agreed += ". Record the screen decision again before planning"
		}
		return b.tellProjectLead(ctx, tx, p, agreed+".")
	}
	w, err := workflow.Kept(ctx, tx, stage.Workflow)
	if err != nil {
		return err
	}
	for _, move := range w.GetMoves() {
		if move.GetFromPhaseId() != stage.PhaseID || move.GetGate() != workflow.GateEndResultAgreed {
			continue
		}
		to := workflow.Phase(w, move.GetToPhaseId())
		heading := agreed + ", and the project entered " + to.GetName() + "."
		return b.moveProject(ctx, tx, p, stage, w, to, output{byOwner: true}, heading)
	}
	return b.tellProjectLead(ctx, tx, p, agreed+".")
}

// reopenEndResult makes an agreed end result a draft again, so that the lead can change it. The
// project stays in its phase. No revision of an import can be approved after the phase Import.
func (b *Board) reopenEndResult(ctx context.Context, tx *store.Tx, projectID string) error {
	p, stage, err := b.ownerStage(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if !stage.Agreed {
		return ownerError{code: codeFailedPrecondition, sentence: "The end result is a draft already."}
	}
	if p.Import && stage.PhaseID != "define" && stage.PhaseID != "import" {
		return importProblem("The import has already left the phase Import, so its requirements cannot be reopened.")
	}
	if _, err := tx.Exec(ctx, `
UPDATE project_stages SET end_result_agreed = false, agreed_revision = NULL, agreed_at = NULL, agreed_by_extras = false,
    screens_change = NULL, screen_change_after_mockup_revision = NULL WHERE project_id = $1`,
		p.ID); err != nil {
		return err
	}
	if err := recordScope(ctx, tx, p.ID); err != nil {
		return err
	}
	if p.Import {
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: p.ID, Change: store.Saved}); err != nil {
			return err
		}
	}
	return b.tellProjectLead(ctx, tx, p, "The owner reopened the end result, which is a draft again.")
}

// ownerStage reads a project's stage for an owner's action, under the lock of its machine.
func (b *Board) ownerStage(ctx context.Context, tx *store.Tx, projectID string) (project, stageRow, error) {
	notFound := ownerError{code: codeNotFound, sentence: "The project was not found."}
	if !validID(projectID) {
		return project{}, stageRow{}, notFound
	}
	p, found, err := b.lockProject(ctx, tx, projectID, false)
	if err != nil {
		return p, stageRow{}, err
	}
	if !found {
		return p, stageRow{}, notFound
	}
	if err := checkImportActive(ctx, tx, p); err != nil {
		return p, stageRow{}, err
	}
	stage, found, err := b.stageOrLateEntry(ctx, tx, p)
	if err == nil && !found {
		err = ownerError{code: codeFailedPrecondition, sentence: "The project's workflow has no phases of the project."}
	}
	return p, stage, err
}

// checkPlanning checks the project's first phase and the effective workflow's mockup gate.
func (b *Board) checkPlanning(ctx context.Context, tx *store.Tx, p project, mockupGate bool) error {
	stage, found, err := b.stageOrLateEntry(ctx, tx, p)
	if err != nil {
		return err
	}
	if found {
		w, err := workflow.Kept(ctx, tx, stage.Workflow)
		if err != nil {
			return err
		}
		first := workflow.FirstPhase(w, webv1.PhaseScope_PHASE_SCOPE_PROJECT)
		if first != nil && first.GetId() == stage.PhaseID {
			return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_PROJECT_IN_DEFINE,
				"The project is in "+first.GetName()+", and the lead plans sprints after the owner agreed the end result.")
		}
	}
	if !mockupGate {
		return nil
	}
	switch {
	case !stage.Agreed:
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
			"Sprint planning waits for the owner's agreement of the end result.")
	case stage.ScreensChange == nil:
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
			"Record the answer to Screens change? before planning a sprint.")
	case !*stage.ScreensChange:
		return nil
	}
	// Keep the latest mockup revision stable until the planning write commits.
	if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id = $1 FOR UPDATE", p.ID); err != nil {
		return err
	}
	var approved bool
	if err := tx.QueryRow(ctx, `
SELECT coalesce((
    SELECT revision > $2 AND approved_at IS NOT NULL FROM mockup_revisions
    WHERE scope = 'project:' || $1 ORDER BY revision DESC LIMIT 1
), false)`, p.ID, stage.ScreenChangeAfterMockupRevision).Scan(&approved); err != nil {
		return err
	}
	if !approved {
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
			"Sprint planning waits for the owner's approval of the mockups.")
	}
	return nil
}

// checkSprintStatements returns a refusal unless every number names a statement of the project's
// end result that was not removed, at most 128 numbers and each once.
func checkSprintStatements(ctx context.Context, q querier, projectID string, numbers []uint32) error {
	if len(numbers) == 0 {
		return nil
	}
	if len(numbers) > maxSprintStatements {
		return invalid("A sprint delivers at most 128 statements.")
	}
	statements, err := readStatements(ctx, q, projectID)
	if err != nil {
		return err
	}
	seen := make(map[uint32]bool, len(numbers))
	for _, number := range numbers {
		if seen[number] {
			return invalid("A sprint names statement " + strconv.Itoa(int(number)) + " twice.")
		}
		seen[number] = true
		s, ok := statements[int(number)]
		if s.Pending || s.Dropped {
			return invalid("A sprint cannot deliver a pending proposal or an owner's exclusion.")
		}
		if !ok || s.Removed {
			return invalid("Statement " + strconv.Itoa(int(number)) + " is not a statement of the end result.")
		}
	}
	return nil
}

// statementNumbers stores a list of statement numbers.
func statementNumbers(numbers []uint32) []int32 {
	stored := make([]int32, len(numbers))
	for i, number := range numbers {
		stored[i] = int32(number)
	}
	return stored
}

// loadEndResult reads a project's end result with its statements and their earlier wordings,
// newest first.
func loadEndResult(ctx context.Context, q querier, projectID string) (*webv1.EndResult, error) {
	result := &webv1.EndResult{}
	var revision int32
	var agreedRevision *int32
	var agreedAt *time.Time
	err := q.QueryRow(ctx, `
SELECT coalesce((SELECT goal FROM projects WHERE id = s.project_id), ''), s.end_result_revision, s.end_result_agreed,
    s.agreed_revision, s.agreed_at, s.next_steps, s.agreed_by_extras
FROM project_stages s WHERE s.project_id = $1`, projectID).
		Scan(&result.Goal, &revision, &result.Agreed, &agreedRevision, &agreedAt, &result.NextSteps, &result.AgreedByExtras)
	if err != nil {
		return nil, err
	}
	result.Revision = uint32(revision)
	if agreedRevision != nil {
		result.AgreedRevision = new(uint32(*agreedRevision))
	}
	if agreedAt != nil {
		result.AgreedAt = timestamppb.New(*agreedAt)
	}
	if !result.Agreed {
		if result.ApprovalReasons, err = waitingApproval(ctx, q, projectID); err != nil {
			return nil, err
		}
	}
	rows, err := q.Query(ctx, `
SELECT number, text, exclusion, removed, proposed, failure_prevented, owner_work, can_defer, pending, dropped_by_owner, scope
FROM end_result_statements WHERE project_id = $1 ORDER BY number`, projectID)
	if err != nil {
		return nil, err
	}
	byNumber := map[int32]*webv1.Statement{}
	scopes := map[int32]string{}
	result.Statements, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.Statement, error) {
		var s webv1.Statement
		var number int32
		var declared string
		if err := row.Scan(&number, &s.Text, &s.Exclusion, &s.Removed, &s.Proposed, &s.FailurePrevented, &s.OwnerWork, &s.CanDefer, &s.Pending, &s.DroppedByOwner, &declared); err != nil {
			return nil, err
		}
		if declared != "" && !s.Exclusion {
			scopes[number] = declared
		}
		s.Number, byNumber[number] = uint32(number), &s
		return &s, nil
	})
	if err != nil || len(result.Statements) == 0 {
		return result, err
	}
	deliverables, err := ImportDeliverables(ctx, q, projectID)
	if err != nil {
		return nil, err
	}
	for _, s := range result.Statements {
		if d := deliverables[s.Number]; d != nil {
			s.DeliverableNumber, s.DeliverableTitle = d.Number, d.Title
		}
	}
	if len(scopes) > 0 {
		choice, err := importscope.ReadChoice(ctx, q, projectID)
		if err != nil {
			return nil, err
		}
		for number, raw := range scopes {
			scope, err := importscope.DecodeScope(raw)
			if err != nil {
				return nil, err
			}
			byNumber[number].OutsideExtras = choice.Beyond(importscope.Requirement{Scope: scope})
		}
	}
	rows, err = q.Query(ctx, `
SELECT number, revision, text, until FROM end_result_wordings WHERE project_id = $1 ORDER BY number, revision DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var number, revision int32
		var earlier webv1.EarlierWording
		var until time.Time
		if err := rows.Scan(&number, &revision, &earlier.Text, &until); err != nil {
			return nil, err
		}
		s := byNumber[number]
		if s == nil || len(s.Earlier) >= maxEarlierWordings {
			continue
		}
		earlier.Revision, earlier.Until = uint32(revision), timestamppb.New(until)
		s.Earlier = append(s.Earlier, &earlier)
	}
	return result, rows.Err()
}

// waitingApproval returns why the confirmed scope of an import waits for the owner's approval.
func waitingApproval(ctx context.Context, q querier, projectID string) ([]string, error) {
	p, found, err := readProject(ctx, q, projectID)
	if err != nil || !found || !p.Import {
		return nil, err
	}
	scope, err := importscope.Scope(ctx, q, projectID)
	if err != nil || !scope.Direct || !scope.Ready() {
		return nil, err
	}
	return approvalReasons(ctx, q, projectID)
}

// AgreeEndResult agrees the newest revision of a project's end result.
func (s *Service) AgreeEndResult(ctx context.Context, req *connect.Request[webv1.AgreeEndResultRequest]) (*connect.Response[webv1.AgreeEndResultResponse], error) {
	if !validID(req.Msg.GetProjectId()) {
		return nil, errInvalidID
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceAgreeEndResultProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return req.Msg.GetProjectId(), s.board.agreeEndResult(ctx, tx, req.Msg)
		})
	if err != nil {
		return nil, err
	}
	stage, err := readRecord(ctx, s, id, loadStage)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.AgreeEndResultResponse{Stage: stage}), nil
}

// ReopenEndResult makes an agreed end result a draft again.
func (s *Service) ReopenEndResult(ctx context.Context, req *connect.Request[webv1.ReopenEndResultRequest]) (*connect.Response[webv1.ReopenEndResultResponse], error) {
	if !validID(req.Msg.GetProjectId()) {
		return nil, errInvalidID
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceReopenEndResultProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return req.Msg.GetProjectId(), s.board.reopenEndResult(ctx, tx, req.Msg.GetProjectId())
		})
	if err != nil {
		return nil, err
	}
	stage, err := readRecord(ctx, s, id, loadStage)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.ReopenEndResultResponse{Stage: stage}), nil
}

// A sprint's displayed checks include the agreed statements. Invalidate the
// existing board views in the same transaction as the requirements view.
func recordScope(ctx context.Context, tx *store.Tx, projectID string) error {
	p, ok, err := readProject(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if ok {
		rows, err := tx.Query(ctx, "SELECT id FROM sprints WHERE project_id=$1", projectID)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := recordSprint(tx, p, id); err != nil {
				return err
			}
		}
	}
	return recordStage(tx, projectID)
}
