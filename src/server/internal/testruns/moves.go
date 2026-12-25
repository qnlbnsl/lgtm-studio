package testruns

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const offlineGrace = 60 * time.Second

type heldTestJob struct {
	ID, RunID, MachineID string
	SkipIfConnected      bool
}

// moveOfflineJobs rechecks presence under the old machine's lock before moving any work.
func (p *Part) moveOfflineJobs(ctx context.Context) error {
	var jobs []heldTestJob
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT j.id, j.run_id, j.machine_id,
       coalesce(m.runs_tests AND m.approval = 'approved', false) AND j.offline_since IS NULL
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id LEFT JOIN machines m ON m.id = j.machine_id
WHERE j.machine_id IS NOT NULL AND j.state IN ('queued', 'sent') AND r.finished_at IS NULL
ORDER BY j.machine_id, j.id`)
		if err != nil {
			return err
		}
		jobs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[heldTestJob])
		return err
	})
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(jobs))
	for _, job := range jobs {
		if len(ids) == 0 || ids[len(ids)-1] != job.MachineID {
			ids = append(ids, job.MachineID)
		}
	}
	var presence map[string]machines.Presence
	if err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		presence, err = p.commands.Presence(ctx, tx, ids)
		return err
	}); err != nil {
		return err
	}
	for _, held := range jobs {
		if held.SkipIfConnected && presence[held.MachineID].Held {
			continue
		}
		if err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return p.checkOfflineJob(ctx, tx, held)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (p *Part) checkOfflineJob(ctx context.Context, tx *store.Tx, held heldTestJob) error {
	machine, err := p.registry.Lock(ctx, tx, held.MachineID)
	if err != nil && !errors.Is(err, machines.ErrNoMachine) {
		return err
	}
	eligible := err == nil && machine.RunsTests && machine.Approval == machines.ApprovalApproved
	presence, err := p.commands.Presence(ctx, tx, []string{held.MachineID})
	if err != nil {
		return err
	}
	open, err := lockRun(ctx, tx, held.RunID)
	if err != nil || !open {
		return err
	}
	if eligible && presence[held.MachineID].Held {
		// A queued part can stay on a busy runner long after it reconnects.
		_, err := tx.Exec(ctx, `
UPDATE test_jobs SET offline_since = NULL
WHERE id = $1 AND machine_id = $2 AND state IN ('queued', 'sent') AND offline_since IS NOT NULL`, held.ID, held.MachineID)
		return err
	}
	job := sentJob{ID: held.ID, RunID: held.RunID, MachineID: held.MachineID}
	var state string
	var offlineSince *time.Time
	// A concurrent release can start a new wait without locking the run.
	err = tx.QueryRow(ctx, `
SELECT j.suite_key, j.os, j.kind, j.state, r.repository_id, j.stop_requested, j.offline_since
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
WHERE j.id = $1 AND j.machine_id = $2 AND j.state IN ('queued', 'sent') FOR UPDATE OF j`, held.ID, held.MachineID).
		Scan(&job.SuiteKey, &job.OS, &job.Kind, &state, &job.RepositoryID, &job.StopRequested, &offlineSince)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var waitSince *time.Time
	if eligible {
		since := time.Now()
		if seen := presence[held.MachineID].LastHeardAt; !seen.IsZero() {
			since = seen
		} else if machine.LastSeenAt != nil {
			since = *machine.LastSeenAt
		} else if offlineSince != nil {
			since = *offlineSince
		}
		if offlineSince == nil {
			if _, err := tx.Exec(ctx, `UPDATE test_jobs SET offline_since = $2 WHERE id = $1`, job.ID, since); err != nil {
				return err
			}
		}
		if time.Since(since) < offlineGrace {
			return nil
		}
		// Only a move caused by a continuous outage inherits the grace period.
		waitSince = &since
	}
	if job.StopRequested {
		// The runner can still run the job. It gets the stop again, and its report of the end frees the place of
		// the job.
		if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'stopped', ended_at = clock_timestamp(), left_running = $2, stop_sent = stop_sent AND NOT $2 WHERE id = $1`,
			job.ID, state == "sent" && machine.Approval == machines.ApprovalApproved); err != nil {
			return err
		}
		if job.Kind == "list" {
			return p.finishLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED.String())
		}
		return p.finishParts(ctx, tx, job)
	}
	// Removing the Tests role prevents new work, but a sent job can still
	// be running on that machine. Stop the old identifier on every move.
	return p.replaceJob(ctx, tx, job, state == "sent", waitSince)
}

// replaceJob retires the old identifier under the run lock. A returning runner can report
// earlier pages, results or command settlements even after it has taken the retry itself.
// Only the new identifier may contribute further evidence. With stop the old runner can still
// run the job, which keeps its place in the agent's workflow run until that runner reports the end.
func (p *Part) replaceJob(ctx context.Context, tx *store.Tx, job sentJob, stop bool, offlineSince *time.Time) error {
	if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'moved', stop_requested = $2, left_running = $2, ended_at = clock_timestamp() WHERE id = $1`, job.ID, stop); err != nil {
		return err
	}
	choices, err := p.poolChoices(ctx, tx, job, job.MachineID)
	if err != nil {
		return err
	}
	if len(choices) == 0 {
		// Leave a fresh job for the next fitting runner, including the old one if it
		// returns. An uninterrupted outage already includes the grace period.
		if offlineSince == nil {
			now := time.Now()
			offlineSince = &now
		}
		choices = []plannedPart{{slots: 1, prepare: coldPrepMilliseconds, offlineSince: offlineSince}}
	}
	if job.Kind == "part" {
		return p.movePart(ctx, tx, job, choices)
	}
	// A list restarts from page zero on the runner that can start first.
	best := choices[0]
	for _, choice := range choices[1:] {
		if choice.queued < best.queued {
			best = choice
		}
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO test_jobs (id, run_id, suite_key, os, kind, machine_id, state, offline_since)
VALUES ($1, $2, $3, $4, 'list', nullif($5, ''), 'queued', $6)`,
		id, job.RunID, job.SuiteKey, job.OS, best.runnerID, best.offlineSince); err != nil {
		return err
	}
	p.kick()
	return recordRun(tx, job.RepositoryID, job.RunID)
}

// partHasNoRunner ends the affected part, and preserves the other parts until they finish.
func (p *Part) partHasNoRunner(ctx context.Context, tx *store.Tx, job sentJob, unmet []need) error {
	if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'stopped', fault = $2, ended_at = clock_timestamp()
WHERE id = $1`, job.ID, legNoMachineFits); err != nil {
		return err
	}
	encoded, err := json.Marshal(nonNilNeeds(unmet))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE test_legs SET unmet = $4 WHERE run_id = $1 AND suite_key = $2 AND os = $3`,
		job.RunID, job.SuiteKey, job.OS, encoded); err != nil {
		return err
	}
	return p.finishParts(ctx, tx, job)
}

func (p *Part) movePart(ctx context.Context, tx *store.Tx, job sentJob, choices []plannedPart) error {
	items, err := collectStrings(ctx, tx, `
SELECT i.item FROM test_part_items i WHERE i.job_id = $1 AND NOT EXISTS (
    SELECT FROM test_results r WHERE r.run_id = $2 AND r.suite_key = $3 AND r.os = $4 AND r.item = i.item)
ORDER BY i.position`, job.ID, job.RunID, job.SuiteKey, job.OS)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return p.finishParts(ctx, tx, job)
	}
	known, fallback, err := itemEstimates(ctx, tx, job)
	if err != nil {
		return err
	}
	// Keep one replacement for the unfinished items. Prefer its earliest estimated end.
	var best plannedPart
	var earliest int64
	for i, choice := range choices {
		planItems(items, known, fallback, choices[i:i+1])
		choice = choices[i]
		if end := choice.queued + choice.duration(); i == 0 || end < earliest {
			best, earliest = choice, end
		}
	}
	if err := insertPart(ctx, tx, job, best); err != nil {
		return err
	}
	p.kick()
	return recordRun(tx, job.RepositoryID, job.RunID)
}
