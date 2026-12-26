package architecture

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

// testLimits makes every wait of the part short enough for a test.
func testLimits() Limits {
	return Limits{
		PollMin: 3 * time.Millisecond, PollMax: 15 * time.Millisecond, Tick: 20 * time.Millisecond,
		Lease: 3 * time.Second, OfflineGrace: 120 * time.Millisecond, PlanningLimit: 20 * time.Second,
		CallTimeout: 5 * time.Second, ProbeTTL: time.Hour,
		// The tests of the dedicated agent describe large maps with it alone. shares_test.go splits them.
		SplitAbove: 10_000,
	}
}

// fixtureMigrations are the real migrations of the parts whose tables Architecture reads. The
// agents part is left out, because its package imports the conversations, which import this one.
func fixtureMigrations() []store.Migrations {
	return []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		usage.Migrations(), Migrations()}
}

// makeScan builds a scan of the given files. A file's hash is its path and the revision's mark,
// so that another mark changes the file.
func makeScan(revision string, files map[string]string) *linkv1.ArchitectureScan {
	scan := &linkv1.ArchitectureScan{Version: 1, Revision: revision, Branch: "main", Fingerprint: "fp-" + revision}
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		scan.Files = append(scan.Files, &linkv1.ArchitectureScanFile{
			Path: path, Language: "go", Hash: files[path], Lines: 10, Bytes: 100, Doc: "Holds " + path + ".",
		})
	}
	return scan
}

// packScan compresses a scan as a runner does.
func packScan(t testing.TB, scan *linkv1.ArchitectureScan) []byte {
	t.Helper()
	raw, err := proto.Marshal(scan)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := gzip.NewWriter(&out)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// runnerScan is one scan that the fake runner holds.
type runnerScan struct {
	polls  int
	result []byte
}

// fakeHub plays the runner of a checkout. It answers the five Architecture calls.
type fakeHub struct {
	t  testing.TB
	mu sync.Mutex
	// offline holds the machines that are not connected.
	offline map[string]bool
	// calls holds the action of every call, in order.
	calls []string
	// starts counts the start calls that began a scan.
	scans map[string]*runnerScan
	// next is the scan that the next start produces, and progress is how many times the runner
	// answers RUNNING before it is done.
	next     *linkv1.ArchitectureScan
	progress int
	preview  *lgtmv1.ArchitecturePreview
	// hold keeps every scan running.
	hold bool
	// afterStart runs under the hub lock after the next start reply is built.
	afterStart func()
	// forget answers UNKNOWN to every poll and read, as a runner does after a restart.
	forget bool
	// corrupt damages every part of a result.
	corrupt bool
	// claimBytes replaces the announced size of a result when it is not zero.
	claimBytes uint64
	// scanError fails the scan with this sentence.
	scanError string
	// refuse answers every start with this error, and refuseProbe every probe.
	refuse, refuseProbe *linkv1.CallError
	// readGate, when set, blocks every read until it is closed.
	readGate chan struct{}
	// probeReply answers a probe, and probes holds every probe that arrived.
	probeReply *linkv1.ArchitectureProbeReply
	probes     []*linkv1.ArchitectureProbe
	// paths holds the checkout path of every call.
	paths []string
	// starts holds every start that arrived.
	starts []*linkv1.ArchitectureScanStart
}

func newFakeHub(t testing.TB) *fakeHub {
	return &fakeHub{t: t, offline: map[string]bool{}, scans: map[string]*runnerScan{},
		next: makeScan("rev1", map[string]string{"web/app.ts": "1", "server/main.go": "1", "legacy/old.go": "1", ".env": "1"})}
}

func (h *fakeHub) set(change func(*fakeHub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(h)
}

func (h *fakeHub) Online(machineID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.offline[machineID]
}

// count returns how many calls of an action the runner received. An empty action counts all.
func (h *fakeHub) count(action string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if action == "" {
		return len(h.calls)
	}
	n := 0
	for _, call := range h.calls {
		if call == action {
			n++
		}
	}
	return n
}

func (h *fakeHub) status(jobID string, scan *runnerScan) *linkv1.ArchitectureScanStatus {
	status := &linkv1.ArchitectureScanStatus{JobId: jobID, Revision: h.next.GetRevision(), Preview: h.preview}
	switch {
	case h.scanError != "":
		status.State, status.Error = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_FAILED, h.scanError
	case h.hold || scan.polls <= h.progress:
		status.State = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING
		status.Step, status.FilesDone, status.FilesTotal = "reading", uint32(scan.polls), 4
	default:
		sum := sha256.Sum256(scan.result)
		status.State = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE
		status.FilesDone, status.FilesTotal, status.FilesReused = 4, 4, 1
		status.ResultBytes, status.ResultSha256 = uint64(len(scan.result)), sum[:]
		if h.claimBytes != 0 {
			status.ResultBytes = h.claimBytes
		}
	}
	return status
}

func (h *fakeHub) Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	call := req.Call.GetArchitecture()
	h.mu.Lock()
	if h.offline[machineID] {
		h.mu.Unlock()
		return machinecalls.Result{}, connect.NewError(connect.CodeUnavailable, errors.New("The runner is not connected."))
	}
	h.paths = append(h.paths, req.Call.GetCheckoutPath())
	reply := func(result *linkv1.ArchitectureCallReply) (machinecalls.Result, error) {
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Architecture{Architecture: result}}}, nil
	}
	unknown := func(jobID string) *linkv1.ArchitectureScanStatus {
		return &linkv1.ArchitectureScanStatus{JobId: jobID, State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNKNOWN}
	}
	switch action := call.GetAction().(type) {
	case *linkv1.ArchitectureCall_Probe:
		h.calls = append(h.calls, "probe")
		h.probes = append(h.probes, action.Probe)
		answer, refused := h.probeReply, h.refuseProbe
		h.mu.Unlock()
		if refused != nil {
			return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: refused}}}, nil
		}
		if answer == nil {
			answer = &linkv1.ArchitectureProbeReply{Revision: "rev1", Files: 4, Bytes: 400, Fingerprint: "fp-rev1"}
		}
		return reply(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Probe{Probe: answer}})
	case *linkv1.ArchitectureCall_Start:
		defer h.mu.Unlock()
		h.calls = append(h.calls, "start")
		h.starts = append(h.starts, action.Start)
		if h.refuse != nil {
			return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: h.refuse}}}, nil
		}
		if !action.Start.GetUseCache() {
			h.t.Errorf("The server asked for a scan without the cache.")
		}
		scan := h.scans[action.Start.GetJobId()]
		if scan == nil {
			scan = &runnerScan{result: packScan(h.t, h.next)}
			h.scans[action.Start.GetJobId()] = scan
		}
		status := h.status(action.Start.GetJobId(), scan)
		if h.afterStart != nil {
			h.afterStart()
			h.afterStart = nil
		}
		return reply(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Start{Start: status}})
	case *linkv1.ArchitectureCall_Poll:
		defer h.mu.Unlock()
		h.calls = append(h.calls, "poll")
		scan := h.scans[action.Poll.GetJobId()]
		if scan == nil || h.forget {
			return reply(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Poll{Poll: unknown(action.Poll.GetJobId())}})
		}
		scan.polls++
		return reply(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Poll{Poll: h.status(action.Poll.GetJobId(), scan)}})
	case *linkv1.ArchitectureCall_Read:
		h.calls = append(h.calls, "read")
		gate := h.readGate
		scan := h.scans[action.Read.GetJobId()]
		forget, corrupt := h.forget, h.corrupt
		h.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return machinecalls.Result{}, connect.NewError(connect.CodeUnavailable, ctx.Err())
			}
		}
		if scan == nil || forget {
			return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{
				Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: "The runner holds no scan of this job.",
			}}}}, nil
		}
		if action.Read.GetLength() > 1<<20 || req.Download != int(action.Read.GetLength()) {
			h.t.Errorf("A read asked for %d bytes with a download of %d.", action.Read.GetLength(), req.Download)
		}
		offset := min(action.Read.GetOffset(), uint64(len(scan.result)))
		end := min(offset+action.Read.GetLength(), uint64(len(scan.result)))
		part := append([]byte(nil), scan.result[offset:end]...)
		if corrupt && len(part) > 0 {
			part[len(part)/2] ^= 0xff
		}
		result, _ := reply(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Read{
			Read: &linkv1.ArchitectureScanPart{Size: uint64(len(scan.result))},
		}})
		result.Data = part
		return result, nil
	case *linkv1.ArchitectureCall_Cancel:
		defer h.mu.Unlock()
		h.calls = append(h.calls, "cancel")
		delete(h.scans, action.Cancel.GetJobId())
		return reply(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Cancel{Cancel: &linkv1.ArchitectureScanStatus{
			JobId: action.Cancel.GetJobId(), State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_CANCELLED,
		}}})
	}
	h.mu.Unlock()
	return machinecalls.Result{}, connect.NewError(connect.CodeInternal, errors.New("The call is not an Architecture call."))
}

// sent is one message that the part gave to the conversations.
type sent struct {
	repositoryID, chatID, text string
	choice                     AgentChoice
}

// logBuffer keeps the log of a service that writes from several goroutines.
type logBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// fakeChats records what the part asks of the conversations and hands out agents.
type fakeChats struct {
	mu     sync.Mutex
	starts []sent
	sends  []sent
	// describers are the starts of agents that describe a share, and describerErr refuses them.
	describers   []sent
	describerErr error
	// describerMax is how many of them the machine has a place for. Zero has no limit.
	describerMax int
	// interrupts holds the chats whose agent was stopped. Their agents end at once, unless slow.
	interrupts []string
	slow       bool
	// ended holds the chats whose agent failed without a turn.
	ended map[string]bool
	// refuseAgent makes every started agent fail without a turn, as an older runner does.
	busy        bool
	refuseAgent bool
	// endCause names why an agent that ended did.
	endCause string
	startErr error
	sendErr  error
	seq      int
	// contact runs inside every write that reaches an agent, where the real conversations lock its machine.
	contact func(ctx context.Context, tx *store.Tx) error
	// living holds the machines on which agents of the repository still live.
	living []string
}

func (c *fakeChats) reach(ctx context.Context, tx *store.Tx) error {
	c.mu.Lock()
	contact := c.contact
	c.mu.Unlock()
	if contact == nil {
		return nil
	}
	return contact(ctx, tx)
}

func (c *fakeChats) Start(ctx context.Context, tx *store.Tx, repositoryID string, choice AgentChoice, title, opening string) (Conversation, error) {
	if err := c.reach(ctx, tx); err != nil {
		return Conversation{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.startErr != nil {
		return Conversation{}, c.startErr
	}
	c.seq++
	conversation := Conversation{ChatID: fmt.Sprintf("chat-%d", c.seq), AgentID: fmt.Sprintf("agent-%d", c.seq)}
	c.starts = append(c.starts, sent{repositoryID: repositoryID, chatID: conversation.ChatID, text: title + "\n" + opening, choice: choice})
	if c.refuseAgent {
		if c.ended == nil {
			c.ended = map[string]bool{}
		}
		c.ended[conversation.ChatID] = true
	}
	return conversation, nil
}

// StartDescriber numbers the chats apart from those of Start, as describer-1 with describer-agent-1.
func (c *fakeChats) StartDescriber(ctx context.Context, tx *store.Tx, repositoryID string, choice AgentChoice, title, opening string) (Conversation, error) {
	if err := c.reach(ctx, tx); err != nil {
		return Conversation{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.describerErr != nil {
		return Conversation{}, c.describerErr
	}
	running := 0
	for _, d := range c.describers {
		if !c.gone(d.chatID) {
			running++
		}
	}
	if c.describerMax > 0 && running >= c.describerMax {
		return Conversation{}, machines.ErrAgentLimitReached
	}
	n := len(c.describers) + 1
	conversation := Conversation{ChatID: fmt.Sprintf("describer-%d", n), AgentID: fmt.Sprintf("describer-agent-%d", n)}
	c.describers = append(c.describers, sent{repositoryID: repositoryID, chatID: conversation.ChatID, text: title + "\n" + opening, choice: choice})
	return conversation, nil
}

func (c *fakeChats) Busy(context.Context, machines.Querier, string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.busy, nil
}

func (c *fakeChats) Interrupt(ctx context.Context, tx *store.Tx, chatID string) error {
	if err := c.reach(ctx, tx); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.interrupts = append(c.interrupts, chatID)
	return nil
}

func (c *fakeChats) Ended(_ context.Context, _ *store.ReadTx, chatID string) (bool, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gone(chatID), c.endCause, nil
}

func (c *fakeChats) gone(chatID string) bool {
	return c.ended[chatID] || !c.slow && slices.Contains(c.interrupts, chatID)
}

// set changes the conversations while the server uses them.
func (c *fakeChats) set(change func(*fakeChats)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change(c)
}

// Machines adds the machine of the newest conversation, as the real one reads it from the agent.
func (c *fakeChats) Machines(ctx context.Context, q machines.Querier, repositoryID, chatID string) ([]string, error) {
	c.mu.Lock()
	found := slices.Clone(c.living)
	c.mu.Unlock()
	if chatID == "" {
		return found, nil
	}
	var current string
	err := q.QueryRow(ctx, "SELECT runner_id FROM architecture_repositories WHERE repository_id=$1", repositoryID).Scan(&current)
	return append(found, current), err
}

func (c *fakeChats) interrupted() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.interrupts...)
}

func (c *fakeChats) Send(ctx context.Context, tx *store.Tx, chatID, text string) error {
	if err := c.reach(ctx, tx); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sendErr != nil {
		return c.sendErr
	}
	c.sends = append(c.sends, sent{chatID: chatID, text: text})
	return nil
}

func (c *fakeChats) counts() (starts, sends int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.starts), len(c.sends)
}

func (c *fakeChats) lastStart() sent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.starts[len(c.starts)-1]
}

func (c *fakeChats) lastSend() sent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sends[len(c.sends)-1]
}

// fakeEngine stands in for the graph package. It records every build.
type fakeEngine struct {
	mu     sync.Mutex
	builds []graph.Input
	// gate, when set, blocks every build until it is closed.
	gate chan struct{}
	fail bool
	// described lists the files that need a description. Empty, a graph needs none.
	described []string
	// changed lists the files that changed through the task fakeTask and need a note.
	changed []string
}

// fakeTask is the task through which the changed files of the fake engine changed.
const fakeTask = "task-fake"

func (e *fakeEngine) engine() Engine {
	return Engine{Build: e.build, DefaultPlan: defaultTestPlan, CheckPlan: checkTestPlan}
}

func (e *fakeEngine) build(in graph.Input) (graph.Reader, error) {
	e.mu.Lock()
	gate, fail := e.gate, e.fail
	e.builds = append(e.builds, in)
	e.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if fail || in.Scan == nil {
		return nil, errors.New("The build failed.")
	}
	plan := in.Plan
	if plan == nil {
		plan = defaultTestPlan(in.Scan)
	}
	e.mu.Lock()
	described, changed := slices.Clone(e.described), slices.Clone(e.changed)
	e.mu.Unlock()
	if !in.AgentReviewed {
		described = nil
	}
	return &fakeReader{in: in, plan: plan, described: described, changed: changed}, nil
}

func (e *fakeEngine) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.builds)
}

func (e *fakeEngine) last() graph.Input {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.builds[len(e.builds)-1]
}

// defaultTestPlan claims every file with one area that is named after the folders.
func defaultTestPlan(scan *linkv1.ArchitectureScan) *lgtmv1.ArchitecturePlan {
	return &lgtmv1.ArchitecturePlan{Name: "By folder", Areas: []*lgtmv1.ArchitecturePlanArea{{Id: "all", Label: "Everything", Paths: []string{"**"}}}}
}

// checkTestPlan refuses an area whose patterns claim no file of the scan, and a flow without steps.
func checkTestPlan(scan *linkv1.ArchitectureScan, plan *lgtmv1.ArchitecturePlan) ([]graph.Problem, []string) {
	var problems []graph.Problem
	if len(plan.GetAreas()) == 0 {
		problems = append(problems, graph.Problem{Field: "areas", Message: "A plan needs at least one area."})
	}
	for index, area := range plan.GetAreas() {
		claims := false
		for _, pattern := range area.GetPaths() {
			prefix := strings.TrimSuffix(pattern, "**")
			for _, file := range scan.GetFiles() {
				claims = claims || strings.HasPrefix(file.GetPath(), prefix)
			}
		}
		if !claims {
			problems = append(problems, graph.Problem{Field: fmt.Sprintf("areas[%d].paths[0]", index), Message: "No tracked file matches the patterns of the area."})
		}
	}
	for index, flow := range plan.GetFlows() {
		if len(flow.GetSteps()) == 0 {
			problems = append(problems, graph.Problem{Field: fmt.Sprintf("flows[%d]", index), Message: "A flow needs steps."})
		}
	}
	return problems, []string{"One file belongs to no area."}
}

// fakeReader is a graph of the fake engine. Its items are `sys`, `a:<area>` and `f:<path>`.
type fakeReader struct {
	in        graph.Input
	plan      *lgtmv1.ArchitecturePlan
	described []string
	changed   []string
}

// noted returns the applied note of a changed file, or "".
func (r *fakeReader) noted(path string) string {
	if !slices.Contains(r.changed, path) {
		return ""
	}
	for _, n := range r.in.Notes {
		if n.Item == "f:"+path && n.TaskID == fakeTask {
			return n.Note
		}
	}
	return ""
}

func (r *fakeReader) ChangeNoteTarget(reference string) (graph.NoteTarget, string) {
	path := strings.TrimPrefix(reference, "f:")
	if !slices.Contains(r.changed, path) {
		return graph.NoteTarget{}, "names no card that changed through a task in this graph."
	}
	return graph.NoteTarget{Item: "f:" + path, Path: path, TaskID: fakeTask}, ""
}

func (r *fakeReader) ChangeNoteProgress() (done, wanted int) {
	for _, path := range r.changed {
		if r.noted(path) != "" {
			done++
		}
	}
	return done, min(graph.MinChangeNotes, len(r.changed))
}

func (r *fakeReader) PendingChangeNotes(limit int) ([]graph.PendingNote, int) {
	var out []graph.PendingNote
	total := 0
	for _, path := range r.changed {
		if r.noted(path) != "" {
			continue
		}
		total++
		if len(out) < limit {
			out = append(out, graph.PendingNote{Item: "f:" + path, Path: path, Change: "changed", Task: "1.1 Fake task"})
		}
	}
	return out, total
}

func (r *fakeReader) ChangeNotes() map[string]string {
	out := map[string]string{}
	for _, path := range r.changed {
		if note := r.noted(path); note != "" {
			out["f:"+path] = note
		}
	}
	return out
}

// has reports whether a saved description of the item matches the file's content in the scan.
func (r *fakeReader) has(path string) bool {
	for _, d := range r.in.Descriptions {
		if d.Item == "f:"+path && d.Fingerprint == r.hash(path) {
			return true
		}
	}
	return false
}

func (r *fakeReader) hash(path string) string {
	for _, file := range r.in.Scan.GetFiles() {
		if file.GetPath() == path {
			return file.GetHash()
		}
	}
	return ""
}

func (r *fakeReader) DescriptionTarget(reference string) (graph.DescriptionTarget, bool) {
	path := strings.TrimPrefix(reference, "f:")
	if !r.file(path) {
		return graph.DescriptionTarget{}, false
	}
	return graph.DescriptionTarget{Item: "f:" + path, Kind: "file", Path: path, Fingerprint: r.hash(path),
		Required: slices.Contains(r.described, path)}, true
}

func (r *fakeReader) PlanDescriptions() []graph.Description { return nil }

func (r *fakeReader) SystemFacts() graph.SystemFacts { return graph.SystemFacts{} }

func (r *fakeReader) DescriptionProgress() (done, required, review int) {
	for _, path := range r.described {
		if r.has(path) {
			done++
		}
	}
	return done, len(r.described), 0
}

// Completion places every file of the fake scan, and counts its descriptions as the fake engine does.
func (r *fakeReader) Completion() graph.Completion {
	done, required, review := r.DescriptionProgress()
	return graph.Completion{Done: done, Required: required, Review: review}
}

func (r *fakeReader) Refused() []graph.Description { return nil }

func (r *fakeReader) Wording() *graph.Wording { return graph.NewWording() }

func (r *fakeReader) PendingDescriptions(limit int, only []string) ([]graph.PendingItem, int) {
	var out []graph.PendingItem
	total := 0
	for _, path := range r.described {
		if r.has(path) || only != nil && !slices.Contains(only, "f:"+path) {
			continue
		}
		total++
		if len(out) < limit {
			out = append(out, graph.PendingItem{Item: "f:" + path, Path: path, Kind: "file", Facts: []string{"lines: 10"}})
		}
	}
	return out, total
}

func (r *fakeReader) file(path string) bool {
	for _, file := range r.in.Scan.GetFiles() {
		if file.GetPath() == path {
			return true
		}
	}
	return false
}

func (r *fakeReader) Resolve(reference string) (string, bool) {
	if reference == "sys" {
		return "sys", true
	}
	for _, area := range r.plan.GetAreas() {
		if reference == area.GetId() || reference == "a:"+area.GetId() {
			return "a:" + area.GetId(), true
		}
	}
	if path := strings.TrimPrefix(reference, "f:"); r.file(path) {
		return "f:" + path, true
	}
	return "", false
}

func (r *fakeReader) Info() *lgtmv1.ArchitectureGraphInfo {
	done, required, _ := r.DescriptionProgress()
	return &lgtmv1.ArchitectureGraphInfo{
		DescriptionsDone: uint32(done), DescriptionsRequired: uint32(required),
		Title: r.plan.GetName(), RootId: "sys", Corrections: uint32(len(r.in.Corrections)),
		Counts: &lgtmv1.ArchitectureCounts{Files: uint32(len(r.in.Scan.GetFiles())), Areas: uint32(len(r.plan.GetAreas()))},
	}
}

func (r *fakeReader) Summary() *lgtmv1.ArchitectureGraph {
	summary := &lgtmv1.ArchitectureGraph{}
	for _, correction := range r.in.Corrections {
		applied := proto.Clone(correction).(*lgtmv1.ArchitectureCorrection)
		_, applied.Applied = r.Resolve(correction.GetItemId())
		summary.Corrections = append(summary.Corrections, applied)
	}
	changes := compareScans(r.in.Previous, r.in.Scan)
	for _, path := range changes.added {
		summary.RecentChanges = append(summary.RecentChanges, &lgtmv1.ArchitectureChange{Path: path, Change: "added"})
	}
	for _, path := range changes.changed {
		summary.RecentChanges = append(summary.RecentChanges, &lgtmv1.ArchitectureChange{Path: path, Change: "changed"})
	}
	for _, path := range changes.deleted {
		summary.RecentChanges = append(summary.RecentChanges, &lgtmv1.ArchitectureChange{Path: path, Change: "deleted"})
	}
	return summary
}

func (r *fakeReader) card(id string) *lgtmv1.ArchitectureCard {
	return &lgtmv1.ArchitectureCard{Id: id, Label: "Label of " + id, Path: strings.TrimPrefix(id, "f:")}
}

func (r *fakeReader) FocusedBoard(itemIDs []string, _ []lgtmv1.ArchitectureLinkKind, _ []lgtmv1.ArchitectureStatus) *lgtmv1.ArchitectureBoard {
	board := &lgtmv1.ArchitectureBoard{Focus: r.card("sys"), Pages: 1}
	for _, id := range itemIDs {
		if at, known := r.Resolve(id); known {
			board.Cards = append(board.Cards, r.card(at))
		}
	}
	if len(board.Cards) == 0 {
		return nil
	}
	return board
}

func (r *fakeReader) Board(itemID string, page uint32, _ []lgtmv1.ArchitectureLinkKind, _ []lgtmv1.ArchitectureStatus) (*lgtmv1.ArchitectureBoard, error) {
	if itemID == "" {
		itemID = "sys"
	}
	id, known := r.Resolve(itemID)
	if !known {
		return nil, graph.ErrNoItem
	}
	board := &lgtmv1.ArchitectureBoard{Focus: r.card(id), Page: page}
	for _, file := range r.in.Scan.GetFiles() {
		board.Cards = append(board.Cards, r.card("f:"+file.GetPath()))
	}
	return board, nil
}

func (r *fakeReader) Item(itemID string) (*lgtmv1.ArchitectureItem, error) {
	id, known := r.Resolve(itemID)
	if !known {
		return nil, graph.ErrNoItem
	}
	return &lgtmv1.ArchitectureItem{Card: r.card(id)}, nil
}

func (r *fakeReader) Connection(from, to string, _ uint32) (*lgtmv1.GetArchitectureConnectionResponse, error) {
	fromID, known := r.Resolve(from)
	toID, alsoKnown := r.Resolve(to)
	if !known || !alsoKnown {
		return nil, graph.ErrNoItem
	}
	return &lgtmv1.GetArchitectureConnectionResponse{From: r.card(fromID), To: r.card(toID), Total: 1}, nil
}

func (r *fakeReader) Components(board *lgtmv1.ArchitectureBoard, paths []string) []*lgtmv1.ArchitectureComponentPlacement {
	g, err := graph.Build(r.in)
	if err != nil {
		return nil
	}
	return g.Components(board, paths)
}

func (r *fakeReader) Search(query string, _ []lgtmv1.ArchitectureItemKind) *lgtmv1.SearchArchitectureResponse {
	response := &lgtmv1.SearchArchitectureResponse{}
	for _, file := range r.in.Scan.GetFiles() {
		if strings.Contains(file.GetPath(), query) {
			response.Hits = append(response.Hits, &lgtmv1.ArchitectureHit{Card: r.card("f:" + file.GetPath())})
		}
	}
	response.Total = uint32(len(response.Hits))
	return response
}

func (r *fakeReader) Path(from, to string) *lgtmv1.ArchitectureFlow {
	fromID, _ := r.Resolve(from)
	toID, _ := r.Resolve(to)
	if fromID == toID {
		return nil
	}
	return &lgtmv1.ArchitectureFlow{Id: "path", Steps: []*lgtmv1.ArchitectureFlowStep{{ItemId: fromID}, {ItemId: toID}}}
}

func (r *fakeReader) Lookup(lookup *linkv1.ArchitectureLookup) string {
	return fmt.Sprintf("%s of %d files with the plan %q at %s", lookup.GetKind(), len(r.in.Scan.GetFiles()), r.plan.GetName(), r.in.Scan.GetRevision())
}

func (r *fakeReader) SourceAllowed(path string) bool { return r.file(path) && path != ".env" }

func (r *fakeReader) Answer(draft *linkv1.ArchitectureAnswerDraft) ([]*lgtmv1.ArchitectureAnswerItem, []string) {
	var items []*lgtmv1.ArchitectureAnswerItem
	var unknown []string
	for _, item := range draft.GetItems() {
		if id, known := r.Resolve(item.GetItemId()); known {
			items = append(items, &lgtmv1.ArchitectureAnswerItem{ItemId: id, Note: item.GetNote()})
		} else {
			unknown = append(unknown, item.GetItemId())
		}
	}
	return items, unknown
}

// exportBytes is the size of the fake export, which needs three parts.
const exportBytes = 600 << 10

func (r *fakeReader) Export(format lgtmv1.ArchitectureExportFormat, _ *lgtmv1.ArchitectureExportContents) (string, string, []byte, error) {
	data := bytes.Repeat([]byte("architecture "), exportBytes/13+1)[:exportBytes]
	if format == lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN {
		return "architecture.md", "text/markdown", []byte("# Architecture\n"), nil
	}
	return "architecture.json", "application/json", data, nil
}

// fixture is one database with two repositories, each with a saved folder on its own client.
type fixture struct {
	// log holds what the service logged.
	log    logBuffer
	t      *testing.T
	db     *store.Store
	hub    *fakeHub
	chats  *fakeChats
	engine *fakeEngine
	svc    *Service
	// stop ends the loop and the drivers of svc, as a server that shuts down.
	stop   func()
	limits Limits
	keys   int
	// real makes the next service use the graph package itself and not the fake engine.
	real bool
	// teamWork makes the next service read the tasks of the Board part.
	teamWork bool
	// importModels gives the next service the import's choice of models, which also makes it look
	// up whether a job belongs to an import.
	importModels ImportModels

	repo, folder, machine string
	other, otherFolder    string
	otherMachine          string
}

func newID(t testing.TB) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Build the empty schema once. Closing all connections checkpoints the write-ahead
// log before we read the file. Only the immutable file contents are shared.
var sqliteSchema = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "architecture-schema-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "studio.sqlite")
	ctx := context.Background()
	db, err := store.OpenSQLite(ctx, path)
	if err != nil {
		return nil, err
	}
	err = db.Migrate(ctx, fixtureMigrations()...)
	db.Close()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// Each live fixture polls its database every few milliseconds. With 78 polling
// services the race build misses job deadlines even on separate databases.
var sqliteSlots = make(chan struct{}, 8)

// openSQLite gives each fixture its own writable copy of the migrated database.
func openSQLite(t *testing.T) *store.Store {
	t.Helper()
	sqliteSlots <- struct{}{}
	t.Cleanup(func() { <-sqliteSlots })
	schema, err := sqliteSchema()
	if err != nil {
		t.Fatalf("The SQLite schema could not be prepared: %v", err)
	}
	path := filepath.Join(t.TempDir(), "studio.sqlite")
	if err := os.WriteFile(path, schema, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatalf("The SQLite store could not be opened: %v", err)
	}
	t.Cleanup(db.Close)
	return db
}

// newFixture makes a fixture on SQLite with a running service. A tweak changes the limits.
func newFixture(t *testing.T, tweaks ...func(*Limits)) *fixture {
	t.Helper()
	return newFixtureOn(t, openSQLite(t), tweaks...)
}

// newPostgresFixture makes a fixture on PostgreSQL. It skips without LGTM_TEST_POSTGRES.
func newPostgresFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureOn(t, migrated.NewStore(t, "architecture", fixtureMigrations()...))
}

func newFixtureOn(t *testing.T, db *store.Store, tweaks ...func(*Limits)) *fixture {
	t.Helper()
	f := &fixture{t: t, db: db, hub: newFakeHub(t), chats: &fakeChats{}, engine: &fakeEngine{}, limits: testLimits()}
	for _, tweak := range tweaks {
		tweak(&f.limits)
	}
	f.machine, f.otherMachine = f.addMachine("desk"), f.addMachine("laptop")
	f.repo, f.folder = f.addRepository("shop", f.machine, "/work/shop")
	f.other, f.otherFolder = f.addRepository("blog", f.otherMachine, "/work/blog")
	f.restart()
	return f
}

// restart makes a new service on the fixture's database, as a server that starts. The service
// before it must have stopped.
func (f *fixture) restart() {
	f.t.Helper()
	f.svc, f.stop = f.startStoppable(f.limits)
	f.t.Cleanup(f.stop)
}

// idle waits until the service drives no job.
func (f *fixture) idle() {
	f.t.Helper()
	f.until("the service drives no job", func() bool {
		f.svc.mu.Lock()
		defer f.svc.mu.Unlock()
		return len(f.svc.drivers) == 0
	})
}

func (f *fixture) write(write func(context.Context, *store.Tx) error) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), write); err != nil {
		var failure *store.Error
		if errors.As(err, &failure) {
			f.t.Fatalf("The write failed: %v (state %s, constraint %q)", err, failure.SQLState, failure.Constraint)
		}
		f.t.Fatalf("The write failed: %v", err)
	}
}

func (f *fixture) addMachine(name string) string {
	f.t.Helper()
	id := newID(f.t)
	arch := "amd64"
	facts, err := proto.Marshal(&linkv1.Facts{Os: "Linux", Arch: &arch, Cores: 8, MemoryBytes: 16 << 30})
	if err != nil {
		f.t.Fatal(err)
	}
	f.keys++
	key := make([]byte, 32)
	key[0] = byte(f.keys)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id, facts, harnesses_scanned,
    runs_agents, runs_tests, test_slots)
VALUES ($1, $2, $3, $3, 'approved', 1, $4, $5, true, true, false, 0)`, id, key, name, "token-"+id, facts)
		return err
	})
	return id
}

func (f *fixture) addRepository(name, machineID, path string) (string, string) {
	f.t.Helper()
	repositoryID, folderID := newID(f.t), newID(f.t)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, $2, 'main', false)`, repositoryID, name); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ($1, $2, $3, $4)`,
			folderID, repositoryID, machineID, path)
		return err
	})
	return repositoryID, folderID
}

// startStoppable makes a service whose loop the test can stop, as a server that shuts down.
func (f *fixture) startStoppable(limits Limits) (*Service, func()) {
	f.t.Helper()
	life, cancel := context.WithCancel(context.Background())
	engine := f.engine.engine()
	if f.real {
		engine = Engine{}
	}
	svc, err := New(Options{Store: f.db, Shutdown: life, Machines: f.hub, Conversations: f.chats, Engine: engine, Limits: limits, TeamWork: f.teamWork, ImportModels: f.importModels, Logger: slog.New(slog.NewTextHandler(&f.log, nil))})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := svc.ReconcileDatabase(life); err != nil {
		f.t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.Run(life)
	}()
	var once sync.Once
	return svc, func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}

func (f *fixture) checkout(folderID string) *lgtmv1.CheckoutRef {
	return &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: folderID}}
}

// startRequest is a request to analyse the first repository.
func (f *fixture) startRequest(agent, refresh bool) *lgtmv1.StartArchitectureAnalysisRequest {
	request := &lgtmv1.StartArchitectureAnalysisRequest{RepositoryId: f.repo, Checkout: f.checkout(f.folder), UseAgent: agent, Refresh: refresh}
	if agent {
		request.Harness, request.SignInId, request.ModelId = "claude", "sign-in-1", "model-1"
	}
	return request
}

// startJob starts an analysis of the first repository and returns the job.
func (f *fixture) startJob(agent, refresh bool) *lgtmv1.ArchitectureJob {
	f.t.Helper()
	request := f.startRequest(agent, refresh)
	response, err := f.svc.StartArchitectureAnalysis(f.t.Context(), connect.NewRequest(request))
	if err != nil {
		f.t.Fatalf("The analysis did not start: %v", err)
	}
	if response.Msg.GetAlreadyRunning() {
		f.t.Fatalf("Another analysis was already running.")
	}
	return response.Msg.GetJob()
}

// job reads a job from the database.
func (f *fixture) job(id string) jobRow {
	f.t.Helper()
	job, err := f.svc.loadJob(f.t.Context(), id)
	if err != nil {
		f.t.Fatalf("The job could not be read: %v", err)
	}
	return job
}

// until waits for a condition for at most ten seconds.
func (f *fixture) until(what string, condition func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			f.t.Fatalf("Timed out waiting until %s.", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// ended waits until a job no longer runs, and returns it.
func (f *fixture) ended(id string) jobRow {
	f.t.Helper()
	var job jobRow
	f.until("the job ends", func() bool {
		job = f.job(id)
		return !job.running()
	})
	return job
}

// succeed runs one analysis without an agent to its end and returns the job.
func (f *fixture) succeed(refresh bool) jobRow {
	f.t.Helper()
	job := f.ended(f.startJob(false, refresh).GetId())
	if job.state != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED {
		f.t.Fatalf("The analysis ended as %v: %s", job.state, job.failureSentence)
	}
	return job
}

// state reads what the page sees of a repository.
func (f *fixture) state(repositoryID string) *lgtmv1.ArchitectureState {
	f.t.Helper()
	var state *lgtmv1.ArchitectureState
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		state, _, err = f.svc.loadState(ctx, tx, repositoryID)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return state
}

// rows counts the rows of a table that belong to a repository.
func (f *fixture) rows(table, repositoryID string) int {
	f.t.Helper()
	var count int
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE repository_id = $1`, repositoryID).Scan(&count)
	}); err != nil {
		f.t.Fatal(err)
	}
	return count
}

// tool calls an Architecture tool as an agent on a machine, inside a write as Link does.
func (f *fixture) tool(agentID, machineID string, request *linkv1.ArchitectureToolRequest) *linkv1.CallToolResponse {
	f.t.Helper()
	var response *linkv1.CallToolResponse
	f.write(func(ctx context.Context, tx *store.Tx) error {
		var err error
		response, err = f.svc.CallTool(ctx, tx, machineID, &linkv1.CallToolRequest{
			AgentId: agentID, CallId: newID(f.t), Tool: &linkv1.CallToolRequest_Architecture{Architecture: request},
		})
		return err
	})
	return response
}

// submit hands in a plan as the agent of the first repository.
func (f *fixture) submit(agentID string, plan *lgtmv1.ArchitecturePlan) *linkv1.ArchitectureToolResult {
	f.t.Helper()
	response := f.tool(agentID, f.machine, &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_SubmitPlan{SubmitPlan: plan}})
	if response.GetArchitecture() == nil {
		f.t.Fatalf("The plan was refused outright: %v", response.GetRefusal().GetSentence())
	}
	return response.GetArchitecture()
}

// turnEnds reports the end of a turn of an agent on a machine, inside a write as Link does.
// describe calls architecture_describe as the agent on the checkout's runner.
func (f *fixture) describe(agentID string, descriptions ...*lgtmv1.ArchitecturePlanDescription) *linkv1.CallToolResponse {
	f.t.Helper()
	return f.tool(agentID, f.machine, &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Describe{
		Describe: &linkv1.ArchitectureDescriptionBatch{Descriptions: descriptions},
	}})
}

func (f *fixture) turnEnds(agentID, machineID string) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return f.svc.TurnEnded(ctx, tx, machineID, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{AgentId: agentID}}})
	})
}

// goodPlan is a plan that the fake check accepts for the default scan.
func goodPlan() *lgtmv1.ArchitecturePlan {
	return &lgtmv1.ArchitecturePlan{Name: "Shop", Summary: "A shop.", Areas: []*lgtmv1.ArchitecturePlanArea{
		{Id: "web", Label: "Website", Paths: []string{"web/**"}},
		{Id: "server", Label: "Server", Paths: []string{"server/**"}},
		{Id: "legacy", Label: "Old importer", Paths: []string{"legacy/**"}},
	}}
}

// code returns the Connect code of an error.
func code(err error) connect.Code { return connect.CodeOf(err) }

// planning waits until a job waits for the plan of its agent.
func (f *fixture) planning(id string) {
	f.t.Helper()
	f.until("the job waits for a plan", func() bool { return f.job(id).planning() })
}

// cancel cancels a job as the person does.
func (f *fixture) cancel(id string) *lgtmv1.ArchitectureJob {
	f.t.Helper()
	response, err := f.svc.CancelArchitectureAnalysis(f.t.Context(), connect.NewRequest(&lgtmv1.CancelArchitectureAnalysisRequest{JobId: id}))
	if err != nil {
		f.t.Fatalf("The job could not be cancelled: %v", err)
	}
	return response.Msg.GetJob()
}

// lookup reads the overview as an agent of the first repository's runner.
func (f *fixture) lookup(agentID string) *linkv1.CallToolResponse {
	f.t.Helper()
	return f.tool(agentID, f.machine, &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{
		Lookup: &linkv1.ArchitectureLookup{Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW},
	}})
}

// board reads the system view of a graph.
func (f *fixture) board(graphID string) (*lgtmv1.ArchitectureBoard, error) {
	response, err := f.svc.GetArchitectureBoard(f.t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureBoardRequest{GraphId: graphID}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetBoard(), nil
}

// usage records the tokens of one turn of an agent, as the usage part does.
func (f *fixture) usage(agentID string, turn int, tokens, priced int64, picoUSD string) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		var cost any
		if picoUSD != "" {
			cost = picoUSD
		}
		_, err := tx.Exec(ctx, `
INSERT INTO usage_turns (agent_id, start_id, turn, machine_id, harness, project_id, repository_id, account_key,
    recorded_at, price_version, has_counts, tokens, priced_tokens, cost_pico_usd)
VALUES ($1, 'start', $2, $3, 'claude', '', $4, 'account', $5, 'v1', true, $6, $7, $8)`,
			agentID, int64(turn), f.machine, f.repo, time.Now().UTC(), tokens, priced, cost)
		return err
	})
}

// distinctText is a name and a sentence for the item with a number, in words that few other numbers
// share, as an agent writes that read each file.
func distinctText(n int) (label, summary string) {
	does := strings.Fields("Prices Packs Ships Counts Sorts Prints Weighs Labels Books Refunds Tracks Greets Bills Stacks Audits Taxes Quotes Routes Grades Merges Holds")
	what := strings.Fields("parcels baskets invoices coupons pallets returns receipts samples vouchers gifts stamps crates orders tickets rebates carts swaps")
	who := strings.Fields("drivers clerks buyers auditors suppliers couriers cashiers managers packers students tenants farmers bakers")
	when := strings.Fields("overnight weekly twice abroad early late indoors monthly offline daily yearly")
	verb, thing, person, moment := does[n%len(does)], what[n*7%len(what)], who[n*5%len(who)], when[n*3%len(when)]
	return strings.TrimSuffix(verb, "s") + " " + thing + " " + moment, verb + " " + moment + " " + thing + " so that " + person + " find them " + when[n/11%len(when)] + "."
}
