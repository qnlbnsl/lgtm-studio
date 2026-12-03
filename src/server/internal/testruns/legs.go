package testruns

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// commandLifetime is how long a test command waits for its runner.
const commandLifetime = time.Hour

// runner is a machine with the role "Tests" as the choice of a runner sees it.
type runner struct {
	ID          string
	Name        string
	OS          string
	Arch        string
	Tools       map[string]string
	MemoryBytes uint64
	Processors  uint32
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
		r := runner{ID: machine.ID, Name: machine.Name, Tools: map[string]string{}}
		var facts linkv1.Facts
		if proto.Unmarshal(machine.Facts, &facts) == nil {
			r.OS = legOS(facts.GetOs())
			r.Arch = facts.GetArch()
			r.MemoryBytes = facts.GetMemoryBytes()
			r.Processors = facts.GetCores()
		}
		if found := machine.TestToolsFound(); found != nil {
			for _, tool := range found.GetTools() {
				r.Tools[tool.GetName()] = tool.GetVersion()
			}
		}
		runners = append(runners, r)
	}
	slices.SortFunc(runners, func(a, b runner) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
	return runners, nil
}

// legOS is the operating system of a leg for the system that a client reports.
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
	CreatedAt                     time.Time
	Definition                    string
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
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT j.id, j.run_id, j.suite_key, j.os, j.kind, j.machine_id, j.created_at, r.definition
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
		}
		held, err := collectStrings(ctx, tx, `SELECT DISTINCT machine_id FROM test_jobs WHERE state = 'sent' AND machine_id IS NOT NULL`)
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
		anyOnline := false
		for _, r := range fitting {
			if !online[r.ID] {
				continue
			}
			anyOnline = true
			if busy[r.ID] {
				continue
			}
			sent, err := p.sendJob(ctx, job, r.ID)
			if err != nil {
				return err
			}
			if sent {
				busy[r.ID] = true
			}
			break
		}
		if !anyOnline && job.Kind == "list" && time.Since(job.CreatedAt) >= p.limits.OnlineWait {
			if err := p.endJobLeg(ctx, job, legNoMachineFits,
				[]need{{Kind: int32(lgtmv1.TestNeedKind_TEST_NEED_KIND_ONLINE), Value: "online"}}); err != nil {
				return err
			}
		}
	}
	return nil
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
		var queued bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM test_jobs WHERE id = $1 AND state = 'queued')`, job.ID).Scan(&queued); err != nil || !queued {
			return err
		}
		return p.endLeg(ctx, tx, job.RunID, job.SuiteKey, job.OS, state, unmet)
	})
}

// releaseJob lets any fitting runner take a queued part whose lister cannot.
func (p *Part) releaseJob(ctx context.Context, jobID string) error {
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE test_jobs SET machine_id = NULL, list_job_id = NULL WHERE id = $1 AND state = 'queued'`, jobID)
		return err
	})
}

// sendJob stores the commands of a job for its runner in a write that holds the runner's lock. It
// reports false when the job or the runner changed since the read.
func (p *Part) sendJob(ctx context.Context, job queuedJob, machineID string) (bool, error) {
	sent := false
	err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		sent = false
		if _, err := p.registry.Lock(ctx, tx, machineID); err != nil {
			if errors.Is(err, machines.ErrNoMachine) {
				return nil
			}
			return err
		}
		var queued, held bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM test_jobs WHERE id = $1 AND state = 'queued'),
       EXISTS (SELECT FROM test_jobs WHERE machine_id = $2 AND state = 'sent')`, job.ID, machineID).Scan(&queued, &held); err != nil {
			return err
		}
		if !queued || held {
			return nil
		}
		commands, err := p.jobCommands(ctx, tx, job.ID)
		if err != nil {
			return err
		}
		for _, command := range commands {
			if _, err := p.commands.EnqueueCommand(ctx, tx, machineID, command, commandLifetime); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'sent', machine_id = $2, sent_at = clock_timestamp() WHERE id = $1`, job.ID, machineID); err != nil {
			return err
		}
		legState := legListing
		if job.Kind == "part" {
			legState = legRunning
		}
		var repositoryID string
		if err := tx.QueryRow(ctx, `
UPDATE test_runs SET state = 'running', started_at = coalesce(started_at, clock_timestamp())
WHERE id = $1 RETURNING repository_id`, job.RunID).Scan(&repositoryID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE test_legs SET state = $4 WHERE run_id = $1 AND suite_key = $2 AND os = $3 AND state IN ('waiting', 'listing')`,
			job.RunID, job.SuiteKey, job.OS, legState); err != nil {
			return err
		}
		sent = true
		return recordRun(tx, repositoryID, job.RunID)
	})
	return sent, err
}

// jobCommands builds the commands of a job: one ListTests, or the pages of a RunTestPart with
// every listed item, each page at most 40 KiB of items.
func (p *Part) jobCommands(ctx context.Context, tx *store.Tx, jobID string) ([]*linkv1.Command, error) {
	var runID, suiteKey, os, kind, treeID, definition, repositoryID string
	var listJobID *string
	var sourceBytes int64
	var digest []byte
	var scope int32
	var changedKnown bool
	var changed []string
	err := tx.QueryRow(ctx, `
SELECT j.run_id, j.suite_key, j.os, j.kind, j.list_job_id, r.tree_id, r.source_bytes, r.source_sha256, r.definition,
       r.scope, r.changed_paths_known, r.changed_paths, r.repository_id
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id WHERE j.id = $1`, jobID).Scan(&runID, &suiteKey, &os, &kind,
		&listJobID, &treeID, &sourceBytes, &digest, &definition, &scope, &changedKnown, &changed, &repositoryID)
	if err != nil {
		return nil, err
	}
	if kind == "list" {
		return []*linkv1.Command{{Action: &linkv1.Command_ListTests{ListTests: &linkv1.ListTests{
			RunId: runID, JobId: jobID, SuiteKey: suiteKey, Os: os, TreeId: treeID, SourceBytes: uint64(sourceBytes),
			SourceSha256: digest, Definition: definition, Scope: linkv1.TestScope(scope),
			ChangedPathsKnown: changedKnown, ChangedPaths: changed,
		}}}}, nil
	}
	items, err := collectStrings(ctx, tx, `
SELECT i.item FROM test_listed_items i JOIN test_jobs j ON j.list_job_id = i.job_id
WHERE j.id = $1 ORDER BY i.item`, jobID)
	if err != nil {
		return nil, err
	}
	if listJobID == nil {
		// A part whose lister went away names the items of the leg's list.
		items, err = collectStrings(ctx, tx, `
SELECT i.item FROM test_listed_items i JOIN test_jobs l ON l.id = i.job_id
WHERE l.run_id = $1 AND l.suite_key = $2 AND l.os = $3 AND l.kind = 'list' ORDER BY i.item`, runID, suiteKey, os)
		if err != nil {
			return nil, err
		}
	}
	budget, err := readBudget(ctx, tx, repositoryID, suiteKey)
	if err != nil {
		return nil, err
	}
	var exceptions []*linkv1.TestBudgetException
	for item, seconds := range budget.Exceptions {
		exceptions = append(exceptions, &linkv1.TestBudgetException{Item: item, BudgetMilliseconds: seconds * 1000})
	}
	slices.SortFunc(exceptions, func(a, b *linkv1.TestBudgetException) int { return strings.Compare(a.Item, b.Item) })
	pages := pageItems(items)
	commands := make([]*linkv1.Command, 0, len(pages))
	for i, page := range pages {
		commands = append(commands, &linkv1.Command{Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{
			RunId: runID, JobId: jobID, ListJobId: listJobID, SuiteKey: suiteKey, Os: os, TreeId: treeID,
			SourceBytes: uint64(sourceBytes), SourceSha256: digest, Definition: definition,
			Page: uint32(i), Pages: uint32(len(pages)), Items: page,
			TestBudgetMilliseconds: budget.TestSeconds * 1000, Exceptions: exceptions,
		}}})
	}
	return commands, nil
}

// pageItems splits items into pages of at most 40 KiB of items, less room for the other fields of
// a command, which hold the definition of up to 16 KiB. At least one page is made.
func pageItems(items []string) [][]string {
	const pageBytes = link.TestPageLimit - 16<<10 - 4<<10
	var pages [][]string
	var page []string
	size := 0
	for _, item := range items {
		if size+len(item)+4 > pageBytes && len(page) > 0 {
			pages = append(pages, page)
			page, size = nil, 0
		}
		page = append(page, item)
		size += len(item) + 4
	}
	if len(page) > 0 || len(pages) == 0 {
		pages = append(pages, page)
	}
	return pages
}

// sendStops sends StopTestJob to the runners of stopped jobs, one write for each runner.
func (p *Part) sendStops(ctx context.Context) error {
	type stop struct{ JobID, MachineID string }
	var stops []stop
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT id, machine_id FROM test_jobs WHERE stop_requested AND NOT stop_sent AND machine_id IS NOT NULL LIMIT 100`)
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
			if _, err := p.registry.Lock(ctx, tx, s.MachineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
				return err
			} else if err == nil {
				if _, err := p.commands.EnqueueCommand(ctx, tx, s.MachineID, &linkv1.Command{Action: &linkv1.Command_StopTestJob{
					StopTestJob: &linkv1.StopTestJob{JobId: s.JobID},
				}}, commandLifetime); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, `UPDATE test_jobs SET stop_sent = true WHERE id = $1`, s.JobID)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
