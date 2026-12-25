package testruns

import (
	"context"
	"errors"
	"math"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// sentJob is a job that a runner holds, as a report of that runner names it.
type sentJob struct {
	ID, RunID, SuiteKey, OS, Kind, RepositoryID, MachineID string
	StopRequested                                          bool
}

// readSentJob returns the job of a report when the reporting machine holds it and its kind
// matches. A late report of a job that moved or ended returns false, and changes nothing.
func readSentJob(ctx context.Context, tx *store.Tx, machineID, jobID, kind string) (sentJob, bool, error) {
	job := sentJob{ID: jobID, MachineID: machineID}
	err := tx.QueryRow(ctx, `
SELECT j.run_id FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
WHERE j.id = $1 AND j.machine_id = $2 AND j.state = 'sent' AND j.kind = $3 AND r.finished_at IS NULL
FOR UPDATE OF r`, jobID, machineID, kind).Scan(&job.RunID)
	if errors.Is(err, pgx.ErrNoRows) {
		return sentJob{}, false, nil
	}
	if err != nil {
		return sentJob{}, false, err
	}
	err = tx.QueryRow(ctx, `
SELECT j.suite_key, j.os, j.kind, r.repository_id, j.stop_requested
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
JOIN machines m ON m.id = j.machine_id
WHERE j.id = $1 AND j.machine_id = $2 AND j.state = 'sent' AND j.kind = $3 AND r.finished_at IS NULL
  AND m.runs_tests AND m.approval = 'approved'`,
		jobID, machineID, kind).Scan(&job.SuiteKey, &job.OS, &job.Kind, &job.RepositoryID, &job.StopRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return sentJob{}, false, nil
	}
	return job, err == nil, err
}

// testsListed stores one page of a list. An empty list ends the leg as not affected. A complete
// list of items goes through the pool planner.
func (p *Part) testsListed(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	listed := event.GetTestsListed()
	job, found, err := readSentJob(ctx, tx, machineID, listed.GetJobId(), "list")
	if err != nil || !found {
		return err
	}
	if listed.GetFault() == linkv1.TestJobFault_TEST_JOB_FAULT_INTERRUPTED && !job.StopRequested {
		return p.replaceJob(ctx, tx, job, false, nil)
	}
	if listed.Fault != nil || job.StopRequested {
		fault, state := listed.GetFault(), "errored"
		if job.StopRequested {
			fault, state = linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED, "stopped"
		}
		// A stopped job can report a page of its list before its end.
		if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = $2, fault = $3, prepare_ms = $4, left_running = $5, ended_at = clock_timestamp() WHERE id = $1`,
			job.ID, state, fault.String(), milliseconds(listed.GetPrepareMilliseconds()), job.StopRequested); err != nil {
			return err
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
		job.ID, int32(listed.GetItemCount()), int32(listed.GetPages()), milliseconds(listed.GetPrepareMilliseconds())).Scan(&pages, &items); err != nil {
		return err
	}
	if pages < int64(listed.GetPages()) {
		return nil
	}
	var names []string
	var problem string
	if items <= link.TestLegItemLimit && items == int64(listed.GetItemCount()) {
		names, err = collectStrings(ctx, tx, `SELECT item FROM test_listed_items WHERE job_id = $1 ORDER BY item`, job.ID)
		if err != nil {
			return err
		}
		names, problem, err = filterListed(ctx, tx, job, names)
		if err != nil {
			return err
		}
	} else {
		problem = "The item count does not match the catalog."
	}
	if problem != "" {
		fault := linkv1.TestJobFault_TEST_JOB_FAULT_OTHER.String()
		if _, err := tx.Exec(ctx, `UPDATE test_jobs SET state = 'errored', fault = $2, ended_at = clock_timestamp()
WHERE id = $1`, job.ID, fault); err != nil {
			return err
		}
		return p.finishLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, fault)
	}
	if _, err := tx.Exec(ctx, `UPDATE test_jobs SET state = 'finished', ended_at = clock_timestamp() WHERE id = $1`, job.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE test_legs SET items = $4 WHERE run_id = $1 AND suite_key = $2 AND os = $3`,
		job.RunID, job.SuiteKey, job.OS, int32(len(names))); err != nil {
		return err
	}
	if len(names) == 0 {
		return p.endLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, legNotAffected, nil)
	}
	if err := p.planLeg(ctx, tx, job, names); err != nil {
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
	if err != nil || !found || job.StopRequested {
		return err
	}
	for _, result := range results.GetResults() {
		outcome := int32(result.GetOutcome())
		if outcome < 1 || outcome > 7 {
			continue
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO test_results (run_id, suite_key, os, item, job_id, machine_id, outcome, duration_ms, budget_ms, output)
SELECT j.run_id, j.suite_key, j.os, i.item, j.id, j.machine_id, $3, $4,
       coalesce(i.dispatch_budget_ms, j.dispatch_test_budget_ms, l.test_budget_ms), $5
FROM test_part_items i JOIN test_jobs j ON j.id = i.job_id JOIN test_legs l USING (run_id, suite_key, os)
WHERE i.job_id = $1 AND i.item = $2
ON CONFLICT DO NOTHING`, job.ID, result.GetItem(), outcome, milliseconds(result.GetDurationMilliseconds()), result.Output); err != nil {
			return err
		}
	}
	return recordRun(tx, job.RepositoryID, job.RunID)
}

// testPartEnded ends a part and decides its leg.
func (p *Part) testPartEnded(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	ended := event.GetTestPartEnded()
	// The test run went on without this job, or it was stopped. Only this report says that nothing of the job
	// runs any more, so its place is free now.
	tag, err := tx.Exec(ctx, "UPDATE test_jobs SET left_running = false WHERE id = $1 AND machine_id = $2 AND left_running", ended.GetJobId(), machineID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		p.kick()
	}
	job, found, err := readSentJob(ctx, tx, machineID, ended.GetJobId(), "part")
	if err != nil {
		return err
	}
	if !found {
		// An unfinished list can also report interruption after the runner restarts.
		list, held, err := readSentJob(ctx, tx, machineID, ended.GetJobId(), "list")
		if err != nil {
			return err
		}
		if !held {
			// A failed list ends the leg in TestsListed. Its screened diagnostic
			// follows in TestPartEnded. Attach it once, without reopening the run.
			if ended.GetFault() == linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED {
				return nil
			}
			var id string
			err := tx.QueryRow(ctx, `UPDATE test_jobs SET output=$3, wall_ms=$4
WHERE id=$1 AND machine_id=$2 AND kind='list' AND state='errored' AND fault=$5 AND output IS NULL AND wall_ms IS NULL
AND EXISTS (SELECT 1 FROM machines WHERE id=$2 AND approval='approved' AND runs_tests)
RETURNING run_id`, ended.GetJobId(), machineID, ended.Output, min(ended.GetWallMilliseconds(), math.MaxInt64), ended.GetFault().String()).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			var repo string
			if err := tx.QueryRow(ctx, `SELECT repository_id FROM test_runs WHERE id=$1`, id).Scan(&repo); err != nil {
				return err
			}
			return recordRun(tx, repo, id)
		}
		if ended.GetFault() == linkv1.TestJobFault_TEST_JOB_FAULT_INTERRUPTED && !list.StopRequested {
			return p.replaceJob(ctx, tx, list, false, nil)
		}
		fault := ended.GetFault()
		if list.StopRequested {
			fault = linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED
		}
		if _, err := tx.Exec(ctx, `UPDATE test_jobs SET state = 'errored', fault = $2, output=$3, prepare_ms=$4, wall_ms=$5, ended_at = clock_timestamp()
WHERE id = $1`, list.ID, fault.String(), ended.Output, milliseconds(ended.GetPrepareMilliseconds()), min(ended.GetWallMilliseconds(), math.MaxInt64)); err != nil {
			return err
		}
		return p.finishLeg(ctx, tx, list.RunID, list.SuiteKey, list.OS, fault.String())
	}
	fault := ended.GetFault()
	if job.StopRequested {
		fault = linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED
	}
	if fault == linkv1.TestJobFault_TEST_JOB_FAULT_INTERRUPTED {
		return p.replaceJob(ctx, tx, job, false, nil)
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
UPDATE test_jobs SET state = $2, fault = $3, prepare_ms = $4, wall_ms = $5, output = $6, ended_at = clock_timestamp(),
 peak_memory_bytes = nullif($7::bigint,0), command_peak_bytes = nullif($8::bigint,0),
 peak_workers = nullif($9::integer,0)
WHERE id = $1`, job.ID, state, faultText, milliseconds(ended.GetPrepareMilliseconds()), min(ended.GetWallMilliseconds(), math.MaxInt64),
		ended.Output, min(ended.GetPeakMemoryBytes(), 1<<50), min(ended.GetCommandPeakBytes(), 1<<50),
		min(ended.GetPeakWorkers(), 65536)); err != nil {
		return err
	}
	return p.finishParts(ctx, tx, job)
}

func milliseconds(value uint32) int32 {
	return int32(min(value, math.MaxInt32))
}

// finishParts waits for all live parts of this leg, including any replacements.
func (p *Part) finishParts(ctx context.Context, tx *store.Tx, job sentJob) error {
	var pending, errored, unavailable, stopped bool
	err := tx.QueryRow(ctx, `
SELECT coalesce(bool_or(state IN ('queued', 'sent')), false),
       coalesce(bool_or(state = 'errored'), false), coalesce(bool_or(fault = $4), false), coalesce(bool_or(state = 'stopped'), false)
FROM test_jobs WHERE run_id = $1 AND suite_key = $2 AND os = $3 AND kind = 'part'`,
		job.RunID, job.SuiteKey, job.OS, legNoMachineFits).Scan(&pending, &errored, &unavailable, &stopped)
	if err != nil {
		return err
	}
	if pending {
		return recordRun(tx, job.RepositoryID, job.RunID)
	}
	fault := ""
	switch {
	case errored:
		fault = linkv1.TestJobFault_TEST_JOB_FAULT_OTHER.String()
	case unavailable:
		fault = legNoMachineFits
	case stopped:
		fault = linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED.String()
	}
	return p.finishLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, fault)
}

func testCommandJob(command *linkv1.Command) (id, kind string) {
	switch action := command.GetAction().(type) {
	case *linkv1.Command_ListTests:
		return action.ListTests.GetJobId(), "list"
	case *linkv1.Command_RunTestPart:
		return action.RunTestPart.GetJobId(), "part"
	default:
		return "", ""
	}
}

// CheckCommandJob runs under the link's machine lock before transport. A command can
// still be in the outbox when its job moves or stops. A runner with a cached source
// could otherwise start the old job without ever requesting its source again.
func CheckCommandJob(ctx context.Context, tx *store.Tx, machineID string, command *linkv1.Command) (bool, error) {
	id, kind := testCommandJob(command)
	if kind == "" {
		return true, nil
	}
	job, found, err := readSentJob(ctx, tx, machineID, id, kind)
	return found && !job.StopRequested, err
}

// jobSettled acts on the end of a test command. A command that the runner ran is followed by its
// reports, so it needs nothing. A command that its runner cannot run ends the leg as errored. A
// command that failed, expired or was cut off puts the job back in the queue, for any fitting
// runner.
func (p *Part) jobSettled(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	jobID, kind := testCommandJob(settlement.Command)
	if kind == "" || settlement.Outcome == link.OutcomeDone {
		return nil
	}
	job, found, err := readSentJob(ctx, tx, settlement.MachineID, jobID, kind)
	if err != nil || !found {
		return err
	}
	if settlement.Outcome == link.OutcomeUnsupported || job.StopRequested {
		state, fault := "errored", linkv1.TestJobFault_TEST_JOB_FAULT_OTHER
		if job.StopRequested {
			state, fault = "stopped", linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED
		}
		if _, err := tx.Exec(ctx, `UPDATE test_jobs SET state = $2, fault = $3, left_running = $4, ended_at = clock_timestamp() WHERE id = $1`,
			job.ID, state, fault.String(), settlement.Outcome != link.OutcomeUnsupported); err != nil {
			return err
		}
		if kind == "part" {
			return p.finishParts(ctx, tx, job)
		}
		return p.finishLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, fault.String())
	}
	// A previous page may already be waiting on the runner. Stop that attempt before
	// sending a replacement, even if the same machine is the only one available.
	return p.replaceJob(ctx, tx, job, true, nil)
}

// stopSettled acts on the answer of a runner to the stop of a job. A runner that took the stop still ends the
// processes of the job, and it reports the end of each stopped job, also of one that it does not have. The job
// keeps its place until then. A stop that the runner did not take is sent again. A runner that runs no tests
// has nothing of the job.
func (p *Part) stopSettled(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	var change string
	switch settlement.Outcome {
	case link.OutcomeDone:
		return nil
	case link.OutcomeUnsupported:
		change = "left_running = false"
	default:
		change = "stop_sent = false"
	}
	_, err := tx.Exec(ctx, "UPDATE test_jobs SET "+change+" WHERE id = $1 AND machine_id = $2 AND (left_running OR stop_requested AND state IN ('sent', 'moved'))",
		settlement.Command.GetStopTestJob().GetJobId(), settlement.MachineID)
	p.kick()
	return err
}

// machineRemoved puts the jobs of a removed machine back in the queue. It runs in the removed
// machine's write and touches no other machine.
func (p *Part) machineRemoved(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, `
SELECT j.id, j.run_id, $1::text, false FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
WHERE j.machine_id = $1 AND j.state IN ('queued', 'sent') AND r.finished_at IS NULL
ORDER BY j.run_id, j.id`, machineID)
	if err != nil {
		return err
	}
	jobs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[heldTestJob])
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := p.checkOfflineJob(ctx, tx, job); err != nil {
			return err
		}
	}
	if len(jobs) > 0 {
		p.kick()
	}
	// Nothing reports the end of a job there any more.
	_, err = tx.Exec(ctx, "UPDATE test_jobs SET left_running = false WHERE machine_id = $1 AND left_running", machineID)
	return err
}
