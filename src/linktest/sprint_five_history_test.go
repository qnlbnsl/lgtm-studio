package linktest

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	historyAnswer       = "The saved answer survives repair."
	historyPrompt       = "Keep the exact second turn."
	historyCancelGoal   = "Cancel the history fixture turn."
	historyStartFailure = webv1.AgentFailureReason_AGENT_FAILURE_REASON_HISTORY_RESTORED
	historyPromptNote   = webv1.ThreadNoteKind_THREAD_NOTE_KIND_HISTORY_RESTORED
	historyCancelNote   = webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED
	historyFailedNote   = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED
	// historyOutageMargin is the distance between the client's saved evidence
	// and a missing event or a raised server mark. The live client numbers a
	// Facts report as soon as a stream ends, so a raise of one is its own next
	// number. Each case still checks that the client returns below the raise.
	historyOutageMargin = 50
	// historyShortSweep is the short interval of the agent sweep (production thirty seconds).
	historyShortSweep = time.Second
)

// This group of paired cases took 44 seconds alone with the race detector on 2026-11-29, four cases at a time
// (pairedParallel). Its longest case, KnownDoneAcrossRaisedMark, took 25 seconds of reconnects and replays; the
// cases wait for no limit of the product.
func TestSprintFiveHistoryEffects(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"StartWithRetainedEvidence/Live", func(t *testing.T) { testHistoryRetainedStart(t, false) }},
		{"StartWithRetainedEvidence/TimedOut", func(t *testing.T) { testHistoryRetainedStart(t, true) }},
		{"StartWithRetainedEvidence/ChangedRun", testHistoryChangedRun},
		{"StartWithoutEvidence", testHistoryMissingStart},
		{"KnownDoneAcrossRaisedMark", testHistoryKnownPrompt},
		{"LostPromptResult", testHistoryLostPrompt},
		{"LostCancellationTerminal/LostEnd", func(t *testing.T) { testHistoryLostCancel(t, false) }},
		{"LostCancellationTerminal/RetainedEnd", func(t *testing.T) { testHistoryLostCancel(t, true) }},
		{"LostStopAndCreation/Stop", testHistoryLostStop},
		{"LostStopAndCreation/Creation", testHistoryLostCreation},
		{"DescriptionAndBell", testHistoryDescription},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			requirePostgres(t)
			test.run(t)
		})
	}
}

// A held suffix still lets results through. The script and result gates can
// therefore establish a durable stage independently of event application.
type historySuffixHold struct {
	from    uint64
	release chan struct{}
}

type historyAdoptionHold struct {
	arrived, release chan struct{}
}

type historyFixture struct {
	heldStartsFixture
	offers lifecycleUpstream
	lost   atomic.Pointer[lostHistoryWelcome]
	suffix atomic.Pointer[historySuffixHold]
	drop   atomic.Pointer[func(noticeResult) bool]
	adopt  atomic.Pointer[historyAdoptionHold]
}

// newHistoryFixture starts the pair. Each configure function may change the options of the server first.
func newHistoryFixture(t *testing.T, configure ...func(*servertest.Options)) *historyFixture {
	t.Helper()
	f := new(historyFixture)
	options := servertest.Options{Password: fixturePassword}
	for _, change := range configure {
		change(&options)
	}
	f.server = servertest.Start(t, options)
	f.page = f.server.Clients(t)
	f.web.server, f.web.page, f.web.projects = f.server, f.page, projectService(f.server)
	f.web.agents = lgtmv1connect.NewAgentServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols}
	t.Cleanup(transport.CloseIdleConnections)
	upstream := linkv1connect.NewLinkServiceClient(&http.Client{Transport: transport}, f.server.URL,
		connect.WithInterceptors(&f.wire, &f.offers))
	f.relay = startRelayWithControls(t, upstream, f.controls())
	f.opts = newClient(t, new(diagnostics))
	f.probe = installVersionProbe(t, &f.opts)
	f.opts.AfterHistoryAdoption = func(ctx context.Context) {
		if gate := f.adopt.Swap(nil); gate != nil {
			close(gate.arrived)
			select {
			case <-gate.release:
			case <-ctx.Done():
			}
		}
	}
	f.id = join(t, f.page, f.opts, f.relay.address)
	f.web.id = f.id
	f.db = openObserver(t, f.server)
	f.scripts, f.marks = t.TempDir(), t.TempDir()
	root := filepath.Join(f.opts.Getenv("HOME"), "repositories")
	if os.Mkdir(root, 0o700) != nil {
		t.Fatal("Could not create the private repository root.")
	}
	writeItemSevenSettings(t, f.opts.StateDir, root, 4)
	if !attachSprintFiveOutputRunner(t, &f.opts, sprintFiveOutputRunnerFixture(itemSevenTools(t, f.scripts, f.checkpoints.callback))) {
		t.Fatal("The real client does not expose the scripted Runner fixture.")
	}
	if writeLifecycleFile(filepath.Join(f.scripts, "describe.json"),
		itemSevenDescribeScenario(lifecycleSession(), filepath.Join(f.marks, "describe-never"))) != nil {
		t.Fatal("Could not write the history description script.")
	}
	f.wire.onStart = func(id string, start *linkv1.StartAgent) {
		if _, err := os.Stat(filepath.Join(f.scripts, id+".json")); err == nil {
			return
		}
		dir := filepath.Join(f.marks, id)
		marker := lifecycleMarkerPath(dir)
		if os.Mkdir(dir, 0o700) != nil || writeLifecycleFile(filepath.Join(f.scripts, id+".json"),
			sprintFiveStartScript(historyScript(start, marker), start, f.opts)) != nil {
			f.scriptError.Store(true)
		}
	}
	t.Cleanup(func() { f.cleanupGroups(t) })
	f.startReady(t)
	return f
}

func (f *historyFixture) controls() relayControls {
	return relayControls{
		observeUpstreamReply: func(*linkv1.OpenResponse) {},
		beforeReply: func(ctx context.Context, reply *linkv1.OpenResponse) bool {
			lost := f.lost.Load()
			return lost == nil || lost.beforeReply(ctx, reply)
		},
		dropResult: func(result noticeResult) bool {
			match := f.drop.Load()
			return match != nil && (*match)(result)
		},
		holdEvent: func(number uint64) <-chan struct{} {
			hold := f.suffix.Load()
			if hold != nil && number >= hold.from {
				return hold.release
			}
			return nil
		},
	}
}

func historyScript(start *linkv1.StartAgent, marker func(string) string) []byte {
	script := lifecycleScript(start, marker, false)
	script.step("wait_file", marker("write-answer"))
	lifecycleText(script, historyAnswer)
	script.step("wait_file", marker("end-goal"))
	script.reply(map[string]string{"stopReason": "end_turn"})
	script.expect("session/prompt", map[string]any{"sessionId": itemSevenSessionID,
		"prompt": []map[string]string{{"type": "text", "text": historyPrompt}}})
	script.step("mark_file", marker("prompt-read"))
	if openingGoal(start) == historyCancelGoal {
		script.expect("session/cancel", map[string]string{"sessionId": itemSevenSessionID})
		script.step("mark_file", marker("cancel-read"))
		script.step("wait_file", marker("end-prompt"))
		script.reply(map[string]string{"stopReason": "cancelled"})
	} else {
		script.step("wait_file", marker("end-prompt"))
		script.reply(map[string]string{"stopReason": "end_turn"})
	}
	script.step("wait_file", marker("never"))
	return script.encode()
}

type historyLead struct {
	key, repository, folder, project, agent, start, goal, branch string
}

func (f *historyFixture) createLead(t *testing.T, repository, goal string) historyLead {
	t.Helper()
	lead := historyLead{key: newPairedID(), repository: repository, goal: goal}
	reply := f.createWithKey(t, lead)
	lead.project, lead.agent = reply.GetProjectId(), reply.GetLeadAgentId()
	lead.start = f.startID(t, reply)
	if lead.project == "" || lead.agent == "" || lead.start == "" {
		t.Fatal("Project creation did not bind the exact lead and start.")
	}
	// Stage 1, part 5 ("A project works in its own worktree and on its own branch" in
	// docs/specs/2026-12-01-repositories-in-full-design.md): a work project no longer reserves its
	// folder. Its lead starts in a new worktree on the branch that the server chose for the project.
	lead.folder, lead.branch = f.projectFolder(t, lead)
	if lead.folder == "" || lead.branch == "" {
		t.Fatal("Project creation did not bind the exact lead's folder and branch.")
	}
	return lead
}

// projectFolder returns the folder and the branch of lead's project. The folder is empty when a
// lead or a hold reserves it.
func (f *historyFixture) projectFolder(t *testing.T, lead historyLead) (string, string) {
	t.Helper()
	folder := scalar[string](t, f.db, `SELECT coalesce((SELECT p.folder_id FROM projects p JOIN repository_folders r
ON r.id=p.folder_id AND r.machine_id=p.machine_id AND r.held_by_agent_id IS NULL
WHERE NOT EXISTS (SELECT FROM folder_holds h WHERE h.folder_id=r.id) AND p.id=$1 AND p.lead_agent_id=$2 AND p.machine_id=$3 AND p.kind='work'), '')`, lead.project, lead.agent, f.id)
	branch := scalar[string](t, f.db, `SELECT coalesce((SELECT branch FROM projects WHERE id=$1), '')`, lead.project)
	return folder, branch
}

func (f *historyFixture) createWithKey(t *testing.T, lead historyLead) *webv1.CreateProjectResponse {
	t.Helper()
	fixture := itemSevenFixture{projectFixture: &projectFixture{commandFixture: commandFixture{id: f.id}}}
	reply, err := fixture.createProject(t.Context(), f.web.projects, lead.key, &webv1.CreateProjectRequest{
		RepositoryId: lead.repository, Goal: lead.goal,
	})
	if err != nil {
		t.Fatalf("The protected project request failed (%s).", connect.CodeOf(err))
	}
	return reply
}

// requireProject checks the project of lead on the watch. Its branch is the project's own from its
// creation on, because the lead's worktree checks out that branch.
func (f *historyFixture) requireProject(t *testing.T, lead historyLead) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	watch, err := f.web.projects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
	if err != nil {
		t.Fatal("Could not open the protected projects watch.")
	}
	defer watch.Close()
	if !watch.Receive() || !slices.ContainsFunc(watch.Msg().GetAll().GetProjects(), func(p *webv1.Project) bool {
		return p.GetId() == lead.project && p.GetLeadAgentId() == lead.agent && p.GetRepositoryId() == lead.repository &&
			p.GetFolderId() == lead.folder && p.GetClientId() == f.id && p.GetGoal() == lead.goal && p.Branch != nil && p.GetBranch() == lead.branch
	}) {
		t.Fatal("The protected watch lost the original project, lead, repository or expected branch.")
	}
}

func (f *historyFixture) signal(t *testing.T, lead historyLead, name string) {
	t.Helper()
	if writeLifecycleFile(filepath.Join(f.marks, lead.start, name), []byte("ready")) != nil {
		t.Fatal("Could not release the scripted marker.")
	}
}

func (f *historyFixture) marker(t *testing.T, lead historyLead, name string) {
	t.Helper()
	waitLifecycleFile(t, filepath.Join(f.marks, lead.start, name), "the scripted marker "+name)
}

func (f *historyFixture) report(t *testing.T, leg *relayLeg, lead historyLead, kind, stage string, turn uint64) sprintFiveRelayReport {
	t.Helper()
	return waitHeldReport(t, leg, "the exact "+kind+" report at "+stage, func(r sprintFiveRelayReport) bool {
		return r.kind == kind && r.stage == stage && r.agentID == lead.agent && r.startID == lead.start &&
			(turn == 0 || r.turn == turn)
	})
}

func (f *historyFixture) leadReady(t *testing.T, repository, goal string, finish bool) historyLead {
	t.Helper()
	lead := f.createLead(t, repository, goal)
	start := f.report(t, f.leg, lead, "agent_started", "forwarded", 0)
	waitForAck(t, f.leg, start.number)
	// The goal's receipt follows the start report as a report of its own (Delivery receipt, rule 5,
	// merged with wt/x6 on 2026-12-05). A lead is ready once the server applied it, so that it does not
	// move the server's mark after a case reads its baseline.
	receipt := f.report(t, f.leg, lead, "message_delivered", "forwarded", 1)
	waitForAck(t, f.leg, receipt.number)
	f.requireProducer(t, start)
	f.ledger(t, lead.start, "done")
	if finish {
		f.signal(t, lead, "write-answer")
		f.signal(t, lead, "end-goal")
		end := f.report(t, f.leg, lead, "turn_ended", "forwarded", 1)
		waitForAck(t, f.leg, end.number)
		f.web.waitAgent(t, lead.agent, "the lead to finish its first goal", sprintFiveIdle)
	}
	return lead
}

func (f *historyFixture) offer(t *testing.T, kind string, lead historyLead, turn uint64, except string) commandDelivery {
	t.Helper()
	var value sprintFiveRelayCommand
	waitFor(t, 15*time.Second, "the exact "+kind+" command and attempt", func() bool {
		for _, c := range f.leg.observeSprintFive().commands {
			if c.kind == kind && c.agentID == lead.agent && c.startID == lead.start && c.turn == turn && c.commandID != except {
				value = c
				return true
			}
		}
		return false
	})
	return commandDelivery{id: value.commandID, attempt: value.attempt}
}

func (f *historyFixture) holdSuffix(t *testing.T, from uint64) func() {
	t.Helper()
	hold := &historySuffixHold{from: from, release: make(chan struct{})}
	if !f.suffix.CompareAndSwap(nil, hold) {
		t.Fatal("A previous event gate is still armed.")
	}
	open := sync.OnceFunc(func() {
		f.suffix.CompareAndSwap(hold, nil)
		close(hold.release)
	})
	t.Cleanup(open)
	return open
}

func (f *historyFixture) waitOtherCommands(t *testing.T, except string) {
	t.Helper()
	waitFor(t, 15*time.Second, "the other fixture commands to settle", func() bool {
		return scalar[bool](t, f.db, `SELECT NOT EXISTS (
SELECT FROM link_commands WHERE machine_id=$1 AND id::text <> $2 AND outcome IS NULL)`, f.id, except)
	})
}

func (f *historyFixture) mark(t *testing.T) uint64 {
	t.Helper()
	return mark(t, f.db, f.id)
}

func (f *historyFixture) ledger(t *testing.T, id, outcome string) time.Time {
	t.Helper()
	return requireHistoryResult(t, &f.commandFixture, id, outcome)
}

func (f *historyFixture) stage(t *testing.T, delivery commandDelivery, outcome string, number uint64) {
	t.Helper()
	waitFor(t, 12*time.Second, "a durable staged result with its real attempt and watermark", func() bool {
		return scalar[bool](t, f.db, `SELECT handoff_started AND dispatched AND attempt=$2 AND outcome IS NULL
AND staged_outcome IS NOT DISTINCT FROM $3 AND staged_event_number IS NOT DISTINCT FROM $4
FROM link_commands WHERE id=$1`, delivery.id, delivery.attempt, outcome, number)
	})
}

// stageMissingSuffix models a predecessor above the live client's retained
// suffix. The fixture keeps the real staged result and changes its watermark.
func (f *historyFixture) stageMissingSuffix(t *testing.T, delivery commandDelivery, missing uint64) {
	t.Helper()
	execute(t, f.db, "UPDATE link_commands SET staged_event_number=$2 WHERE id=$1 AND staged_outcome IS NOT NULL", delivery.id, missing)
}

func (f *historyFixture) loseWelcome(t *testing.T, verify func(*relayLeg, uint64)) {
	t.Helper()
	lost := newLostHistoryWelcome()
	lost.armed.Store(true)
	f.lost.Store(lost)
	leg := f.nextLeg(t)
	welcomeMark := lost.wait(t, &f.commandFixture, leg)
	verify(leg, welcomeMark)
	lost.cut(t, &f.commandFixture, leg)
	f.lost.Store(nil)
}

func (f *historyFixture) loseWelcomeAt(t *testing.T, wantMark uint64, verify func(*relayLeg)) {
	t.Helper()
	f.loseWelcome(t, func(leg *relayLeg, welcomeMark uint64) {
		if welcomeMark != wantMark {
			t.Fatal("The lost Welcome carried the wrong repair mark.")
		}
		verify(leg)
	})
}

func (f *historyFixture) admit(t *testing.T, wantMark uint64) legObservation {
	t.Helper()
	gate := &historyAdoptionHold{arrived: make(chan struct{}), release: make(chan struct{})}
	f.adopt.Store(gate)
	leg := f.nextLeg(t)
	trace := waitForWelcome(t, leg)
	receive(t, gate.arrived, "the client to save Welcome's history adoption")
	if trace.mark != wantMark || f.mark(t) != wantMark ||
		trace.hello.machineID != f.id || trace.hello.runID == "" ||
		trace.hello.revision != linkRevision || leg.observeSprintFive().welcomeRevision != linkRevision ||
		slices.ContainsFunc(leg.observe().sends, isHistoryClientFrame) {
		t.Fatal("The exact revision, machine or mark did not survive adoption before the first client frame.")
	}
	close(gate.release)
	return trace
}

func (f *historyFixture) fresh(t *testing.T, stage string) sprintFiveRelayReport {
	t.Helper()
	trace := waitForWelcome(t, f.leg)
	return waitHeldReport(t, f.leg, "fresh AgentStarts at "+stage, func(r sprintFiveRelayReport) bool {
		return r.kind == "agent_starts" && r.stage == stage && r.number > max(trace.mark, trace.lastEventNumber)
	})
}

func (f *historyFixture) applyFresh(t *testing.T, open func()) {
	t.Helper()
	held := f.fresh(t, "held")
	if f.inventoryApplied(t) || f.mark(t) >= held.number {
		t.Fatal("The fresh inventory was applied before its gate opened.")
	}
	open()
	waitForAck(t, f.leg, held.number)
	if !f.inventoryApplied(t) {
		t.Fatal("Fresh inventory was acknowledged without applying its cutoff.")
	}
}

func (f *historyFixture) noteCount(t *testing.T, lead historyLead, turn uint64, kind webv1.ThreadNoteKind) int {
	t.Helper()
	items, ok := f.web.thread(t, lead.agent)
	if !ok {
		t.Fatal("Could not read the thread from its authenticated watch.")
	}
	var count int
	for _, item := range items {
		if item.GetTurn() == turn && item.GetNote().GetKind() == kind {
			count++
		}
	}
	return count
}

func (f *historyFixture) leadState(t *testing.T, lead historyLead, state webv1.AgentState, turn uint64, held bool) *webv1.Agent {
	t.Helper()
	agent := f.web.agent(t, lead.agent)
	if agent == nil || agent.GetState() != state || agent.GetActiveTurn() != turn || agent.GetHoldsFolder() != held {
		t.Fatal("The authenticated lead changed state, exact turn or checkout hold at the wrong boundary.")
	}
	// The lead of a work project works in its worktree, so the project's folder stays free.
	if folder, _ := f.projectFolder(t, lead); folder != lead.folder {
		t.Fatal("The lead's repository folder was reserved, or the project lost it.")
	}
	return agent
}

func (f *historyFixture) requireBell(t *testing.T, scan string, at time.Time) {
	t.Helper()
	rows, ok := snapshot(t.Context(), f.page)
	if !ok {
		t.Fatal("Could not read the authenticated machine watch.")
	}
	for _, row := range rows {
		if row.GetId() == f.id {
			if scan == "" {
				if len(row.GetFailedRequests()) != 0 {
					t.Fatal("A restored local action appeared on the machine bell.")
				}
			} else {
				requireHistoryFailure(t, row, scan, webv1.FailedClientRequestKind_FAILED_CLIENT_REQUEST_KIND_SCAN_HARNESSES, at)
			}
			return
		}
	}
	t.Fatal("The machine disappeared from the authenticated watch.")
}

func (f *historyFixture) reconnect(t *testing.T, verify func()) {
	t.Helper()
	f.cut(t)
	f.ready(t, f.nextLeg(t))
	verify()
}

func (f *historyFixture) prompt(t *testing.T, lead historyLead) (uint64, string) {
	t.Helper()
	key := newPairedID()
	req := connect.NewRequest(&webv1.SendMessageRequest{AgentId: lead.agent, Text: historyPrompt})
	req.Header().Set("Lgtm-Request-Key", key)
	reply, err := f.web.agents.SendMessage(t.Context(), req)
	if err != nil || reply.Msg.GetTurn() <= 1 {
		t.Fatalf("The protected prompt did not create a successor turn (%s).", connect.CodeOf(err))
	}
	return reply.Msg.GetTurn(), key
}

func (f *historyFixture) cancel(t *testing.T, lead historyLead, turn uint64, key string) {
	t.Helper()
	req := connect.NewRequest(&webv1.CancelReplyRequest{AgentId: lead.agent, Turn: turn})
	req.Header().Set("Lgtm-Request-Key", key)
	if _, err := f.web.agents.CancelReply(t.Context(), req); err != nil {
		t.Fatalf("The protected cancellation failed (%s).", connect.CodeOf(err))
	}
}

func (f *historyFixture) requireAnswer(t *testing.T, lead historyLead) {
	t.Helper()
	f.requireAnswerText(t, lead, historyAnswer)
}

// requireAnswerText requires one agent item in the first turn with exactly the given text.
func (f *historyFixture) requireAnswerText(t *testing.T, lead historyLead, want string) {
	t.Helper()
	items, ok := f.web.thread(t, lead.agent)
	answer := sprintFiveAgentItems(items, 1)
	if !ok || len(answer) != 1 || sprintFiveJoinedText(answer) != want {
		t.Fatal("The authenticated thread did not keep the original answer exactly once.")
	}
}

func (f *historyFixture) requireNote(t *testing.T, lead historyLead, turn uint64, kind webv1.ThreadNoteKind, want int) {
	t.Helper()
	if count := f.noteCount(t, lead, turn, kind); count != want {
		t.Fatalf("The exact turn had %d notes of the expected kind, want %d.", count, want)
	}
}

func (f *historyFixture) requireLostResult(t *testing.T, delivery commandDelivery, outcome linkv1.CommandOutcome) noticeResult {
	t.Helper()
	result := waitForResult(t, f.leg, delivery, outcome)
	if slices.ContainsFunc(f.leg.observe().sends, func(send frameSend) bool {
		return send.kind == "result" && send.commandID == delivery.id
	}) {
		t.Fatal("The result crossed the relay's independent loss gate.")
	}
	requireHistoryPending(t, &f.commandFixture, delivery.id, true)
	return result
}

func (f *historyFixture) raiseServerMark(t *testing.T, through uint64) {
	t.Helper()
	if through <= f.mark(t) {
		t.Fatal("The disposable server mark must move above the client's saved evidence.")
	}
	execute(t, f.db, "UPDATE link_machines SET event_mark=$2 WHERE machine_id=$1", f.id, through)
}

func (f *historyFixture) failedHeld(t *testing.T, lead historyLead, reason webv1.AgentFailureReason, beforeStart bool) {
	t.Helper()
	agent := f.leadState(t, lead, webv1.AgentState_AGENT_STATE_FAILED, 0, true)
	if agent.GetFailure().GetReason() != reason || agent.GetFailure().GetBeforeStart() != beforeStart {
		t.Fatal("The lead lost its original failure reason or phase.")
	}
}

func (f *historyFixture) requireOutcomeTime(t *testing.T, id, outcome string, at time.Time) {
	t.Helper()
	if !at.Equal(f.ledger(t, id, outcome)) {
		t.Fatal("The original outcome was recorded again or changed its terminal time.")
	}
}

func testHistoryRetainedStart(t *testing.T, timedOut bool) {
	// The timed-out case waits for the sweep. A short sweep stands in for the thirty seconds of production.
	f := newHistoryFixture(t, func(o *servertest.Options) {
		if timedOut {
			o.Limits.AgentSweep = historyShortSweep
		}
	})
	repository := f.checkout(t).GetRepository().GetId()
	baseline := f.mark(t)
	openRetained := f.holdSuffix(t, baseline+1)
	lead := f.createLead(t, repository, "Retain the first start and its answer.")
	start := f.report(t, f.leg, lead, "agent_started", "held", 0)
	command := f.offer(t, "start_agent", lead, 0, "")
	result := waitForResult(t, f.leg, command, commandDone)
	// The written goal's receipt follows the start report at once (Delivery receipt, rule 5, merged
	// with wt/x6 on 2026-12-05). The client ends the start's command when it numbers the keeper's
	// start report, and the keeper's receipt reaches the client as a report of its own, so the
	// result names the one or the other.
	receipt := f.report(t, f.leg, lead, "message_delivered", "held", 1)
	if start.number <= baseline || receipt.number != start.number+1 || receipt.runID != start.runID ||
		receipt.delivery != linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN ||
		result.lastEventNumber != start.number && result.lastEventNumber != receipt.number {
		t.Fatal("The real done start did not name its numbered, held start report or the goal's receipt after it.")
	}
	f.stage(t, command, "done", result.lastEventNumber)
	f.signal(t, lead, "write-answer")
	text := f.report(t, f.leg, lead, "thread_output", "held", 1)
	if text.runID != start.runID || text.number <= start.number {
		t.Fatal("The retained text did not follow its exact producer's start.")
	}
	// The client's screen holds back a final piece of text that could begin a registered secret, such as
	// the raw seed of its machine key, until more output or the end of the turn (issue 1835). The retained
	// answer is the text that the client numbered, and the held rest arrives when the process ends.
	retained := text.text
	if retained == "" || !strings.HasPrefix(historyAnswer, retained) {
		t.Fatal("The retained text is not a beginning of the scripted answer.")
	}
	f.cut(t)
	openRetained()
	missing := text.number + historyOutageMargin
	f.stageMissingSuffix(t, command, missing)
	f.requireProject(t, lead)
	if timedOut {
		execute(t, f.db, "UPDATE agents SET created_at=now()-interval '9 minutes' WHERE id=$1", lead.agent)
		f.web.waitAgent(t, lead.agent, "the ordinary sweep to fail the disconnected lead", lifecycleFailed(
			webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT, true, true))
	}
	release := f.checkpoints.hold(t, heldRelease, func(call itemSevenCall) bool {
		return call.agent == lead.agent && call.id == lead.start
	})
	defer release.open()

	var settled time.Time
	f.loseWelcomeAt(t, baseline, func(leg *relayLeg) {
		if leg.observe().lastEventNumber < text.number || leg.observe().lastEventNumber >= missing || leg.observe().hello.runID != start.runID {
			t.Fatal("The lost leg did not advertise the same run and exact retained suffix below the missing watermark.")
		}
		settled = f.ledger(t, command.id, "done")
		if timedOut {
			f.failedHeld(t, lead, webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT, true)
		} else {
			f.leadState(t, lead, webv1.AgentState_AGENT_STATE_STARTING, 0, true)
		}
	})
	openFresh := f.holdSuffix(t, text.number+1)
	trace := f.admit(t, baseline)
	if trace.lastEventNumber < text.number || trace.lastEventNumber >= missing || trace.hello.runID != start.runID {
		t.Fatal("Redial changed the retained range or producing run.")
	}
	f.fresh(t, "held")
	for _, original := range []sprintFiveRelayReport{start, receipt, text} {
		replayed := f.report(t, f.leg, lead, original.kind, "forwarded", original.turn)
		if replayed.number != original.number || replayed.runID != original.runID || replayed.itemID != original.itemID ||
			replayed.delivery != original.delivery {
			t.Fatal("A retained start or text report changed its original identity.")
		}
		waitForAck(t, f.leg, replayed.number)
	}
	f.requireAnswerText(t, lead, retained)
	if timedOut {
		if !scalar[bool](t, f.db, "SELECT run_id=$2 FROM agents WHERE id=$1", lead.agent, start.runID) {
			t.Fatal("The late producer did not bind the historical run.")
		}
		f.failedHeld(t, lead, webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT, true)
		f.requireProject(t, lead)
	} else {
		f.requireProducer(t, start)
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, 1, true)
		f.requireProject(t, lead)
	}
	f.applyFresh(t, openFresh)
	f.requireOutcomeTime(t, command.id, "done", settled)
	requireNoHistoryRedelivery(t, f.leg, command.id)
	f.requireBell(t, "", time.Time{})
	if timedOut {
		release.wait(t)
		group := readSprintFiveGroup(t, filepath.Join(f.marks, lead.start, "child.json"))
		if sprintFiveGroupAlive(group.PGID) {
			t.Fatal("The timed-out lead reached cleanup before group exit.")
		}
		f.failedHeld(t, lead, webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT, true)
		release.open()
		f.releaseReport(t, start, text.number)
		f.web.waitAgent(t, lead.agent, "the confirmed release to free the failed lead", lifecycleFailed(
			webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT, true, false))
	}
	f.reconnect(t, func() {
		f.requireOutcomeTime(t, command.id, "done", settled)
		if timedOut {
			f.requireAnswer(t, lead)
		} else {
			f.requireAnswerText(t, lead, retained)
		}
		requireNoHistoryRedelivery(t, f.leg, command.id)
		if timedOut {
			f.leadState(t, lead, webv1.AgentState_AGENT_STATE_FAILED, 0, false)
			f.requireProject(t, lead)
			f.requireNote(t, lead, 1, historyFailedNote, 1)
		} else {
			f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, 1, true)
			f.requireProject(t, lead)
		}
	})
}

func testHistoryChangedRun(t *testing.T) {
	f := newHistoryFixture(t)
	lead := f.leadReady(t, f.checkout(t).GetRepository().GetId(), "Keep the failure owned by the earlier run.", true)
	start := f.report(t, f.leg, lead, "agent_started", "forwarded", 0)
	dbImage := f.capture(t)
	f.restore(t, dbImage)
	f.ready(t, f.nextLeg(t))
	f.stopLead(t, start)
	release := f.releaseReport(t, start, start.number)
	// The relay records an acknowledgement once it has passed it on. The barrier proves that the client
	// has handled it before the stop, which would otherwise drop an acknowledgement still in flight.
	waitForClientToProcessReplies(t, f.leg)
	f.run.stop(t)
	f.cut(t)
	_, _, floor := readClosedHistory(t, f.opts)
	if floor < release.number {
		t.Fatal("The client did not durably acknowledge its original release.")
	}
	f.restore(t, dbImage)
	offer := f.offers.delay(t, heldCleanupOf(start))
	openFresh := f.holdSuffix(t, floor+1)
	f.run = startClient(t, f.opts)
	trace := f.admit(t, floor)
	if trace.hello.runID == start.runID || trace.acknowledgedEventNumber != floor {
		t.Fatal("The raised mark did not belong to a genuinely changed run.")
	}
	f.fresh(t, "held")
	// Since stage 1, part 1, the change of run fails nothing: the inventory decides, in the write that
	// applies it ("What the server does when the client process changes" in
	// docs/specs/2026-12-01-full-survival-design.md). The lead's start is absent from the new run's
	// inventory, so the lead stays as it was until the inventory applies, and then fails as "process
	// not reported". The lead had answered its goal when the image was taken, so it stays idle
	// until then. The inventory notes a failure only on an active turn, so the idle lead's thread
	// holds no note of the failure and no note of a restart.
	reason := webv1.AgentFailureReason_AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_IDLE, 0, true)
	f.applyFresh(t, openFresh)
	f.failedHeld(t, lead, reason, false)
	f.requireProducer(t, start)
	f.requireNote(t, lead, 1, historyFailedNote, 0)
	f.requireNote(t, lead, 1, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CLIENT_RESTARTED, 0)
	f.requireAnswer(t, lead)
	f.requireProject(t, lead)
	offer.wait(t)
	offer.open()
	f.releaseReport(t, start, floor)
	f.web.waitAgent(t, lead.agent, "matching confirmation to free the run-changed lead", lifecycleFailed(reason, false, false))
	f.reconnect(t, func() {
		agent := f.leadState(t, lead, webv1.AgentState_AGENT_STATE_FAILED, 0, false)
		if agent.GetFailure().GetReason() != reason {
			t.Fatal("The later Welcome replaced the failure that the inventory of the changed run decided.")
		}
		f.requireNote(t, lead, 1, historyFailedNote, 0)
		f.requireAnswer(t, lead)
	})
}

func testHistoryMissingStart(t *testing.T) {
	f := newHistoryFixture(t)
	offer := f.offers.delay(t, func(c *linkv1.Command) bool { return c.GetStartAgent() != nil })
	lead := f.createLead(t, f.checkout(t).GetRepository().GetId(), "Keep the project if its handed start is lost.")
	if offer.wait(t).GetId() != lead.start {
		t.Fatal("The held offer was not the original start.")
	}
	requireHistoryPending(t, &f.commandFixture, lead.start, true)
	through := f.mark(t) + historyOutageMargin
	f.cut(t)
	offer.open()
	f.raiseServerMark(t, through)
	var first time.Time
	before := func() {
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_STARTING, 0, true)
		f.requireNote(t, lead, 1, historyFailedNote, 0)
		f.requireProject(t, lead)
	}
	f.loseWelcomeAt(t, through, func(leg *relayLeg) {
		first = f.ledger(t, lead.start, "history_restored")
		before()
		requireNoHistoryRedelivery(t, leg, lead.start)
	})
	cleanup := f.offers.delay(t, func(c *linkv1.Command) bool {
		return c.GetStopAgent().GetAgentId() == lead.agent && c.GetStopAgent().GetStartId() == lead.start
	})
	openFresh := f.holdSuffix(t, through+1)
	trace := f.admit(t, through)
	if trace.lastEventNumber >= through {
		t.Fatal("The client did not return behind the disposable server mark.")
	}
	f.fresh(t, "held")
	before()
	f.requireOutcomeTime(t, lead.start, "history_restored", first)
	f.applyFresh(t, openFresh)
	f.failedHeld(t, lead, historyStartFailure, true)
	f.requireNote(t, lead, 1, historyFailedNote, 1)
	f.requireProject(t, lead)
	f.requireBell(t, "", time.Time{})
	if reply := f.createWithKey(t, lead); reply.GetProjectId() != lead.project || reply.GetLeadAgentId() != lead.agent {
		t.Fatal("The original key did not return the same project and lead.")
	}
	if itemSevenCount(t, f.db, "SELECT count(*) FROM link_commands WHERE machine_id=$1 AND action='start_agent'", f.id) != 1 {
		t.Fatal("Reusing the accepted key stored another start.")
	}
	requireNoHistoryRedelivery(t, f.leg, lead.start)
	stop := cleanup.wait(t).GetId()
	if stop == lead.start {
		t.Fatal("Cleanup reused the start's command identifier.")
	}
	cleanup.open()
	release := f.releaseReport(t, sprintFiveRelayReport{agentID: lead.agent, startID: lead.start, runID: trace.hello.runID}, through)
	if release.number <= through {
		t.Fatal("The matching cleanup did not generate a fresh numbered release.")
	}
	f.reconnect(t, func() {
		f.web.waitAgent(t, lead.agent, "the failed lead with its release confirmed", lifecycleFailed(historyStartFailure, true, false))
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_FAILED, 0, false)
		f.requireNote(t, lead, 1, historyFailedNote, 1)
		f.requireOutcomeTime(t, lead.start, "history_restored", first)
		requireNoHistoryRedelivery(t, f.leg, lead.start)
	})
}

func testHistoryKnownPrompt(t *testing.T) {
	f := newHistoryFixture(t)
	lead := f.leadReady(t, f.checkout(t).GetRepository().GetId(), "Keep the known prompt on its healthy lead.", true)
	other := f.leadReady(t, f.checkout(t).GetRepository().GetId(), "Number the unrelated awaited event.", false)
	baseline := f.mark(t)
	openOutput := f.holdSuffix(t, baseline+1)
	f.signal(t, other, "write-answer")
	output := f.report(t, f.leg, other, "thread_output", "held", 1)

	turn, key := f.prompt(t, lead)
	command := f.offer(t, "prompt", lead, turn, "")
	f.marker(t, lead, "prompt-read")
	result := waitForResult(t, f.leg, command, commandDone)
	// The prompt's own receipt says that it began its turn (Delivery receipt, rule 5). The keeper
	// gives a command's reports before its outcome, so the result names that receipt, which the
	// client numbered after the other lead's output.
	receipt := f.report(t, f.leg, lead, "message_delivered", "held", turn)
	if result.lastEventNumber != receipt.number || receipt.number <= output.number || output.number <= baseline ||
		receipt.delivery != linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN {
		t.Fatal("The real done prompt did not await the numbered output of the other lead and its own receipt.")
	}
	f.stage(t, command, "done", receipt.number)
	if f.mark(t) != baseline {
		t.Fatal("The awaited event applied before the staged image.")
	}
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)

	image := f.capture(t)
	openOutput()
	f.server.Restart(t)
	f.db = openObserver(t, f.server)
	leg := f.nextLeg(t)
	original := f.report(t, leg, other, "thread_output", "forwarded", 1)
	if original.number != output.number || original.itemID != output.itemID {
		t.Fatal("The kept client did not replay the exact awaited event after the snapshot.")
	}
	waitForAck(t, leg, output.number)
	waitForAck(t, leg, receipt.number)
	f.ready(t, leg)
	f.ledger(t, command.id, "done")
	f.waitOtherCommands(t, "")
	waitForClientToProcessReplies(t, leg)
	f.cut(t)

	// A subsequent real Hello shows the acknowledgement reached the client's
	// durable floor. Losing its Welcome keeps this witness from numbering reports.
	var floor uint64
	f.loseWelcome(t, func(leg *relayLeg, welcomeMark uint64) {
		floor = leg.observe().acknowledgedEventNumber
		if floor != welcomeMark || floor > leg.observe().lastEventNumber || floor < receipt.number {
			t.Fatal("The live client did not durably acknowledge the awaited event and the prompt's receipt.")
		}
	})
	f.restore(t, image)
	f.stage(t, command, "done", receipt.number)
	if f.mark(t) != baseline {
		t.Fatal("The staged image did not restore its original mark.")
	}
	var at time.Time
	f.loseWelcomeAt(t, floor, func(leg *relayLeg) {
		if leg.observe().acknowledgedEventNumber != floor || f.mark(t) != floor {
			t.Fatal("Admission did not raise the saved mark to the unchanged live client's announced floor.")
		}
		at = f.ledger(t, command.id, "done")
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
	})
	openFresh := f.holdSuffix(t, floor+1)
	f.admit(t, floor)
	f.fresh(t, "held")
	f.requireOutcomeTime(t, command.id, "done", at)
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
	f.applyFresh(t, openFresh)

	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
	f.requireNote(t, lead, turn, historyPromptNote, 0)
	f.requireAnswer(t, lead)
	f.requireProject(t, lead)
	f.requirePromptReceipt(t, lead, turn, key)
	requireNoHistoryRedelivery(t, f.leg, command.id)
	f.signal(t, lead, "end-prompt")
	end := f.report(t, f.leg, lead, "turn_ended", "forwarded", turn)
	waitForAck(t, f.leg, end.number)
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_IDLE, 0, true)
	f.reconnect(t, func() {
		f.requireOutcomeTime(t, command.id, "done", at)
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_IDLE, 0, true)
		f.requireNote(t, lead, turn, historyPromptNote, 0)
		requireNoHistoryRedelivery(t, f.leg, command.id)
	})
}

func (f *historyFixture) requirePromptReceipt(t *testing.T, lead historyLead, turn uint64, key string) {
	t.Helper()
	req := connect.NewRequest(&webv1.SendMessageRequest{AgentId: lead.agent, Text: historyPrompt})
	req.Header().Set("Lgtm-Request-Key", key)
	reply, err := f.web.agents.SendMessage(t.Context(), req)
	if err != nil || reply.Msg.GetTurn() != turn {
		t.Fatalf("The original prompt key failed to return its original turn (%s).", connect.CodeOf(err))
	}
	items, ok := f.web.thread(t, lead.agent)
	count := 0
	for _, item := range items {
		if item.GetTurn() == turn && item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetText() == historyPrompt {
			count++
		}
	}
	if !ok || count != 1 {
		t.Fatal("The protected thread lost or duplicated the original user message.")
	}
}

func testHistoryLostPrompt(t *testing.T) {
	f := newHistoryFixture(t)
	lead := f.leadReady(t, f.checkout(t).GetRepository().GetId(), "Keep the prompt active until there is terminal evidence.", true)
	gate := f.checkpoints.hold(t, "before-prompt-write", func(call itemSevenCall) bool {
		return call.agent == lead.agent && call.id == lead.start && call.number > 1
	})
	turn, key := f.prompt(t, lead)
	command := f.offer(t, "prompt", lead, turn, "")
	if gate.wait(t).number != turn {
		t.Fatal("The independent script check held the wrong turn.")
	}
	drop := func(result noticeResult) bool { return result.id == command.id }
	f.drop.Store(&drop)
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
	gate.open()
	f.marker(t, lead, "prompt-read")
	result := f.requireLostResult(t, command, commandDone)
	run := f.leg.observe().hello.runID
	through := max(f.mark(t), result.lastEventNumber) + historyOutageMargin
	f.cut(t)
	f.raiseServerMark(t, through)
	before := func() {
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
		f.requireNote(t, lead, turn, historyPromptNote, 0)
		f.requireAnswer(t, lead)
	}
	var at time.Time
	f.loseWelcomeAt(t, through, func(leg *relayLeg) {
		at = f.ledger(t, command.id, "history_restored")
		before()
		requireNoHistoryRedelivery(t, leg, command.id)
	})
	openFresh := f.holdSuffix(t, through+1)
	trace := f.admit(t, through)
	if trace.hello.runID != run || trace.lastEventNumber >= through {
		t.Fatal("The prompt did not come back on the same run below the repaired mark.")
	}
	f.fresh(t, "held")
	// A Welcome above LastEventNumber leaves an empty replay suffix. The
	// earlier applied answer is still visible before the fresh suffix opens.
	before()
	f.requireOutcomeTime(t, command.id, "history_restored", at)
	f.applyFresh(t, openFresh)
	verify := func() {
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
		f.requireNote(t, lead, turn, historyPromptNote, 1)
		f.requirePromptReceipt(t, lead, turn, key)
		f.requireAnswer(t, lead)
		f.requireBell(t, "", time.Time{})
		f.requireOutcomeTime(t, command.id, "history_restored", at)
		requireNoHistoryRedelivery(t, f.leg, command.id)
	}
	verify()
	f.reconnect(t, verify)
}

func testHistoryLostCancel(t *testing.T, retainEnd bool) {
	f := newHistoryFixture(t)
	lead := f.leadReady(t, f.checkout(t).GetRepository().GetId(), historyCancelGoal, true)
	turn, _ := f.prompt(t, lead)
	prompt := f.offer(t, "prompt", lead, turn, "")
	f.ledger(t, prompt.id, "done")
	f.marker(t, lead, "prompt-read")
	baseline := f.mark(t)
	openTerminal := f.holdSuffix(t, baseline+1)
	// The upstream interceptor records each command before the relay sends it,
	// so the client's immediate result cannot cross before the drop is armed.
	// Only the first cancellation of the turn is lost. A later keyed
	// cancellation keeps its result.
	var canceled atomic.Pointer[string]
	drop := func(result noticeResult) bool {
		cancel := f.offers.command(result.id).GetCancelTurn()
		if cancel.GetAgentId() != lead.agent || cancel.GetStartId() != lead.start || cancel.GetTurn() != turn {
			return false
		}
		canceled.CompareAndSwap(nil, &result.id)
		return *canceled.Load() == result.id
	}
	f.drop.Store(&drop)
	key := newPairedID()
	f.cancel(t, lead, turn, key)
	command := f.offer(t, "cancel_turn", lead, turn, "")
	f.marker(t, lead, "cancel-read")
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
	f.signal(t, lead, "end-prompt")
	end := f.report(t, f.leg, lead, "turn_ended", "held", turn)
	if end.turnOutcome != linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
		t.Fatal("The scripted cancellation did not produce the exact cancelled TurnEnded.")
	}
	result := f.requireLostResult(t, command, commandDone)
	if id := canceled.Load(); id == nil || *id != command.id {
		t.Fatal("The relay lost a result other than the first cancellation's.")
	}
	// The runner returns done once it has written the cancel frame, so the
	// result need not cover the later cancelled TurnEnded. It cannot name it.
	if result.lastEventNumber > end.number || end.number <= baseline || f.mark(t) != baseline {
		t.Fatal("The terminal report and result did not stay independently held above the unchanged mark.")
	}

	cutoff := end.number
	if retainEnd {
		// A known scan names a missing predecessor beyond the retained end.
		requestScan(t, &f.commandFixture)
		scan := waitForCommand(t, f.leg, scanAction, 0)
		scanned := waitForResult(t, f.leg, scan, commandDone)
		f.stage(t, scan, "done", scanned.lastEventNumber)
		cutoff = scanned.lastEventNumber
		if cutoff <= end.number {
			t.Fatal("The independent scan did not number a later report.")
		}
		f.stageMissingSuffix(t, scan, cutoff+historyOutageMargin)
	}
	scanMissing := cutoff + historyOutageMargin
	f.cut(t)
	openTerminal()
	through := baseline
	if !retainEnd {
		through = end.number + historyOutageMargin
		f.raiseServerMark(t, through)
	}
	before := func() {
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
		f.requireNote(t, lead, turn, historyCancelNote, 0)
		f.requireNote(t, lead, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED, 0)
	}
	var at time.Time
	f.loseWelcomeAt(t, through, func(leg *relayLeg) {
		at = f.ledger(t, command.id, "history_restored")
		before()
		requireNoHistoryRedelivery(t, leg, command.id)
	})
	cutoff = max(cutoff, through)
	openFresh := f.holdSuffix(t, cutoff+1)
	trace := f.admit(t, through)
	if trace.hello.runID != end.runID || trace.lastEventNumber < end.number ||
		(!retainEnd && trace.lastEventNumber >= through) || (retainEnd && (trace.lastEventNumber < cutoff || trace.lastEventNumber >= scanMissing)) {
		t.Fatal("The loaded history did not advertise the exact terminal report on the same producing run.")
	}
	f.fresh(t, "held")
	f.requireOutcomeTime(t, command.id, "history_restored", at)
	if retainEnd {
		replayed := f.report(t, f.leg, lead, "turn_ended", "forwarded", turn)
		if replayed.number != end.number {
			t.Fatal("The same terminal report did not replay before the fresh inventory.")
		}
		waitForAck(t, f.leg, replayed.number)
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_IDLE, 0, true)
		f.requireNote(t, lead, turn, historyCancelNote, 0)
	} else {
		before()
		if slices.Contains(f.leg.observe().events, end.number) {
			t.Fatal("The terminal report below the adopted mark replayed on the new stream.")
		}
	}
	f.applyFresh(t, openFresh)
	verify := func() {
		f.requireOutcomeTime(t, command.id, "history_restored", at)
		requireNoHistoryRedelivery(t, f.leg, command.id)
		f.requireBell(t, "", time.Time{})
		if retainEnd {
			f.leadState(t, lead, webv1.AgentState_AGENT_STATE_IDLE, 0, true)
			f.requireNote(t, lead, turn, historyCancelNote, 0)
			f.requireNote(t, lead, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED, 1)
		} else {
			f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
			f.requireNote(t, lead, turn, historyCancelNote, 1)
		}
	}
	verify()
	f.reconnect(t, verify)

	// A stale turn and the original key allocate no later cancellation.
	f.cancel(t, lead, 1, newPairedID())
	f.cancel(t, lead, turn, key)
	if itemSevenCount(t, f.db, "SELECT count(*) FROM link_commands WHERE machine_id=$1 AND action='cancel_turn'", f.id) != 1 {
		t.Fatal("A stale cancellation or repeated key stored another command.")
	}
	if retainEnd {
		f.cancel(t, lead, turn, newPairedID())
		if itemSevenCount(t, f.db, "SELECT count(*) FROM link_commands WHERE machine_id=$1 AND action='cancel_turn'", f.id) != 1 {
			t.Fatal("The already-ended turn accepted another cancellation command.")
		}
		verify()
		return
	}
	openReissued := f.holdSuffix(t, f.mark(t)+1)
	f.cancel(t, lead, turn, newPairedID())
	newCommand := f.offer(t, "cancel_turn", lead, turn, command.id)
	resent := f.report(t, f.leg, lead, "turn_ended", "held", turn)
	if resent.number <= through || resent.runID != end.runID || resent.turnOutcome != end.turnOutcome {
		t.Fatal("The fresh cancellation did not re-report the exact lost end.")
	}
	newResult := waitForResult(t, f.leg, newCommand, commandDone)
	if newResult.lastEventNumber != resent.number {
		t.Fatal("The fresh cancellation result did not name its terminal evidence.")
	}
	f.stage(t, newCommand, "done", resent.number)
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, turn, true)
	openReissued()
	waitForAck(t, f.leg, resent.number)
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_IDLE, 0, true)
	f.requireNote(t, lead, turn, historyCancelNote, 1)
	f.requireNote(t, lead, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED, 1)
	f.reconnect(t, func() {
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_IDLE, 0, true)
		f.requireNote(t, lead, turn, historyCancelNote, 1)
		f.requireNote(t, lead, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED, 1)
		f.requireOutcomeTime(t, command.id, "history_restored", at)
		requireNoHistoryRedelivery(t, f.leg, command.id)
	})
}

func testHistoryLostStop(t *testing.T) {
	f := newHistoryFixture(t)
	lead := f.leadReady(t, f.checkout(t).GetRepository().GetId(), "Keep the owner's stop until confirmation.", false)
	start := f.report(t, f.leg, lead, "agent_started", "forwarded", 0)
	f.marker(t, lead, "goal-read")
	group := readSprintFiveGroup(t, filepath.Join(f.marks, lead.start, "child.json"))
	if !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The original process group was gone before the owner requested stop.")
	}
	offer := f.offers.delay(t, heldCleanupOf(start))
	key := newPairedID()
	stop := func() {
		req := connect.NewRequest(&webv1.StopAgentRequest{AgentId: lead.agent})
		req.Header().Set("Lgtm-Request-Key", key)
		if _, err := f.web.agents.StopAgent(t.Context(), req); err != nil {
			t.Fatalf("The protected stop request failed (%s).", connect.CodeOf(err))
		}
	}
	stop()
	original := offer.wait(t).GetId()
	requireHistoryPending(t, &f.commandFixture, original, true)
	requester := scalar[string](t, f.db, `SELECT coalesce(owner_requested_by::text,'')
FROM agent_stop_intents WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3`, f.id, lead.agent, lead.start)
	requestedAt := scalar[time.Time](t, f.db, `SELECT requested_at FROM agent_stop_intents
WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3`, f.id, lead.agent, lead.start)
	if requester == "" {
		t.Fatal("The stop intent did not record its owner.")
	}
	requireStopping := func() {
		agent := f.leadState(t, lead, webv1.AgentState_AGENT_STATE_WORKING, 1, true)
		if !agent.GetStopping() || !scalar[bool](t, f.db, `SELECT owner_requested_by::text=$4 AND requested_at=$5
FROM agent_stop_intents WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3`,
			f.id, lead.agent, lead.start, requester, requestedAt) {
			t.Fatal("The pending stop lost its original requester, time or visible stopping state.")
		}
	}
	requireStopping()
	through := f.mark(t) + historyOutageMargin
	f.cut(t)
	offer.open()
	f.raiseServerMark(t, through)
	var at time.Time
	f.loseWelcomeAt(t, through, func(leg *relayLeg) {
		at = f.ledger(t, original, "history_restored")
		requireStopping()
		requireNoHistoryRedelivery(t, leg, original)
	})

	replacement := f.offers.delay(t, heldCleanupOf(start))
	openFresh := f.holdSuffix(t, through+1)
	trace := f.admit(t, through)
	if trace.hello.runID != start.runID || trace.lastEventNumber >= through {
		t.Fatal("The stop was not repaired on its original live run.")
	}
	f.fresh(t, "held")
	requireStopping()
	f.requireOutcomeTime(t, original, "history_restored", at)
	f.applyFresh(t, openFresh)
	next := replacement.wait(t).GetId()
	if next == original || !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The restored stop did not allocate a replacement while the original group still lived.")
	}
	stop()
	requireStopping()
	f.requireBell(t, "", time.Time{})
	requireNoHistoryRedelivery(t, f.leg, original)

	// Let the replacement finish but keep its actual exit report below the
	// application boundary. Its staged done result cannot free the hold.
	f.waitOtherCommands(t, next)
	exitMark := f.mark(t)
	openExit := f.holdSuffix(t, exitMark+1)
	replacement.open()
	command := f.offer(t, "stop_agent", lead, 0, original)
	if command.id != next {
		t.Fatal("The delivered cleanup did not have the held replacement identifier.")
	}
	end := f.report(t, f.leg, lead, "agent_ended", "held", 0)
	if end.runID != start.runID || sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The cleanup report did not follow the exact producer's group exit.")
	}
	result := waitForResult(t, f.leg, command, commandDone)
	if result.lastEventNumber < end.number {
		t.Fatal("The stop result did not cover its release report.")
	}
	f.stage(t, command, "done", result.lastEventNumber)
	requireStopping()

	// Repair the staged done while keeping the real AgentEnded in the suffix.
	// A ledger result that has already settled still cannot release the hold.
	f.cut(t)
	openExit()
	missing := result.lastEventNumber + historyOutageMargin
	f.stageMissingSuffix(t, command, missing)
	var doneAt time.Time
	f.loseWelcomeAt(t, exitMark, func(leg *relayLeg) {
		hello := leg.observe()
		if hello.lastEventNumber < end.number || hello.lastEventNumber >= missing {
			t.Fatal("The replacement stop did not return with its release below the missing watermark.")
		}
		doneAt = f.ledger(t, next, "done")
		requireStopping()
	})
	openReplay := f.holdSuffix(t, exitMark+1)
	f.admit(t, exitMark)
	replayed := f.report(t, f.leg, lead, "agent_ended", "held", 0)
	if replayed.number != end.number || replayed.runID != end.runID {
		t.Fatal("The replacement stop's original release was not retained.")
	}
	f.requireOutcomeTime(t, next, "done", doneAt)
	requireStopping()
	openReplay()
	waitForAck(t, f.leg, end.number)
	f.ready(t, f.leg)
	f.leadState(t, lead, webv1.AgentState_AGENT_STATE_STOPPED, 0, false)
	f.requireProject(t, lead)
	f.reconnect(t, func() {
		f.requireOutcomeTime(t, original, "history_restored", at)
		f.requireOutcomeTime(t, next, "done", doneAt)
		f.leadState(t, lead, webv1.AgentState_AGENT_STATE_STOPPED, 0, false)
		f.requireNote(t, lead, 1, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN, 1)
		requireNoHistoryRedelivery(t, f.leg, original)
	})
}

func testHistoryLostCreation(t *testing.T) {
	f := newHistoryFixture(t)
	// The real client publishes the repository and pauses before numbering its report.
	created := f.checkpoints.hold(t, itemSevenCreated, nil)
	const name = "history-created"
	key := newPairedID()
	projects := itemSevenFixture{projectFixture: &projectFixture{commandFixture: commandFixture{id: f.id}, projects: f.web.projects}}
	request := func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return projects.createRepository(ctx, key, name)
	}
	pending := beginItemSeven(t, request)
	cmd := f.wire.waitCommand(t, "the creation request with its root and operation identifier", itemSevenMakes(name))
	operation := readProjectOperation(t, f.db, key)
	if operation.id == "" || operation.state != "open" {
		t.Fatal("The handed creation did not have an open keyed operation.")
	}
	if observed := created.wait(t); observed.id != cmd.id || observed.number != 0 ||
		operation.id != cmd.make.GetOperationId() || operation.command != cmd.id {
		t.Fatal("The publication checkpoint did not match the handed command and keyed operation.")
	}
	if _, observed := f.wire.findReport(itemSevenMadeFor(cmd)); observed {
		t.Fatal("The creation report crossed while still paused before numbering.")
	}
	path := filepath.Join(cmd.make.GetExpectedRoot(), name)
	if checkItemSevenUnbornMain(path) != nil {
		t.Fatal("The script did not publish the expected empty repository.")
	}
	requireHistoryPending(t, &f.commandFixture, cmd.id, true)
	run := f.leg.observe().hello.runID
	through := f.mark(t) + historyOutageMargin
	f.cut(t)
	f.raiseServerMark(t, through)
	requireOpen := func() {
		op := readProjectOperation(t, f.db, key)
		if op.id != operation.id || op.command != cmd.id || op.state != "open" || op.failure != "" {
			t.Fatal("The keyed operation ceased to be open before fresh inventory applied.")
		}
	}
	var at time.Time
	f.loseWelcomeAt(t, through, func(leg *relayLeg) {
		at = f.ledger(t, cmd.id, "history_restored")
		requireOpen()
		requireNoHistoryRedelivery(t, leg, cmd.id)
	})
	openFresh := f.holdSuffix(t, through+1)
	trace := f.admit(t, through)
	if trace.hello.runID != run || trace.lastEventNumber >= through {
		t.Fatal("Creation did not reach repair on its original client run.")
	}
	f.fresh(t, "held")
	requireOpen()
	f.requireOutcomeTime(t, cmd.id, "history_restored", at)
	f.applyFresh(t, openFresh)
	finishItemSeven(t, pending)
	requireUnknown := func() {
		_, err := request(t.Context())
		requireItemSevenRefusal(t, err, connect.CodeDeadlineExceeded, itemSevenOutcomeLost, "The original creation request key")
		op := readProjectOperation(t, f.db, key)
		if op.id != operation.id || op.command != cmd.id || op.state != "unknown" {
			t.Fatal("The repair did not settle the original operation as unknown.")
		}
		f.requireOutcomeTime(t, cmd.id, "history_restored", at)
		requireNoHistoryRedelivery(t, f.leg, cmd.id)
	}
	requireUnknown()
	f.requireBell(t, "", time.Time{})
	f.reconnect(t, requireUnknown)

	// Put otherwise valid facts on the numbered report stream with the wrong
	// command identifier. The matching real creation report stays gated.
	wrong := newPairedID()
	f.wire.setRewrite(func(event *linkv1.Event) *linkv1.Event {
		if event.GetHarnessesFound() == nil {
			return nil
		}
		event.Report = &linkv1.Event_RepositoryMade{RepositoryMade: &linkv1.RepositoryMade{
			OperationId: operation.id, CommandId: wrong,
			Result: &linkv1.RepositoryMade_Facts{Facts: &linkv1.FolderFacts{
				ResolvedPath: path, Name: name, MainBranch: "main", CheckedOutBranch: proto.String("main"), Clean: true,
			}},
		}}
		return event
	})
	requestScan(t, &f.commandFixture)
	bad := f.wire.waitReport(t, "the numbered creation report with a different command", func(r itemSevenReport) bool {
		return r.made.GetOperationId() == operation.id && r.made.GetCommandId() == wrong
	})
	f.wire.waitAck(t, bad.number)
	f.wire.setRewrite(nil)
	requireUnknown()
	if itemSevenCount(t, f.db, "SELECT count(*) FROM repository_folders WHERE machine_id=$1 AND resolved_path=$2", f.id, path) != 0 {
		t.Fatal("The mismatched report attached a repository.")
	}

	created.open()
	report := f.wire.waitReport(t, "the real late report for the original command and operation", itemSevenMadeFor(cmd))
	f.wire.waitAck(t, report.number)
	reply, err := request(t.Context())
	if err != nil || reply.GetRepository().GetId() == "" || reply.GetFolder().GetId() == "" ||
		reply.GetFolder().GetResolvedPath() != path {
		t.Fatalf("The same key did not return the late repository and its original path (%s).", connect.CodeOf(err))
	}
	if op := readProjectOperation(t, f.db, key); op.id != operation.id || op.command != cmd.id || op.state != "succeeded" {
		t.Fatal("The late report did not resolve the original operation.")
	}
	f.requireOutcomeTime(t, cmd.id, "history_restored", at)
	f.requireBell(t, "", time.Time{})
	f.reconnect(t, func() {
		replayed, err := request(t.Context())
		if err != nil || !proto.Equal(reply, replayed) ||
			f.wire.countCommands(itemSevenMakes(name)) != 1 {
			t.Fatalf("The original key changed its resolved repository or repeated creation (%s).", connect.CodeOf(err))
		}
		f.requireOutcomeTime(t, cmd.id, "history_restored", at)
		requireNoHistoryRedelivery(t, f.leg, cmd.id)
	})
}

func (f *historyFixture) currentChoice(t *testing.T) *webv1.HarnessChoice {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	watch, err := f.web.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
	if err != nil {
		t.Fatal("Could not open the protected harness choice watch.")
	}
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		t.Fatal("The protected harness choice watch did not deliver a snapshot.")
	}
	for _, choice := range watch.Msg().GetAll().GetChoices() {
		if choice.GetClientId() == f.id && choice.GetHarness() == "claude" {
			return choice
		}
	}
	return nil
}

func testHistoryDescription(t *testing.T) {
	f := newHistoryFixture(t)
	original := f.currentChoice(t)
	if !original.GetDescription().GetSignedIn() {
		t.Fatal("The start of the comparison lacked a usable choice.")
	}
	var dropScan atomic.Bool
	drop := func(result noticeResult) bool { return dropScan.Load() }
	f.drop.Store(&drop)
	offer := f.offers.delay(t, func(c *linkv1.Command) bool { return c.GetDescribeHarness() != nil })
	dropScan.Store(true)
	requestScan(t, &f.commandFixture)
	scan := waitForCommand(t, f.leg, scanAction, 0)
	res := f.requireLostResult(t, scan, commandDone)
	description := offer.wait(t).GetId()
	requireHistoryPending(t, &f.commandFixture, description, true)
	through := max(res.lastEventNumber, f.mark(t)) + historyOutageMargin
	f.cut(t)
	offer.open()
	dropScan.Store(false)
	f.raiseServerMark(t, through)
	verify := func(at time.Time) {
		f.requireBell(t, scan.id, at)
		if !proto.Equal(original, f.currentChoice(t)) {
			t.Fatal("Losing the description changed the latest authenticated usable choice.")
		}
	}
	var at, described time.Time
	f.loseWelcomeAt(t, through, func(leg *relayLeg) {
		at = f.ledger(t, scan.id, "history_restored")
		described = f.ledger(t, description, "history_restored")
		verify(at)
		requireNoHistoryRedelivery(t, leg, description)
	})

	// Keep the latter description from masking a lost choice with a new result.
	newOffer := f.offers.delay(t, func(c *linkv1.Command) bool { return c.GetDescribeHarness() != nil })
	openFresh := f.holdSuffix(t, through+1)
	f.admit(t, through)
	f.fresh(t, "held")
	verify(at)
	f.applyFresh(t, openFresh)
	freshDescription := newOffer.wait(t).GetId()
	if freshDescription == description {
		t.Fatal("The fresh harness list reoffered the lost description.")
	}
	f.requireOutcomeTime(t, description, "history_restored", described)
	verify(at)
	requireNoHistoryRedelivery(t, f.leg, description)

	// The next current list contains no installed harness. Preserve its real
	// event number and change only the inventory body for this control.
	f.cut(t)
	newOffer.open()
	f.wire.setRewrite(func(event *linkv1.Event) *linkv1.Event {
		if event.GetHarnessesFound() == nil {
			return nil
		}
		event.Report = &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{}}
		return event
	})
	f.ready(t, f.nextLeg(t))
	f.wire.setRewrite(nil)
	if f.currentChoice(t).GetDescription().GetSignedIn() {
		t.Fatal("The newly applied list without the harness left its choice selectable.")
	}
	f.requireOutcomeTime(t, description, "history_restored", described)
	f.requireBell(t, scan.id, at)
	requireNoHistoryRedelivery(t, f.leg, description)
}

// These controls run before the revision 3 paired candidate is available.
func TestSprintFiveHistoryControl(t *testing.T) {
	t.Parallel()
	t.Run("ScriptedTerminal", testHistoryScriptControl)
	t.Run("IndependentLoss", testHistoryLossControl)
}

func testHistoryScriptControl(t *testing.T) {
	t.Parallel()
	checkout := t.TempDir()
	markers := t.TempDir()
	marker := lifecycleMarkerPath(markers)
	start := &linkv1.StartAgent{
		ResolvedPath: checkout, Goal: historyCancelGoal,
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
	}
	path := filepath.Join(t.TempDir(), "start.json")
	if writeLifecycleFile(path, historyScript(start, marker)) != nil {
		t.Fatal("Could not write the private history scenario.")
	}
	d := startLifecycleDriver(t, buildItemSevenAgent(t, t.TempDir()), path, checkout)
	d.handshake(start)
	waitLifecycleFile(t, marker("goal-read"), "the first goal to reach the script")
	group := readSprintFiveGroup(t, marker("child.json"))
	signal := func(name string) {
		t.Helper()
		if writeLifecycleFile(marker(name), nil) != nil {
			t.Fatal("Could not release the script's marker.")
		}
	}
	requireEnd := func(id, reason string) {
		t.Helper()
		reply := d.frame()
		var gotID string
		var result struct {
			Reason string `json:"stopReason"`
		}
		if json.Unmarshal(reply.ID, &gotID) != nil || gotID != id ||
			json.Unmarshal(reply.Result, &result) != nil || result.Reason != reason || reply.Error != nil {
			t.Fatal("The script did not report the specified terminal outcome for the exact prompt.")
		}
	}
	signal("write-answer")
	if d.chunk() != historyAnswer {
		t.Fatal("The script did not write the expected history answer.")
	}
	signal("end-goal")
	requireEnd("driver-4", "end_turn")
	promptID := d.write("session/prompt", map[string]any{"sessionId": itemSevenSessionID,
		"prompt": []map[string]string{{"type": "text", "text": historyPrompt}}})
	waitLifecycleFile(t, marker("prompt-read"), "the second turn to reach the script")
	d.startReport(checkout)
	if json.NewEncoder(d.stdin).Encode(map[string]any{
		"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]string{"sessionId": itemSevenSessionID},
	}) != nil {
		t.Fatal("Could not send the scripted cancellation notification.")
	}
	waitLifecycleFile(t, marker("cancel-read"), "the exact cancellation to reach the script")
	d.silent("before the terminal reply was released")
	signal("end-prompt")
	requireEnd(promptID, "cancelled")
	d.killGroup(group)
}

func testHistoryLossControl(t *testing.T) {
	t.Parallel()
	f := new(historyFixture)
	const mark = 8
	terminal := &linkv1.Event{
		Number: mark + 1,
		Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
			AgentId: newPairedID(), StartId: newPairedID(), RunId: newPairedID(),
			Turn: 3, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED,
		}},
	}
	id := newPairedID()
	drop := func(result noticeResult) bool { return result.id == id }
	f.drop.Store(&drop)
	open := f.holdSuffix(t, terminal.GetNumber())
	welcome := &linkv1.Welcome{LinkRevision: 2, LastEventNumber: mark}
	hello := &linkv1.Hello{LinkRevision: 2, FirstEventNumber: mark + 1}
	r, peer, client := startSprintFiveFixtureRelay(t, f.controls(), welcome)
	stream, leg := openSprintFiveFixtureRelay(t, r, peer, client, hello)
	sendPairedFrame(t, stream, pairedEvent(terminal))
	result := &linkv1.CommandResult{CommandId: id, Attempt: 1, Outcome: commandDone, LastEventNumber: terminal.GetNumber()}
	sendPairedFrame(t, stream, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{CommandResult: result}})
	waitForResult(t, leg, commandDelivery{id: id, attempt: 1}, commandDone)
	if r := receiveHistoryTerminal(t, leg, "held"); r.turn != 3 || r.number != terminal.GetNumber() ||
		r.turnOutcome != linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
		t.Fatal("The relay did not separately observe the numbered terminal evidence and result.")
	}
	sendPairedFrame(t, stream, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Heartbeat{Heartbeat: &linkv1.Heartbeat{}}})
	if frame := receive(t, peer.arrived, "the upstream heartbeat fence"); frame.GetCommandResult() != nil {
		t.Fatal("The result was forwarded despite its independent loss gate.")
	} else if frame.GetHeartbeat() == nil || receivePairedFrame(t, stream).GetHeartbeatAck() == nil {
		t.Fatal("The held terminal report crossed or blocked the heartbeat fence.")
	}
	open()
	requireSprintFiveRelayEvents(t, peer, stream, []*linkv1.Event{terminal})
	if r := receiveHistoryTerminal(t, leg, "forwarded"); r.number != terminal.GetNumber() {
		t.Fatal("The release did not forward the original terminal report.")
	}
}

func receiveHistoryTerminal(t *testing.T, leg *relayLeg, stage string) sprintFiveRelayReport {
	t.Helper()
	return waitHeldReport(t, leg, "the exact terminal report at "+stage, func(r sprintFiveRelayReport) bool {
		return r.kind == "turn_ended" && r.stage == stage
	})
}
