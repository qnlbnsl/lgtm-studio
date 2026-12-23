package linktest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
	"google.golang.org/protobuf/proto"
)

const (
	heldStartsGate = "The machine is checking its running agents."
	heldStartsGoal = "Hold the paired checkout during reconciliation."
	heldRelease    = "before-release-buffered"
)

// This group of 13 paired cases took 51 seconds alone with the race detector on 2026-11-29, four cases at a time
// (pairedParallel). Its longest case, ServerBehindUnknownStart/Queued, took 26 seconds of runner, guard and server
// round trips; it waits for no limit of the product.
func TestSprintFiveHeldStarts(t *testing.T) {
	t.Parallel()
	t.Run("OldInventoryLostWelcome", func(t *testing.T) {
		t.Parallel()
		t.Run("Retained", parallel(testHeldStartsLostWelcome))
		t.Run("WaitingApproval", parallel(testHeldStartsWaitingApproval))
		t.Run("OccupiedPermits", func(t *testing.T) {
			t.Parallel()
			requirePostgres(t)
			testPairedReplayWithOccupiedPermits(t)
		})
	})
	t.Run("ServerBehindUnknownStart", func(t *testing.T) {
		t.Parallel()
		t.Run("Live", func(t *testing.T) { t.Parallel(); testHeldStartsUnknown(t, false) })
		t.Run("Queued", func(t *testing.T) { t.Parallel(); testHeldStartsUnknown(t, true) })
		t.Run("HandedRunnerBehind", parallel(testHeldStartsHanded))
	})
	t.Run("MissingRecordedStart", func(t *testing.T) {
		t.Parallel()
		t.Run("Absent", func(t *testing.T) { t.Parallel(); testHeldStartsMissing(t, "absent") })
		t.Run("Dead", func(t *testing.T) { t.Parallel(); testHeldStartsMissing(t, "dead") })
		t.Run("RunChanged", func(t *testing.T) { t.Parallel(); testHeldStartsMissing(t, "run-changed") })
		t.Run("MaximumInventoryRollback", parallel(testHeldStartsMaximumRollback))
	})
}

// heldStartsShortSweep is the short interval of the agent sweep (production thirty seconds).
const heldStartsShortSweep = time.Second

type heldStartsEventGate struct {
	number  uint64
	release chan struct{}
}

type heldStartsOfferGate struct {
	matches func(*linkv1.Command) bool
	arrived chan string
	release chan struct{}
}

type heldStartsFixture struct {
	commandFixture
	web         sprintFiveOutputFixture
	wire        itemSevenWire
	checkpoints itemSevenCheckpoints
	eventGate   atomic.Pointer[heldStartsEventGate]
	offerGate   atomic.Pointer[heldStartsOfferGate]
	scriptError atomic.Bool
	scripts     string
	marks       string
	leg         *relayLeg
	run         *runningRunner
}

// newHeldStartsFixture starts the pair. Each configure function may change the options of the server first.
func newHeldStartsFixture(t *testing.T, seams servertest.LinkSeams, lost *lostHistoryWelcome, configure ...func(*servertest.Options)) *heldStartsFixture {
	t.Helper()
	f := new(heldStartsFixture)
	options := servertest.Options{Password: fixturePassword, LinkSeams: seams}
	for _, change := range configure {
		change(&options)
	}
	f.server = startPairedServer(t, options)
	f.page = f.server.Clients(t)
	f.web.server, f.web.page, f.web.projects = f.server, f.page, projectService(f.server)
	f.web.agents = lgtmv1connect.NewAgentServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	f.relay = startRelayWithControls(t, f.wire.client(t, f.server.URL), relayControls{
		observeUpstreamReply: func(*linkv1.OpenResponse) {},
		beforeReply: func(ctx context.Context, reply *linkv1.OpenResponse) bool {
			if lost != nil && !lost.beforeReply(ctx, reply) {
				return false
			}
			command := reply.GetCommand()
			if gate := f.offerGate.Load(); command != nil && gate != nil && gate.matches(command) && f.offerGate.CompareAndSwap(gate, nil) {
				gate.arrived <- command.GetId()
				select {
				case <-gate.release:
				case <-ctx.Done():
					return false
				}
			}
			return true
		},
		holdEvent: func(number uint64) <-chan struct{} {
			if gate := f.eventGate.Load(); gate != nil && number == gate.number {
				return gate.release
			}
			return nil
		},
	})
	f.opts = newClient(t, new(diagnostics))
	f.probe = installVersionProbe(t, &f.opts)
	f.id = join(t, f.page, f.opts, f.relay.address)
	f.db = openObserver(t, f.server)
	f.scripts, f.marks = t.TempDir(), t.TempDir()
	tools := itemSevenTools(t, f.scripts, f.checkpoints.callback)
	if !attachSprintFiveOutputRunner(t, &f.opts, sprintFiveOutputRunnerFixture(tools)) {
		t.Fatal("The real runner does not expose the scripted Runner fixture.")
	}
	if os.WriteFile(filepath.Join(f.scripts, "describe.json"),
		sprintFiveOutputDescribe(t, f.marks, sprintFiveOutputSafeLabel), 0o600) != nil {
		t.Fatal("Could not write the held-start description script.")
	}
	f.wire.onStart = func(id string, command *linkv1.StartAgent) {
		// A repeated offer keeps the original script and its independent markers.
		if _, err := os.Stat(filepath.Join(f.scripts, id+".json")); err == nil {
			return
		}
		dir := filepath.Join(f.marks, id)
		if os.Mkdir(dir, 0o700) != nil {
			f.scriptError.Store(true)
			return
		}
		// Store the script before the actual offer can reach the runner.
		scenario := newSprintFiveScenario(t, dir, command.GetResolvedPath(), command.GetGoal())
		if os.WriteFile(filepath.Join(f.scripts, id+".json"), sprintFiveStartScript(scenario.encode(t), command, f.opts), 0o600) != nil {
			f.scriptError.Store(true)
		}
	}
	t.Cleanup(func() { f.cleanupGroups(t) })
	return f
}

func (f *heldStartsFixture) cleanupGroups(t *testing.T) {
	t.Helper()
	dirs, _ := os.ReadDir(f.marks)
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		fixture := sprintFiveOutputFixture{marks: filepath.Join(f.marks, dir.Name())}
		fixture.cleanupGroups(t)
	}
}

func (f *heldStartsFixture) holdEvent(number uint64) func() {
	gate := &heldStartsEventGate{number: number, release: make(chan struct{})}
	f.eventGate.Store(gate)
	return func() {
		if f.eventGate.CompareAndSwap(gate, nil) {
			close(gate.release)
		}
	}
}

func (f *heldStartsFixture) holdOffer(matches func(*linkv1.Command) bool) (*heldStartsOfferGate, func()) {
	gate := &heldStartsOfferGate{matches: matches, arrived: make(chan string, 1), release: make(chan struct{})}
	f.offerGate.Store(gate)
	return gate, sync.OnceFunc(func() { close(gate.release) })
}

func (f *heldStartsFixture) cut(t *testing.T) {
	t.Helper()
	f.relay.blockNew.Store(true)
	f.leg.cut()
	joinHistoryLeg(t, f.leg)
	receive(t, f.leg.repliesDone, "the cut held-start reply relay to exit")
	waitHistoryDisconnect(t, &f.commandFixture)
}

func (f *heldStartsFixture) nextLeg(t *testing.T) *relayLeg {
	t.Helper()
	f.relay.blockNew.Store(false)
	f.leg = receive(t, f.relay.legs, "the next held-start stream")
	return f.leg
}

func (f *heldStartsFixture) start(t *testing.T, approved bool) *relayLeg {
	t.Helper()
	if approved {
		approve(t, f.page, f.id, "Held-start fixture")
	}
	f.relay.blockNew.Store(false)
	f.run = startRunner(t, f.opts)
	return f.nextLeg(t)
}

func (f *heldStartsFixture) ready(t *testing.T, leg *relayLeg) sprintFiveRelayReport {
	t.Helper()
	welcome := waitForWelcome(t, leg)
	fresh := waitHeldReport(t, leg, "held-start inventory to cross the relay", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_starts" && report.stage == "forwarded" &&
			report.number > max(welcome.lastEventNumber, welcome.mark)
	})
	waitForAck(t, leg, fresh.number)
	if !f.inventoryApplied(t) {
		t.Fatal("The acknowledged fresh report did not open the stream's start inventory gate.")
	}
	return fresh
}

func (f *heldStartsFixture) inventoryApplied(t *testing.T) bool {
	t.Helper()
	return scalar[bool](t, f.db, `
SELECT EXISTS (SELECT FROM link_connections WHERE machine_id=$1 AND agent_starts_received)`, f.id)
}

func (f *heldStartsFixture) checkout(t *testing.T) *webv1.AddRepositoryResponse {
	t.Helper()
	root, _, _ := gitCheckout(t)
	return requireAddReply(t, addFolder(t.Context(), f.web.projects, f.id, newPairedID(), root), f.id, root)
}

func (f *heldStartsFixture) startReady(t *testing.T) *relayLeg {
	t.Helper()
	leg := f.start(t, true)
	f.ready(t, leg)
	f.web.id = f.id
	f.web.waitChoice(t)
	waitFor(t, 15*time.Second, "the standing and description commands to settle", func() bool {
		return scalar[bool](t, f.db, "SELECT NOT EXISTS (SELECT FROM link_commands WHERE machine_id=$1 AND outcome IS NULL)", f.id)
	})
	return leg
}

func (f *heldStartsFixture) create(t *testing.T, repository string) (*webv1.CreateProjectResponse, error) {
	t.Helper()
	fixture := itemSevenFixture{projectFixture: &projectFixture{commandFixture: commandFixture{id: f.id}}}
	return fixture.createProject(t.Context(), f.web.projects, newPairedID(), &webv1.CreateProjectRequest{
		RepositoryId: repository, Goal: heldStartsGoal,
		ModelId: proto.String(accountUsageOpus), EffortId: proto.String("high"),
		PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY.Enum(),
	})
}

func (f *heldStartsFixture) startProject(t *testing.T, repository string) *webv1.CreateProjectResponse {
	t.Helper()
	reply, err := f.create(t, repository)
	if err != nil || reply.GetProjectId() == "" || reply.GetLeadAgentId() == "" {
		t.Fatalf("The ready fixture did not accept a new project (%s).", connect.CodeOf(err))
	}
	return reply
}

func (f *heldStartsFixture) projectWrites(t *testing.T) [5]int {
	t.Helper()
	var writes [5]int
	if f.db.QueryRow(t.Context(), `SELECT
    (SELECT count(*) FROM projects WHERE machine_id=$1),
    (SELECT count(*) FROM thread_items i JOIN agents a ON i.agent_id=a.id WHERE a.machine_id=$1 AND i.kind='user'),
    (SELECT count(*) FROM agents WHERE machine_id=$1),
    (SELECT count(*) FROM repository_folders WHERE machine_id=$1 AND held_by_agent_id IS NOT NULL),
    (SELECT count(*) FROM link_commands WHERE machine_id=$1 AND action='start_agent')`, f.id).
		Scan(&writes[0], &writes[1], &writes[2], &writes[3], &writes[4]) != nil {
		t.Fatal("Could not count the private project, goal, lead, hold and command records.")
	}
	return writes
}

func (f *heldStartsFixture) requireRefused(t *testing.T, repository string, code connect.Code, message string) {
	t.Helper()
	before := f.projectWrites(t)
	_, err := f.create(t, repository)
	requireItemSevenRefusal(t, err, code, message, "CreateProject while a held-start gate is closed")
	if f.projectWrites(t) != before {
		t.Fatal("The refused project left a project, goal, lead, hold or start command.")
	}
}

func (f *heldStartsFixture) startID(t *testing.T, reply *webv1.CreateProjectResponse) string {
	t.Helper()
	return scalar[string](t, f.db, "SELECT start_id FROM agents WHERE id=$1", reply.GetLeadAgentId())
}

func (f *heldStartsFixture) live(t *testing.T, reply *webv1.CreateProjectResponse) (sprintFiveRelayReport, sprintFiveGroup) {
	t.Helper()
	id := f.startID(t, reply)
	report := waitHeldReport(t, f.leg, "the exact AgentStarted report to cross the relay", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_started" && report.stage == "forwarded" &&
			report.agentID == reply.GetLeadAgentId() && report.startID == id
	})
	waitForAck(t, f.leg, report.number)
	if f.scriptError.Load() {
		t.Fatal("Could not prepare the scripted lead.")
	}
	group := readSprintFiveGroup(t, filepath.Join(f.marks, id, "child.json"))
	if !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The scripted lead's child group was already gone.")
	}
	f.requireWorking(t, report)
	return report, group
}

func (f *heldStartsFixture) requireWorking(t *testing.T, start sprintFiveRelayReport) {
	t.Helper()
	agent := f.web.agent(t, start.agentID)
	if agent.GetState() != webv1.AgentState_AGENT_STATE_WORKING || agent.GetActiveTurn() != 1 || !agent.GetHoldsFolder() {
		t.Fatal("The lead was not working on its first turn with a held folder before inventory.")
	}
	f.requireProducer(t, start)
}

func (f *heldStartsFixture) requireProducer(t *testing.T, start sprintFiveRelayReport) {
	t.Helper()
	if !scalar[bool](t, f.db, "SELECT start_id=$2 AND run_id=$3 AND session_id=$4 FROM agents WHERE id=$1",
		start.agentID, start.startID, start.runID, start.sessionID) {
		t.Fatal("Reconciliation replaced the recorded start, producing run or session.")
	}
}

func (f *heldStartsFixture) capture(t *testing.T) string {
	t.Helper()
	f.cut(t)
	closeSprintFiveObserver(t, f.db)
	return captureSprintFiveSnapshot(t, f.server)
}

func (f *heldStartsFixture) restore(t *testing.T, snapshot string) {
	t.Helper()
	if !f.db.IsClosed() {
		closeSprintFiveObserver(t, f.db)
	}
	restoreSprintFiveSnapshot(t, f.server, snapshot)
	f.db = openObserver(t, f.server)
}

func waitHeldReport(t *testing.T, leg *relayLeg, description string, match func(sprintFiveRelayReport) bool) sprintFiveRelayReport {
	t.Helper()
	var report sprintFiveRelayReport
	waitFor(t, 25*time.Second, description, func() bool {
		trace := leg.observeSprintFive()
		if i := slices.IndexFunc(trace.reports, match); i >= 0 {
			report = trace.reports[i]
			return true
		}
		return false
	})
	return report
}

func heldStartEntry(report sprintFiveRelayReport, start sprintFiveRelayReport, live bool) bool {
	return slices.Contains(report.starts, sprintFiveHeldStart{agentID: start.agentID, startID: start.startID, runID: start.runID, processAlive: live})
}

func heldOfferPosition(leg *relayLeg, id string) int {
	return slices.IndexFunc(leg.observe().sends, func(send frameSend) bool {
		return send.kind == "upstream_command" && send.commandID == id
	})
}

func (f *heldStartsFixture) requireUnoffered(t *testing.T, leg *relayLeg, id string, seq int64) {
	t.Helper()
	if heldOfferPosition(leg, id) >= 0 || !scalar[bool](t, f.db, `
SELECT seq=$2 AND NOT handoff_started AND NOT dispatched AND outcome IS NULL
FROM link_commands WHERE id=$1`, id, seq) {
		t.Fatal("A waiting command changed order or acquired a durable or wire offer before its gate.")
	}
}

func (f *heldStartsFixture) requireCleanup(t *testing.T, start sprintFiveRelayReport, unknown bool) {
	t.Helper()
	if !scalar[bool](t, f.db, `
SELECT count(*)=1 AND bool_and(unknown_start=$4 AND command_id IS NOT NULL)
FROM agent_stop_intents WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3`,
		f.id, start.agentID, start.startID, unknown) {
		t.Fatal("Reconciliation did not store exactly one cleanup intent for the reported identity.")
	}
}

func heldCleanupOf(start sprintFiveRelayReport) func(*linkv1.Command) bool {
	return func(command *linkv1.Command) bool {
		stop := command.GetStopAgent()
		return stop.GetAgentId() == start.agentID && stop.GetStartId() == start.startID
	}
}

func (f *heldStartsFixture) releaseReport(t *testing.T, start sprintFiveRelayReport, after uint64) sprintFiveRelayReport {
	t.Helper()
	report := waitHeldReport(t, f.leg, "matching numbered cleanup to cross the relay", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_ended" && report.stage == "forwarded" && report.number > after &&
			report.agentID == start.agentID && report.startID == start.startID
	})
	waitForAck(t, f.leg, report.number)
	return report
}

func (f *heldStartsFixture) stopLead(t *testing.T, start sprintFiveRelayReport) {
	t.Helper()
	request := connect.NewRequest(&webv1.StopAgentRequest{AgentId: start.agentID})
	request.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.web.agents.StopAgent(t.Context(), request); err != nil {
		t.Fatalf("The fixture could not request stop (%s).", connect.CodeOf(err))
	}
}

func (f *heldStartsFixture) requireFailure(t *testing.T, start sprintFiveRelayReport, why webv1.AgentFailureReason, note webv1.ThreadNoteKind, held bool) {
	t.Helper()
	agent := f.web.agent(t, start.agentID)
	if agent.GetState() != webv1.AgentState_AGENT_STATE_FAILED || agent.ActiveTurn != nil ||
		agent.GetFailure().GetReason() != why || agent.GetFailure().GetBeforeStart() || agent.GetHoldsFolder() != held {
		t.Fatal("The reconciled lead did not retain the expected failure, ended turn and reservation.")
	}
	items, ok := f.web.thread(t, start.agentID)
	if !ok || !slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
		return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetTurn() == 1 && goalPart(item.GetText()) == heldStartsGoal
	}) {
		t.Fatal("The saved first goal was missing after reconciliation.")
	}
	notes := 0
	for _, item := range items {
		if item.GetNote() != nil {
			if item.GetNote().GetKind() != note || item.GetTurn() != 1 {
				t.Fatal("Reconciliation added a different note or attached it to a different turn.")
			}
			notes++
		}
	}
	if notes != 1 {
		t.Fatal("The active turn did not receive exactly one failure note.")
	}
	f.requireProducer(t, start)
}

func testHeldStartsLostWelcome(t *testing.T) {
	requirePostgres(t)
	lost := newLostHistoryWelcome()
	type preparedScan struct {
		id   string
		done chan struct{}
	}
	claims := make(chan preparedScan, 1)
	var holdClaim, holdAdoption atomic.Bool
	entered, resume := make(chan struct{}, 1), make(chan struct{})
	f := newHeldStartsFixture(t, servertest.LinkSeams{
		BeforeCommandSend: func(ctx context.Context, _, command string) error {
			if !holdClaim.Load() {
				return nil
			}
			done := make(chan struct{})
			defer close(done)
			select {
			case claims <- preparedScan{id: command, done: done}:
			case <-ctx.Done():
				return ctx.Err()
			}
			<-ctx.Done()
			return ctx.Err()
		},
	}, lost)
	f.opts.AfterHistoryAdoption = func(ctx context.Context) {
		if holdAdoption.Swap(false) {
			entered <- struct{}{}
			select {
			case <-resume:
			case <-ctx.Done():
			}
		}
	}
	initial := f.startReady(t)
	repository := f.checkout(t).GetRepository().GetId()
	waitForClientToProcessReplies(t, initial)
	baseline := mark(t, f.db, f.id)
	openPrefix := f.holdEvent(baseline + 1)

	// The real scan leaves a durable, known result behind its numbered report.
	// Its dependent scan and the start are both accepted before the reset.
	staged := requestScanOn(t, &f.commandFixture, initial)
	result := waitForResult(t, initial, staged, commandDone)
	if result.lastEventNumber != baseline+1 {
		t.Fatal("The control scan did not stage behind the first retained report.")
	}
	waitFor(t, 10*time.Second, "the known scan result to stage", func() bool {
		return scalar[bool](t, f.db, `
SELECT coalesce(staged_outcome='done' AND staged_event_number=$2, false) FROM link_commands WHERE id=$1`,
			staged.id, result.lastEventNumber)
	})
	holdClaim.Store(true)
	requestScan(t, &f.commandFixture)
	claim := receive(t, claims, "the second scan's prepared claim")
	scan := queuedHistoryScan{id: claim.id, seq: scalar[int64](t, f.db,
		"SELECT seq FROM link_commands WHERE id=$1 AND action='scan_harnesses'", claim.id)}
	project := f.startProject(t, repository)
	startID := f.startID(t, project)
	startSeq := scalar[int64](t, f.db, "SELECT seq FROM link_commands WHERE id=$1", startID)
	if scan.id == staged.id || startSeq <= scan.seq {
		t.Fatal("The unoffered start did not keep its order after the queued scan.")
	}
	f.requireUnoffered(t, initial, scan.id, scan.seq)
	f.requireUnoffered(t, initial, startID, startSeq)
	f.cut(t)
	receive(t, claim.done, "the prepared scan writer to exit before the next leg")

	// The preceding real stream emits the old snapshot. Leave that snapshot and
	// the preceding scan report in the running runner's durable replay suffix.
	predecessor := f.nextLeg(t)
	old := waitHeldReport(t, predecessor, "the previous stream's real inventory to be retained", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_starts" && report.stage == "held"
	})
	prepared := receive(t, claims, "the same scan claim to wait on the inventory-producing stream")
	if prepared.id != scan.id {
		t.Fatal("Another command overtook the waiting scan before history repair.")
	}
	f.cut(t)
	receive(t, prepared.done, "the inventory-producing stream's writer to stop")
	holdClaim.Store(false)
	openPrefix()

	// Move only the staged result's fence beyond the retained suffix. The
	// first admission removes that reset cause without moving the server mark.
	const stagedBeyondFixtureHistory uint64 = 1 << 62
	execute(t, f.db, "UPDATE link_commands SET staged_event_number=$2 WHERE id=$1", staged.id, stagedBeyondFixtureHistory)
	standing := f.rename(t, "Lost held-start Welcome")
	lost.armed.Store(true)
	first := f.nextLeg(t)
	firstMark := lost.wait(t, &f.commandFixture, first)
	firstHello := first.observe()
	if firstMark != baseline || firstHello.acknowledgedEventNumber != baseline ||
		firstHello.lastEventNumber < old.number || firstHello.lastEventNumber >= stagedBeyondFixtureHistory {
		t.Fatal("The lost reset Welcome did not preserve the committed mark and the runner's longer retained history.")
	}
	waitForHistoryStandingOffer(t, first, standing)
	f.requireUnoffered(t, first, scan.id, scan.seq)
	f.requireUnoffered(t, first, startID, startSeq)
	lost.cut(t, &f.commandFixture, first)
	f.requireUnoffered(t, first, scan.id, scan.seq)
	f.requireUnoffered(t, first, startID, startSeq)
	waitForStoredResult(t, f.db, staged, "done")

	holdAdoption.Store(true)
	retry := f.nextLeg(t)
	welcome := waitForWelcome(t, retry)
	if welcome.hello != firstHello.hello || welcome.mark != baseline ||
		welcome.acknowledgedEventNumber != baseline || welcome.lastEventNumber < firstHello.lastEventNumber {
		t.Fatal("The retry did not preserve the run, mark and retained prefix of the lost leg.")
	}
	receive(t, entered, "durable history adoption before the first runner frame")
	openFresh := f.holdEvent(welcome.lastEventNumber + 1)
	defer openFresh()
	waitForHistoryStandingOffer(t, retry, standing)
	f.requireUnoffered(t, retry, scan.id, scan.seq)
	f.requireUnoffered(t, retry, startID, startSeq)
	if slices.ContainsFunc(retry.observe().sends, isHistoryRunnerFrame) {
		t.Fatal("A runner frame crossed before the adoption checkpoint was released.")
	}
	f.requireRefused(t, repository, connect.CodeUnavailable, heldStartsGate)
	close(resume)

	// The first non-inventory frame qualifies for the local history check.
	// The last retained report can commit without opening the start gate.
	waitForAck(t, retry, old.number)
	replayed := waitHeldReport(t, retry, "the same retained inventory to cross on retry", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_starts" && report.stage == "forwarded" && report.number == old.number
	})
	if !slices.Equal(old.starts, replayed.starts) {
		t.Fatal("Replay changed the previous stream's inventory.")
	}
	scanOffer := waitForCommand(t, retry, scanAction, 0)
	trace := retry.observe()
	firstFrame := slices.IndexFunc(trace.sends, isHistoryRunnerFrame)
	if scanOffer.id != scan.id || scanOffer.attempt < 1 || firstFrame < 0 ||
		trace.sends[firstFrame] == (frameSend{kind: "event", number: old.number}) ||
		heldOfferPosition(retry, scan.id) <= firstFrame {
		t.Fatal("The queued scan did not follow the first non-inventory frame with its original identity.")
	}
	fresh := waitHeldReport(t, retry, "the retry's distinct fresh inventory to stay held", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_starts" && report.stage == "held" && report.number > welcome.lastEventNumber
	})
	waitForAck(t, retry, welcome.lastEventNumber)
	if f.inventoryApplied(t) || mark(t, f.db, f.id) != welcome.lastEventNumber {
		t.Fatal("The acknowledged old inventory opened readiness or the fresh inventory crossed its hold.")
	}
	f.requireUnoffered(t, retry, startID, startSeq)
	f.requireRefused(t, repository, connect.CodeUnavailable, heldStartsGate)
	openFresh()
	if accepted := f.ready(t, retry); accepted.number != fresh.number {
		t.Fatal("The gate opened for a different report than the held fresh inventory.")
	}
	f.live(t, project)
	requireHeldStartOfferOnce(t, retry, startID, fresh.number)
	waitForStoredResult(t, f.db, scanOffer, "done")
}

func (f *heldStartsFixture) rename(t *testing.T, name string) string {
	t.Helper()
	if _, err := f.page.RenameRunner(t.Context(), connect.NewRequest(&webv1.RenameRunnerRequest{Id: f.id, Name: name})); err != nil {
		t.Fatal("Could not enqueue the independent standing update.")
	}
	return scalar[string](t, f.db, `
SELECT id FROM link_commands WHERE machine_id=$1 AND action='set_state' ORDER BY seq DESC LIMIT 1`, f.id)
}

func requireHeldStartOfferOnce(t *testing.T, leg *relayLeg, startID string, fresh uint64) {
	t.Helper()
	trace := leg.observe()
	event := slices.Index(trace.sends, frameSend{kind: "event", number: fresh})
	offer := heldOfferPosition(leg, startID)
	count := 0
	for _, command := range leg.observeSprintFive().commands {
		if command.kind == "start_agent" && command.commandID == startID {
			count++
		}
	}
	if event < 0 || offer <= event || count != 1 {
		t.Fatal("The relay did not observe one delivery of the original start after the fresh inventory.")
	}
}

func testHeldStartsWaitingApproval(t *testing.T) {
	requirePostgres(t)
	f := newHeldStartsFixture(t, servertest.LinkSeams{}, nil)
	f.startReady(t)
	repository := f.checkout(t).GetRepository().GetId()
	f.cut(t)
	execute(t, f.db, "UPDATE machines SET approval='waiting', state_revision=state_revision+1 WHERE id=$1", f.id)
	leg := f.nextLeg(t)
	welcome := waitForWelcome(t, leg)
	if welcome.approval != linkv1.Approval_APPROVAL_WAITING {
		t.Fatal("The waiting control did not receive a waiting Welcome.")
	}
	waitFor(t, 20*time.Second, "the waiting stream to acknowledge its heartbeat", func() bool {
		return leg.observe().heartbeatAcks > 0
	})
	if f.inventoryApplied(t) || len(leg.observeSprintFive().reports) != 0 || len(leg.observe().events) != 0 {
		t.Fatal("A waiting stream sent new inventory before approval.")
	}
	f.requireRefused(t, repository, connect.CodeUnavailable, "The machine is not connected.")
	openFresh := f.holdEvent(welcome.mark + 1)
	approve(t, f.page, f.id, "Held-start fixture")
	waitHeldReport(t, leg, "fresh approval inventory to reach its hold", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_starts" && report.stage == "held" && report.number > welcome.lastEventNumber
	})
	f.requireRefused(t, repository, connect.CodeUnavailable, heldStartsGate)
	// The Welcome of this stream had no connection token. The description of a sign-in calls the server
	// for its material and needs one, so the runner opens a new stream as soon as it receives the
	// description (issue 1643, item 8). Hold that offer until the gate of this stream was read.
	describe, offerDescription := f.holdOffer(func(command *linkv1.Command) bool {
		return command.GetDescribeHarness().GetSignInId() != ""
	})
	defer offerDescription()
	openFresh()
	receive(t, describe.arrived, "the description of the sign-in after approval")
	waitFor(t, 15*time.Second, "the fresh approval inventory to open the stream's start inventory gate", func() bool {
		return f.inventoryApplied(t)
	})
	offerDescription()
	f.ready(t, f.nextLeg(t))
	f.live(t, f.startProject(t, repository))
}

func testHeldStartsUnknown(t *testing.T, queued bool) {
	requirePostgres(t)
	var park atomic.Bool
	claim, writerDone := make(chan string, 1), make(chan struct{})
	f := newHeldStartsFixture(t, servertest.LinkSeams{
		BeforeCommandSend: func(ctx context.Context, _, id string) error {
			if !park.Swap(false) {
				return nil
			}
			claim <- id
			defer close(writerDone)
			<-ctx.Done()
			return ctx.Err()
		},
	}, nil)
	f.startReady(t)
	checkout := f.checkout(t)
	repository := checkout.GetRepository().GetId()
	baseline := mark(t, f.db, f.id)
	waitForAck(t, f.leg, baseline)
	waitForClientToProcessReplies(t, f.leg)
	empty := f.capture(t)
	f.restore(t, empty)
	f.ready(t, f.nextLeg(t))

	var pendingID string
	var pendingSeq int64
	var pending *webv1.CreateProjectResponse
	target := empty
	if queued {
		park.Store(true)
		pending = f.startProject(t, repository)
		pendingID = f.startID(t, pending)
		if receive(t, claim, "the queued start's prepared claim") != pendingID {
			t.Fatal("A different command entered the prepared-claim checkpoint.")
		}
		pendingSeq = scalar[int64](t, f.db, "SELECT seq FROM link_commands WHERE id=$1", pendingID)
		if !scalar[bool](t, f.db, "SELECT sent_stream_id IS NOT NULL FROM link_commands WHERE id=$1", pendingID) {
			t.Fatal("The checkpoint did not witness a durable prepared claim.")
		}
		f.requireUnoffered(t, f.leg, pendingID, pendingSeq)
		f.cut(t)
		receive(t, writerDone, "the cancelled prepared writer to exit before capture")
		f.requireUnoffered(t, f.leg, pendingID, pendingSeq)
		closeSprintFiveObserver(t, f.db)
		target = captureSprintFiveSnapshot(t, f.server)
		f.restore(t, empty)
		f.ready(t, f.nextLeg(t))
	}

	old := f.startProject(t, repository)
	start, group := f.live(t, old)
	waitForClientToProcessReplies(t, f.leg)
	head := mark(t, f.db, f.id)
	waitForAck(t, f.leg, head)
	waitForClientToProcessReplies(t, f.leg)
	f.cut(t)
	f.restore(t, target)
	oldMark := mark(t, f.db, f.id)
	if oldMark >= start.number || !sprintFiveGroupAlive(group.PGID) ||
		scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM agents WHERE id=$1)", start.agentID) {
		t.Fatal("The restored image did not forget the acknowledged live start while its process group stayed up.")
	}

	offer, releaseOffer := f.holdOffer(heldCleanupOf(start))
	defer releaseOffer()
	openInventory := f.holdEvent(head + 1)
	leg := f.nextLeg(t)
	welcome := waitForWelcome(t, leg)
	if welcome.mark != head || welcome.acknowledgedEventNumber != head || welcome.hello.runID != start.runID ||
		mark(t, f.db, f.id) != head {
		t.Fatal("Server-behind admission did not raise the mark to the live runner's acknowledged floor.")
	}
	if queued {
		f.requireUnoffered(t, leg, pendingID, pendingSeq)
	}
	inventory := waitHeldReport(t, leg, "fresh inventory to report the forgotten process alive", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_starts" && report.stage == "held" && report.number > max(head, welcome.lastEventNumber)
	})
	if !heldStartEntry(inventory, start, true) || f.inventoryApplied(t) {
		t.Fatal("The held fresh inventory did not name the exact unknown live start before application.")
	}
	f.requireRefused(t, repository, connect.CodeUnavailable, heldStartsGate)
	openInventory()
	f.ready(t, leg)
	stopID := receive(t, offer.arrived, "the exact unknown-start cleanup to wait on the relay")
	f.requireCleanup(t, start, true)
	if !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The unknown group ended before the cleanup offer crossed the relay.")
	}

	var refused uint64
	if queued {
		// Since stage 1, part 5, the lead of a work project works in a worktree of its own, so the
		// unknown lead no longer occupies the folder of the queued start ("Several projects on one
		// repository at once" in docs/specs/2026-12-01-repositories-in-full-design.md). The queued
		// start keeps its order and now starts, where it was refused before.
		started := waitHeldReport(t, leg, "the runner to start the queued start in its own worktree", func(report sprintFiveRelayReport) bool {
			return (report.kind == "agent_started" || report.kind == "agent_start_failed") && report.stage == "forwarded" &&
				report.agentID == pending.GetLeadAgentId() && report.startID == pendingID
		})
		if started.kind != "agent_started" {
			t.Fatal("The queued start failed although the unknown lead no longer occupies its folder.")
		}
		// The held cleanup offer stops every later reply on the relay, and the
		// server may send that offer before it acknowledges the start. Observe
		// the server's apply here, and the acknowledgement after the offer is released.
		refused = started.number
		waitFor(t, 10*time.Second, "the server to apply the queued start's AgentStarted", func() bool {
			return mark(t, f.db, f.id) >= refused
		})
		requireHeldStartOfferOnce(t, leg, pendingID, inventory.number)
		if heldOfferPosition(leg, stopID) <= heldOfferPosition(leg, pendingID) ||
			scalar[int64](t, f.db, "SELECT seq FROM link_commands WHERE id=$1", pendingID) != pendingSeq ||
			!slices.ContainsFunc(f.checkpoints.observed("before-guard-spawn"), func(call itemSevenCall) bool { return call.id == pendingID }) ||
			f.web.agent(t, pending.GetLeadAgentId()).GetState() != webv1.AgentState_AGENT_STATE_WORKING {
			t.Fatal("The original queued start lost its order, or did not start beside the unknown lead.")
		}
	}
	f.requireRefused(t, repository, connect.CodeUnavailable, heldStartsGate)
	// Stop the exact group, then keep its numbered release off the link long
	// enough to prove that process exit alone cannot open storage.
	release := f.checkpoints.hold(t, heldRelease, heldCheckpointOf(start))
	releaseOffer()
	if queued {
		waitForAck(t, leg, refused)
	}
	receive(t, release.arrived, "the unknown start's release checkpoint after teardown")
	if sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The unknown-start release reached its checkpoint before group exit.")
	}
	f.requireCleanup(t, start, true)
	f.requireRefused(t, repository, connect.CodeUnavailable, heldStartsGate)
	release.open()
	f.releaseReport(t, start, inventory.number)
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id=$1 AND start_id=$2)", f.id, start.startID) {
		t.Fatal("The exact cleanup report did not retire the unknown intent.")
	}
	f.live(t, f.startProject(t, repository))
}

func testHeldStartsHanded(t *testing.T) {
	requirePostgres(t)
	f := newHeldStartsFixture(t, servertest.LinkSeams{}, nil)
	f.startReady(t)
	repository := f.checkout(t).GetRepository().GetId()
	waitForClientToProcessReplies(t, f.leg)
	f.cut(t)
	f.run.stop(t)
	saved := saveHistory(t, f.opts)
	// The cut comes before the stop, so the saved image keeps the Facts report
	// that the runner numbered when its stream ended. Hello names that number.
	savedNext, _, _ := readClosedHistory(t, f.opts)
	old := savedNext - 1

	original := f.start(t, false)
	f.ready(t, original)
	offer, release := f.holdOffer(func(command *linkv1.Command) bool { return command.GetStartAgent() != nil })
	project := f.startProject(t, repository)
	id := f.startID(t, project)
	if receive(t, offer.arrived, "the handed StartAgent to wait before runner delivery") != id ||
		!scalar[bool](t, f.db, "SELECT handoff_started AND outcome IS NULL FROM link_commands WHERE id=$1", id) {
		t.Fatal("The handed control did not record the durable offer.")
	}
	through := mark(t, f.db, f.id)
	if through <= old {
		t.Fatal("The handed control did not advance beyond the saved runner image.")
	}
	f.cut(t)
	release()
	f.run.stop(t)
	restoreHistory(t, f.opts, saved)
	retry := f.start(t, false)
	welcome := waitForWelcome(t, retry)
	if welcome.mark != through || welcome.lastEventNumber != old {
		t.Fatal("The handed control did not return with earlier runner history.")
	}
	requireHistoryResult(t, &f.commandFixture, id, "history_restored")
	f.ready(t, retry)
	requestScan(t, &f.commandFixture)
	scan := waitForCommand(t, retry, scanAction, 0)
	waitForStoredResult(t, f.db, scan, "done")
	requireNoHistoryRedelivery(t, retry, id)
	if heldOfferPosition(retry, id) >= 0 {
		t.Fatal("The runner-behind admission reoffered the original handed start.")
	}
}

func testHeldStartsMissing(t *testing.T, variant string) {
	requirePostgres(t)
	f := newHeldStartsFixture(t, servertest.LinkSeams{}, nil)
	f.startReady(t)
	repository := f.checkout(t).GetRepository().GetId()
	start, group := f.live(t, f.startProject(t, repository))
	waitForClientToProcessReplies(t, f.leg)

	// Matching live inventory is the control for both kinds of missing liveness.
	f.cut(t)
	matching := f.ready(t, f.nextLeg(t))
	if !heldStartEntry(matching, start, true) {
		t.Fatal("The control reconnect did not report the exact live start.")
	}
	f.requireWorking(t, start)

	expectedReason := webv1.AgentFailureReason_AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED
	expectedNote := webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED
	after := matching.number
	var release *itemSevenHold
	if variant == "dead" {
		release = f.checkpoints.hold(t, heldRelease, heldCheckpointOf(start))
		if os.WriteFile(filepath.Join(f.marks, start.startID, "finish"), nil, 0o600) != nil {
			t.Fatal("Could not let the scripted agent exit.")
		}
		receive(t, release.arrived, "the dead group's release to stop before numbering")
		if sprintFiveGroupAlive(group.PGID) {
			t.Fatal("The dead-entry control reached release while its process group still lived.")
		}
		f.cut(t)
		after = mark(t, f.db, f.id)
	} else {
		snapshot := f.capture(t)
		f.restore(t, snapshot)
		f.ready(t, f.nextLeg(t))
		f.stopLead(t, start)
		released := f.releaseReport(t, start, after)
		waitForClientToProcessReplies(t, f.leg)
		if sprintFiveGroupAlive(group.PGID) || f.web.agent(t, start.agentID).GetHoldsFolder() {
			t.Fatal("The original stop did not free the checkout before restoring the earlier server.")
		}
		// A runner that is still running numbers a Facts report when its stream
		// ends. Stopping it first leaves the old run without an event above its
		// acknowledged release, which would wait behind the inventory gate.
		if variant == "run-changed" {
			f.run.stop(t)
		}
		f.cut(t)
		f.restore(t, snapshot)
		after = released.number
	}

	// The exact cleanup cannot race the durable liveness and reservation checks.
	offer, openOffer := f.holdOffer(heldCleanupOf(start))
	defer openOffer()
	openInventory := f.holdEvent(after + 1)
	defer openInventory()
	var leg *relayLeg
	if variant == "run-changed" {
		leg = f.start(t, false)
	} else {
		leg = f.nextLeg(t)
	}
	welcome := waitForWelcome(t, leg)
	if welcome.mark != after || (welcome.hello.runID != start.runID) != (variant == "run-changed") {
		t.Fatal("The liveness comparison did not reconnect at the expected mark and producing run.")
	}
	inventory := waitHeldReport(t, leg, "the liveness report to pause before application", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_starts" && report.stage == "held" && report.number > max(after, welcome.lastEventNumber)
	})
	if variant == "dead" {
		if !heldStartEntry(inventory, start, false) {
			t.Fatal("The frozen cleanup did not leave the exact dead entry for this run.")
		}
	} else if slices.ContainsFunc(inventory.starts, func(entry sprintFiveHeldStart) bool {
		return entry.agentID == start.agentID || entry.startID == start.startID
	}) {
		t.Fatal("The prior acknowledged release did not remove the original start from inventory.")
	}
	// Since stage 1, part 1, a new run fails nothing before its inventory, and the inventory fails a
	// living agent whose start is absent as "process not reported", also for a changed run ("What
	// the server does when the runner process changes" in docs/specs/2026-12-01-full-survival-design.md).
	f.requireWorking(t, start)
	openInventory()
	if variant == "run-changed" {
		// The run-change cleanup goes out at admission. Its held offer stops
		// every later reply, so observe the server's apply, not the acknowledgement.
		fresh := waitHeldReport(t, leg, "the fresh inventory to be forwarded", func(report sprintFiveRelayReport) bool {
			return report.kind == "agent_starts" && report.stage == "forwarded" && report.number > max(after, welcome.lastEventNumber)
		})
		waitFor(t, 10*time.Second, "the server to apply the fresh inventory", func() bool {
			return mark(t, f.db, f.id) >= fresh.number && f.inventoryApplied(t)
		})
	} else {
		f.ready(t, leg)
	}
	f.requireFailure(t, start, expectedReason, expectedNote, true)
	f.requireCleanup(t, start, false)
	f.requireFolderHold(t, start, repository)
	// Since stage 1, part 5, the failed lead's hold no longer refuses a second project on the same
	// repository, because each work project starts in a worktree of its own ("Several projects on one
	// repository at once" in docs/specs/2026-12-01-repositories-in-full-design.md). The lead's own
	// hold until its release is the check above and requireFailure's.
	receive(t, offer.arrived, "the exact missing-start cleanup to reach the runner link")

	if variant == "dead" {
		// Another current-stream report of the same dead start preserves the
		// final failure, its one note, its first producer and its original hold.
		f.cut(t)
		leg = f.nextLeg(t)
		inventory = f.ready(t, leg)
		if !heldStartEntry(inventory, start, false) {
			t.Fatal("The dead entry disappeared while its confirmed release was still held.")
		}
		f.requireFailure(t, start, expectedReason, expectedNote, true)
		f.requireCleanup(t, start, false)
		f.sendCompetingProducer(t, leg, start)
		f.requireFailure(t, start, expectedReason, expectedNote, true)
		release.open()
	}
	openOffer()
	f.releaseReport(t, start, inventory.number)
	f.requireFailure(t, start, expectedReason, expectedNote, false)
	f.live(t, f.startProject(t, repository))
}

func (f *heldStartsFixture) sendCompetingProducer(t *testing.T, leg *relayLeg, original sprintFiveRelayReport) {
	t.Helper()
	conflictingRun := newPairedID()
	numbered := make(chan uint64, 1)
	var replaced atomic.Bool
	f.wire.setRewrite(func(event *linkv1.Event) *linkv1.Event {
		if event.GetHarnessesFound() != nil && !replaced.Swap(true) {
			event.Report = &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
				AgentId: original.agentID, StartId: original.startID, RunId: conflictingRun, SessionId: "later-session",
			}}
			numbered <- event.GetNumber()
		}
		return event
	})
	defer f.wire.setRewrite(nil)
	requestScan(t, &f.commandFixture)
	number := receive(t, numbered, "a competing producer to use the next scan's numbered carrier")
	waitForAck(t, leg, number)
}

func heldCheckpointOf(start sprintFiveRelayReport) func(itemSevenCall) bool {
	return func(call itemSevenCall) bool { return call.agent == start.agentID && call.id == start.startID }
}

// requireFolderHold checks the repository's one stored folder and the lead's project on it. Since
// stage 1, part 5, the lead of a work project works in its worktree and reserves no folder ("A
// project works in its own worktree and on its own branch" in
// docs/specs/2026-12-01-repositories-in-full-design.md), so the folder stays free.
func (f *heldStartsFixture) requireFolderHold(t *testing.T, start sprintFiveRelayReport, repository string) {
	t.Helper()
	if !scalar[bool](t, f.db, `
SELECT count(*)=1 AND bool_and(r.held_by_agent_id IS NULL) AND bool_and(EXISTS (
    SELECT FROM projects p WHERE p.folder_id=r.id AND p.lead_agent_id=$3 AND p.kind='work'))
FROM repository_folders r WHERE r.machine_id=$1 AND r.repository_id=$2`, f.id, repository, start.agentID) {
		t.Fatal("The stored repository folder was reserved, or the original lead's project lost it.")
	}
}

func testHeldStartsMaximumRollback(t *testing.T) {
	requirePostgres(t)
	var abortNumber atomic.Uint64
	atCommit, abort := make(chan struct{}, 1), make(chan struct{})
	f := newHeldStartsFixture(t, servertest.LinkSeams{
		BeforeEventCommit: func(ctx context.Context, _ string, number uint64) error {
			if abortNumber.Load() != number {
				return nil
			}
			atCommit <- struct{}{}
			select {
			case <-abort:
				return errors.New("The fixture aborted the fresh inventory transaction.")
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}, nil, func(o *servertest.Options) {
		// A short sweep stands in for the thirty seconds of production.
		o.Limits.AgentSweep = heldStartsShortSweep
	})
	f.startReady(t)
	repository := f.checkout(t).GetRepository().GetId()
	start, group := f.live(t, f.startProject(t, repository))
	release := f.checkpoints.hold(t, heldRelease, heldCheckpointOf(start))
	if os.WriteFile(filepath.Join(f.marks, start.startID, "finish"), nil, 0o600) != nil {
		t.Fatal("Could not let the rollback fixture's scripted agent exit.")
	}
	receive(t, release.arrived, "the real release to pause before numbering")
	if sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The rollback fixture reached its release checkpoint before group exit.")
	}
	f.cut(t)

	// The test transport substitutes a shape-valid maximum-size snapshot.
	// Its 64 matching starting rows leave one independently observed working
	// lead unreported, so only that exact lead needs liveness reconciliation.
	starts, sweepAgent := f.maximumInventory(t, start.runID)
	const inventorySize = 64
	if len(starts) != inventorySize {
		t.Fatal("The boundary fixture did not reach the maximum held-start count.")
	}
	var failFirst atomic.Bool
	failFirst.Store(true)
	f.wire.setRewrite(func(event *linkv1.Event) *linkv1.Event {
		if inventory := event.GetAgentStarts(); inventory != nil {
			inventory.Starts = starts
			if failFirst.Swap(false) {
				abortNumber.Store(event.GetNumber())
			}
		}
		return event
	})
	first := f.nextLeg(t)
	receive(t, atCommit, "the full fresh inventory to reach the pre-commit seam")
	number := abortNumber.Load()
	if number == 0 || mark(t, f.db, f.id) != number-1 || f.inventoryApplied(t) {
		t.Fatal("The inventory advanced the mark or stored readiness before commit.")
	}
	f.requireWorking(t, start)
	f.requireFolderHold(t, start, repository)
	f.requireNoInventoryEffects(t, first, start, number)

	f.relay.blockNew.Store(true)
	close(abort)
	joinHistoryLeg(t, first)
	receive(t, first.repliesDone, "the aborted inventory reply reader to exit")
	waitHistoryDisconnect(t, &f.commandFixture)
	if mark(t, f.db, f.id) != number-1 {
		t.Fatal("The failed inventory write changed the committed mark.")
	}
	f.requireNoInventoryEffects(t, first, start, number)
	f.requireWorking(t, start)
	f.requireFolderHold(t, start, repository)

	abortNumber.Store(0)
	openFresh := f.holdEvent(number + 1)
	defer openFresh()
	retry := f.nextLeg(t)
	waitForAck(t, retry, number)
	f.requireWorking(t, start)
	f.requireFolderHold(t, start, repository)
	if f.inventoryApplied(t) {
		t.Fatal("Replay of the rejected inventory opened permission before the retry's fresh report.")
	}
	f.requireRefused(t, repository, connect.CodeUnavailable, heldStartsGate)
	fresh := waitHeldReport(t, retry, "the retry's fresh inventory to stay held", func(report sprintFiveRelayReport) bool {
		return report.kind == "agent_starts" && report.stage == "held" && report.number > number
	})
	openFresh()
	if f.ready(t, retry).number != fresh.number {
		t.Fatal("The next accepted inventory was not the retry's fresh report.")
	}
	reason := webv1.AgentFailureReason_AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED
	note := webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED
	f.requireFailure(t, start, reason, note, true)
	f.requireCleanup(t, start, false)
	stopID := scalar[string](t, f.db, "SELECT command_id FROM agent_stop_intents WHERE machine_id=$1 AND start_id=$2", f.id, start.startID)
	// Age an independent starting row for the ordinary sweep. Keep the real
	// release held through the sweep to catch a duplicate cleanup request.
	// The row is aged after the retry's inventory applies: the short sweep
	// would otherwise fail it before the inventory, which the production
	// interval of thirty seconds almost never does.
	execute(t, f.db, "UPDATE agents SET created_at=clock_timestamp()-interval '9 minutes' WHERE id=$1", sweepAgent)
	waitFor(t, 45*time.Second, "the ordinary sweep to process the separate due start", func() bool {
		return scalar[bool](t, f.db, "SELECT state='failed' AND failure_reason='start_timed_out' FROM agents WHERE id=$1", sweepAgent)
	})
	f.requireFailure(t, start, reason, note, true)
	if !scalar[bool](t, f.db, `
SELECT count(*)=1 AND bool_and(command_id=$3) FROM agent_stop_intents WHERE machine_id=$1 AND start_id=$2`,
		f.id, start.startID, stopID) {
		t.Fatal("The retry or the sweep added another cleanup intent or replaced its outstanding command.")
	}
	release.open()
	f.releaseReport(t, start, fresh.number)
	f.requireFailure(t, start, reason, note, false)
}

func (f *heldStartsFixture) maximumInventory(t *testing.T, run string) ([]*linkv1.HeldAgentStart, string) {
	t.Helper()
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	tx, err := f.db.Begin(ctx)
	if err != nil {
		t.Fatal("Could not open the maximum-inventory fixture write.")
	}
	defer tx.Rollback(ctx)
	var starts []*linkv1.HeldAgentStart
	for range 64 {
		agent, start := newPairedID(), newPairedID()
		_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id,
    last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision)
VALUES ($1,$2,$3,'Inventory fixture','claude',1,'starting',$4,1,true,1,1,1)`,
			agent, newPairedID(), f.id, start)
		if err != nil {
			t.Fatal("Could not seed the maximum-inventory fixture's matching start.")
		}
		_, err = tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1,1,1,clock_timestamp(),1,'user','Inventory fixture goal.')`, agent)
		if err != nil {
			t.Fatal("Could not seed the maximum-inventory fixture's goal.")
		}
		starts = append(starts, &linkv1.HeldAgentStart{AgentId: agent, StartId: start, RunId: run})
	}
	if tx.Commit(ctx) != nil {
		t.Fatal("Could not commit the maximum-inventory fixture.")
	}
	slices.SortFunc(starts, func(a, b *linkv1.HeldAgentStart) int { return strings.Compare(a.GetStartId(), b.GetStartId()) })
	return starts, starts[0].GetAgentId()
}

func (f *heldStartsFixture) requireNoInventoryEffects(t *testing.T, leg *relayLeg, start sprintFiveRelayReport, number uint64) {
	t.Helper()
	if slices.Contains(leg.observe().acks, number) || !scalar[bool](t, f.db, `
SELECT NOT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3)
   AND NOT EXISTS (SELECT FROM thread_items WHERE agent_id=$2 AND kind='note')`, f.id, start.agentID, start.startID) {
		t.Fatal("The uncommitted inventory acknowledged its number, wrote a note or queued cleanup.")
	}
}
