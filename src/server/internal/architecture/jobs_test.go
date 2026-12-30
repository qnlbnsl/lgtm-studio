package architecture

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	jobSucceeded = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED
	jobFailed    = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_FAILED
	jobCancelled = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED
	jobRunning   = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING

	failOffline     = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_RUNNER_OFFLINE
	failScan        = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_SCAN
	failTooLarge    = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_TOO_LARGE
	failInterrupted = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_INTERRUPTED
	failOther       = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_OTHER
)

func TestJobWithoutAgentScansTransfersAndSavesAGraph(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.hub.set(func(h *fakeHub) { h.progress = 3 })
	started := f.startJob(false, false)
	if started.GetState() != jobRunning || started.GetStage() != lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_SCANNING ||
		started.GetRunnerId() != f.machine || started.GetRunnerName() != "desk" {
		t.Fatalf("The started job is not a scanning job of the checkout's runner: %v", started)
	}
	job := f.ended(started.GetId())
	if job.state != jobSucceeded || job.graphID == "" || job.revision != "rev1" || job.filesTotal != 4 || job.filesDone != 4 ||
		job.finishedAt == nil || job.hasScan || len(job.warnings) != 0 {
		t.Fatalf("The job did not succeed cleanly: %+v", job)
	}
	if f.hub.count("start") != 1 || f.hub.count("poll") < 3 || f.hub.count("read") != 1 || f.hub.count("cancel") != 0 || f.hub.count("probe") != 0 {
		t.Fatalf("The runner received unexpected calls: %v", f.hub.calls)
	}
	for _, path := range f.hub.paths {
		if path != "/work/shop" {
			t.Fatalf("A call went to the checkout %q.", path)
		}
	}
	if starts, sends := f.chats.counts(); starts != 0 || sends != 0 {
		t.Fatalf("A job without an agent reached the conversations.")
	}
	state := f.state(f.repo)
	info := state.GetGraph()
	if info.GetId() != job.graphID || info.GetRevision() != "rev1" || info.GetBranch() != "main" || info.GetAgentReviewed() ||
		info.GetJobId() != job.id || info.GetRunnerId() != f.machine || info.GetCounts().GetFiles() != 4 || info.GetTitle() != "By folder" {
		t.Fatalf("The state does not show the new graph: %v", info)
	}
	if fresh := state.GetFreshness(); !fresh.GetChecked() || fresh.GetStale() || !fresh.GetRunnerOnline() || fresh.GetRevision() != "rev1" {
		t.Fatalf("A graph that was just scanned is not fresh: %v", fresh)
	}
	if state.GetJob().GetId() != job.id || state.GetJob().GetStage() != 0 || len(state.GetHistory()) != 0 {
		t.Fatalf("The state does not show the ended job: %v", state.GetJob())
	}
	built := f.engine.last()
	if built.Plan != nil || built.AgentReviewed || built.Previous != nil || built.ID != job.graphID || len(built.Scan.GetFiles()) != 4 {
		t.Fatalf("The graph was not built from the scan alone: %+v", built)
	}
	// The newest graph answers from memory. Nothing is built again for a read.
	builds := f.engine.count()
	board, err := f.board(job.graphID)
	if err != nil || board.GetGraphId() != job.graphID || len(board.GetCards()) != 4 || f.engine.count() != builds {
		t.Fatalf("The board of the new graph was not served from memory: %v %v", board, err)
	}
}

func TestJobWithAgentWaitsForAnAcceptedPlan(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	started := f.startJob(true, false)
	f.planning(started.GetId())
	start := f.chats.lastStart()
	if start.repositoryID != f.repo || start.choice != (AgentChoice{RunnerID: f.machine, Harness: "claude", SignInID: "sign-in-1", ModelID: "model-1"}) ||
		!strings.HasPrefix(start.text, "Architecture\n") {
		t.Fatalf("The conversation did not start with the person's choice on the checkout's runner: %+v", start.choice)
	}
	// The runner's guide lists every tool. The opening names the tools of the steps that it asks for.
	for _, tool := range []string{"architecture_overview", "architecture_read_source", "architecture_submit_plan",
		"architecture_describe", "architecture_answer"} {
		if !strings.Contains(start.text, tool) {
			t.Fatalf("The opening instructions do not name the tool %s.", tool)
		}
	}
	state := f.state(f.repo)
	if state.GetChatId() != "chat-1" || state.GetAgentId() != "agent-1" || state.GetGraph() != nil ||
		state.GetJob().GetStage() != lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING {
		t.Fatalf("The state does not show the conversation and the agent's step: %v", state)
	}
	// The agent reads the provisional graph, which follows the folders.
	if text := f.lookup("agent-1").GetArchitecture().GetText(); !strings.Contains(text, `the plan "By folder" at rev1`) {
		t.Fatalf("The lookup did not read the provisional graph: %q", text)
	}
	// A plan with a problem comes back with the field, and the job goes on waiting.
	bad := goodPlan()
	bad.Areas[2].Paths = []string{"missing/**"}
	if result := f.submit("agent-1", bad); result.GetAccepted() || !strings.Contains(result.GetText(), "areas[2].paths[0]: No tracked file matches") {
		t.Fatalf("The faulty plan was not refused with its field: %v", result)
	}
	if !f.job(started.GetId()).planning() {
		t.Fatalf("A refused plan ended the agent's step.")
	}
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() || !strings.Contains(result.GetText(), "One file belongs to no area.") {
		t.Fatalf("The good plan was not accepted with the advice of the check: %v", result)
	}
	job := f.ended(started.GetId())
	if job.state != jobSucceeded || len(job.warnings) != 0 || !job.useAgent || job.harness != "claude" {
		t.Fatalf("The job did not succeed with the agent's plan: %+v", job)
	}
	built := f.engine.last()
	if built.Plan.GetName() != "Shop" || !built.AgentReviewed || len(built.Plan.GetAreas()) != 3 {
		t.Fatalf("The graph was not built from the agent's plan: %+v", built.Plan)
	}
	info := f.state(f.repo).GetGraph()
	if !info.GetAgentReviewed() || info.GetTitle() != "Shop" || info.GetCounts().GetAreas() != 3 {
		t.Fatalf("The saved graph is not the agent's: %v", info)
	}
	if _, sends := f.chats.counts(); sends != 0 {
		t.Fatalf("An agent that submitted its plan was reminded.")
	}
	// After the job, the agent's lookups read the saved graph.
	if text := f.lookup("agent-1").GetArchitecture().GetText(); !strings.Contains(text, `the plan "Shop"`) {
		t.Fatalf("The lookup did not read the saved graph: %q", text)
	}
}

func TestAgentThatEndsWithoutAPlanIsRemindedOnceAndThenTheFoldersDecide(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	started := f.startJob(true, false)
	f.planning(started.GetId())
	f.turnEnds("agent-1", f.machine)
	f.until("the agent is reminded", func() bool { _, sends := f.chats.counts(); return sends == 1 })
	if reminder := f.chats.lastSend(); reminder.chatID != "chat-1" || !strings.Contains(reminder.text, "architecture_submit_plan") {
		t.Fatalf("The reminder did not go to the conversation: %+v", reminder)
	}
	f.until("the reminder is recorded", func() bool { return f.job(started.GetId()).nudged })
	if job := f.job(started.GetId()); !job.planning() {
		t.Fatalf("The job did not wait after the reminder: %+v", job)
	}
	f.turnEnds("agent-1", f.machine)
	job := f.ended(started.GetId())
	if job.state != jobSucceeded || !slices.Contains(job.warnings, warnNoPlan) || job.failure != 0 {
		t.Fatalf("The job did not fall back to the folders with a warning: %+v", job)
	}
	if job.costOpen {
		t.Fatal("The second turn already ended, but the cost window is still open")
	}
	f.usage("agent-1", 3, 900, 900, "5000000000")
	f.turnEnds("agent-1", f.machine)
	if later := f.job(started.GetId()); later.tokens != job.tokens {
		t.Fatal("A later question was billed to the finished analysis")
	}
	if built := f.engine.last(); built.Plan != nil || built.AgentReviewed {
		t.Fatalf("The fallback graph claims the agent's review.")
	}
	if _, sends := f.chats.counts(); sends != 1 {
		t.Fatalf("The agent was reminded %d times.", sends)
	}
	if info := f.state(f.repo).GetGraph(); info.GetAgentReviewed() || info.GetTitle() != "By folder" {
		t.Fatalf("The saved graph is not the fallback: %v", info)
	}
}

func TestAgentThatSubmitsAfterTheReminderIsAccepted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	started := f.startJob(true, false)
	f.planning(started.GetId())
	f.turnEnds("agent-1", f.machine)
	f.until("the reminder is recorded", func() bool { return f.job(started.GetId()).nudged })
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan after the reminder was refused: %v", result)
	}
	if job := f.ended(started.GetId()); job.state != jobSucceeded || len(job.warnings) != 0 || !f.engine.last().AgentReviewed {
		t.Fatalf("The job did not use the late plan: %+v", job)
	}
}

func TestAgentStepIsBoundedAndNeverFailsTheJob(t *testing.T) {
	t.Parallel()
	t.Run("time limit", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, func(l *Limits) { l.PlanningLimit = 60 * time.Millisecond })
		job := f.ended(f.startJob(true, false).GetId())
		if job.state != jobSucceeded || !slices.Contains(job.warnings, warnLate) {
			t.Fatalf("A silent agent did not end in a graph by folder: %+v", job)
		}
	})
	t.Run("agent cannot start", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.chats.startErr = store.NewDomainError("The account has no session.")
		job := f.ended(f.startJob(true, false).GetId())
		if job.state != jobSucceeded || !slices.Contains(job.warnings, warnNoStart) || f.state(f.repo).GetChatId() != "" {
			t.Fatalf("A refused start of the agent did not end in a graph by folder: %+v", job)
		}
		f.keepsCause(job, "The account has no session.")
	})
	t.Run("older runner refuses the agent", func(t *testing.T) {
		t.Parallel()
		// The start is accepted, and the runner then refuses the Architecture tool set, so the
		// agent fails without a turn. The job must not wait for the planning limit.
		f := newFixture(t, func(l *Limits) { l.PlanningLimit = 10 * time.Minute })
		f.chats.refuseAgent, f.chats.endCause = true, "The machine has no adapter for the agent."
		began := time.Now()
		job := f.ended(f.startJob(true, false).GetId())
		if job.state != jobSucceeded || !slices.Contains(job.warnings, warnNoStart) || time.Since(began) > time.Minute {
			t.Fatalf("A refused agent did not end promptly in a graph by folder after %s: %+v", time.Since(began), job)
		}
		f.keepsCause(job, "The machine has no adapter for the agent.")
	})
	t.Run("agent refused with a public error", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.chats.startErr = connect.NewError(connect.CodeFailedPrecondition, store.NewDomainError("The harness is not installed."))
		job := f.ended(f.startJob(true, false).GetId())
		if job.state != jobSucceeded || !slices.Contains(job.warnings, warnNoStart) {
			t.Fatalf("A refused start of the agent did not end in a graph by folder: %+v", job)
		}
		f.keepsCause(job, "The harness is not installed.")
	})
	t.Run("error of the server", func(t *testing.T) {
		t.Parallel()
		// The text of such an error can hold data, so only the log has it.
		f := newFixture(t)
		f.chats.startErr = errors.New("relation holds secret-value")
		job := f.ended(f.startJob(true, false).GetId())
		if job.state != jobSucceeded || job.incompleteSentence != incompleteNoStart || strings.Contains(strings.Join(job.warnings, " "), "secret-value") {
			t.Fatalf("The job shows the error of the server: %+v", job)
		}
		if text := f.log.String(); !strings.Contains(text, "secret-value") {
			t.Fatalf("The log misses the error: %s", text)
		}
	})
	t.Run("server without agents", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.svc.SetConversations(nil)
		job := f.ended(f.startJob(true, false).GetId())
		if job.state != jobSucceeded || !slices.Contains(job.warnings, warnNoAgents) {
			t.Fatalf("A server without agents did not draw the graph from the scan alone: %+v", job)
		}
	})
}

// keepsCause checks that a job, its graph and the log name why the agent did not start.
func (f *fixture) keepsCause(job jobRow, cause string) {
	f.t.Helper()
	want := incompleteNoStart + " " + cause
	if graph := f.state(f.repo).GetGraph(); job.incompleteSentence != want || graph.GetIncompleteSentence() != want {
		f.t.Fatalf("The job says %q and its graph says %q, want %q.", job.incompleteSentence, graph.GetIncompleteSentence(), want)
	}
	if text := f.log.String(); !strings.Contains(text, "The Architecture agent could not start.") || !strings.Contains(text, cause) || !strings.Contains(text, job.id) {
		f.t.Fatalf("The log misses the cause: %s", text)
	}
}

func TestStartValidatesAndRefusesWithSentences(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	start := func(change func(*lgtmv1.StartArchitectureAnalysisRequest)) error {
		request := f.startRequest(true, false)
		change(request)
		_, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(request))
		return err
	}
	cases := map[string]struct {
		change func(*lgtmv1.StartArchitectureAnalysisRequest)
		want   connect.Code
	}{
		"no repository":      {func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.RepositoryId = "" }, connect.CodeInvalidArgument},
		"unknown repository": {func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.RepositoryId = newID(t) }, connect.CodeNotFound},
		"no checkout":        {func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.Checkout = nil }, connect.CodeInvalidArgument},
		"a worktree": {func(r *lgtmv1.StartArchitectureAnalysisRequest) {
			r.Checkout = &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: "agent"}}
		}, connect.CodeInvalidArgument},
		"folder of another repository": {func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.Checkout = f.checkout(f.otherFolder) }, connect.CodeNotFound},
		"agent without an account":     {func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.SignInId = "" }, connect.CodeInvalidArgument},
		"agent without a harness":      {func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.Harness = "" }, connect.CodeInvalidArgument},
		"a harness that is no text":    {func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.Harness = "a\x00b" }, connect.CodeInvalidArgument},
	}
	for name, test := range cases {
		if err := start(test.change); code(err) != test.want || err.Error() == "" {
			t.Fatalf("%s: got %v, want the code %v.", name, err, test.want)
		}
	}
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	if err := start(func(*lgtmv1.StartArchitectureAnalysisRequest) {}); code(err) != connect.CodeUnavailable || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("A start on an offline runner was not refused: %v", err)
	}
	if f.rows("architecture_jobs", f.repo) != 0 || f.hub.count("") != 0 {
		t.Fatalf("A refused start left a job or reached the runner.")
	}
}

func TestSecondStartReturnsTheRunningJob(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.hub.set(func(h *fakeHub) { h.hold = true })
	request := connect.NewRequest(f.startRequest(false, false))
	request.Header().Set(store.RequestKeyHeader, "key-1")
	first, err := f.svc.StartArchitectureAnalysis(t.Context(), request)
	if err != nil || first.Msg.GetAlreadyRunning() {
		t.Fatalf("The first start failed: %v", err)
	}
	// The same request key answers the same job and starts nothing.
	again, err := f.svc.StartArchitectureAnalysis(t.Context(), request)
	if err != nil || again.Msg.GetJob().GetId() != first.Msg.GetJob().GetId() || again.Msg.GetAlreadyRunning() {
		t.Fatalf("A repeated request key did not answer the first job: %v %v", again, err)
	}
	// Another start, such as from a second tab, returns the running job.
	second, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(f.startRequest(true, true)))
	if err != nil || !second.Msg.GetAlreadyRunning() || second.Msg.GetJob().GetId() != first.Msg.GetJob().GetId() ||
		second.Msg.GetJob().GetUseAgent() || second.Msg.GetJob().GetState() != jobRunning {
		t.Fatalf("The second start did not return the running job: %v %v", second, err)
	}
	if f.rows("architecture_jobs", f.repo) != 1 {
		t.Fatalf("The repository holds %d jobs.", f.rows("architecture_jobs", f.repo))
	}
	f.until("the scan starts", func() bool { return f.job(first.Msg.GetJob().GetId()).scanStarted })
	if f.hub.count("start") != 1 {
		t.Fatalf("The runner was asked to scan %d times.", f.hub.count("start"))
	}
	// The database itself allows one running job for each repository.
	running := f.job(first.Msg.GetJob().GetId())
	running.id = newID(t)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error { return insertJob(ctx, tx, running) }); err == nil {
		t.Fatalf("The database accepted a second running job of one repository.")
	}
	// Another repository is not held up.
	other, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(&lgtmv1.StartArchitectureAnalysisRequest{
		RepositoryId: f.other, Checkout: f.checkout(f.otherFolder),
	}))
	if err != nil || other.Msg.GetAlreadyRunning() {
		t.Fatalf("A job of another repository did not start: %v", err)
	}
	f.cancel(first.Msg.GetJob().GetId())
	f.cancel(other.Msg.GetJob().GetId())
	// A key that ended keeps answering its job, also after the job ended.
	replay, err := f.svc.StartArchitectureAnalysis(t.Context(), request)
	if err != nil || replay.Msg.GetJob().GetId() != first.Msg.GetJob().GetId() || replay.Msg.GetJob().GetState() != jobCancelled {
		t.Fatalf("The request key did not answer its ended job: %v %v", replay, err)
	}
}

func TestCancelWorksInEveryStep(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, f *fixture, id string) {
		t.Helper()
		f.idle()
		job := f.job(id)
		if job.state != jobCancelled || job.finishedAt == nil || job.hasScan || job.graphID != "" || job.activity != activityCancelled {
			t.Fatalf("The job is not cancelled: %+v", job)
		}
		if f.rows("architecture_graphs", f.repo) != 0 || f.state(f.repo).GetGraph() != nil {
			t.Fatalf("A cancelled job saved a graph.")
		}
		f.until("the runner is told to stop", func() bool { return f.hub.count("cancel") >= 1 })
		// A cancelled job stays cancelled, and a second cancel returns it as it is.
		if again := f.cancel(id); again.GetState() != jobCancelled {
			t.Fatalf("A second cancel changed the job: %v", again)
		}
		// The repository is free for the next analysis.
		f.hub.set(func(h *fakeHub) { h.hold, h.readGate = false, nil })
		f.engine.mu.Lock()
		f.engine.gate = nil
		f.engine.mu.Unlock()
		if next := f.succeed(false); next.id == id {
			t.Fatalf("The next analysis reused the cancelled job.")
		}
	}
	t.Run("scanning", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.hub.set(func(h *fakeHub) { h.hold = true })
		started := f.startJob(false, false)
		f.until("the scan starts", func() bool { return f.job(started.GetId()).scanStarted })
		if cancelled := f.cancel(started.GetId()); cancelled.GetState() != jobCancelled || cancelled.GetStage() != 0 {
			t.Fatalf("The cancel did not answer a cancelled job: %v", cancelled)
		}
		check(t, f, started.GetId())
	})
	t.Run("transferring", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		gate := make(chan struct{})
		f.hub.set(func(h *fakeHub) { h.readGate = gate })
		started := f.startJob(false, false)
		f.until("the transfer starts", func() bool { return f.hub.count("read") == 1 })
		f.cancel(started.GetId())
		close(gate)
		check(t, f, started.GetId())
	})
	t.Run("planning", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		started := f.startJob(true, false)
		f.planning(started.GetId())
		f.cancel(started.GetId())
		// The cancel stops the agent, so that it spends no more tokens.
		if stopped := f.chats.interrupted(); len(stopped) != 1 || stopped[0] != "chat-1" {
			t.Fatalf("The cancel interrupted %v, want the conversation of the job.", stopped)
		}
		// A turn that was already answering may still submit. Its late plan must not draw a graph.
		if result := f.submit("agent-1", goodPlan()); result.GetAccepted() || result.GetText() != toolCancelled {
			t.Fatalf("A plan after the cancel was not refused: %v", result)
		}
		// Without a graph, the tools say so.
		if text := f.lookup("agent-1").GetArchitecture().GetText(); text != toolNoGraph {
			t.Fatalf("A lookup without a graph answered %q.", text)
		}
		f.turnEnds("agent-1", f.machine)
		var discard bool
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			repo, err := readRepo(ctx, tx, f.repo)
			discard = repo.discardPlans
			return err
		}); err != nil || discard {
			t.Fatalf("The end of the turn did not let the agent plan again: %v", err)
		}
		check(t, f, started.GetId())
	})
	t.Run("building", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		gate := make(chan struct{})
		f.engine.gate = gate
		started := f.startJob(false, false)
		f.until("the build starts", func() bool { return f.engine.count() == 1 })
		f.cancel(started.GetId())
		close(gate)
		check(t, f, started.GetId())
	})
	t.Run("unknown and invalid jobs", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		_, err := f.svc.CancelArchitectureAnalysis(t.Context(), connect.NewRequest(&lgtmv1.CancelArchitectureAnalysisRequest{JobId: newID(t)}))
		if code(err) != connect.CodeNotFound {
			t.Fatalf("An unknown job was not refused as not found: %v", err)
		}
		_, err = f.svc.CancelArchitectureAnalysis(t.Context(), connect.NewRequest(&lgtmv1.CancelArchitectureAnalysisRequest{JobId: "x"}))
		if code(err) != connect.CodeInvalidArgument {
			t.Fatalf("An invalid job identifier was not refused: %v", err)
		}
	})
}

func TestRunnerFailuresEndTheJobWithASentenceAndKeepTheGraph(t *testing.T) {
	t.Parallel()
	// Each case starts with a saved graph, which must stay readable.
	run := func(t *testing.T, tweak func(*Limits), arrange func(f *fixture), kind lgtmv1.ArchitectureFailureKind, sentence string) *fixture {
		t.Helper()
		f := newFixture(t, tweak)
		saved := f.succeed(false)
		readsBefore := f.hub.count("read")
		arrange(f)
		job := f.ended(f.startJob(false, true).GetId())
		if job.state != jobFailed || job.failure != kind || !strings.Contains(job.failureSentence, sentence) || job.hasScan || job.graphID != "" {
			t.Fatalf("The job did not fail as %v with %q: %+v", kind, sentence, job)
		}
		state := f.state(f.repo)
		if state.GetGraph().GetId() != saved.graphID || state.GetJob().GetFailureSentence() != job.failureSentence {
			t.Fatalf("The saved graph did not stay with the failed job beside it: %v", state)
		}
		if board, err := f.board(saved.graphID); err != nil || len(board.GetCards()) != 4 {
			t.Fatalf("The saved graph is not readable after the failure: %v", err)
		}
		_ = readsBefore
		return f
	}
	none := func(*Limits) {}
	t.Run("runner goes offline", func(t *testing.T) {
		t.Parallel()
		f := run(t, none, func(f *fixture) {
			f.hub.set(func(h *fakeHub) {
				h.hold = true
				h.afterStart = func() { h.offline[f.machine] = true }
			})
		}, failOffline, sentenceOffline)
		if fresh := f.state(f.repo).GetFreshness(); fresh.GetRunnerOnline() || fresh.GetChecked() {
			t.Fatalf("The state does not say that the runner is offline: %v", fresh)
		}
	})
	t.Run("runner restarts and answers unknown", func(t *testing.T) {
		t.Parallel()
		run(t, none, func(f *fixture) {
			f.hub.set(func(h *fakeHub) {
				h.hold = true
				h.afterStart = func() { h.forget = true }
			})
		}, failOffline, sentenceRestarted)
	})
	t.Run("scan fails on the runner", func(t *testing.T) {
		t.Parallel()
		run(t, none, func(f *fixture) {
			f.hub.set(func(h *fakeHub) { h.scanError = "The checkout has no commit." })
		}, failScan, "The checkout has no commit.")
	})
	t.Run("runner is too old", func(t *testing.T) {
		t.Parallel()
		run(t, none, func(f *fixture) {
			f.hub.set(func(h *fakeHub) { h.refuse = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED} })
		}, failScan, sentenceOldRunner)
	})
	t.Run("transfer arrives damaged", func(t *testing.T) {
		t.Parallel()
		f := run(t, none, func(f *fixture) {
			f.hub.set(func(h *fakeHub) { h.corrupt = true })
		}, failOther, sentenceDamaged)
		// The first job read once. The damaged transfer is read twice before the job gives up.
		if reads := f.hub.count("read"); reads != 3 {
			t.Fatalf("The runner received %d reads.", reads)
		}
		f.until("the runner is told to drop the scan", func() bool { return f.hub.count("cancel") == 1 })
	})
	t.Run("result is larger than the server accepts", func(t *testing.T) {
		t.Parallel()
		f := run(t, none, func(f *fixture) {
			f.hub.set(func(h *fakeHub) { h.claimBytes = 65 << 20 })
		}, failTooLarge, sentenceTooLarge)
		if reads := f.hub.count("read"); reads != 1 {
			t.Fatalf("The server read a result that is too large: %d reads.", reads)
		}
	})
	t.Run("scan is larger than the server accepts after decompression", func(t *testing.T) {
		t.Parallel()
		var f *fixture
		f = run(t, func(l *Limits) { l.MaxScanBytes = 400 }, func(f *fixture) {
			files := map[string]string{}
			for i := 0; i < 200; i++ {
				files[strings.Repeat("a", 40)+string(rune('a'+i%26))+strings.Repeat("b", i)] = "1"
			}
			f.hub.set(func(h *fakeHub) { h.next = makeScan("rev2", files) })
		}, failTooLarge, sentenceTooLarge)
		_ = f
	})
	t.Run("scan of an unknown version", func(t *testing.T) {
		t.Parallel()
		run(t, none, func(f *fixture) {
			scan := makeScan("rev2", map[string]string{"a.go": "1"})
			scan.Version = 9
			f.hub.set(func(h *fakeHub) { h.next = scan })
		}, failOther, sentenceVersion)
	})
	t.Run("graph cannot be built", func(t *testing.T) {
		t.Parallel()
		run(t, none, func(f *fixture) {
			f.engine.mu.Lock()
			f.engine.fail = true
			f.engine.mu.Unlock()
			// The cached graph still answers, so the saved graph stays readable.
		}, failOther, sentenceNoBuild)
	})
}

func TestRunningJobSurvivesARestartOfTheServer(t *testing.T) {
	t.Parallel()
	lease := func(l *Limits) { l.Lease = 250 * time.Millisecond }
	t.Run("the next server picks the job up by its identifier", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, lease)
		f.hub.set(func(h *fakeHub) { h.hold = true })
		started := f.startJob(false, false)
		f.until("the scan starts", func() bool { return f.job(started.GetId()).scanStarted })
		first := f.svc.instance
		f.stop()
		if job := f.job(started.GetId()); !job.running() || job.owner != first {
			t.Fatalf("A stopping server ended its job: %+v", job)
		}
		f.hub.set(func(h *fakeHub) { h.hold = false })
		f.restart()
		job := f.ended(started.GetId())
		if job.state != jobSucceeded || job.owner != f.svc.instance || job.owner == first {
			t.Fatalf("The next server did not finish the job: %+v", job)
		}
		if f.hub.count("start") != 1 {
			t.Fatalf("The runner was asked to scan %d times.", f.hub.count("start"))
		}
	})
	t.Run("a runner that lost the scan meanwhile interrupts the job", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, lease)
		f.hub.set(func(h *fakeHub) { h.hold = true })
		started := f.startJob(false, false)
		f.until("the scan starts", func() bool { return f.job(started.GetId()).scanStarted })
		f.stop()
		f.hub.set(func(h *fakeHub) { h.forget = true })
		f.restart()
		job := f.ended(started.GetId())
		if job.state != jobFailed || job.failure != failInterrupted || job.failureSentence != sentenceInterrupted {
			t.Fatalf("The job was not interrupted with a sentence: %+v", job)
		}
	})
	t.Run("the agent's step goes on after a restart", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, lease)
		started := f.startJob(true, false)
		f.planning(started.GetId())
		f.stop()
		f.restart()
		f.until("the next server owns the job", func() bool { return f.job(started.GetId()).owner == f.svc.instance })
		// The provisional graph is built again from the stored scan.
		if text := f.lookup("agent-1").GetArchitecture().GetText(); !strings.Contains(text, `the plan "By folder" at rev1`) {
			t.Fatalf("The lookup after the restart answered %q.", text)
		}
		if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
			t.Fatalf("The plan after the restart was refused: %v", result)
		}
		if job := f.ended(started.GetId()); job.state != jobSucceeded || !f.engine.last().AgentReviewed {
			t.Fatalf("The job did not end with the agent's plan: %+v", job)
		}
		if starts, _ := f.chats.counts(); starts != 1 {
			t.Fatalf("The conversation was started %d times.", starts)
		}
	})
	t.Run("of several servers exactly one drives the job", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, lease)
		f.hub.set(func(h *fakeHub) { h.hold = true })
		started := f.startJob(false, false)
		f.until("the scan starts", func() bool { return f.job(started.GetId()).scanStarted })
		f.stop()
		second, stopSecond := f.startStoppable(f.limits)
		defer stopSecond()
		f.restart()
		f.until("one server owns the job", func() bool {
			owner := f.job(started.GetId()).owner
			return owner == second.instance || owner == f.svc.instance
		})
		time.Sleep(2 * f.limits.Tick)
		drivers := 0
		for _, svc := range []*Service{second, f.svc} {
			svc.mu.Lock()
			drivers += len(svc.drivers)
			svc.mu.Unlock()
		}
		if drivers != 1 {
			t.Fatalf("%d servers drive the job.", drivers)
		}
		f.hub.set(func(h *fakeHub) { h.hold = false })
		if job := f.ended(started.GetId()); job.state != jobSucceeded || f.rows("architecture_graphs", f.repo) != 1 {
			t.Fatalf("The job did not end with one graph: %+v", job)
		}
	})
}
