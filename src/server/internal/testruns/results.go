package testruns

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// sentJob is a job that a runner holds, as a report of that runner names it.
type sentJob struct {
	ID, RunID, SuiteKey, OS, Kind, RepositoryID string
	StopRequested                               bool
}

// readSentJob returns the job of a report when the reporting machine holds it and its kind
// matches. A late report of a job that moved or ended returns false, and changes nothing.
func readSentJob(ctx context.Context, tx *store.Tx, machineID, jobID, kind string) (sentJob, bool, error) {
	var job sentJob
	err := tx.QueryRow(ctx, `
SELECT j.id, j.run_id, j.suite_key, j.os, j.kind, r.repository_id, j.stop_requested
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
WHERE j.id = $1 AND j.machine_id = $2 AND j.state = 'sent' AND j.kind = $3 AND r.finished_at IS NULL
FOR UPDATE OF j`, jobID, machineID, kind).Scan(&job.ID, &job.RunID, &job.SuiteKey, &job.OS, &job.Kind,
		&job.RepositoryID, &job.StopRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return sentJob{}, false, nil
	}
	return job, err == nil, err
}

// testsListed stores one page of a list. When every page has arrived, a leg without items ends as
// not affected, and any other leg gets one part with every item, held for the lister so that it
// does not prepare the source again (rule 36).
func (p *Part) testsListed(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	listed := event.GetTestsListed()
	job, found, err := readSentJob(ctx, tx, machineID, listed.GetJobId(), "list")
	if err != nil || !found {
		return err
	}
	if listed.Fault != nil {
		if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'errored', fault = $2, prepare_ms = $3, ended_at = clock_timestamp() WHERE id = $1`,
			job.ID, listed.GetFault().String(), int32(listed.GetPrepareMilliseconds())); err != nil {
			return err
		}
		fault := listed.GetFault()
		if job.StopRequested {
			fault = linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED
		}
		return p.finishLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, fault.String())
	}
	if listed.GetPages() == 0 || listed.GetPage() >= listed.GetPages() || listed.GetItemCount() > link.TestLegItemLimit {
		return nil
	}
	tag, err := tx.Exec(ctx, `INSERT INTO test_list_pages (job_id, page) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		job.ID, int32(listed.GetPage()))
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	for _, item := range listed.GetItems() {
		if _, err := tx.Exec(ctx, `INSERT INTO test_listed_items (job_id, item) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			job.ID, item); err != nil {
			return err
		}
	}
	var pages, items int64
	if err := tx.QueryRow(ctx, `
UPDATE test_jobs SET item_count = $2, list_pages = $3, prepare_ms = $4 WHERE id = $1
RETURNING (SELECT count(*) FROM test_list_pages WHERE job_id = $1), (SELECT count(*) FROM test_listed_items WHERE job_id = $1)`,
		job.ID, int32(listed.GetItemCount()), int32(listed.GetPages()), int32(listed.GetPrepareMilliseconds())).Scan(&pages, &items); err != nil {
		return err
	}
	if pages < int64(listed.GetPages()) {
		return nil
	}
	if items > link.TestLegItemLimit {
		items = link.TestLegItemLimit
	}
	if _, err := tx.Exec(ctx, `UPDATE test_jobs SET state = 'finished', ended_at = clock_timestamp() WHERE id = $1`, job.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE test_legs SET items = $4 WHERE run_id = $1 AND suite_key = $2 AND os = $3`,
		job.RunID, job.SuiteKey, job.OS, int32(items)); err != nil {
		return err
	}
	if items == 0 {
		return p.endLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, legNotAffected, nil)
	}
	partID, err := store.NewID()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO test_jobs (id, run_id, suite_key, os, kind, machine_id, list_job_id, state, item_count)
VALUES ($1, $2, $3, $4, 'part', $5, $6, 'queued', $7)`, partID, job.RunID, job.SuiteKey, job.OS, machineID, job.ID,
		int32(items)); err != nil {
		return err
	}
	p.kick()
	return recordRun(tx, job.RepositoryID, job.RunID)
}

// testResults stores the results of a part. A late or repeated result changes nothing. Each result
// keeps the budget that applied to it.
func (p *Part) testResults(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	results := event.GetTestResults()
	job, found, err := readSentJob(ctx, tx, machineID, results.GetJobId(), "part")
	if err != nil || !found {
		return err
	}
	budget, err := readBudget(ctx, tx, job.RepositoryID, job.SuiteKey)
	if err != nil {
		return err
	}
	for _, result := range results.GetResults() {
		outcome := int32(result.GetOutcome())
		if outcome < 1 || outcome > 7 {
			continue
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO test_results (run_id, suite_key, os, item, job_id, machine_id, outcome, duration_ms, budget_ms, output)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT DO NOTHING`, job.RunID, job.SuiteKey, job.OS, result.GetItem(), job.ID, machineID, outcome,
			int64(result.GetDurationMilliseconds()), int64(budget.itemBudgetMilliseconds(result.GetItem())), result.Output); err != nil {
			return err
		}
	}
	return recordRun(tx, job.RepositoryID, job.RunID)
}

// testPartEnded ends a part and decides its leg.
func (p *Part) testPartEnded(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	ended := event.GetTestPartEnded()
	job, found, err := readSentJob(ctx, tx, machineID, ended.GetJobId(), "part")
	if err != nil || !found {
		return err
	}
	fault := ended.GetFault()
	if job.StopRequested && fault != linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED {
		fault = linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED
	}
	state, faultText := "finished", (*string)(nil)
	if fault != linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED {
		state = "errored"
		if fault == linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED {
			state = "stopped"
		}
		text := fault.String()
		faultText = &text
	}
	if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = $2, fault = $3, prepare_ms = $4, wall_ms = $5, output = $6, ended_at = clock_timestamp()
WHERE id = $1`, job.ID, state, faultText, int32(ended.GetPrepareMilliseconds()), int64(ended.GetWallMilliseconds()),
		ended.Output); err != nil {
		return err
	}
	leg := ""
	if faultText != nil {
		leg = *faultText
	}
	return p.finishLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, leg)
}

// jobSettled acts on the end of a test command. A command that the runner ran is followed by its
// reports, so it needs nothing. A command that its runner cannot run ends the leg as errored. A
// command that failed, expired or was cut off puts the job back in the queue, for any fitting
// runner.
func (p *Part) jobSettled(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	var jobID string
	switch action := settlement.Command.GetAction().(type) {
	case *linkv1.Command_ListTests:
		jobID = action.ListTests.GetJobId()
	case *linkv1.Command_RunTestPart:
		jobID = action.RunTestPart.GetJobId()
	default:
		return nil
	}
	if settlement.Outcome == link.OutcomeDone {
		return nil
	}
	var job sentJob
	err := tx.QueryRow(ctx, `
SELECT j.id, j.run_id, j.suite_key, j.os, j.kind, r.repository_id, j.stop_requested
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
WHERE j.id = $1 AND j.machine_id = $2 AND j.state = 'sent' FOR UPDATE OF j`, jobID, settlement.MachineID).Scan(
		&job.ID, &job.RunID, &job.SuiteKey, &job.OS, &job.Kind, &job.RepositoryID, &job.StopRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if settlement.Outcome == link.OutcomeUnsupported || job.StopRequested {
		state, fault := "errored", linkv1.TestJobFault_TEST_JOB_FAULT_OTHER
		if job.StopRequested {
			state, fault = "stopped", linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED
		}
		if _, err := tx.Exec(ctx, `UPDATE test_jobs SET state = $2, fault = $3, ended_at = clock_timestamp() WHERE id = $1`,
			job.ID, state, fault.String()); err != nil {
			return err
		}
		return p.finishLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, fault.String())
	}
	if err := requeueJob(ctx, tx, job.ID); err != nil {
		return err
	}
	p.kick()
	return recordRun(tx, job.RepositoryID, job.RunID)
}

// requeueJob puts a job back in the queue for any fitting runner. A list starts over, and a part
// keeps the results that arrived.
func requeueJob(ctx context.Context, tx *store.Tx, jobID string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM test_list_pages WHERE job_id = $1`, jobID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM test_listed_items WHERE job_id = $1 AND EXISTS (SELECT FROM test_jobs WHERE id = $1 AND kind = 'list')`, jobID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'queued', machine_id = NULL, list_job_id = NULL, sent_at = NULL, stop_sent = false
WHERE id = $1`, jobID)
	return err
}

// machineRemoved puts the jobs of a removed machine back in the queue. It runs in the removed
// machine's write and touches no other machine.
func (p *Part) machineRemoved(ctx context.Context, tx *store.Tx, machineID string) error {
	ids, err := collectStrings(ctx, tx, `
SELECT id FROM test_jobs WHERE machine_id = $1 AND state IN ('queued', 'sent') ORDER BY id`, machineID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := requeueJob(ctx, tx, id); err != nil {
			return err
		}
	}
	if len(ids) > 0 {
		p.kick()
	}
	return nil
}
