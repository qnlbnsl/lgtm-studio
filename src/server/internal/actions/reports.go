package actions

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Parts registers the routes of a part with Link.
type Parts interface {
	RegisterPart(link.PartHooks) error
}

// Register installs the settlements of RunAction and CancelActionRun, the three reports of a run,
// the removal of a machine and the restart of a runner.
func (p *Part) Register(parts Parts) error {
	return parts.RegisterPart(link.PartHooks{
		StreamAdmitted: p.admitActions,
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandRunAction:       p.settleRun,
			link.CommandCancelActionRun: p.settleCancel,
		},
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportActionRunStarted:  p.runStarted,
			link.ReportActionStepChanged: p.stepChanged,
			link.ReportActionRunEnded:    p.runEnded,
		},
		MachineRemoved: p.machineRemoved,
		RunChanged:     p.runChanged,
	})
}

// settleRun errors a run whose RunAction the machine did not take. A run that the machine took is
// followed by its reports.
func (p *Part) settleRun(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	run := settlement.Command.GetRunAction()
	if run == nil || settlement.Outcome == link.OutcomeDone {
		return nil
	}
	r, err := readRunRecord(ctx, tx, run.GetRunId(), true)
	if errors.Is(err, errNoRun) || errors.Is(err, errInvalid) {
		return nil
	}
	if err != nil || r.machineID != settlement.MachineID || !open(r.state) {
		return err
	}
	p.kick()
	var expired bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM action_runs r JOIN action_triggers e ON e.key=r.studio_event_key
 WHERE r.id=$1 AND r.subscription_id<>'' AND r.state=1 AND e.handled_at<=$2)`, r.id, p.limits.Now().Add(-triggerHorizon)).Scan(&expired); err != nil {
		return err
	}
	if expired {
		return p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_SKIPPED, studioLifetime, nil)
	}
	return p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_ERRORED, sentenceNotTaken, nil)
}

// settleCancel asks for another cancellation when this one did not reach the machine, because the run can
// still go on there.
func (p *Part) settleCancel(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	if !settlement.Outcome.Undelivered() {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE action_runs SET cancel_sent = false WHERE id = $1 AND machine_id = $2 AND state <= 2`,
		settlement.Command.GetCancelActionRun().GetRunId(), settlement.MachineID)
	p.kick()
	return err
}

// ownRun reads an open run that the reporting machine holds, or reports false.
func ownRun(ctx context.Context, tx *store.Tx, machineID, runID string) (runRecord, bool, error) {
	r, err := readRunRecord(ctx, tx, runID, true)
	if errors.Is(err, errNoRun) || errors.Is(err, errInvalid) {
		return runRecord{}, false, nil
	}
	if err != nil {
		return runRecord{}, false, err
	}
	return r, r.machineID == machineID && open(r.state), nil
}

// runStarted stores the plan of a run that started: its jobs, each with its steps queued.
func (p *Part) runStarted(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	report := event.GetActionRunStarted()
	r, ok, err := ownRun(ctx, tx, machineID, report.GetRunId())
	if err != nil || !ok {
		return err
	}
	offset := int(report.GetJobOffset())
	if report.JobOffset == nil {
		if _, err := tx.Exec(ctx, `DELETE FROM action_run_jobs WHERE run_id = $1`, r.id); err != nil {
			return err
		}
	} else {
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM action_run_jobs WHERE run_id = $1`, r.id).Scan(&count); err != nil {
			return err
		}
		if offset != count {
			return nil
		}
	}
	for j, job := range report.GetJobs() {
		if _, err := tx.Exec(ctx, `INSERT INTO action_run_jobs (run_id, job, id, name) VALUES ($1, $2, $3, $4)`,
			r.id, offset+j, clip(job.GetId(), maxNameBytes), clip(job.GetName(), maxNameBytes)); err != nil {
			return err
		}
		for s, step := range job.GetSteps() {
			if _, err := tx.Exec(ctx, `INSERT INTO action_run_steps (run_id, job, step, name) VALUES ($1, $2, $3, $4)`,
				r.id, offset+j, s, clip(step, maxNameBytes)); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE action_runs SET state = 2, started_at = coalesce(started_at, clock_timestamp()) WHERE id = $1`, r.id); err != nil {
		return err
	}
	return recordRun(tx, r.place, r.id)
}

// stepChanged stores the new state of one step. A step that starts gets its start time, and a step
// that ends gets its end time and exit code.
func (p *Part) stepChanged(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	report := event.GetActionStepChanged()
	r, ok, err := ownRun(ctx, tx, machineID, report.GetRunId())
	if err != nil || !ok {
		return err
	}
	state := int16(report.GetState())
	tag, err := tx.Exec(ctx, `
UPDATE action_run_steps SET state = $4::smallint, exit_code = $5::integer,
    started_at = CASE WHEN $4::smallint BETWEEN 2 AND 6 THEN coalesce(started_at, clock_timestamp()) ELSE started_at END,
    ended_at = CASE WHEN $4::smallint >= 3 THEN clock_timestamp() ELSE NULL END
WHERE run_id = $1 AND job = $2 AND step = $3`, r.id, int32(report.GetJob()), int32(report.GetStep()), state, report.ExitCode)
	if err != nil || tag.RowsAffected() == 0 {
		// A step outside the plan changes nothing.
		return err
	}
	if r.state == lgtmv1.RunState_RUN_STATE_QUEUED {
		if _, err := tx.Exec(ctx, `
UPDATE action_runs SET state = 2, started_at = coalesce(started_at, clock_timestamp()) WHERE id = $1`, r.id); err != nil {
			return err
		}
	}
	return recordRun(tx, r.place, r.id)
}

// runEnded stores the end of a run with its outcome, its reason and its test counts, and wakes the
// loop so that the machine's next queued run is sent.
func (p *Part) runEnded(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	report := event.GetActionRunEnded()
	r, ok, err := ownRun(ctx, tx, machineID, report.GetRunId())
	if err != nil || !ok {
		return err
	}
	p.kick()
	outcome, reason := lgtmv1.RunState(report.GetOutcome()), report.GetReason()
	if outcome == lgtmv1.RunState_RUN_STATE_CANCELLED && r.cancelled() != "" {
		reason = r.cancelled()
	}
	if err := p.endRun(ctx, tx, r.id, outcome, reason, publicTests(report.GetTests())); err != nil {
		return err
	}
	if outcome == lgtmv1.RunState_RUN_STATE_FAILED && r.cancelled() == "" {
		return p.retryWorkflow(ctx, tx, r)
	}
	return nil
}

// publicTests copies the link's test counts into the website's.
func publicTests(tests *linkv1.TestCounts) *lgtmv1.TestCounts {
	if tests == nil {
		return nil
	}
	out := &lgtmv1.TestCounts{Passed: tests.GetPassed(), Failed: tests.GetFailed(), Skipped: tests.GetSkipped()}
	for _, f := range tests.GetFailures() {
		out.Failures = append(out.Failures, &lgtmv1.TestFailure{Name: f.GetName(), File: f.GetFile(), Message: f.GetMessage()})
	}
	return out
}

// machineRemoved errors every open run of a removed machine.
func (p *Part) machineRemoved(ctx context.Context, tx *store.Tx, machineID string) error {
	return p.endMachineRuns(ctx, tx, machineID, `state <= 2`, sentenceMachineRemoved)
}

// runChanged errors the runs that a runner held when it restarted: a run that started cannot go on
// in a new run of the runner. A run that was only sent is followed by its command's settlement.
func (p *Part) runChanged(ctx context.Context, tx *store.Tx, change link.RunChange) error {
	if change.PreviousRunID == "" {
		return nil
	}
	return p.endMachineRuns(ctx, tx, change.MachineID, `state = 2`, sentenceRestarted)
}

func (p *Part) endMachineRuns(ctx context.Context, tx *store.Tx, machineID, condition, reason string) error {
	rows, err := tx.Query(ctx, `SELECT id FROM action_runs WHERE machine_id = $1 AND `+condition+` ORDER BY created_at, id`, machineID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := p.endRun(ctx, tx, id, lgtmv1.RunState_RUN_STATE_ERRORED, reason, nil); err != nil {
			return err
		}
	}
	if len(ids) > 0 {
		p.kick()
	}
	return nil
}

// RunPending reports whether a run started by one of the agents still owes it a result. A run on a machine
// that is away owes none.
func RunPending(ctx context.Context, tx *store.Tx, agentIDs, away []string) (bool, error) {
	var pending bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM action_runs
 WHERE starter_agent_id=ANY($1) AND (ended_at IS NULL AND NOT machine_id=ANY($2) OR notice_pending))`, agentIDs, append([]string{}, away...)).Scan(&pending)
	return pending, err
}

// deliverNotices sends the end of each ended run to the agent that started it, and the end of a
// nightly full run to the project's lead, one write for each run with the lock of the agent's
// machine. Without a delivery installed, the notices wait.
func (p *Part) deliverNotices(ctx context.Context) error {
	if p.notice == nil {
		return nil
	}
	type pending struct{ ID, AgentID, MachineID string }
	var notices []pending
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT r.id, coalesce(a.id, ''), coalesce(a.machine_id, '') FROM action_runs r
LEFT JOIN agents a ON a.id = CASE WHEN r.starter = 'agent' THEN r.starter_agent_id
    ELSE (SELECT lead_agent_id FROM projects WHERE id = r.project_id) END
WHERE r.notice_pending ORDER BY r.ended_at, r.id LIMIT 100`)
		if err != nil {
			return err
		}
		notices, err = pgx.CollectRows(rows, pgx.RowToStructByPos[pending])
		return err
	})
	if err != nil {
		return err
	}
	for _, n := range notices {
		err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			var still bool
			if n.AgentID != "" {
				if err := p.lock(ctx, tx, n.MachineID); err != nil {
					return err
				}
			}
			if err := tx.QueryRow(ctx, `SELECT notice_pending FROM action_runs WHERE id = $1 FOR UPDATE`, n.ID).Scan(&still); err != nil || !still {
				return err
			}
			if n.AgentID != "" {
				runs, err := readRuns(ctx, tx, runFilter{runID: n.ID})
				if err != nil {
					return err
				}
				if len(runs) == 1 {
					if err := p.notice(ctx, tx, n.MachineID, n.AgentID, summary(runs[0])); err != nil {
						return err
					}
				}
			}
			_, err := tx.Exec(ctx, `UPDATE action_runs SET notice_pending = false WHERE id = $1`, n.ID)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
