package testruns

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// commandLifetime is how long a test command waits for its runner.
const commandLifetime = time.Hour

var errPartBudgetPayload = errors.New("The test job settings exceed the link message limit.")
var errImportConsent = errors.New("The import test job no longer matches the approved settings.")

// runner is a machine with the role "Tests" as the choice of a runner sees it.
type runner struct {
	ID          string
	Name        string
	OS          string
	Arch        string
	Tools       map[string]string
	MemoryBytes uint64
	Processors  uint32
	Slots       uint32
}

// readRunners returns the approved machines with the role "Tests", in the order of their names.
func (p *Part) readRunners(ctx context.Context, q machines.Querier) ([]runner, error) {
	all, err := p.registry.List(ctx, q)
	if err != nil {
		return nil, err
	}
	var runners []runner
	for _, machine := range all {
		if machine.Approval != machines.ApprovalApproved || !machine.RunsTests {
			continue
		}
		runners = append(runners, runnerFor(machine))
	}
	slices.SortFunc(runners, func(a, b runner) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
	return runners, nil
}

func runnerFor(machine machines.Machine) runner {
	r := runner{ID: machine.ID, Name: machine.Name, Tools: map[string]string{}}
	var facts linkv1.Facts
	if proto.Unmarshal(machine.Facts, &facts) == nil {
		r.OS = legOS(facts.GetOs())
		r.Arch = facts.GetArch()
		r.MemoryBytes = facts.GetMemoryBytes()
		r.Processors = facts.GetCores()
	}
	r.Slots = machine.TestSlots
	if r.Slots == 0 {
		r.Slots = max(1, r.Processors)
	}
	if found := machine.TestToolsFound(); found != nil {
		for _, tool := range found.GetTools() {
			r.Tools[tool.GetName()] = tool.GetVersion()
		}
	}
	return r
}

// legOS is the operating system of a leg for the system that a runner reports.
func legOS(system string) string {
	switch strings.ToLower(system) {
	case "linux":
		return "linux"
	case "macos", "darwin":
		return "macos"
	}
	return strings.ToLower(system)
}

// unmetNeeds lists what the runner lacks for a leg of the suite (rule 37). A tool with a version
// needs a reported version that is equal or higher, compared number by number.
func unmetNeeds(suite Suite, os string, r runner) []need {
	var unmet []need
	if r.OS != os {
		unmet = append(unmet, need{Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_OS), Value: os})
	}
	if len(suite.Needs.Arch) > 0 && !slices.Contains(suite.Needs.Arch, r.Arch) {
		unmet = append(unmet, need{Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_ARCH), Value: strings.Join(suite.Needs.Arch, " or ")})
	}
	for _, tool := range suite.Needs.Tools {
		version, found := r.Tools[tool.Name]
		if !found || (tool.Version != "" && compareVersions(version, tool.Version) < 0) {
			unmet = append(unmet, need{Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_TOOL), Value: tool.Text()})
		}
	}
	if suite.Needs.MemoryGigabytes > 0 && r.MemoryBytes < uint64(suite.Needs.MemoryGigabytes)<<30 {
		unmet = append(unmet, need{Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_MEMORY), Value: strconv.FormatUint(uint64(suite.Needs.MemoryGigabytes), 10)})
	}
	if suite.Needs.Processors > 0 && r.Processors < suite.Needs.Processors {
		unmet = append(unmet, need{Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_PROCESSORS), Value: strconv.FormatUint(uint64(suite.Needs.Processors), 10)})
	}
	return unmet
}

// closestUnmet returns nil when a runner fits the leg, and otherwise the unmet needs of the runner
// that comes closest. Without any runner, the leg's operating system is unmet.
func closestUnmet(suite Suite, os string, runners []runner) []need {
	best := []need{{Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_OS), Value: os}}
	first := true
	for _, r := range runners {
		unmet := unmetNeeds(suite, os, r)
		if len(unmet) == 0 {
			return nil
		}
		if first || len(unmet) < len(best) {
			best, first = unmet, false
		}
	}
	return best
}

var versionNumber = regexp.MustCompile(`[0-9]+(\.[0-9]+)*`)

// compareVersions compares the first dotted number of a reported version, such as go1.22.3 or
// v20.11.0, with a needed version, number by number. A report without a number is lower.
func compareVersions(reported, needed string) int {
	found := versionNumber.FindString(reported)
	if found == "" {
		return -1
	}
	a, b := strings.Split(found, "."), strings.Split(needed, ".")
	for i := range max(len(a), len(b)) {
		var x, y int
		if i < len(a) {
			x, _ = strconv.Atoi(a[i])
		}
		if i < len(b) {
			y, _ = strconv.Atoi(b[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// queuedJob is a job that waits for its runner.
type queuedJob struct {
	ID, RunID, SuiteKey, OS, Kind string
	MachineID                     *string
	OfflineSince, MemoryWaitSince *time.Time
	Definition                    string
	WorkerBytes                   int64
}

// dispatch gives queued jobs to idle fitting runners that are online, one write for each job. The
// jobs of checks come before the jobs of full runs, and within a class the jobs keep the order of
// their runs' creation (rule 40). A started job is never stopped for another. A leg whose fitting
// runners stayed offline past the wait ends as "No machine fits" with the need "online" (rule 39).
func (p *Part) dispatch(ctx context.Context) error {
	var jobs []queuedJob
	var runners []runner
	busy := map[string]bool{}
	online := map[string]bool{}
	usage := map[string]*uint32{}

	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT j.id, j.run_id, j.suite_key, j.os, j.kind, j.machine_id, j.offline_since, j.memory_wait_since, r.definition, `+memoryEstimate+`
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
WHERE j.state = 'queued' AND r.finished_at IS NULL
ORDER BY r.class = 'full', r.created_at, r.id, j.created_at, j.id
LIMIT 200`)
		if err != nil {
			return err
		}
		jobs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[queuedJob])
		if err != nil || len(jobs) == 0 {
			return err
		}
		if runners, err = p.readRunners(ctx, tx); err != nil {
			return err
		}
		ids := make([]string, 0, len(runners))
		for _, r := range runners {
			ids = append(ids, r.ID)
		}
		presence, err := p.commands.Presence(ctx, tx, ids)
		if err != nil {
			return err
		}
		for id, seen := range presence {
			online[id] = seen.Held && seen.FactsReceived
			usage[id] = seen.CurrentMemoryPercent()
		}
		held, err := collectStrings(ctx, tx, `SELECT DISTINCT machine_id FROM test_jobs WHERE (state = 'sent' OR (stop_requested AND NOT stop_sent)) AND machine_id IS NOT NULL`)
		for _, id := range held {
			busy[id] = true
		}
		return err
	})
	if err != nil || len(jobs) == 0 {
		return err
	}
	definitions := map[string]Definition{}
	for _, job := range jobs {
		definition, ok := definitions[job.RunID]
		if !ok {
			definition, _ = ParseDefinition(job.Definition)
			definitions[job.RunID] = definition
		}
		suite, found := findSuite(definition, job.SuiteKey)
		if !found {
			if err := p.endJobLeg(ctx, job, legErrored, nil); err != nil {
				return err
			}
			continue
		}
		var fitting []runner
		for _, r := range runners {
			if (job.MachineID == nil || *job.MachineID == r.ID) && len(unmetNeeds(suite, job.OS, r)) == 0 {
				fitting = append(fitting, r)
			}
		}
		if len(fitting) == 0 {
			unmet := closestUnmet(suite, job.OS, runners)
			if job.MachineID != nil || len(unmet) == 0 {
				// The lister of a part lost its role or its fit: another runner prepares from scratch.
				if err := p.releaseJob(ctx, job.ID); err != nil {
					return err
				}
				continue
			}
			if err := p.endJobLeg(ctx, job, legNoMachineFits, unmet); err != nil {
				return err
			}
			continue
		}
		cost := uint64(job.WorkerBytes)
		slots := func(r runner) uint32 { return r.parallelism(suite, usage[r.ID], cost) }
		slices.SortStableFunc(fitting, func(a, b runner) int {
			return cmp.Compare(slots(b), slots(a))
		})
		// A planned part can lose headroom before dispatch. Allow another
		// compatible online runner to take it, forfeiting the warm checkout.
		if job.MachineID != nil && online[*job.MachineID] && slots(fitting[0]) == 0 {
			if slices.ContainsFunc(runners, func(r runner) bool {
				return online[r.ID] && !busy[r.ID] && slots(r) > 0 && len(unmetNeeds(suite, job.OS, r)) == 0
			}) {
				if err := p.releaseJob(ctx, job.ID); err != nil {
					return err
				}
				continue
			}
		}
		var anyOnline, queuedBehindWork, sent, limited bool
		for _, r := range fitting {
			if !online[r.ID] {
				continue
			}
			anyOnline = true
			if busy[r.ID] {
				queuedBehindWork = true
				continue
			}
			if slots(r) == 0 {
				continue
			}
			// The machine may change between the read and the locked send.
			// Do not count this attempt as a memory refusal.
			queuedBehindWork = true
			sent, limited, err = p.sendJob(ctx, job, suite, r.ID)
			if err != nil {
				return err
			}
			if limited {
				// The machine of the agent itself can still take it.
				continue
			}
			if sent {
				busy[r.ID] = true
			}
			break
		}
		if sent {
			continue
		}
		if anyOnline && !queuedBehindWork {
			gib := (workerFootprint(suite, cost) + (1 << 30) - 1) >> 30
			if err := p.waitForMemory(ctx, job, gib); err != nil {
				return err
			}
			continue
		}
		if job.MemoryWaitSince != nil {
			if err := p.clearMemoryWait(ctx, job); err != nil {
				return err
			}
		}
		if job.MachineID == nil {
			if err := p.updateOnlineWait(ctx, job, anyOnline); err != nil {
				return err
			}
		}
	}
	return nil
}

// Only continuous memory pressure counts against this deadline. Keep the
// timestamp across sweeps and restarts. Offline and busy time are separate.
func (p *Part) waitForMemory(ctx context.Context, job queuedJob, gib uint64) error {
	if job.MemoryWaitSince != nil {
		if time.Since(*job.MemoryWaitSince) >= p.limits.OnlineWait {
			return p.endJobLeg(ctx, job, legNoMachineFits, []need{{
				Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_MEMORY), Value: strconv.FormatUint(gib, 10),
			}})
		}
		return nil
	}
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
UPDATE test_jobs SET memory_wait_since = clock_timestamp(), memory_wait_gib = $2, offline_since = NULL
WHERE id = $1 AND state = 'queued' AND memory_wait_since IS NULL
    AND offline_since IS NOT DISTINCT FROM $3 AND machine_id IS NOT DISTINCT FROM $4`, job.ID, int64(gib), job.OfflineSince, job.MachineID)
		return err
	})
}

func (p *Part) clearMemoryWait(ctx context.Context, job queuedJob) error {
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
UPDATE test_jobs SET memory_wait_since = NULL, memory_wait_gib = NULL
WHERE id = $1 AND state = 'queued' AND memory_wait_since = $2`, job.ID, job.MemoryWaitSince)
		return err
	})
}

// A busy fitting runner ends an unassigned job's outage. Only start another
// wait when all fitting runners go offline again, regardless of the queue age.
func (p *Part) updateOnlineWait(ctx context.Context, job queuedJob, anyOnline bool) error {
	if !anyOnline && job.OfflineSince != nil {
		if time.Since(*job.OfflineSince) >= p.limits.OnlineWait {
			return p.endJobLeg(ctx, job, legNoMachineFits, onlineNeed())
		}
		return nil
	}
	if anyOnline && job.OfflineSince == nil {
		return nil
	}
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
UPDATE test_jobs SET offline_since = CASE WHEN $2 THEN NULL ELSE clock_timestamp() END
WHERE id = $1 AND state = 'queued' AND machine_id IS NULL AND offline_since IS NOT DISTINCT FROM $3 AND memory_wait_since IS NULL`,
			job.ID, anyOnline, job.OfflineSince)
		return err
	})
}

func onlineNeed() []need {
	return []need{{Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_ONLINE), Value: "online"}}
}

func findSuite(definition Definition, key string) (Suite, bool) {
	for _, suite := range definition.Suites {
		if suite.Key == key {
			return suite, true
		}
	}
	return Suite{}, false
}

// endJobLeg ends the leg of a queued job with a state of its own.
func (p *Part) endJobLeg(ctx context.Context, job queuedJob, state string, unmet []need) error {
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		open, err := lockRun(ctx, tx, job.RunID)
		if err != nil || !open {
			return err
		}
		var queued bool
		// A concurrent pass may have cleared or restarted the wait since dispatch read it.
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM test_jobs WHERE id = $1 AND state = 'queued'
    AND offline_since IS NOT DISTINCT FROM $2 AND memory_wait_since IS NOT DISTINCT FROM $3 FOR UPDATE)`, job.ID, job.OfflineSince, job.MemoryWaitSince).Scan(&queued); err != nil || !queued {
			return err
		}
		if job.Kind == "part" && state == legNoMachineFits {
			var repositoryID string
			if err := tx.QueryRow(ctx, `SELECT repository_id FROM test_runs WHERE id = $1`, job.RunID).Scan(&repositoryID); err != nil {
				return err
			}
			return p.partHasNoRunner(ctx, tx, sentJob{ID: job.ID, RunID: job.RunID, SuiteKey: job.SuiteKey,
				OS: job.OS, RepositoryID: repositoryID}, unmet)
		}
		return p.endLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, state, unmet)
	})
}

// releaseJob lets any fitting runner take a queued part whose lister cannot.
// Its original queue time can predate the wait for another runner.
func (p *Part) releaseJob(ctx context.Context, jobID string) error {
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
UPDATE test_jobs SET machine_id = NULL, list_job_id = NULL, offline_since = clock_timestamp(), memory_wait_since = NULL, memory_wait_gib = NULL
WHERE id = $1 AND state = 'queued' AND machine_id IS NOT NULL`, jobID)
		return err
	})
}

// sendJob stores the commands of a job for its runner in a write that holds the runner's lock. It
// reports sent as false when the job or the runner changed since the read, and limited when the workflow
// run of the agent has no room for it.
func (p *Part) sendJob(ctx context.Context, job queuedJob, suite Suite, machineID string) (sent, limited bool, err error) {
	err = p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		sent, limited = false, false
		machine, err := p.registry.Lock(ctx, tx, machineID)
		if errors.Is(err, machines.ErrNoMachine) || (err == nil && (!machine.RunsTests || machine.Approval != machines.ApprovalApproved)) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(unmetNeeds(suite, job.OS, runnerFor(machine))) != 0 {
			return nil
		}
		presence, err := p.commands.Presence(ctx, tx, []string{machineID})
		if err != nil || !presence[machineID].Held || !presence[machineID].FactsReceived {
			return err
		}
		takes, waitsFor, over, err := p.roomFor(ctx, tx, job, machineID)
		if err != nil {
			return err
		}
		open, err := lockRun(ctx, tx, job.RunID)
		if err != nil || !open {
			return err
		}
		if over {
			return p.stopRun(ctx, tx, job.RunID, waitsFor)
		}
		if waitsFor != "" {
			limited = true
			return noteWait(ctx, tx, job.RunID, waitsFor)
		}
		// A delivery failure can race the gap between sendStops and dispatch. The
		// previous attempt's stop must be ahead of any retry in this runner's queue.
		var queued, held bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM test_jobs WHERE id = $1 AND state = 'queued' AND (machine_id IS NULL OR machine_id = $2)),
       EXISTS (SELECT FROM test_jobs WHERE machine_id = $2 AND (state = 'sent' OR (stop_requested AND NOT stop_sent)))`, job.ID, machineID).Scan(&queued, &held); err != nil {
			return err
		}
		if !queued || held {
			return nil
		}
		cost, err := workerBytes(ctx, tx, job.ID)
		if err != nil {
			return err
		}
		used := presence[machineID].CurrentMemoryPercent()
		slots := runnerFor(machine).parallelism(suite, used, cost)
		if slots == 0 {
			return nil
		}
		commands, err := p.jobCommands(ctx, tx, job.ID, slots)
		if errors.Is(err, errPartBudgetPayload) || errors.Is(err, errImportConsent) {
			if _, err := tx.Exec(ctx, `UPDATE test_jobs SET state = 'errored', output = $2, ended_at = clock_timestamp()
WHERE id = $1`, job.ID, err.Error()); err != nil {
				return err
			}
			var repositoryID string
			if err := tx.QueryRow(ctx, `SELECT repository_id FROM test_runs WHERE id = $1`, job.RunID).Scan(&repositoryID); err != nil {
				return err
			}
			return p.finishParts(ctx, tx, sentJob{RunID: job.RunID, SuiteKey: job.SuiteKey, OS: job.OS, RepositoryID: repositoryID})
		}
		if err != nil {
			return err
		}
		// Every page of a part carries the same budget. Save it with the dispatch.
		var testBudgetMS *uint32
		if part := commands[0].GetRunTestPart(); part != nil {
			testBudgetMS = &part.TestBudgetMilliseconds
			for _, exception := range part.GetExceptions() {
				if _, err := tx.Exec(ctx, `UPDATE test_part_items SET dispatch_budget_ms = $3 WHERE job_id = $1 AND item = $2`,
					job.ID, exception.GetItem(), exception.GetBudgetMilliseconds()); err != nil {
					return err
				}
			}
		}
		for _, command := range commands {
			if _, err := p.commands.EnqueueCommand(ctx, tx, machineID, command, commandLifetime); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'sent', machine_id = $2, sent_at = clock_timestamp(), offline_since = NULL, memory_wait_since = NULL, memory_wait_gib = NULL, dispatch_test_budget_ms = $3
WHERE id = $1`, job.ID, machineID, testBudgetMS); err != nil {
			return err
		}
		legState := legListing
		if job.Kind == "part" {
			legState = legRunning
		}
		var repositoryID string
		if err := tx.QueryRow(ctx, `
UPDATE test_runs SET state = 'running', started_at = coalesce(started_at, clock_timestamp()), waits_for = ''
WHERE id = $1 RETURNING repository_id`, job.RunID).Scan(&repositoryID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE test_legs SET state = $4 WHERE run_id = $1 AND suite_key = $2 AND os = $3 AND state IN ('waiting', 'listing')`,
			job.RunID, job.SuiteKey, job.OS, legState); err != nil {
			return err
		}
		for _, work := range takes {
			if err := p.workflows.HoldWork(ctx, tx, work); err != nil {
				return err
			}
		}
		slog.InfoContext(ctx, "test_job_sent", "job_id", job.ID, "kind", job.Kind, "machine_id", machineID, "workers", slots, "memory_known", used != nil)
		sent = true
		return recordRun(tx, repositoryID, job.RunID)
	})
	return sent, limited, err
}

// roomFor is the last check before a machine gets a job, in the write that sends it. over is true when the
// test run has no use any more, for the reason waitsFor. That holds for every job, also for one that no limit
// counts. Otherwise waitsFor is the limit that leaves no room now, and takes is what the job takes of the
// limits of the agent's workflow run: its test run counts once, and a job counts when the machine is not the
// agent's own. A proof of the server's own, which runs after the tests of an agent, counts only as a job on
// another machine.
func (p *Part) roomFor(ctx context.Context, tx *store.Tx, job queuedJob, machineID string) (takes []workflow.Work, waitsFor string, over bool, err error) {
	if p.workflows == nil {
		return nil, "", false, nil
	}
	var agentMachine string
	var proof bool
	asked := workflow.Asked{Resource: workflow.ResourceTest}
	if err := tx.QueryRow(ctx, `
SELECT coalesce(p.id, r.id), coalesce(p.agent_machine_id, r.agent_machine_id, ''), p.id IS NOT NULL, r.started_at IS NOT NULL
FROM test_runs r LEFT JOIN test_mutations m ON m.run_id = r.id LEFT JOIN test_runs p ON p.id = m.parent_id WHERE r.id = $1`, job.RunID).
		Scan(&asked.Holder, &agentMachine, &proof, &asked.Sent); err != nil {
		return nil, "", false, err
	}
	if waitsFor, err = p.workflows.StillUseless(ctx, tx, asked); err != nil || waitsFor != "" {
		return nil, waitsFor, true, err
	}
	if !proof {
		takes = append(takes, workflow.Work{Resource: workflow.ResourceTest, Holder: job.RunID, Asked: asked})
	}
	if machineID != agentMachine {
		takes = append(takes, workflow.Work{Resource: workflow.ResourceRequest, Holder: job.ID, Asked: asked})
	}
	for _, work := range takes {
		if waitsFor, err = p.workflows.RoomForWork(ctx, tx, work); err != nil || waitsFor != "" {
			return nil, waitsFor, false, err
		}
	}
	return takes, "", false, nil
}

// noteWait shows on a run what holds back its next job.
func noteWait(ctx context.Context, tx *store.Tx, runID, reason string) error {
	var repositoryID string
	err := tx.QueryRow(ctx, "UPDATE test_runs SET waits_for = $2 WHERE id = $1 AND waits_for <> $2 RETURNING repository_id", runID, reason).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return recordRun(tx, repositoryID, runID)
}

// jobCommands builds the commands of a job: one ListTests, or the pages of a RunTestPart with
// its assigned items, each page within the link limit.
func (p *Part) jobCommands(ctx context.Context, tx *store.Tx, jobID string, slots uint32) ([]*linkv1.Command, error) {
	var runID, suiteKey, os, kind, treeID, definition, repositoryID string
	var consent *string
	var listJobID *string
	var sourceBytes int64
	var digest []byte
	var scope int32
	var changedKnown bool
	var changed []string
	err := tx.QueryRow(ctx, `
SELECT j.run_id, j.suite_key, j.os, j.kind, j.list_job_id, r.tree_id, r.source_bytes, r.source_sha256, r.definition,
       r.scope, r.changed_paths_known, r.changed_paths, r.repository_id,
 CASE WHEN o.run_id=r.id AND o.testing='baseline' AND o.test_definition=r.definition THEN p.import_extras
      WHEN p.import_request_id IS NOT NULL OR o.run_id=r.id THEN '' ELSE NULL END
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
 LEFT JOIN projects p ON p.id=r.project_id LEFT JOIN import_options o ON o.project_id=p.id
 WHERE j.id = $1`, jobID).Scan(&runID, &suiteKey, &os, &kind,
		&listJobID, &treeID, &sourceBytes, &digest, &definition, &scope, &changedKnown, &changed, &repositoryID, &consent)
	if err != nil {
		return nil, err
	}
	parsed, err := ParseDefinition(definition)
	if err != nil {
		return nil, err
	}
	suite, _ := findSuite(parsed, suiteKey)
	var selection *lgtmv1.ImportExtras
	selectionBytes := 0
	if consent != nil {
		extras, err := importscope.DecodeExtras(*consent)
		if err != nil || !confirmedDefinition(extras, definition) || !slices.Contains(extras.Suites, suiteKey) {
			return nil, errImportConsent
		}
		selection = &lgtmv1.ImportExtras{Suites: extras.Suites, TestDefinitionSha256: extras.TestDefinitionSha256}
		for _, cell := range extras.Cells {
			if cell.Part == lgtmv1.ImportPart_IMPORT_PART_TESTS {
				selection.Cells = append(selection.Cells, cell)
			}
		}
		selectionBytes = proto.Size(selection) + 5
		if len(definition)+selectionBytes > 47<<10 {
			return nil, errPartBudgetPayload
		}
	} else {
		definition, err = testdefinition.RunnerText(definition)
		if err != nil {
			return nil, err
		}
	}
	if kind == "list" {
		if len(suite.Index) > 0 || scope == int32(linkv1.TestScope_TEST_SCOPE_ALL) {
			// The server filters the entire catalog against its own selection.
			scope, changedKnown, changed = int32(linkv1.TestScope_TEST_SCOPE_ALL), false, nil
		} else if changedKnown {
			changed = suite.MatchingPaths(changed)
		}
		return []*linkv1.Command{{Action: &linkv1.Command_ListTests{ListTests: &linkv1.ListTests{
			MaxParallel: slots, RunId: runID, JobId: jobID, SuiteKey: suiteKey, Os: os, TreeId: treeID, SourceBytes: uint64(sourceBytes),
			SourceSha256: digest, Definition: definition, ImportSelection: selection, Scope: linkv1.TestScope(scope),
			ChangedPathsKnown: changedKnown, ChangedPaths: changed,
		}}}}, nil
	}
	items, err := collectStrings(ctx, tx, `
SELECT i.item FROM test_part_items i JOIN test_jobs j ON j.id = i.job_id
WHERE i.job_id = $1 AND NOT EXISTS (
    SELECT FROM test_results r WHERE r.run_id = j.run_id AND r.suite_key = j.suite_key AND r.os = j.os
    AND r.item = i.item)
ORDER BY i.position`, jobID)
	if err != nil {
		return nil, err
	}
	budget, err := readBudget(ctx, tx, repositoryID, suite)
	if err != nil {
		return nil, err
	}
	var exceptions []*linkv1.TestBudgetException
	exceptionBytes := 0
	for _, item := range items {
		if seconds, found := budget.Exceptions[item]; found {
			exception := &linkv1.TestBudgetException{Item: item, BudgetMilliseconds: seconds * 1000}
			exceptions = append(exceptions, exception)
			exceptionBytes += proto.Size(exception) + 4
		}
	}
	// The command envelope, identifiers and source digest leave room for 47 KiB of payload.
	room := min(link.TestPageLimit, (47<<10)-len(definition)-exceptionBytes-selectionBytes)
	if room < link.TestItemLimit+4 {
		return nil, errPartBudgetPayload
	}
	pages := pageItems(items, room)
	commands := make([]*linkv1.Command, 0, len(pages))
	for i, page := range pages {
		commands = append(commands, &linkv1.Command{Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{
			MaxParallel: slots, RunId: runID, JobId: jobID, ListJobId: listJobID, SuiteKey: suiteKey, Os: os, TreeId: treeID,
			SourceBytes: uint64(sourceBytes), SourceSha256: digest, Definition: definition, ImportSelection: selection,
			Page: uint32(i), Pages: uint32(len(pages)), Items: page,
			// The runner runs a part's failed items alone again after its pool. solo_rerun marks only
			// a part that is such a rerun (rule 56).
			TestBudgetMilliseconds: budget.TestSeconds * 1000, Exceptions: exceptions,
		}}})
	}
	return commands, nil
}

// pageItems splits items into pages within the remaining command space. At least one page is made.
func pageItems(items []string, pageBytes int) [][]string {
	var pages [][]string
	var page []string
	size := 0
	for _, item := range items {
		itemBytes := 1 + protowire.SizeBytes(len(item))
		if size+itemBytes > pageBytes && len(page) > 0 {
			pages = append(pages, page)
			page, size = nil, 0
		}
		page = append(page, item)
		size += itemBytes
	}
	if len(page) > 0 || len(pages) == 0 {
		pages = append(pages, page)
	}
	return pages
}

// stopUseless stops the test runs whose agent's workflow run was stopped or lost its approval, and the
// proofs that belong to them. A queued job ends at once. A job that a runner has keeps its place in the
// workflow run until the runner reports its end.
func (p *Part) stopUseless(ctx context.Context) error {
	if p.workflows == nil {
		return nil
	}
	reasons := map[string]string{}
	if err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT r.id, coalesce(p.id, r.id), r.started_at IS NOT NULL FROM test_runs r LEFT JOIN test_mutations m ON m.run_id = r.id LEFT JOIN test_runs p ON p.id = m.parent_id
WHERE r.finished_at IS NULL AND coalesce(p.agent_id, r.agent_id) IS NOT NULL AND (r.packing_machine_id IS NOT NULL
    OR EXISTS (SELECT FROM test_jobs j WHERE j.run_id = r.id AND (j.state = 'queued' OR j.state = 'sent' AND NOT j.stop_requested)))`)
		if err != nil {
			return err
		}
		type asked struct {
			RunID, Asked string
			Begun        bool
		}
		runs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[asked])
		if err != nil {
			return err
		}
		for _, r := range runs {
			reason, err := workflow.Useless(ctx, tx, workflow.Asked{Resource: workflow.ResourceTest, Holder: r.Asked, Sent: r.Begun})
			if err != nil {
				return err
			}
			if reason != "" {
				reasons[r.RunID] = reason
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for id, reason := range reasons {
		if err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return p.stopRun(ctx, tx, id, reason) }); err != nil {
			return err
		}
	}
	return nil
}

// sendStops sends StopTestJob to the runners of stopped jobs, one write for each runner.
func (p *Part) sendStops(ctx context.Context) error {
	type stop struct{ JobID, MachineID string }
	var stops []stop
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT j.id, j.machine_id FROM test_jobs j JOIN machines m ON m.id = j.machine_id
WHERE j.stop_requested AND NOT j.stop_sent AND m.approval = 'approved' LIMIT 100`)
		if err != nil {
			return err
		}
		stops, err = pgx.CollectRows(rows, pgx.RowToStructByPos[stop])
		return err
	})
	if err != nil {
		return err
	}
	for _, s := range stops {
		err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			// Revoking Tests must not prevent cleanup. Keep approval and the
			// machine lock as prerequisites, including when retrying a stop.
			machine, err := p.registry.Lock(ctx, tx, s.MachineID)
			if errors.Is(err, machines.ErrNoMachine) || (err == nil && machine.Approval != machines.ApprovalApproved) {
				return nil
			}
			if err != nil {
				return err
			}
			var pending bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM test_jobs WHERE id = $1 AND stop_requested AND NOT stop_sent)`,
				s.JobID).Scan(&pending); err != nil || !pending {
				return err
			}
			if _, err := p.commands.EnqueueCommand(ctx, tx, s.MachineID, &linkv1.Command{Action: &linkv1.Command_StopTestJob{
				StopTestJob: &linkv1.StopTestJob{JobId: s.JobID},
			}}, commandLifetime); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE test_jobs SET stop_sent = true WHERE id = $1`, s.JobID)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
