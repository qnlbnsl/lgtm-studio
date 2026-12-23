package architecture

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestRefreshHonorsChangedChoice(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*lgtmv1.StartArchitectureAnalysisRequest){
		"harness": func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.Harness = "codex" },
		"account": func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.SignInId = "sign-in-2" },
		"model":   func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.ModelId = "model-2" },
		"effort":  func(r *lgtmv1.StartArchitectureAnalysisRequest) { r.EffortId = "high" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := withAgent(t)
			req := f.startRequest(true, true)
			change(req)
			response, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(req))
			if err != nil {
				t.Fatal(err)
			}
			f.planning(response.Msg.GetJob().GetId())
			starts, sends := f.chats.counts()
			want := AgentChoice{RunnerID: f.machine, Harness: req.Harness, SignInID: req.SignInId, ModelID: req.ModelId, EffortID: req.EffortId}
			if got := f.chats.lastStart().choice; got != want || starts != 2 || sends != 0 {
				t.Fatalf("requested %+v, active %+v after %d starts and %d sends", want, got, starts, sends)
			}
		})
	}
}

func TestUnsupportedArchitectureHarnessRefusedBeforeStart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.succeed(false)
	for _, h := range []string{"cursor", "antigravity"} {
		req := f.startRequest(true, true)
		req.Harness = h
		if _, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(req)); code(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s analysis: %v", h, err)
		}
		if _, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{RepositoryId: f.repo, GraphId: first.graphID, Text: "Explain.", Harness: h, SignInId: "account"})); code(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s question: %v", h, err)
		}
	}
	if starts, _ := f.chats.counts(); starts != 0 || f.rows("architecture_jobs", f.repo) != 1 {
		t.Fatal("Unsupported account started work")
	}
}

func TestTimedOutPlanCannotRedrawFinishedGraph(t *testing.T) {
	t.Parallel()
	f := newFixture(t, func(l *Limits) { l.PlanningLimit = 70 * time.Millisecond })
	original := f.ended(f.startJob(true, false).GetId())
	if original.state != jobSucceeded || !slices.Contains(original.warnings, warnLate) || len(f.chats.interrupted()) != 1 {
		t.Fatal("no timeout")
	}
	f.turnEnds("agent-1", f.machine)
	if f.submit("agent-1", goodPlan()).GetAccepted() {
		t.Fatal("Late plan accepted")
	}
	if f.state(f.repo).GetGraph().GetId() != original.graphID {
		t.Errorf("late plan replaced finished graph, interruptions=%d", len(f.chats.interrupted()))
	}
}

func TestQuestionAfterCancellationOffersNewAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.succeed(false)
	job := f.startJob(true, true)
	f.planning(job.GetId())
	f.cancel(job.GetId())
	state := f.state(f.repo)
	if state.GetChatId() != "" || state.GetAgentId() != "" || len(f.chats.interrupted()) != 1 {
		t.Fatal("The stopped agent is still offered for questions")
	}
	reply, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{
		RepositoryId: f.repo, Text: "What is this?", GraphId: state.GetGraph().GetId(), Harness: "codex", SignInId: "new-account",
	}))
	if err != nil || reply.Msg.GetChatId() != "chat-2" {
		t.Fatalf("A question after cancellation did not start a fresh conversation: %v %v", reply, err)
	}
}

func TestQuestionStaysOnSelectedGraph(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.succeed(false)
	f.hub.set(func(h *fakeHub) {
		h.next = makeScan("changed", map[string]string{"web/app.ts": "2", "server/main.go": "2"})
	})
	second := f.succeed(true)
	if first.graphID == second.graphID {
		t.Fatal("expected 2 distinct graphs")
	}
	reply, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{RepositoryId: f.repo, Text: "What was this?", GraphId: first.graphID, Harness: "codex", SignInId: "sign-in-2"}))
	if err != nil {
		t.Fatal(err)
	}
	agent := reply.Msg.GetAgentId()
	if text := f.lookup(agent).GetArchitecture().GetText(); !strings.Contains(text, "rev1") {
		t.Fatalf("Wrong graph: %s", text)
	}
	if text := f.tool(agent, f.machine, readSource("web/app.ts", 1, 1)).GetArchitecture().GetText(); text != toolHistorical {
		t.Fatalf("Live checkout reached: %s", text)
	}
	if result := f.submit(agent, goodPlan()); result.GetAccepted() || result.GetText() != toolHistorical {
		t.Fatal("Historical question could redraw the current graph")
	}
	f.tool(reply.Msg.GetAgentId(), f.machine, answer("An answer.", false, "web/app.ts", "server/main.go", "legacy/old.go"))
	state := f.state(f.repo)
	if got := state.GetAnswers()[0].GetGraphId(); got != first.graphID {
		t.Errorf("asked about graph 1, answer saved against graph 2: %t", got == second.graphID)
	}

	current, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{RepositoryId: f.repo, GraphId: second.graphID, Text: "And now?"}))
	if err != nil {
		t.Fatal(err)
	}
	if current.Msg.GetAgentId() == agent || !strings.Contains(f.lookup(current.Msg.GetAgentId()).GetArchitecture().GetText(), "changed") {
		t.Fatal("Changing snapshots did not isolate the two conversations")
	}
}

func TestAgentRefreshCannotRedirectAnActiveQuestion(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.succeed(false)
	reply, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{
		RepositoryId: f.repo, GraphId: first.graphID, Text: "Explain this version.", Harness: "claude", SignInId: "sign-in-1", ModelId: "model-1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	f.chats.mu.Lock()
	f.chats.busy = true
	f.chats.mu.Unlock()
	_, err = f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(f.startRequest(true, true)))
	if code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Refresh during a question returned %v", err)
	}
	if f.rows("architecture_jobs", f.repo) != 1 {
		t.Fatal("A second analysis was started")
	}
	if text := f.lookup(reply.Msg.GetAgentId()).GetArchitecture().GetText(); !strings.Contains(text, "rev1") {
		t.Fatalf("The question changed scans: %q", text)
	}
	f.chats.mu.Lock()
	f.chats.busy = false
	f.chats.mu.Unlock()
	refresh := f.startJob(true, true)
	f.planning(refresh.GetId())
	if starts, sends := f.chats.counts(); starts != 1 || sends != 1 {
		t.Fatal("The idle conversation was not reused")
	}
}
