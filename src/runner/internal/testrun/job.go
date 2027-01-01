package testrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
)

// The limits of the reports of a job.
const (
	// pageLimit bounds the items of one TestsListed and the results of one TestResults.
	pageLimit = 40 << 10
	// resultFlushEvery sends the results gathered so far, so that the website shows progress.
	resultFlushEvery = 2 * time.Second
)

const (
	faultNone        = linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED
	faultPrepare     = linkv1.TestJobFault_TEST_JOB_FAULT_PREPARE_FAILED
	faultSource      = linkv1.TestJobFault_TEST_JOB_FAULT_SOURCE_UNAVAILABLE
	faultToolMissing = linkv1.TestJobFault_TEST_JOB_FAULT_TOOL_MISSING
	faultDefinition  = linkv1.TestJobFault_TEST_JOB_FAULT_DEFINITION_INVALID
	faultStopped     = linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED
	faultOther       = linkv1.TestJobFault_TEST_JOB_FAULT_OTHER
)

// jobSpec is what a command asks of a job.
type jobSpec struct {
	importApproval string
	id, runID      string
	list           bool
	suiteKey       string
	os             string
	treeID         string
	size           uint64
	digest         []byte
	definition     string
	page           uint32
	pages          uint32
	items          []string
	budgets        budgets
	// listJobID names the list whose prepared folder a part may take (rule 52).
	listJobID string
	// scope, changedKnown and changedPaths select the items of a list (rules 54 and 55).
	scope        linkv1.TestScope
	changedKnown bool
	changedPaths []string
	// soloRerun says that the part runs failed items alone again (rule 56).
	soloRerun   bool
	maxParallel uint32
}

func jobSpecOf(cmd *linkv1.Command) (jobSpec, bool) {
	switch {
	case cmd.GetListTests() != nil:
		c := cmd.GetListTests()
		approval, ok := importApproval(c.ImportSelection, c.Definition, c.SuiteKey)
		if !ok || approval != "" && c.Scope != linkv1.TestScope_TEST_SCOPE_ALL {
			return jobSpec{}, false
		}
		return jobSpec{
			importApproval: approval,
			id:             c.GetJobId(), runID: c.GetRunId(), list: true, suiteKey: c.GetSuiteKey(), os: c.GetOs(),
			treeID: c.GetTreeId(), size: c.GetSourceBytes(), digest: c.GetSourceSha256(), definition: c.GetDefinition(),
			maxParallel: c.GetMaxParallel(), pages: 1, scope: c.GetScope(), changedKnown: c.GetChangedPathsKnown(), changedPaths: c.GetChangedPaths(),
		}, true
	case cmd.GetRunTestPart() != nil:
		c := cmd.GetRunTestPart()
		approval, ok := importApproval(c.ImportSelection, c.Definition, c.SuiteKey)
		if !ok || c.GetPages() == 0 || c.GetPage() >= c.GetPages() {
			return jobSpec{}, false
		}
		return jobSpec{
			importApproval: approval,
			id:             c.GetJobId(), runID: c.GetRunId(), suiteKey: c.GetSuiteKey(), os: c.GetOs(),
			treeID: c.GetTreeId(), size: c.GetSourceBytes(), digest: c.GetSourceSha256(), definition: c.GetDefinition(),
			maxParallel: c.GetMaxParallel(), page: c.GetPage(), pages: c.GetPages(), items: c.GetItems(),
			budgets:   newBudgets(c.GetTestBudgetMilliseconds(), c.GetExceptions(), 0),
			listJobID: c.GetListJobId(), soloRerun: c.GetSoloRerun(),
		}, true
	}
	return jobSpec{}, false
}

// job is one list or part that the runner holds. The runner's lock guards its pages and started.
type job struct {
	r     *Runner
	id    string
	spec  jobSpec
	slots int
	pages map[uint32][]string

	started bool
	ctx     context.Context
	cancel  context.CancelFunc
	stopped atomic.Bool

	// results counts the results that the job reported.
	results                atomic.Uint32
	active, peakWorkers    atomic.Uint32
	peakBytes, commandPeak uint64
	// listed says that a list job reported its items.
	listed atomic.Bool
	// handover is the prepared folder that a list job keeps for its part.
	handover *prepared
}

func newJob(r *Runner, spec jobSpec, slots int) *job {
	if spec.maxParallel > 0 && spec.maxParallel < uint32(slots) {
		slots = int(spec.maxParallel)
	}
	ctx, cancel := context.WithCancel(r.ctx)
	j := &job{r: r, id: spec.id, spec: spec, slots: slots, ctx: ctx, cancel: cancel, pages: make(map[uint32][]string)}
	j.spec.budgets.minimum = r.opts.StopMinimum
	if spec.list {
		j.spec.budgets = newBudgets(0, nil, r.opts.StopMinimum)
	}
	j.pages[spec.page] = spec.items
	return j
}

// addPage takes another page of a part. The page must belong to the same part.
func (j *job) addPage(spec jobSpec) bool {
	if spec.importApproval != j.spec.importApproval || spec.maxParallel != j.spec.maxParallel || spec.pages != j.spec.pages || spec.treeID != j.spec.treeID || spec.suiteKey != j.spec.suiteKey {
		return false
	}
	if _, ok := j.pages[spec.page]; !ok {
		j.pages[spec.page] = spec.items
	}
	return true
}

func (j *job) complete() bool { return uint32(len(j.pages)) == j.spec.pages }

func (j *job) stop() {
	j.stopped.Store(true)
	j.cancel()
}

// items returns the items of a part's pages in their order.
func (j *job) items() []string {
	var items []string
	for page := range j.spec.pages {
		items = append(items, j.pages[page]...)
	}
	return items
}

// run carries out the job and reports its end. It returns whether its end was reported.
func (j *job) run() bool {
	defer j.cancel()
	started := time.Now()
	fault, output, prepared := j.work(started)
	if j.stopped.Load() {
		fault, output = faultStopped, ""
	}
	// The runner takes its next job while this one reports its end.
	j.r.release(j)
	return j.endWith(fault, output, started, prepared)
}

// work fetches, prepares, lists and runs. It returns the fault of the job, the output that
// explains it, and when preparing ended.
func (j *job) work(started time.Time) (linkv1.TestJobFault, string, time.Time) {
	r := j.r
	ctx := j.ctx
	// The lister's own part takes the folder that its list prepared (rule 52).
	if kept := r.takeKept(j.spec); kept != nil {
		defer kept.release()
		defer j.measure(kept)
		return j.runPrepared(kept, started)
	}
	if j.spec.os != r.opts.OS {
		return j.listFault(faultOther, fmt.Sprintf("This runner runs %s, and the leg is %s.", r.opts.OS, j.spec.os), started)
	}
	parse := parseJobDefinition
	if j.spec.importApproval != "" {
		parse = parseImportDefinition
	}
	definition, err := parse(j.spec.definition)
	if err != nil {
		return j.listFault(faultDefinition, err.Error(), started)
	}
	suite, err := definition.suite(j.spec.suiteKey)
	if err != nil {
		return j.listFault(faultDefinition, "The definition has no suite "+j.spec.suiteKey+".", started)
	}
	kind := jobKind(suite)
	if k, ok := kind.(*goKind); ok && j.spec.importApproval != "" {
		k.imported = true
	}
	if kind == nil {
		return j.listFault(faultDefinition, "This runner cannot run the kind "+suite.Kind+".", started)
	}
	// A leg whose paths match no change is not affected, and is not prepared (rule 55).
	changes := changesOf(j.spec)
	if changes != nil && len(changes.matching(suite)) == 0 {
		if !j.reportListed(nil, time.Since(started)) {
			return faultOther, "", time.Now()
		}
		return faultNone, "", time.Now()
	}
	ws := newPrepared(r, j.spec)
	defer func() {
		if j.handover != ws {
			ws.release()
		}
	}()
	cache := &sourceCache{dir: r.folder("sources"), limit: sourceCacheLimit, fetch: r.opts.Fetch}
	archive, err := cache.get(ctx, j.id, j.spec.treeID, j.spec.size, j.spec.digest)
	if err != nil {
		return j.listFault(faultSource, err.Error(), started)
	}
	folders, err := newPartFolders(r.folder("parts", j.id))
	if err != nil {
		return j.listFault(faultOther, "The folder of the part could not be made.", started)
	}
	ws.folders = folders
	if err := unpack(archive, folders.source); err != nil {
		return j.listFault(faultSource, err.Error(), started)
	}

	// Resolve on the machine running this part, before starting services or
	// running repository code. A kept list passes its selection to its part.
	selection, err := devenv.ResolveForTest(ctx, folders.source, r.opts.SystemEnv, suite.toolNeeds(),
		devenv.Options{StateDir: r.opts.StateDir, DisableInstall: r.opts.DisableToolInstall || j.spec.importApproval != ""})
	if err != nil {
		return j.listFault(faultToolMissing, err.Error(), started)
	}
	env := selection.Apply(partEnvironment(r.opts.Env, folders, suite))
	tools, capOK := r.knownTools(ctx)
	missing := missingTools(suite, tools, selection.Versions)
	if suite.Services != nil && suite.Services.Postgres != nil {
		_, docker := tools["docker"]
		_, programs := tools["postgres"]
		if !docker && !programs {
			missing = append(missing, "postgres")
		}
	}
	if len(missing) > 0 {
		return j.listFault(faultToolMissing, "Missing: "+strings.Join(missing, ", "), started)
	}

	launch := &launcher{}
	defer j.measure(ws)
	var databaseLimit uint64
	if capOK {
		capBytes := r.opts.MemoryCapBytes
		if capBytes == 0 {
			capBytes = memoryCapBytes(r.opts.MemoryBytes)
		}
		// A systemd Docker daemon cannot parent containers inside a user's
		// scope. Reserve a portion for a separately limited database. This
		// runner only holds one prepared workspace at a time.
		if _, docker := tools["docker"]; docker && suite.Services != nil && suite.Services.Postgres != nil {
			starter := postgresStarter{env: r.opts.SystemEnv}
			if driver, err := starter.docker(ctx, "info", "--format", "{{.CgroupDriver}}"); err == nil && driver == "systemd" {
				databaseLimit = min(uint64(8<<30), capBytes/4)
				databaseLimit -= databaseLimit % uint64(os.Getpagesize())
				capBytes -= databaseLimit
			}
		}
		memory, err := startMemoryCap(ctx, r.opts.SystemEnv, capBytes, r.opts.StateDir)
		if err != nil {
			r.logger.Warn("test_memory_cap_unavailable", "job_id", j.id, "message", err.Error())
			return j.listFault(faultPrepare, err.Error(), started)
		}
		ws.memory = memory
		launch.cap = memory
		launch.extraEnv = runtimeVariables(r.opts.SystemEnv)
	}

	if suite.Services != nil && suite.Services.Postgres != nil {
		starter := postgresStarter{launch: launch, databaseLimit: databaseLimit, env: r.opts.SystemEnv, tools: tools}
		db, err := starter.start(ctx, j.id, folders, suite.loopback())
		if err != nil {
			if errors.Is(err, errNoPostgres) {
				return j.listFault(faultToolMissing, "Missing: postgres", started)
			}
			return j.listFault(faultPrepare, err.Error(), started)
		}
		ws.db = db
		env = setVariable(env, suite.Services.Postgres.Variable, db.url)
	}

	// Only the runner starts services. Every repository command, including
	// prepare, shares the same private writable part and its tool caches.
	launch.wrap, err = r.isolate(ctx, r.opts, folders, ws.db, selection.ReadOnly)
	if err != nil {
		return j.listFault(faultPrepare, err.Error(), started)
	}
	work := &workspace{launch: launch, folders: folders, env: env, suite: suite, slots: j.slots, changes: changes}
	if output, err := runPrepare(ctx, launch, suite, folders.source, env); err != nil {
		return j.listFault(faultPrepare, output, started)
	}
	ws.kind, ws.work = kind, work
	return j.runPrepared(ws, started)
}

func jobKind(suite *Suite) suiteKind {
	switch suite.Kind {
	case kindPlaywright:
		return playwrightKind{}
	case kindPytest:
		return pytestKind{}
	default:
		return kindOf(suite)
	}
}

// parseJobDefinition checks the options common to all kinds before dispatch. File kinds
// have no kind-specific options and use the same common checks as a Go suite without options.
func parseJobDefinition(text string) (*Definition, error) {
	var definition Definition
	if err := decodeDefinition(text, &definition); err != nil {
		return nil, err
	}
	return checkedDefinition(definition)
}

// Baselines carry the exact approved bytes. The index and plugin metadata
// affect the catalog, never the executable arguments.
func parseImportDefinition(text string) (*Definition, error) {
	var raw struct {
		Suites []struct {
			Suite
			Index  json.RawMessage `json:"index"`
			Plugin json.RawMessage `json:"plugin"`
		} `json:"suites"`
	}
	if err := decodeDefinition(text, &raw); err != nil {
		return nil, err
	}
	var d Definition
	for _, entry := range raw.Suites {
		d.Suites = append(d.Suites, entry.Suite)
	}
	return checkedDefinition(d)
}

func decodeDefinition(text string, out any) error {
	if len(text) > definitionLimit || !utf8.ValidString(text) {
		return fmt.Errorf("%w: the file is larger than 16 KiB or is not text", errDefinitionBad)
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("%w: %v", errDefinitionBad, err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: the file holds more than one object", errDefinitionBad)
	}
	return nil
}

func checkedDefinition(definition Definition) (*Definition, error) {
	kinds := make([]string, len(definition.Suites))
	for i := range definition.Suites {
		suite := &definition.Suites[i]
		kinds[i] = suite.Kind
		if suite.Kind != kindPlaywright && suite.Kind != kindPytest {
			continue
		}
		if suite.Go != nil || suite.Command != nil {
			return nil, fmt.Errorf("%w: suite %s has options for another kind", errDefinitionBad, suite.Key)
		}
		suite.Kind = kindGo
	}
	if err := definition.check(); err != nil {
		return nil, fmt.Errorf("%w: %v", errDefinitionBad, err)
	}
	for i, kind := range kinds {
		definition.Suites[i].Kind = kind
	}
	return &definition, nil
}

// listFault ends a job before its items ran. A list job reports the fault in TestsListed too.
func (j *job) listFault(fault linkv1.TestJobFault, output string, started time.Time) (linkv1.TestJobFault, string, time.Time) {
	if j.stopped.Load() || j.ctx.Err() != nil {
		return faultStopped, "", time.Now()
	}
	if j.spec.list {
		faultCopy := fault
		j.emit(&linkv1.TestsListed{
			JobId: j.id, Pages: 1, Fault: &faultCopy,
			PrepareMilliseconds: milliseconds32(time.Since(started)),
		})
	}
	return fault, output, time.Now()
}

// reportListed reports the items in pages of at most 40 KiB.
func (j *job) reportListed(items []string, prepare time.Duration) bool {
	var pages [][]string
	var page []string
	size := 0
	for _, item := range items {
		cost := len(item) + 3
		if len(page) > 0 && size+cost > pageLimit {
			pages = append(pages, page)
			page, size = nil, 0
		}
		page = append(page, item)
		size += cost
	}
	pages = append(pages, page)
	for i, page := range pages {
		listed := &linkv1.TestsListed{
			JobId: j.id, Page: uint32(i), Pages: uint32(len(pages)), ItemCount: uint32(len(items)),
			Items: page, PrepareMilliseconds: milliseconds32(prepare),
		}
		if !j.emit(listed) {
			return false
		}
	}
	j.listed.Store(true)
	return true
}

// end reports a job that ended before it started.
func (j *job) end(fault linkv1.TestJobFault, output string, started time.Time) bool {
	return j.endWith(fault, output, started, started)
}

func (j *job) endWith(fault linkv1.TestJobFault, output string, started, prepared time.Time) bool {
	if j.r.ctx.Err() != nil {
		// The runner stops. The next runner reports the job as interrupted.
		return false
	}
	ended := &linkv1.TestPartEnded{
		PeakWorkers: j.peakWorkers.Load(), PeakMemoryBytes: j.peakBytes, CommandPeakBytes: j.commandPeak,
		JobId: j.id, Fault: fault, PrepareMilliseconds: milliseconds32(prepared.Sub(started)),
		WallMilliseconds: uint64(time.Since(started).Milliseconds()), ResultCount: j.results.Load(),
	}
	if output != "" {
		ended.Output = proto.String(tailText(output, outputLimit))
	}
	return j.emit(ended)
}

// emit numbers one report of the job with the process's context, so that a stopped job still
// reports its end.
func (j *job) emit(report proto.Message) bool {
	event := &linkv1.Event{HappenedAt: timestamppb.Now()}
	switch report := report.(type) {
	case *linkv1.TestsListed:
		event.Report = &linkv1.Event_TestsListed{TestsListed: report}
	case *linkv1.TestResults:
		event.Report = &linkv1.Event_TestResults{TestResults: report}
	case *linkv1.TestPartEnded:
		event.Report = &linkv1.Event_TestPartEnded{TestPartEnded: report}
	default:
		return false
	}
	j.r.mu.Lock()
	emit := j.r.emit
	j.r.mu.Unlock()
	if emit == nil {
		return false
	}
	if _, err := emit(j.r.ctx, event); err != nil {
		j.r.logger.Warn("test_job_report_failed", "job_id", j.id, "message", err.Error())
		return false
	}
	return true
}

// resultBatch gathers results into TestResults of at most 40 KiB, and sends what it holds every
// two seconds.
type resultBatch struct {
	j       *job
	mu      sync.Mutex
	pending []*linkv1.TestItemResult
	size    int
	done    chan struct{}
	stopped sync.WaitGroup
}

func newResultBatch(j *job) *resultBatch {
	b := &resultBatch{j: j, done: make(chan struct{})}
	b.stopped.Go(func() {
		ticker := time.NewTicker(resultFlushEvery)
		defer ticker.Stop()
		for {
			select {
			case <-b.done:
				return
			case <-ticker.C:
				b.mu.Lock()
				b.flushLocked()
				b.mu.Unlock()
			}
		}
	})
	return b
}

func (b *resultBatch) add(result itemResult) {
	row := &linkv1.TestItemResult{
		Item: result.item, Outcome: result.outcome, DurationMilliseconds: milliseconds32(result.duration),
	}
	if result.output != "" && result.outcome != outcomePassed && result.outcome != outcomeSkipped {
		row.Output = proto.String(tailText(result.output, outputLimit))
	}
	cost := proto.Size(row) + 4
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.pending) > 0 && b.size+cost > pageLimit {
		b.flushLocked()
	}
	b.pending = append(b.pending, row)
	b.size += cost
}

func (b *resultBatch) flushLocked() {
	if len(b.pending) == 0 {
		return
	}
	results := b.pending
	b.pending, b.size = nil, 0
	if b.j.emit(&linkv1.TestResults{JobId: b.j.id, Results: results}) {
		b.j.results.Add(uint32(len(results)))
	}
}

func (b *resultBatch) close() {
	close(b.done)
	b.stopped.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.j.r.ctx.Err() == nil {
		b.flushLocked()
	}
}

func milliseconds32(d time.Duration) uint32 {
	ms := d.Milliseconds()
	switch {
	case ms < 0:
		return 0
	case ms > 1<<32-1:
		return 1<<32 - 1
	}
	return uint32(ms)
}

// runtimeVariables are the variables that the scope of the memory cap needs to reach the user's
// service manager.
func runtimeVariables(env []string) []string {
	var out []string
	for _, name := range []string{"XDG_RUNTIME_DIR"} {
		if value := envValue(env, name); value != "" {
			out = append(out, name+"="+value)
		}
	}
	return out
}

// Read the group before releasing its holder. A part may inherit its list's
// prepared workspace, so this high-water mark also covers cold preparation.
func (j *job) measure(ws *prepared) {
	if ws.memory != nil {
		j.peakBytes = ws.memory.peakBytes()
	}
	if j.peakBytes == 0 && ws.work != nil && ws.work.launch != nil {
		j.commandPeak = ws.work.launch.peak.Load()
	}
}
