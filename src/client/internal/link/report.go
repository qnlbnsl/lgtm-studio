package link

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/harness"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sysinfo"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/testrun"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type reportProbes struct {
	now       func() time.Time
	readFacts func(clientVersion string) (sysinfo.Facts, error)
	readLoad  func() (sysinfo.Load, error)
	scan      func(context.Context, harness.ScanOptions) []harness.Found
}

type reportKind uint8

const (
	factsReport reportKind = iota
	harnessReport
	// testToolsReport is the report TestToolsFound of a machine with the role Tests (stage 2,
	// part 11).
	testToolsReport
	reportKindCount
)

type snapshot struct {
	order uint64
	event *linkv1.Event
}

type reportQueue struct {
	committed uint64
	// number is the event number of the committed report, or zero when the committed
	// order was raised without a report, as when captures are retired.
	number  uint64
	pending snapshot
}

type reporter struct {
	settings       config.Settings
	repositoryRoot string
	version        string
	options        harness.ScanOptions
	append         func(context.Context, *linkv1.Event) (uint64, error)
	logger         *slog.Logger
	probes         reportProbes
	order          atomic.Uint64
	// roles returns the roles of the machine's standing. Nil means a machine for agents.
	roles func() (agents, tests bool)
	// tests scans the test tools of a machine with the role Tests.
	tests *testrun.Runner
	// isolation is the probe of the machine's sandbox, which Facts reports (stage 2, part 12).
	isolation *runner.Isolation

	// The probes run independently. The publisher serializes appends and logs.
	mu     sync.Mutex
	queues [reportKindCount]reportQueue
	fault  error
}

var errReadFacts = errors.New("link: could not read machine facts")

// harnessPathLimit is the most bytes of a harness's path in HarnessesFound.
const harnessPathLimit = 1024

func newReporter(settings config.Settings, version string, options harness.ScanOptions, appendReport func([]byte) (uint64, error), logger *slog.Logger, probes reportProbes) *reporter {
	return newReporterWithContextAppend(settings, version, options, func(_ context.Context, payload []byte) (uint64, error) {
		return appendReport(payload)
	}, logger, probes)
}

func newReporterWithContextAppend(settings config.Settings, version string, options harness.ScanOptions, appendReport func(context.Context, []byte) (uint64, error), logger *slog.Logger, probes reportProbes) *reporter {
	return newReporterWithEventAppend(settings, version, options, func(ctx context.Context, event *linkv1.Event) (uint64, error) {
		payload, err := (*OutgoingFilter)(nil).encodeFilteredReport(event)
		if err != nil {
			return 0, err
		}
		return appendReport(ctx, payload)
	}, logger, probes)
}

func newReporterWithEventAppend(settings config.Settings, version string, options harness.ScanOptions, appendReport func(context.Context, *linkv1.Event) (uint64, error), logger *slog.Logger, probes reportProbes) *reporter {
	if probes.now == nil {
		probes.now = time.Now
	}
	if probes.readFacts == nil {
		probes.readFacts = sysinfo.ReadFacts
	}
	if probes.readLoad == nil {
		probes.readLoad = sysinfo.ReadLoad
	}
	if probes.scan == nil {
		probes.scan = harness.Scan
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	// The scan logs each failed probe and its cause to the client's own log (issue 1848).
	if options.Logger == nil {
		options.Logger = logger
	}
	// The pinned parts in the client's cache count as an installed harness (stage 2, part 10,
	// rule 51).
	if options.Pinned == nil && options.AdapterCache != "" {
		cache := options.AdapterCache
		options.Pinned = func(name harness.Name) (string, bool) { return runner.PinnedInCache(cache, string(name)) }
	}
	return &reporter{
		settings: settings, version: version, options: options,
		append: appendReport, logger: logger, probes: probes,
	}
}

func (r *reporter) captureFacts() error {
	order := r.order.Add(1)
	event, err := r.factsEvent(context.Background())
	if err != nil {
		return err
	}
	_, err = r.publish(context.Background(), factsReport, order, event, false)
	return err
}

func (r *reporter) factsEvent(ctx context.Context) (*linkv1.Event, error) {
	captured := timestamppb.New(r.probes.now())
	facts, err := r.probes.readFacts(r.version)
	if err != nil {
		return nil, errReadFacts
	}
	var root *string
	if r.repositoryRoot != "" {
		if dir, canonical, err := folders.OpenRepositoryRoot(ctx, r.repositoryRoot); err == nil {
			_ = dir.Close()
			root = proto.String(canonical)
		}
	}
	return &linkv1.Event{
		HappenedAt: captured,
		Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{
			Os:             r.factsOS(facts.OS),
			Cores:          max(facts.Cores, 1),
			MemoryBytes:    facts.MemoryBytes,
			ClientVersion:  facts.ClientVersion,
			Workspace:      reportWorkspace(r.settings.RepositoriesFolder, r.options.Home),
			AgentLimit:     r.settings.AgentLimit,
			RepositoryRoot: root,
			Arch:           optionalFact(facts.Arch),
			Isolation:      r.probedIsolation(ctx),
		}},
	}, nil
}

// useIsolation binds the probe of the machine's sandbox to the reports. A change of the limits
// that is large enough sends Facts again (rule 36 of stage 2, part 12).
func (r *reporter) useIsolation(isolation *runner.Isolation) {
	if isolation == nil {
		return
	}
	r.isolation = isolation
	isolation.OnChange(func() { _ = r.captureFacts() })
}

// probedIsolation returns the last probe of the sandbox. The first Facts of a run probes (rule 30).
func (r *reporter) probedIsolation(ctx context.Context) *linkv1.Isolation {
	if r.isolation == nil {
		return nil
	}
	r.isolation.Ensure(ctx)
	return r.isolation.Facts()
}

// probeIsolation probes the sandbox again with a scan of harnesses, and sends Facts when the result
// changed (rules 30 and 36). Facts with the same result would tell the server nothing new.
func (r *reporter) probeIsolation(ctx context.Context) error {
	if r.isolation == nil || ctx.Err() != nil {
		return nil
	}
	before := r.isolation.Facts()
	r.isolation.Probe(ctx)
	if proto.Equal(before, r.isolation.Facts()) {
		return nil
	}
	order := r.order.Add(1)
	event, err := r.factsEvent(ctx)
	if errors.Is(err, errReadFacts) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = r.publish(ctx, factsReport, order, event, false)
	return err
}

// prepareRepositoryRoot creates a missing root privately. An existing directory must be owned
// by the client user, accessible to that user, and within the allowed permissions for this root.
func prepareRepositoryRoot(defaultRoot string, allowed os.FileMode) string {
	if err := os.MkdirAll(defaultRoot, 0o700); err != nil {
		return ""
	}
	var stat unix.Stat_t
	if unix.Lstat(defaultRoot, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR ||
		int(stat.Uid) != os.Geteuid() {
		return ""
	}
	mode := os.FileMode(stat.Mode).Perm()
	if mode&0o700 != 0o700 || mode&^allowed != 0 {
		return ""
	}
	return defaultRoot
}

func (r *reporter) heartbeat(approved bool) *linkv1.Heartbeat {
	beat := new(linkv1.Heartbeat)
	if !approved {
		return beat
	}
	load, err := r.probes.readLoad()
	if err != nil {
		return beat
	}
	if load.CPUPercent <= 100 {
		beat.CpuPercent = proto.Uint32(load.CPUPercent)
	}
	if load.MemoryPercent <= 100 {
		beat.MemoryPercent = proto.Uint32(load.MemoryPercent)
	}
	return beat
}

func (r *reporter) scanHarnesses(ctx context.Context, requested bool) (bool, error) {
	if ctx.Err() != nil {
		return false, nil
	}
	// HarnessesFound can trigger descriptions that use the current sandbox probe.
	if err := r.probeIsolation(ctx); err != nil {
		return false, err
	}
	order := r.order.Add(1)
	committed, err := r.publish(ctx, harnessReport, order, r.harnessEvent(ctx), requested)
	if err == nil {
		// A machine with the role Tests reports its test tools after each scan (stage 2, part 11,
		// rule 7).
		err = r.scanTestTools(ctx)
	}
	return committed, err
}

// rolesOf returns the roles of the machine's standing.
// factsOS is the operating system that Facts reports: the machine's, or the one that a test
// option of the runner names (stage 2, part 11, check T8).
func (r *reporter) factsOS(machine string) string {
	if named := r.tests.ReportedOS(); named != "" {
		return named
	}
	return machine
}

func (r *reporter) rolesOf() (agents, tests bool) {
	if r.roles == nil {
		return true, false
	}
	return r.roles()
}

// scanTestTools publishes TestToolsFound when the machine has the role Tests and a runner.
func (r *reporter) scanTestTools(ctx context.Context) error {
	if _, tests := r.rolesOf(); !tests || r.tests == nil || ctx.Err() != nil {
		return nil
	}
	order := r.order.Add(1)
	event := &linkv1.Event{HappenedAt: timestamppb.New(r.probes.now()),
		Report: &linkv1.Event_TestToolsFound{TestToolsFound: r.tests.ScanTools(ctx)}}
	_, err := r.publish(ctx, testToolsReport, order, event, false)
	return err
}

// optionalFact returns a fact that the machine may lack.
func optionalFact(value string) *string {
	if value == "" {
		return nil
	}
	return proto.String(value)
}

func (r *reporter) harnessEvent(ctx context.Context) *linkv1.Event {
	captured := timestamppb.New(r.probes.now())
	var found []harness.Found
	if agents, _ := r.rolesOf(); agents {
		// A machine without the role Agents runs no harness program and reports none (stage 2,
		// part 11, rule 5).
		found = r.probes.scan(ctx, r.options)
	}
	versions := make(map[string]string, len(found))
	paths := make(map[string]string, len(found))
	for _, row := range found {
		if row.Installed {
			versions[string(row.Harness)] = row.Version
			paths[string(row.Harness)] = row.Path
		}
	}
	defs := harness.Definitions()
	rows := make([]*linkv1.Harness, 0, len(defs))
	for _, def := range defs {
		row := &linkv1.Harness{Name: string(def.Name)}
		if version := versions[row.Name]; version != "" {
			row.Version = proto.String(version)
			// The interactive run mode is offered for a found harness whose native program this
			// build holds on this platform (the interactive run mode slice).
			row.Interactive = runner.InteractiveHarness(row.Name)
			// The program's path leaves the machine (stage 2, part 10, rule 50). A harness that runs
			// from the cache of pinned parts has none, and a path that does not fit is left out.
			if path := paths[row.Name]; path != "" && len(path) <= harnessPathLimit && utf8.ValidString(path) {
				row.Path = proto.String(path)
			}
		}
		rows = append(rows, row)
	}
	return &linkv1.Event{
		HappenedAt: captured,
		Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{
			Harnesses: rows,
		}},
	}
}

func (r *reporter) publish(ctx context.Context, kind reportKind, order uint64, event *linkv1.Event, requested bool) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fault != nil {
		return false, r.fault
	}
	queue := &r.queues[kind]
	if ctx.Err() != nil || order <= queue.committed {
		return false, nil
	}
	candidate := snapshot{order: order, event: event}
	committed, err := r.appendSnapshot(ctx, queue, candidate)
	if err == context.Canceled || err == context.DeadlineExceeded {
		return false, nil
	}
	if !committed && err == nil && !requested && order > queue.pending.order {
		queue.pending = candidate
	}
	return committed, err
}

func (r *reporter) flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fault != nil {
		return r.fault
	}
	queues := make([]*reportQueue, 0, reportKindCount)
	for i := range r.queues {
		queues = append(queues, &r.queues[i])
	}
	// The pending reports commit in the order of their observation.
	slices.SortStableFunc(queues, func(a, b *reportQueue) int { return cmp.Compare(a.pending.order, b.pending.order) })
	for _, queue := range queues {
		if queue.pending.order != 0 {
			if _, err := r.appendSnapshot(context.Background(), queue, queue.pending); err != nil {
				return err
			}
		}
	}
	return nil
}

// retireCaptures discards pending reports and rejects captures already started.
// The caller holds the publication lock.
func (r *reporter) retireCaptures() {
	cutoff := r.order.Load()
	for i := range r.queues {
		r.queues[i] = reportQueue{committed: cutoff}
	}
}

func (r *reporter) appendSnapshot(ctx context.Context, queue *reportQueue, candidate snapshot) (bool, error) {
	sequence, err := r.append(ctx, candidate.event)
	if errors.Is(err, ErrOutboxFull) {
		return false, nil
	}
	if err != nil {
		if err == context.Canceled || err == context.DeadlineExceeded {
			return false, err
		}
		if errors.Is(err, ErrStoreFailed) {
			err = ErrStoreFailed
		}
		// A failed transaction may have reached disk. Fence further appends.
		r.fault = err
		return false, err
	}
	queue.committed, queue.number = candidate.order, sequence
	if queue.pending.order <= candidate.order {
		queue.pending = snapshot{}
	}
	r.logger.Info("link_event_buffered", "sequence", sequence)
	return true, nil
}

func reportString(value string, limit int) string {
	return truncateReportString(normalizeReportString(value), limit)
}

func normalizeReportString(value string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(value, ""), "\x00", "")
}

func truncateReportString(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

func reportWorkspace(folder, home string) string {
	if !filepath.IsAbs(home) || !filepath.IsAbs(folder) {
		return ""
	}
	rel, err := filepath.Rel(home, folder)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	if rel == "." {
		return "~"
	}
	folder = normalizeReportString("~/" + filepath.ToSlash(rel))
	if len(folder) > 256 {
		return ""
	}
	return folder
}
