package teams

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func discoveryRefusal(message string) error {
	return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: message}
}

// The assignment and worker start commit together. Architecture owns its own job.
func prepareDiscovery(ctx context.Context, tx *store.Tx, lead string, r *linkv1.StartWorkerRequest) (string, error) {
	if r.GetDiscoveryPart() == "" {
		if r.GetRole() == linkv1.WorkerRole_WORKER_ROLE_EXPLORER {
			return "", discoveryRefusal("An explorer needs a discovery_part during import Define.")
		}
		return "", nil
	}
	switch r.DiscoveryPart {
	case "products", "dependencies", "interface", "tests":
	default:
		return "", discoveryRefusal("Choose products, dependencies, interface or tests for import discovery.")
	}
	if r.GetRole() != linkv1.WorkerRole_WORKER_ROLE_EXPLORER || !r.GetInLeadCheckout() || !r.ReadOnlyBoundary ||
		webv1.PermissionLevel(r.GetPermissionLevel()) != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY ||
		r.SprintId != nil || r.TaskId != nil || r.Branch != nil {
		return "", discoveryRefusal("Start a read-only explorer in the import lead's checkout without a task, sprint or branch.")
	}
	var project, state string
	err := tx.QueryRow(ctx, `SELECT d.project_id,d.state FROM import_discovery d JOIN projects p ON p.id=d.project_id
 JOIN project_stages s ON s.project_id=p.id
 WHERE p.lead_agent_id=$1 AND d.part=$2 AND s.phase_id='define' AND NOT p.deleted AND NOT p.archived FOR UPDATE`, lead, r.DiscoveryPart).Scan(&project, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", discoveryRefusal("Use discovery_part only during Define on a new import project.")
	}
	if err != nil {
		return "", err
	}
	if state == "working" {
		return "", discoveryRefusal("This assignment is already running. Wait for its report.")
	}
	high := r.GetComplexity() == linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH
	if state == "reported" && !high {
		return "", discoveryRefusal("Reuse the existing report. Escalate only a specific unresolved question to high complexity.")
	}
	if state == "reported" {
		if choosing, err := importChoicesBegun(ctx, tx, project); err != nil {
			return "", err
		} else if choosing {
			return "", discoveryRefusal("The owner's import choices have begun. Reuse the report and record the open question as a gap.")
		}
	}
	if high && state == "pending" || !high && r.GetComplexity() != linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM {
		return "", discoveryRefusal("Start discovery at medium complexity. Reserve high complexity for an unresolved assignment.")
	}
	return project, nil
}

// importChoicesBegun reports whether the owner's choices have begun. They follow the reports, so a report
// stays as it is from the first choice on.
func importChoicesBegun(ctx context.Context, tx *store.Tx, project string) (begun bool, err error) {
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
   WHERE c.project_id=$1 AND c.kind='products' AND (r.open OR r.outcome=$2))
  OR EXISTS(SELECT 1 FROM import_discovery WHERE project_id=$1 AND part='products' AND single_product)`,
		project, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED)).Scan(&begun)
	return begun, err
}

// bindDiscovery gives the part to its new explorer. It returns the former one when that still runs,
// because the part no longer takes its report.
func bindDiscovery(ctx context.Context, tx *store.Tx, project, part, worker string) (former string, err error) {
	err = tx.QueryRow(ctx, `SELECT a.id FROM import_discovery d JOIN agents a ON a.id=d.worker_id
 WHERE d.project_id=$1 AND d.part=$2 AND a.state IN ('starting','working')`, project, part).Scan(&former)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	_, err = tx.Exec(ctx, `UPDATE import_discovery SET worker_id=$3,state='working',
 detail=CASE WHEN state='reported' THEN detail ELSE '' END WHERE project_id=$1 AND part=$2`, project, part, worker)
	if err != nil {
		return "", err
	}
	return former, tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// A worker can be stopped after reporting. Keep the report and ignore late
// events from an earlier worker after the assignment has been transferred.
// A stall leaves the part recoverable: its explorer can still report, and the
// lead or the owner can replace it.
func discoveryChanged(ctx context.Context, tx *store.Tx, change agents.WorkerChange, answer string) error {
	state, reason := "interrupted", ""
	switch change.Kind {
	case agents.WorkerTurnEnded:
		switch {
		case change.Outcome != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
			reason = "The explorer has no report: " + turnEndPhrase(change.Outcome) + "."
		case strings.TrimSpace(answer) == "":
			reason = "The explorer ended its turn without a report."
		default:
			state = "reported"
		}
	case agents.WorkerEnded:
		reason = "The explorer stopped before its report."
		if change.State == "failed" {
			reason = "The explorer errored before its report. " + FailureSentence(change.FailureReason)
		}
	case agents.WorkerStalled:
		reason = "The explorer gives no output."
	default:
		return nil
	}
	return settleDiscovery(ctx, tx, change.WorkerID, state, reason)
}

// settleDiscovery stores how the assignment of its current explorer ended.
func settleDiscovery(ctx context.Context, tx *store.Tx, worker, state, reason string) error {
	var project string
	err := tx.QueryRow(ctx, `UPDATE import_discovery SET state=$2,detail=CASE WHEN state='interrupted' OR $3<>'' THEN $3 ELSE detail END
 WHERE worker_id=$1 AND worker_id<>'' AND (state='working' OR (state='interrupted' AND $2='reported')) RETURNING project_id`, worker, state, reason).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// submitDiscoveryReport saves the report that an explorer hands in, and marks its part reported in the
// same write. The link has checked that the call comes from the current start of the explorer. The turn
// can have ended before the call arrives, so the state of the explorer does not matter.
func submitDiscoveryReport(ctx context.Context, tx *store.Tx, work *board.Board, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	worker, report := req.GetAgentId(), strings.TrimSpace(req.GetSubmitDiscoveryReport().GetReport())
	switch {
	case report == "":
		return nil, discoveryRefusal("The report is empty. Give the whole report in report.")
	case len(report) > lastAnswerLimit:
		return nil, discoveryRefusal(fmt.Sprintf("The report has %d bytes. A report has at most %d. Shorten it and submit it again.", len(report), lastAnswerLimit))
	case strings.ContainsRune(report, 0):
		return nil, discoveryRefusal("The report holds a zero byte. Remove it and submit the report again.")
	}
	saved := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_SubmitDiscoveryReport{SubmitDiscoveryReport: &linkv1.SubmitDiscoveryReportResult{}}}
	var project, state, lead, before, beforeCall string
	var turn, beforeTurn int64
	// The lock of the project orders a correction and the first choice of the owner.
	err := tx.QueryRow(ctx, `SELECT d.project_id,d.state,coalesce(a.started_by_agent_id,''),coalesce(a.active_turn,a.last_turn),
 coalesce(r.report,''),coalesce(r.turn,0),coalesce(r.call_id,'')
 FROM import_discovery d JOIN projects p ON p.id=d.project_id JOIN agents a ON a.id=d.worker_id
 LEFT JOIN import_discovery_reports r ON r.worker_id=d.worker_id
 WHERE d.worker_id=$1 AND d.worker_id<>'' AND d.state IN ('working','interrupted','reported') FOR UPDATE OF p`, worker).
		Scan(&project, &state, &lead, &turn, &before, &beforeTurn, &beforeCall)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, discoveryRefusal("A new explorer takes over this part of the discovery. Studio did not save the report.")
	}
	if err != nil {
		return nil, err
	}
	// The report belongs to the turn that made the call. The call can arrive in a later one.
	if req.GetTurn() != 0 {
		turn = int64(req.GetTurn())
	}
	// The later turn has the newer report. Within a turn, the identifiers order the calls by their time.
	older := turn == beforeTurn && req.GetCallId() < beforeCall
	if before != "" && turn != beforeTurn {
		if older, err = agents.TurnRanAfter(ctx, tx, worker, beforeTurn, turn); err != nil {
			return nil, err
		}
	}
	if older {
		if report == before {
			return saved, nil
		}
		return nil, discoveryRefusal("Studio has a newer report of this explorer. It did not save this one.")
	}
	key, notice, known := "discovery/"+worker, discoveryReady(worker), false
	if state == "reported" {
		if known = report == before; !known && before == "" {
			// Without a report from the tool, the lead was given the last answer, whichever turn wrote it.
			text, err := agents.LastTurnText(ctx, tx, worker)
			if err != nil {
				return nil, err
			}
			known = strings.Contains(text, report)
		}
		if !known {
			if choosing, err := importChoicesBegun(ctx, tx, project); err != nil {
				return nil, err
			} else if choosing {
				return nil, discoveryRefusal("The owner's import choices have begun. Studio keeps the earlier report of this part.")
			}
			key, notice = key+"/"+req.GetCallId(), "There is another report of "+worker+". Use read_worker for it again."
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO import_discovery_reports (worker_id,project_id,turn,call_id,report) VALUES ($1,$2,$3,$4,$5)
 ON CONFLICT (worker_id) DO UPDATE SET turn=excluded.turn,call_id=excluded.call_id,report=excluded.report`, worker, project, turn, req.GetCallId(), report); err != nil {
		return nil, err
	}
	if err := settleDiscovery(ctx, tx, worker, "reported", ""); err != nil {
		return nil, err
	}
	if known || work == nil || lead == "" {
		return saved, nil
	}
	return saved, work.WorkerEvent(ctx, tx, worker, lead, "", key, notice, linkv1.PostKind_POST_KIND_HANDOFF)
}

func discoveryReady(worker string) string {
	return "Discovery is ready. Use read_worker for " + worker + " to review the evidence and unresolved questions."
}

// discoveryAnswer is what the lead reads of an explorer: its last answer and the report that it handed
// in. The report is the last answer until a later turn answered. The last message of the turn that
// handed the report in only repeats it. The two stay apart, so that neither shortens the other.
func discoveryAnswer(ctx context.Context, tx *store.Tx, worker, answer string, cut bool) (last string, lastCut bool, report string, err error) {
	var turn, answered int64
	err = tx.QueryRow(ctx, `SELECT r.report,r.turn,coalesce(a.last_answer_turn,0) FROM import_discovery_reports r JOIN agents a ON a.id=r.worker_id
 WHERE r.worker_id=$1`, worker).Scan(&report, &turn, &answered)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return answer, cut, "", nil
	case err != nil:
		return "", false, "", err
	}
	later, err := agents.TurnRanAfter(ctx, tx, worker, answered, turn)
	switch {
	case err != nil:
		return "", false, "", err
	case !later || strings.TrimSpace(answer) == "":
		return report, false, "", nil
	case strings.Contains(answer, report):
		return answer, cut, "", nil
	}
	return answer, cut, report, nil
}

// discoveryWaits stores why the explorer of a part has not started: the server refused its start, or
// the start waits for a place. The part keeps the reason until an explorer runs.
func discoveryWaits(ctx context.Context, tx *store.Tx, lead string, start *linkv1.StartWorkerRequest, reason string) error {
	if start.GetDiscoveryPart() == "" || reason == "" {
		return nil
	}
	var project string
	err := tx.QueryRow(ctx, `UPDATE import_discovery SET detail=$3 WHERE part=$2 AND part<>'architecture' AND state NOT IN ('working','reported','reused')
 AND detail<>$3 AND project_id=(SELECT p.id FROM projects p JOIN project_stages s ON s.project_id=p.id
  WHERE p.lead_agent_id=$1 AND p.kind='import' AND s.phase_id='define' AND NOT p.deleted AND NOT p.archived) RETURNING project_id`,
		lead, start.DiscoveryPart, reason).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

const (
	leadLeftOut = "The import lead ended its turn before it started this explorer."
	leadStopped = "The import lead stopped before it started this explorer."
)

// discoveryNotStarted ends the wait for the explorers that the import lead left out. The lead ended
// its turn or stopped, and neither a running explorer nor a waiting start or message brings it back.
func discoveryNotStarted(ctx context.Context, tx *store.Tx, change agents.WorkerChange) error {
	lead, reason := change.WorkerID, leadLeftOut
	switch {
	case change.Kind == agents.WorkerEnded:
		reason = leadStopped
	case change.Kind != agents.WorkerTurnEnded:
		return nil
	case change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT, change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT:
		// The turn continues after the reset or the sign-in, and starts the explorers then.
		return nil
	}
	return blockUnstarted(ctx, tx, lead, reason)
}

// discoveryFinalized ends the last step of the discovery with the turn of the lead, which can end after a
// question about the products and without another draft.
func discoveryFinalized(ctx context.Context, tx *store.Tx, change agents.WorkerChange) error {
	if change.Kind != agents.WorkerTurnEnded || change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT ||
		change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT {
		return nil
	}
	var project string
	err := tx.QueryRow(ctx, `SELECT p.id FROM projects p JOIN project_stages s ON s.project_id=p.id
 WHERE p.lead_agent_id=$1 AND p.kind='import' AND NOT p.import_finalized AND s.phase_id='define' AND NOT p.deleted AND NOT p.archived`, change.WorkerID).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return importscope.Finalize(ctx, tx, project)
}

// unstartedParts finds the import whose lead rests while explorers of the discovery have not started, and
// nothing brings the lead back: no explorer works, and no start or message waits.
func unstartedParts(ctx context.Context, q workflow.Querier, lead, lock string) (string, error) {
	var project string
	err := q.QueryRow(ctx, `SELECT p.id FROM projects p JOIN project_stages s ON s.project_id=p.id
 WHERE p.lead_agent_id=$1 AND p.kind='import' AND s.phase_id='define' AND NOT p.deleted AND NOT p.archived
 AND EXISTS(SELECT 1 FROM import_discovery WHERE project_id=p.id AND part<>'architecture' AND state='pending')
 AND NOT EXISTS(SELECT 1 FROM import_discovery WHERE project_id=p.id AND part<>'architecture' AND state='working')
 AND NOT EXISTS(SELECT 1 FROM agents a WHERE a.id=$1 AND (a.state='working' OR `+agents.ContinuesAfterPause("a")+`))
 AND NOT EXISTS(SELECT 1 FROM agent_waiting_notices WHERE lead_id=$1)`+lock, lead).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	waiting, err := workflow.Waiting(ctx, q, "")
	if err != nil {
		return "", err
	}
	for _, w := range waiting {
		if w.LeadID == lead && !w.First() {
			return "", nil
		}
	}
	return project, nil
}

func blockUnstarted(ctx context.Context, tx *store.Tx, lead, reason string) error {
	project, err := unstartedParts(ctx, tx, lead, " FOR UPDATE")
	if err != nil || project == "" {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE import_discovery SET state='blocked',detail=CASE WHEN detail='' THEN $2 ELSE detail END
 WHERE project_id=$1 AND part<>'architecture' AND state='pending'`, project, reason); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// SettleDiscovery ends the waits of the discovery that no event of an agent ends, also after a restart of
// the server: an explorer that works no longer, and explorers that a resting lead never started. A lead
// whose last turn ended at a usage limit or without its sign-in goes on with that turn later. It writes
// only for an import that has such a part.
func SettleDiscovery(ctx context.Context, db *store.Store) error {
	abandoned := ` FROM import_discovery d JOIN projects p ON p.id=d.project_id JOIN project_stages s ON s.project_id=p.id
 WHERE d.part<>'architecture' AND d.state='working' AND p.kind='import' AND s.phase_id='define' AND NOT p.deleted AND NOT p.archived
 AND NOT EXISTS(SELECT 1 FROM agents a WHERE a.id=d.worker_id AND (a.state='working' OR ` + agents.ContinuesAfterPause("a") + `))`
	type rest struct{ Lead, State string }
	var workers []string
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, "SELECT d.worker_id"+abandoned)
		if err != nil {
			return err
		}
		workers, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil {
		return err
	}
	for _, worker := range workers {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			var still bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1"+abandoned+" AND d.worker_id=$1)", worker).Scan(&still); err != nil || !still {
				return err
			}
			return discoveryChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerEnded, WorkerID: worker}, "")
		}); err != nil {
			return err
		}
	}
	var resting []rest
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT a.id,a.state FROM projects p JOIN project_stages s ON s.project_id=p.id JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.kind='import' AND s.phase_id='define' AND NOT p.deleted AND NOT p.archived AND a.state IN ('idle','failed','stopped') AND a.sign_in_renewal IS NULL AND NOT `+agents.ContinuesAfterPause("a")+`
 AND EXISTS(SELECT 1 FROM import_discovery d WHERE d.project_id=p.id AND d.part<>'architecture' AND d.state='pending')
 AND NOT EXISTS(SELECT 1 FROM thread_items i WHERE i.agent_id=a.id AND i.turn=a.last_turn AND i.kind='note' AND i.note_kind IN ($1,$2))`,
			int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_NO_USAGE_LEFT), int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGNED_OUT))
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[rest])
		if err != nil {
			return err
		}
		for _, lead := range all {
			project, err := unstartedParts(ctx, tx, lead.Lead, "")
			if err != nil {
				return err
			}
			if project != "" {
				resting = append(resting, lead)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, lead := range resting {
		reason := leadLeftOut
		if lead.State != "idle" {
			reason = leadStopped
		}
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return blockUnstarted(ctx, tx, lead.Lead, reason) }); err != nil {
			return err
		}
	}
	return nil
}

// Serialize the lead's determination with importForm on the same project and stage.
// A later read-up without the flag cannot erase a settled decision.
func recordSingleProduct(ctx context.Context, tx *store.Tx, agent, machine string) error {
	var project string
	err := tx.QueryRow(ctx, `SELECT p.id FROM projects p JOIN project_stages ps ON ps.project_id=p.id
        WHERE p.lead_agent_id=$1 AND p.machine_id=$2 AND p.kind='import' AND p.import_start_commit IS NOT NULL
        AND p.import_request_id IS NOT NULL AND NOT p.deleted AND NOT p.archived AND ps.phase_id='define'
        FOR UPDATE`, agent, machine).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return discoveryRefusal("Only the direct import lead can record a single product during Define.")
	}
	if err != nil {
		return err
	}
	if d, err := importscope.ReadDiscovery(ctx, tx, project); err != nil {
		return err
	} else if !d.Settled {
		return discoveryRefusal("Record a single product after the architecture map and each explorer's report, or after the owner goes on without them. Save the read-up without single_product until then.")
	}
	tag, err := tx.Exec(ctx, `UPDATE import_discovery SET single_product=true WHERE project_id=$1 AND part='products'
        AND NOT EXISTS (SELECT 1 FROM import_choices c LEFT JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
            WHERE c.project_id=$1 AND c.kind='products' AND (r.id IS NULL OR r.open OR r.outcome=$2))`, project, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return discoveryRefusal("A single product requires the Products assignment without an open or answered Products question.")
	}
	// The single product replaces the cancelled choice for readiness and the project watch.
	// The closed request itself remains in Questions.
	if _, err := tx.Exec(ctx, "DELETE FROM import_choices WHERE project_id=$1 AND kind='products'", project); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}
