package architecture

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"

	"context"
)

// withAgent runs an analysis with the agent's plan, so that the repository has a graph and a
// conversation whose agent is agent-1.
func withAgent(t *testing.T, tweaks ...func(*Limits)) (*fixture, jobRow) {
	t.Helper()
	f := newFixture(t, tweaks...)
	started := f.startJob(true, false)
	f.planning(started.GetId())
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result)
	}
	return f, f.ended(started.GetId())
}

func readSource(path string, start, count uint32) *linkv1.ArchitectureToolRequest {
	return &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_ReadSource{
		ReadSource: &linkv1.ArchitectureSourceRead{Path: path, StartLine: start, LineCount: count},
	}}
}

func answer(text string, walkthrough bool, items ...string) *linkv1.ArchitectureToolRequest {
	draft := &linkv1.ArchitectureAnswerDraft{Text: text, Walkthrough: walkthrough, Title: "The answer",
		FollowUps: []string{"What calls it?", "Where is it stored?"}}
	for _, item := range items {
		draft.Items = append(draft.Items, &lgtmv1.ArchitectureAnswerItem{ItemId: item, Note: "Note on " + item})
	}
	return &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Answer{Answer: draft}}
}

func TestToolsRefuseEveryCallerButTheDedicatedAgentOnItsClient(t *testing.T) {
	t.Parallel()
	f, job := withAgent(t)
	overview := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{
		Lookup: &linkv1.ArchitectureLookup{Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW},
	}}
	requests := map[string]*linkv1.ArchitectureToolRequest{
		"lookup": overview, "read_source": readSource("web/app.ts", 1, 10),
		"submit_plan": {Action: &linkv1.ArchitectureToolRequest_SubmitPlan{SubmitPlan: goodPlan()}},
		"answer":      answer("An answer.", false, "web/app.ts", "server/main.go", "legacy/old.go"),
	}
	callers := map[string][2]string{
		"another agent":             {"agent-9", f.machine},
		"the agent on another host": {"agent-1", f.otherMachine},
		"no agent":                  {"", f.machine},
		"no machine":                {"agent-1", ""},
	}
	for tool, request := range requests {
		for who, caller := range callers {
			var response *linkv1.CallToolResponse
			f.write(func(ctx context.Context, tx *store.Tx) error {
				var err error
				response, err = f.svc.CallTool(ctx, tx, caller[1], &linkv1.CallToolRequest{
					AgentId: caller[0], Tool: &linkv1.CallToolRequest_Architecture{Architecture: request},
				})
				return err
			})
			if response.GetArchitecture() != nil || response.GetRefusal().GetSentence() != toolNotYours ||
				response.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST {
				t.Fatalf("%s by %s was not refused: %v", tool, who, response)
			}
		}
	}
	if f.rows("architecture_answers", f.repo) != 0 || f.rows("architecture_graphs", f.repo) != 1 || f.state(f.repo).GetGraph().GetId() != job.graphID {
		t.Fatalf("A refused tool call changed the repository.")
	}
	// A call without an Architecture tool is refused as well.
	var response *linkv1.CallToolResponse
	f.write(func(ctx context.Context, tx *store.Tx) error {
		var err error
		response, err = f.svc.CallTool(ctx, tx, f.machine, &linkv1.CallToolRequest{AgentId: "agent-1"})
		return err
	})
	if response.GetRefusal().GetSentence() != toolNoTool {
		t.Fatalf("A call without a tool was not refused: %v", response)
	}
	if response := f.tool("agent-1", f.machine, &linkv1.ArchitectureToolRequest{}); response.GetRefusal().GetSentence() != toolNoTool {
		t.Fatalf("An empty tool request was not refused: %v", response)
	}
	// The agent of the repository on its client is answered.
	if text := f.lookup("agent-1").GetArchitecture().GetText(); !strings.Contains(text, "ARCHITECTURE_LOOKUP_KIND_OVERVIEW of 4 files") {
		t.Fatalf("The dedicated agent was not answered: %q", text)
	}
	bad := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: &linkv1.ArchitectureLookup{Query: "x"}}}
	if text := f.tool("agent-1", f.machine, bad).GetArchitecture().GetText(); text != toolBadLookup {
		t.Fatalf("A lookup without a kind answered %q.", text)
	}
}

func TestReadSourceGrantsOnlyTrackedFilesOfTheCheckoutOnTheCaller(t *testing.T) {
	t.Parallel()
	f, _ := withAgent(t)
	read := func(path string, start, count uint32) *linkv1.ArchitectureToolResult {
		t.Helper()
		result := f.tool("agent-1", f.machine, readSource(path, start, count)).GetArchitecture()
		if result == nil {
			t.Fatalf("The read of %q was refused outright.", path)
		}
		return result
	}
	grant := read("web/app.ts", 0, 0).GetSource()
	if grant.GetCheckoutPath() != "/work/shop" || grant.GetPath() != "web/app.ts" || grant.GetStartLine() != 1 || grant.GetLineCount() != 200 {
		t.Fatalf("The grant does not name the resolved checkout and the default lines: %v", grant)
	}
	if grant := read("./server/main.go", 40, 5000).GetSource(); grant.GetPath() != "server/main.go" || grant.GetStartLine() != 40 || grant.GetLineCount() != 400 {
		t.Fatalf("The grant does not bound the lines: %v", grant)
	}
	refusals := map[string]string{
		".env":                toolNotAllowed, // The scan lists it, and the graph marks it private.
		"web/untracked.ts":    toolNotAllowed,
		"../outside":          toolBadPath,
		"/etc/passwd":         toolBadPath,
		"web/../.git/config":  toolBadPath,
		".git/config":         toolBadPath,
		"web\\app.ts":         toolBadPath,
		"":                    toolBadPath,
		"web//app.ts":         toolBadPath,
		"web/app.ts\x00.html": toolBadPath,
	}
	for path, want := range refusals {
		if result := read(path, 1, 10); result.GetSource() != nil || result.GetText() != want {
			t.Fatalf("The read of %q was not refused with its sentence: %v", path, result)
		}
	}
	// The checkout moves to another client. The agent's client can no longer read it.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE repository_folders SET machine_id = $2 WHERE id = $1`, f.folder, f.otherMachine)
		return err
	})
	if result := read("web/app.ts", 1, 10); result.GetSource() != nil || result.GetText() != toolOtherClient {
		t.Fatalf("A checkout on another client was granted: %v", result)
	}
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM repository_folders WHERE id = $1`, f.folder)
		return err
	})
	if result := read("web/app.ts", 1, 10); result.GetSource() != nil || result.GetText() != toolNoCheckout {
		t.Fatalf("A checkout that is no longer saved was granted: %v", result)
	}
}

func TestAnswersAreCheckedStoredAndBounded(t *testing.T) {
	t.Parallel()
	f, job := withAgent(t)
	result := f.tool("agent-1", f.machine, answer("The website calls the server.", true, "web/app.ts", "nope.go", "server", "legacy")).GetArchitecture()
	if !result.GetAccepted() || !strings.Contains(result.GetText(), "with 3 items") || !strings.Contains(result.GetText(), "nope.go") {
		t.Fatalf("The agent was not told what matched: %v", result)
	}
	answers := f.state(f.repo).GetAnswers()
	if len(answers) != 1 {
		t.Fatalf("The state holds %d answers.", len(answers))
	}
	got := answers[0]
	if got.GetChatId() != "chat-1" || got.GetGraphId() != job.graphID || got.GetText() != "The website calls the server." || !got.GetWalkthrough() ||
		len(got.GetItems()) != 3 || got.GetItems()[0].GetItemId() != "f:web/app.ts" || got.GetItems()[0].GetNote() != "Note on web/app.ts" ||
		got.GetItems()[1].GetItemId() != "a:server" || len(got.GetUnknownItems()) != 1 || got.GetUnknownItems()[0] != "nope.go" || got.GetCreatedAt() == nil ||
		got.GetTitle() != "The answer" || !slices.Equal(got.GetFollowUps(), []string{"What calls it?", "Where is it stored?"}) {
		t.Fatalf("The answer was not stored with its valid items: %v", got)
	}
	bad := map[string]*linkv1.ArchitectureToolRequest{
		"no text":        answer(" ", false, "web/app.ts"),
		"long text":      answer(strings.Repeat("a", 6001), false),
		"too many items": answer("x", false, strings.Split(strings.Repeat("web/app.ts,", 25), ",")[:25]...),
	}
	for name, request := range bad {
		if result := f.tool("agent-1", f.machine, request).GetArchitecture(); result.GetAccepted() || result.GetText() != toolBadAnswer {
			t.Fatalf("%s: the answer was not refused: %v", name, result)
		}
	}
	// Floorplan's shape: a short title, 2 or 3 follow-up questions and 3 to 14 items that the graph holds.
	shape := map[string]func(*linkv1.ArchitectureAnswerDraft){
		"no title":        func(d *linkv1.ArchitectureAnswerDraft) { d.Title = " " },
		"long title":      func(d *linkv1.ArchitectureAnswerDraft) { d.Title = strings.Repeat("t", 81) },
		"one follow-up":   func(d *linkv1.ArchitectureAnswerDraft) { d.FollowUps = d.FollowUps[:1] },
		"four follow-ups": func(d *linkv1.ArchitectureAnswerDraft) { d.FollowUps = append(d.FollowUps, "A?", "B?") },
		"blank follow-up": func(d *linkv1.ArchitectureAnswerDraft) { d.FollowUps[1] = " " },
		"two items":       func(d *linkv1.ArchitectureAnswerDraft) { d.Items = d.Items[:2] },
		"two known items": func(d *linkv1.ArchitectureAnswerDraft) { d.Items[2].ItemId = "nope.go" },
	}
	for name, change := range shape {
		request := answer("An answer.", false, "web/app.ts", "server/main.go", "legacy/old.go")
		change(request.GetAnswer())
		if result := f.tool("agent-1", f.machine, request).GetArchitecture(); result.GetAccepted() || !strings.HasPrefix(result.GetText(), toolAnswerShape) {
			t.Fatalf("%s: the answer was not refused for its shape: %v", name, result)
		}
	}
	if result := f.tool("agent-1", f.machine, answer("Two known.", false, "web/app.ts", "server/main.go", "gone.go")).GetArchitecture(); !strings.Contains(result.GetText(), "gone.go") {
		t.Fatalf("a refusal for too few known items does not name the unknown one: %v", result)
	}
	if len(f.state(f.repo).GetAnswers()) != 1 {
		t.Fatal("a refused answer was stored")
	}
	// An answer shows at most 14 items, the first ones, since they matter most.
	many := []string{}
	for range 20 {
		many = append(many, "web/app.ts", "server/main.go", "legacy/old.go")
	}
	f.tool("agent-1", f.machine, answer("Many.", false, many[:20]...))
	if got := f.state(f.repo).GetAnswers()[0].GetItems(); len(got) != 14 || got[0].GetItemId() != "f:web/app.ts" {
		t.Fatalf("an answer was not cut to its first 14 items: %d", len(got))
	}
	// A repository keeps its newest eight answers, newest first.
	for i := 3; i <= 11; i++ {
		f.tool("agent-1", f.machine, answer(fmt.Sprintf("Answer %d.", i), false, "web/app.ts", "server/main.go", "legacy/old.go"))
	}
	answers = f.state(f.repo).GetAnswers()
	if len(answers) != 8 || answers[0].GetText() != "Answer 11." || answers[7].GetText() != "Answer 4." || f.rows("architecture_answers", f.repo) != 8 {
		t.Fatalf("The repository does not keep its newest eight answers: %d", len(answers))
	}
}

func TestPlanOutsideAJobDrawsTheNewestScanAgain(t *testing.T) {
	t.Parallel()
	f, job := withAgent(t)
	smaller := goodPlan()
	smaller.Name, smaller.Areas = "Shop, redrawn", smaller.Areas[:2]
	smaller.Areas[1].Paths = []string{"server/**", "legacy/**"}
	bad := goodPlan()
	bad.Areas[0].Paths = []string{"nowhere/**"}
	if result := f.submit("agent-1", bad); result.GetAccepted() || !strings.Contains(result.GetText(), "areas[0].paths[0]") {
		t.Fatalf("A faulty plan outside a job was not refused: %v", result)
	}
	if result := f.submit("agent-1", &lgtmv1.ArchitecturePlan{}); result.GetAccepted() || result.GetText() != toolBadPlan {
		t.Fatalf("An empty plan was not refused: %v", result)
	}
	if result := f.submit("agent-1", smaller); !result.GetAccepted() {
		t.Fatalf("The plan outside a job was refused: %v", result)
	}
	state := f.state(f.repo)
	if state.GetGraph().GetId() == job.graphID || state.GetGraph().GetTitle() != "Shop, redrawn" || !state.GetGraph().GetAgentReviewed() ||
		state.GetGraph().GetRevision() != "rev1" || len(state.GetHistory()) != 1 || state.GetHistory()[0].GetId() != job.graphID {
		t.Fatalf("The state does not show the redrawn graph: %v", state.GetGraph())
	}
	if !state.GetFreshness().GetChecked() || state.GetFreshness().GetStale() {
		t.Fatalf("The redrawn graph lost what is known about its checkout: %v", state.GetFreshness())
	}
	if f.rows("architecture_jobs", f.repo) != 1 || f.hub.count("start") != 1 {
		t.Fatalf("A plan outside a job started an analysis.")
	}
	// The scan is stored once: the new graph took it, and the earlier graph is a summary.
	if board, err := f.board(state.GetGraph().GetId()); err != nil || len(board.GetCards()) != 4 {
		t.Fatalf("The redrawn graph cannot be opened: %v", err)
	}
	if _, err := f.board(job.graphID); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The earlier graph still holds the scan: %v", err)
	}
	// While a job waits for no plan, a plan is not used.
	f.hub.set(func(h *fakeHub) { h.hold = true })
	refresh := f.startJob(false, true)
	if result := f.submit("agent-1", goodPlan()); result.GetAccepted() || result.GetText() != toolJobBusy {
		t.Fatalf("A plan during a job without an agent was not refused: %v", result)
	}
	f.cancel(refresh.GetId())
}

func TestAskSendsTheQuestionToTheDedicatedConversation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ask := func(change func(*lgtmv1.AskArchitectureRequest)) (*lgtmv1.AskArchitectureResponse, error) {
		request := &lgtmv1.AskArchitectureRequest{RepositoryId: f.repo, Text: "How does a request reach the server?", Harness: "codex", SignInId: "sign-in-2", EffortId: "high"}
		change(request)
		response, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(request))
		if err != nil {
			return nil, err
		}
		return response.Msg, nil
	}
	none := func(*lgtmv1.AskArchitectureRequest) {}
	if _, err := ask(none); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "no Architecture graph") {
		t.Fatalf("A question without a graph was not refused: %v", err)
	}
	job := f.succeed(false)
	refusals := map[string]struct {
		change func(*lgtmv1.AskArchitectureRequest)
		want   connect.Code
	}{
		"empty question":     {func(r *lgtmv1.AskArchitectureRequest) { r.Text = "  " }, connect.CodeInvalidArgument},
		"long question":      {func(r *lgtmv1.AskArchitectureRequest) { r.Text = strings.Repeat("a", 8001) }, connect.CodeInvalidArgument},
		"too many items":     {func(r *lgtmv1.AskArchitectureRequest) { r.ItemIds = make([]string, 13) }, connect.CodeInvalidArgument},
		"no account":         {func(r *lgtmv1.AskArchitectureRequest) { r.SignInId = "" }, connect.CodeInvalidArgument},
		"no harness":         {func(r *lgtmv1.AskArchitectureRequest) { r.Harness = "" }, connect.CodeInvalidArgument},
		"unknown repository": {func(r *lgtmv1.AskArchitectureRequest) { r.RepositoryId = newID(t) }, connect.CodeNotFound},
		"unknown graph":      {func(r *lgtmv1.AskArchitectureRequest) { r.GraphId = newID(t) }, connect.CodeNotFound},
	}
	for name, test := range refusals {
		if _, err := ask(test.change); code(err) != test.want {
			t.Fatalf("%s: got %v, want the code %v.", name, err, test.want)
		}
	}
	if starts, sends := f.chats.counts(); starts != 0 || sends != 0 {
		t.Fatalf("A refused question reached the conversations.")
	}
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	if _, err := ask(none); code(err) != connect.CodeUnavailable {
		t.Fatalf("A question for an offline client was not refused: %v", err)
	}
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = false })

	// The first question starts the conversation with the person's choice.
	first, err := ask(func(r *lgtmv1.AskArchitectureRequest) {
		r.ItemIds, r.GraphId = []string{"web/app.ts", "gone.go"}, job.graphID
	})
	if err != nil || first.GetChatId() != "chat-1" || first.GetAgentId() != "agent-1" {
		t.Fatalf("The first question did not start the conversation: %v %v", first, err)
	}
	start := f.chats.lastStart()
	if start.choice != (AgentChoice{ClientID: f.machine, Harness: "codex", SignInID: "sign-in-2", EffortID: "high"}) {
		t.Fatalf("The conversation did not start with the person's choice: %+v", start.choice)
	}
	for _, part := range []string{"How does a request reach the server?", "f:web/app.ts — Label of f:web/app.ts (web/app.ts)",
		"gone.go (not on the selected graph)", "architecture_answer", "answer the person's questions"} {
		if !strings.Contains(start.text, part) {
			t.Fatalf("The opening of a question does not hold %q.", part)
		}
	}
	if state := f.state(f.repo); state.GetChatId() != "chat-1" || state.GetAgentId() != "agent-1" {
		t.Fatalf("The state does not show the conversation: %v", state)
	}
	// The next question goes to the same conversation and needs no account.
	second, err := ask(func(r *lgtmv1.AskArchitectureRequest) { r.Text, r.Harness, r.SignInId = "And the worker?", "", "" })
	if err != nil || second.GetChatId() != "chat-1" || second.GetAgentId() != "agent-1" {
		t.Fatalf("The second question did not reach the conversation: %v %v", second, err)
	}
	if starts, sends := f.chats.counts(); starts != 1 || sends != 1 || f.chats.lastSend().chatID != "chat-1" ||
		!strings.Contains(f.chats.lastSend().text, "And the worker?") {
		t.Fatalf("The second question was not sent: %d starts, %d sends.", starts, sends)
	}
	// A conversation that is gone starts anew, which needs an account again.
	f.chats.sendErr = ErrNoConversation
	if _, err := ask(func(r *lgtmv1.AskArchitectureRequest) { r.Harness, r.SignInId = "", "" }); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("A lost conversation without an account was not refused: %v", err)
	}
	third, err := ask(none)
	if err != nil || third.GetChatId() != "chat-2" || f.state(f.repo).GetAgentId() != "agent-2" {
		t.Fatalf("A lost conversation was not started anew: %v %v", third, err)
	}
	// A question starts no analysis.
	if f.rows("architecture_jobs", f.repo) != 1 || f.hub.count("start") != 1 {
		t.Fatalf("A question started an analysis.")
	}
	// A refusal of the conversations reaches the person, and nothing changes.
	f.chats.sendErr = connect.NewError(connect.CodeResourceExhausted, store.NewDomainError("The account reached its limit."))
	if _, err := ask(none); code(err) != connect.CodeResourceExhausted || !strings.Contains(err.Error(), "reached its limit") {
		t.Fatalf("The refusal of the conversations was not passed on: %v", err)
	}
	// A server without agents says so.
	f.svc.SetConversations(nil)
	if _, err := ask(none); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "runs no agents") {
		t.Fatalf("A server without agents did not refuse the question with a sentence: %v", err)
	}
}

func TestJobShowsTheCostOfItsAgent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	started := f.startJob(true, false)
	f.planning(started.GetId())
	// A turn of another agent is not the job's cost.
	f.usage("agent-9", 1, 999, 999, "1000000")
	f.turnEnds("agent-9", f.machine)
	f.usage("agent-1", 1, 1000, 1000, "5000000000")
	f.submit("agent-1", goodPlan())
	job := f.ended(started.GetId())
	if job.tokens != 1000 || job.costMicros != 5000 || !job.priced || !job.costOpen {
		t.Fatalf("The ended job does not show the cost so far: %+v", job)
	}
	// The turn that was open when the job ended is counted when it ends. A token without a
	// known price makes the job's price incomplete.
	f.usage("agent-1", 2, 500, 0, "")
	f.turnEnds("agent-1", f.machine)
	job = f.job(started.GetId())
	if job.tokens != 1500 || job.costMicros != 5000 || job.priced || job.costOpen {
		t.Fatalf("The job does not show the cost of its last turn: %+v", job)
	}
	if view := f.state(f.repo).GetJob(); view.GetTokens() != 1500 || view.GetEstimatedUsdMicros() != 5000 || view.GetPriced() {
		t.Fatalf("The state does not show the cost: %v", view)
	}
	// A later question is not the job's cost.
	f.usage("agent-1", 3, 700, 700, "1000000")
	f.turnEnds("agent-1", f.machine)
	if job = f.job(started.GetId()); job.tokens != 1500 {
		t.Fatalf("A later turn was added to the job: %+v", job)
	}
	// A job without an agent has no cost.
	if plain := f.succeed(true); plain.tokens != 0 || plain.costOpen || plain.priced {
		t.Fatalf("A job without an agent shows a cost: %+v", plain)
	}
}
