package board

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func verifiedMeasure(m *web.ImportMeasure) bool {
	return m.GetTotalKnown() && m.Total > 0 && m.Count == m.Total
}

// A selected cell needs positive evidence and every assignment for it must
// agree. A recorded screen, an unknown denominator or a deferral is not a pass.
func partImported(p *web.ImportProgressPart) bool {
	if p.AcceptanceStale {
		return false
	}
	switch p.Capability {
	case web.ImportPart_IMPORT_PART_INTERFACE:
		return isEmptyPart(p) || (p.ScreensVerified != nil || p.ComponentsVerified != nil) &&
			(p.ScreensVerified == nil || verifiedMeasure(p.ScreensVerified)) &&
			(p.ComponentsVerified == nil || verifiedMeasure(p.ComponentsVerified))
	case web.ImportPart_IMPORT_PART_TESTS:
		switch p.TestingStage {
		case web.ImportProgressPart_TESTING_STAGE_DOCUMENTED, web.ImportProgressPart_TESTING_STAGE_CONFIGURE:
			return true
		case web.ImportProgressPart_TESTING_STAGE_BASELINE:
			return verifiedMeasure(p.TestsRun) && (p.RunState == web.TestRunState_TEST_RUN_STATE_PASSED || p.RunState == web.TestRunState_TEST_RUN_STATE_FAILED)
		}
	}
	return false
}

func matchesCell(p *web.ImportProgressPart, cell *web.ImportExtraChoice) bool {
	return p.Capability == cell.Part && (p.Component == cell.Component ||
		p.Capability == web.ImportPart_IMPORT_PART_TESTS && slices.Contains(p.SuiteComponents, cell.Component))
}

func remainingCells(extras *web.ImportExtras, progress *web.GetImportProgressResponse) []*web.ImportExtraChoice {
	var left []*web.ImportExtraChoice
	for _, cell := range extras.GetCells() {
		if cell.Timing != web.ImportExtraChoice_TIMING_NOW {
			continue
		}
		done := false
		for _, p := range progress.Parts {
			if !matchesCell(p, cell) {
				continue
			}
			done = partImported(p)
			if !done {
				break
			}
		}
		if !done {
			left = append(left, cell)
		}
	}
	return left
}

// FinishImport is called inside the tool receipt's savepoint. Delivery
// verifies and publishes assets. The lead supplies the report here.
func FinishImport(ctx context.Context, tx *store.Tx, machine string, call *link.CallToolRequest) (string, web.ImportStatus, error) {
	report := strings.TrimSpace(call.GetFinishImport().GetSessionReport())
	if report == "" || len(report) > 4096 || strings.ContainsRune(report, 0) {
		return "", 0, invalid("The final session report must contain between 1 and 4096 bytes.")
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT p.id FROM agents a JOIN projects p ON p.lead_agent_id=a.id AND p.id=a.project_id
 WHERE a.id=$1 AND a.machine_id=$2 AND a.start_id=$3 AND a.run_id=$4 AND a.role='lead' AND a.state='working' FOR UPDATE`, call.AgentId, machine, call.StartId, call.RunId).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, invalid("Only the active Import lead can finish an import in progress.")
	}
	if err != nil {
		return "", 0, err
	}
	end, err := inspectImportEnd(ctx, tx, id)
	if err != nil {
		return "", 0, err
	}
	if end.status == web.ImportStatus_IMPORT_STATUS_PARTIAL && !end.requested {
		return "", 0, invalid("Only the owner can end an unfinished import. The open parts, such as an interface whose previews the owner refused, wait for the owner in the Import center. End the turn.")
	}
	if err := end.archive(ctx, tx, id, call.AgentId, report); err != nil {
		return "", 0, err
	}
	return id, end.status, nil
}

type importEnd struct {
	number    int64
	requested bool
	leadState string
	status    web.ImportStatus
	left      *link.ImportRemainder
}

func inspectImportEnd(ctx context.Context, tx *store.Tx, id string) (importEnd, error) {
	var end importEnd
	var raw, phase string
	var mapped, agreed, verified, delivered bool
	err := tx.QueryRow(ctx, `SELECT p.import_session_number,p.import_end_requested,a.state,p.import_extras,s.phase_id,s.end_result_agreed,
 NOT EXISTS(SELECT 1 FROM import_discovery WHERE project_id=p.id AND part='architecture' AND state NOT IN ('mapped','reused')),
 EXISTS(SELECT 1 FROM sprints WHERE project_id=p.id) AND NOT EXISTS(SELECT 1 FROM sprints WHERE project_id=p.id AND (phase_id<>'done' OR accepted_sha256 IS NULL)),
 CASE WHEN EXISTS (SELECT 1 FROM import_local_delivery WHERE project_id=p.id)
 THEN EXISTS (SELECT 1 FROM import_local_delivery WHERE project_id=p.id AND delivered_commit<>'')
 WHEN EXISTS (SELECT 1 FROM import_github_delivery WHERE project_id=p.id)
 THEN EXISTS (SELECT 1 FROM import_github_delivery d JOIN project_merges m ON m.project_id=d.project_id
 WHERE d.project_id=p.id AND d.verified_commit<>'' AND m.published_head=d.verified_commit AND m.state='merged' AND m.github_merge_commit<>'')
 ELSE s.phase_id='handover' END
 FROM agents a JOIN projects p ON p.lead_agent_id=a.id AND p.id=a.project_id JOIN project_stages s ON s.project_id=p.id
 WHERE p.id=$1 AND p.kind='import' AND NOT p.deleted AND NOT p.archived AND p.import_status=$2 FOR UPDATE`,
		id, int32(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS)).Scan(&end.number, &end.requested, &end.leadState, &raw, &phase, &agreed, &mapped, &verified, &delivered)
	if errors.Is(err, pgx.ErrNoRows) {
		return end, invalid("This import is no longer in progress.")
	}
	if err != nil {
		return end, err
	}
	if phase == "publishing" {
		return end, invalid("Studio is still publishing the import. The delivery result is pending.")
	}
	// A verified branch is itself a delivery of the reviewed work. A failed
	// publication or local merge does not undo that verification.
	if !delivered && agreed && verified && (phase == "delivery" || phase == "handover") {
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM verified_import_results v
 JOIN import_options o ON o.project_id=v.project_id
 WHERE v.project_id=$1 AND o.refresh_base='' AND v.commit_id<>''
 AND NOT EXISTS(SELECT 1 FROM import_github_delivery d WHERE d.project_id=v.project_id AND d.verified_commit<>v.commit_id))`, id).Scan(&delivered)
		if err != nil {
			return end, err
		}
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		return end, err
	}
	progress := new(web.GetImportProgressResponse)
	if slices.ContainsFunc(extras.GetCells(), func(cell *web.ImportExtraChoice) bool { return cell.Timing == web.ImportExtraChoice_TIMING_NOW }) {
		if err = importProgressFor(ctx, tx, id, extras, progress, true); err != nil {
			return end, err
		}
	}
	left := &link.ImportRemainder{
		Architecture: !mapped,
		Cells:        remainingCells(extras, progress),
		Delivery:     !agreed || !verified || !delivered || extras == nil || (phase != "delivery" && phase != "handover"),
	}
	refused, err := previewsRefused(ctx, tx, id)
	if err != nil {
		return end, err
	}
	if !refused && len(nowInterface(extras)) > 0 {
		missing, err := missingInterface(ctx, tx, id, extras)
		if err != nil {
			return end, err
		}
		missing.addTo(left)
	}
	status := web.ImportStatus_IMPORT_STATUS_COMPLETE
	if left.Architecture || left.Delivery || len(left.Cells) > 0 || left.MissingScreenCount+left.MissingStateCount > 0 {
		status = web.ImportStatus_IMPORT_STATUS_PARTIAL
	}
	end.left, end.status = left, status
	return end, nil
}

func (end importEnd) archive(ctx context.Context, tx *store.Tx, id, lead, report string) error {
	status, left := end.status, end.left
	session := &link.ImportSession{Report: report, Remaining: left, Archived: true}
	if err := saveSession(ctx, tx, id, status, session); err != nil {
		return err
	}
	// A stopped lead advertises a fresh session to the website. Keep the
	// transcript as history but retire the harness session immediately.
	if _, err := tx.Exec(ctx, "UPDATE agents SET session_id=NULL WHERE id=$1", lead); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE repository_imports SET state='ready' WHERE state='importing'
 AND repository_id=(SELECT repository_id FROM projects WHERE id=$1)`, id); err != nil {
		return err
	}
	return nil
}

func saveSession(ctx context.Context, tx *store.Tx, id string, status web.ImportStatus, session *link.ImportSession) error {
	data, err := proto.Marshal(session)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE projects SET import_status=$2,import_session=$3,import_end_requested=false WHERE id=$1`, id, int32(status), data); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: id, Change: store.Saved})
}

// The queued start can fail before it reaches the runner. The archived
// session stays intact until its own AgentStarted report is accepted.
func ResumeImport(ctx context.Context, tx *store.Tx, project, agent string, automatic bool) (string, error) {
	saved, err := archivedImport(ctx, tx, agent)
	if err != nil || saved == nil || saved.project != project {
		return "", err
	}
	if automatic {
		return "", ErrImportArchived
	}
	if saved.status == web.ImportStatus_IMPORT_STATUS_COMPLETE {
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects p JOIN projects other ON other.repository_id=p.repository_id
 WHERE p.id=$1 AND other.id<>p.id AND other.kind='import' AND NOT other.archived AND NOT other.deleted AND (other.import_status<>$2 OR EXISTS(SELECT 1 FROM agents WHERE id=other.lead_agent_id AND state='starting')))`, project, int32(saved.status)).Scan(&busy); err != nil {
			return "", err
		}
		if busy {
			return "", ErrOtherImport
		}
	}
	return saved.session.Report, nil
}

type savedImport struct {
	project, extras string
	status          web.ImportStatus
	session         *link.ImportSession
}

func archivedImport(ctx context.Context, tx *store.Tx, agent string) (*savedImport, error) {
	var data []byte
	saved := &savedImport{session: new(link.ImportSession)}
	var state int32
	err := tx.QueryRow(ctx, `SELECT id,import_status,import_session,import_extras FROM projects WHERE lead_agent_id=$1 AND kind='import'
 AND import_session IS NOT NULL AND NOT archived AND NOT deleted FOR UPDATE`, agent).Scan(&saved.project, &state, &data, &saved.extras)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = proto.Unmarshal(data, saved.session); err != nil || !saved.session.Archived {
		return nil, err
	}
	saved.status = web.ImportStatus(state)
	return saved, nil
}

// AcceptImportStart reopens the report and invalidates stale evidence in
// the same transaction that accepts the runner's current start.
func AcceptImportStart(ctx context.Context, tx *store.Tx, agent string) error {
	saved, err := archivedImport(ctx, tx, agent)
	if err != nil {
		return err
	}
	if saved == nil {
		// A stop leaves the session open. Only the accepted lead start
		// may put the stopped map back in the discovery queue.
		var id string
		err := tx.QueryRow(ctx, `UPDATE import_discovery SET state='pending',job_id='',detail=''
 WHERE project_id=(SELECT id FROM projects WHERE lead_agent_id=$1 AND kind='import'
 AND import_status=1 AND NOT import_end_requested AND NOT archived AND NOT deleted)
 AND part='architecture' AND state='interrupted' AND detail=$2 AND NOT waived RETURNING project_id`, agent, importscope.MapStopped).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: id, Change: store.Saved})
	}
	if saved.status == web.ImportStatus_IMPORT_STATUS_PARTIAL || saved.status == web.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH {
		extras, err := importscope.DecodeExtras(saved.extras)
		if err != nil {
			return err
		}
		if err = resumeRemaining(ctx, tx, saved.project, saved.session.GetRemaining(), extras); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE projects SET import_session_number=import_session_number+1 WHERE id=$1", saved.project); err != nil {
		return err
	}
	saved.session.Archived = false
	return saveSession(ctx, tx, saved.project, web.ImportStatus_IMPORT_STATUS_IN_PROGRESS, saved.session)
}

var ErrOtherImport = store.NewDomainError("Another import of this repository is unfinished.")

var ErrImportArchived = store.NewDomainError("The Import lead is archived.")

// Preserve the outstanding assignments of a partial import. On refresh, reopen
// only the verified assignments whose recorded paths changed, and drop their evidence.
func resumeRemaining(ctx context.Context, tx *store.Tx, id string, left *link.ImportRemainder, extras *web.ImportExtras) error {
	if left.GetArchitecture() {
		// The owner went on without the map of one commit. A map of another commit needs a new decision.
		if _, err := tx.Exec(ctx, `UPDATE import_discovery SET waived=false,waived_commit='' WHERE project_id=$1 AND part='architecture' AND waived
 AND waived_commit<>(SELECT coalesce(nullif(import_checked_commit,''),import_start_commit,'') FROM projects WHERE id=$1)`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE import_discovery SET state='pending',job_id='',detail='' WHERE project_id=$1 AND part='architecture' AND state NOT IN ('pending','working')`, id); err != nil {
			return err
		}
	}
	refused, err := previewsRefused(ctx, tx, id)
	if err != nil {
		return err
	}
	pending := slices.DeleteFunc(slices.Clone(left.GetCells()), func(c *web.ImportExtraChoice) bool {
		return refused && c.Part == web.ImportPart_IMPORT_PART_INTERFACE
	})
	// Even a map-only refresh can change the repository guide. Its setup
	// must be verified and delivered from the same revision as the map.
	// Refused interface cells wait for the owner alone, so the accepted stages stay as they are.
	if len(pending) == 0 && left.GetRevision() == "" {
		return nil
	}
	if left.Revision != "" {
		// The next verification must produce its own setup and delivery.
		if _, err := tx.Exec(ctx, "UPDATE import_local_delivery SET base_commit=$2,delivered_commit='' WHERE project_id=$1", id, left.Revision); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_github_delivery SET base_commit=$2,previous_basic=coalesce(nullif(verified_commit,''),previous_basic),verified_commit='' WHERE project_id=$1", id, left.Revision); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET refresh_base=$2,previous_source=coalesce(nullif(verified_source,''),previous_source) WHERE project_id=$1", id, left.Revision); err != nil {
			return err
		}
		left.Delivery = true
	}
	if err = returnToImport(ctx, tx, id); err != nil {
		return err
	}
	if slices.ContainsFunc(left.Cells, func(cell *web.ImportExtraChoice) bool { return cell.Part == web.ImportPart_IMPORT_PART_TESTS }) {
		// A run for the old source cannot satisfy this session. Keep historical
		// runs and the owner's suite filter. Never authorize an unselected run.
		if _, err = tx.Exec(ctx, `UPDATE import_options SET run_id='',failed_baseline_commit='',baseline_deferred=false,promoted=false,
 baseline_commit=coalesce(nullif($2,''),baseline_commit)
 WHERE project_id=$1 AND testing='baseline' AND (run_id='' OR NOT EXISTS(SELECT 1 FROM test_runs WHERE id=import_options.run_id AND finished_at IS NULL))`, id, left.Revision); err != nil {
			return err
		}
	}
	if left.Revision == "" || len(left.Cells) == 0 {
		return nil
	}
	changed := changedCells(left)
	progress := new(web.GetImportProgressResponse)
	if err = importProgressFor(ctx, tx, id, extras, progress, true); err != nil {
		return err
	}
	p, found, err := readProject(ctx, tx, id)
	if err != nil || !found {
		return err
	}
	reopened, err := releaseInterface(ctx, tx, id, changed)
	if err != nil {
		return err
	}
	if refused {
		// No capture can follow a refusal. The old evidence is gone all the same.
		reopened = nil
	}
	for _, part := range progress.Parts {
		if part.SprintId != "" && slices.ContainsFunc(changed, func(c *web.ImportExtraChoice) bool { return matchesCell(part, c) }) {
			reopened = append(reopened, part.SprintId)
		}
	}
	for _, sprint := range reopened {
		tag, err := tx.Exec(ctx, `UPDATE sprints SET phase_id='collect',lane=$3,phase_entered_at=transaction_timestamp(),accepted_sha256=NULL,acceptance_result=NULL WHERE id=$1 AND project_id=$2 AND phase_id='done'`, sprint, id, int32(web.SprintLane_SPRINT_LANE_IN_PROGRESS))
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err = recordSprint(tx, p, sprint); err != nil {
				return err
			}
		}
	}
	return nil
}
