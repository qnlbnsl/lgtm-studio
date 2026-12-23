package linktest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks of account usage (U1 to U5 of docs/specs/2026-12-01-account-usage-design.md).
// Each case starts its own server, runner and database, so a case takes longer than 20 seconds:
// the fixture of sprint 8 builds the runner and the stand-in, joins and approves a machine, and
// describes both harnesses twice.

// TestAccountUsageAccounts checks the readings of the accounts, the bell's warning, a changed
// account at a start, and the reread after an exhaustion.
func TestAccountUsageAccounts(t *testing.T) {
	t.Parallel()
	t.Run("Readings", parallel(testAccountUsageReadings))
	t.Run("AccountChanged", parallel(testAccountUsageAccountChanged))
	t.Run("Exhaustion", parallel(testAccountUsageExhaustion))
	t.Run("Hold", parallel(testAccountUsageHold))
}

// TestAccountUsageWork checks a worker's fallback and its retry, the usage refusal of a reviewer,
// and the ledger of turns with its breakdown.
func TestAccountUsageWork(t *testing.T) {
	t.Parallel()
	t.Run("Fallback", parallel(testAccountUsageFallback))
	t.Run("Reviewer", parallel(testAccountUsageReviewer))
	t.Run("Ledger", parallel(testAccountUsageLedger))
}

// U1 and U3. The machine describes two signed-in harnesses, and Usage shows their distinct readings
// and reset times. A Codex limit update during a turn travels through the runner's relay as a
// sparse reading and keeps the other window. It crosses 90 percent, so the bell warns, and a
// duplicate update leaves one row with one window. A fresh reading below the threshold clears the
// warning. A changed sign-in starts without the earlier account's readings. A reconnect counts
// nothing twice.
func testAccountUsageReadings(t *testing.T) {
	const goal = "account usage readings goal"
	f := newAccountUsageFixture(t)
	accounts := f.accounts(t)
	claude, codex := f.rows(accounts, "claude"), f.rows(accounts, "codex")
	if len(claude) != 1 || len(codex) != 1 {
		t.Fatalf("Usage shows %d rows of Claude Code and %d of Codex for the machine, want one each.", len(claude), len(codex))
	}
	claudeAccount, codexAccount := claude[0], codex[0]
	if len(claudeAccount.GetAccountId()) != 64 || len(codexAccount.GetAccountId()) != 64 ||
		claudeAccount.GetAccountId() == codexAccount.GetAccountId() || !claudeAccount.GetSignedIn() || !codexAccount.GetSignedIn() ||
		claudeAccount.GetObservedAt() == nil || codexAccount.GetObservedAt() == nil {
		t.Fatal("The two signed-in accounts are not distinct opaque accounts with a reading time.")
	}
	for _, text := range []string{accountUsageEmailA, accountUsageOrg, accountUsageCodexA} {
		if strings.Contains(claudeAccount.String()+codexAccount.String(), text) {
			t.Fatal("The account watch carries an account's address, organization or provider identifier.")
		}
	}
	fiveHour, sevenDay := accountUsageLimit(claudeAccount, "five_hour"), accountUsageLimit(claudeAccount, "seven_day")
	if fiveHour.GetUsedBasisPoints() != 4200 || fiveHour.GetWindowMinutes() != 300 || !accountUsageAround(fiveHour, 3) ||
		sevenDay.GetUsedBasisPoints() != 1000 || sevenDay.GetWindowMinutes() != 10080 || !accountUsageAround(sevenDay, 100) {
		t.Fatalf("The Claude Code account shows %v, want five_hour at 42 percent and seven_day at 10 percent with their resets.", claudeAccount.GetLimits())
	}
	primary, secondary := accountUsageLimit(codexAccount, "codex.primary"), accountUsageLimit(codexAccount, "codex.secondary")
	if primary.GetUsedBasisPoints() != 3000 || secondary.GetUsedBasisPoints() != 5500 || !accountUsageAround(primary, 4) ||
		!accountUsageAround(secondary, 120) || primary.GetWindowMinutes() != 300 || secondary.GetWindowMinutes() != 10080 {
		t.Fatalf("The Codex account shows %v, want both windows with their own resets.", codexAccount.GetLimits())
	}

	// A Codex lead's turn sends the same limit update twice through the relay.
	over := codexBucket("codex", 91, accountUsageHours(2), 55, accountUsageHours(120))
	delete(over, "secondary")
	f.plan = func(_ string, start *linkv1.StartAgent) []accountUsageTurn {
		if start.GetHarness() != "codex" {
			return nil
		}
		return []accountUsageTurn{{CodexUpdates: []map[string]any{over, over}}}
	}
	lead, leadStart := f.createCodexLead(t, goal)
	if _, start := f.startAgentOf(t, lead); start.GetAccountId() != codexAccount.GetAccountId() {
		t.Fatal("The Codex lead's start did not carry the Codex account that the machine described.")
	}
	warned := f.account(t, "codex", "the live Codex reading above 90 percent", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "codex.primary").GetUsedBasisPoints() == 9100
	})
	f.log.wait(t, sprintSixWait, "the Codex lead to answer its goal", lead, sprintFiveIdle)
	if accountUsageLimit(warned, "codex.secondary").GetUsedBasisPoints() != 5500 || warned.GetAccountId() != codexAccount.GetAccountId() {
		t.Fatal("The sparse Codex update did not keep the other window of the same account.")
	}
	if !slices.ContainsFunc(f.journal(t, leadStart), func(frame sprintSixFrame) bool { return frame.Method == "session/prompt" }) {
		t.Fatal("The Codex lead received no prompt.")
	}
	rows := f.rows(f.accounts(t), "codex")
	if len(rows) != 1 || len(slices.DeleteFunc(slices.Clone(rows[0].GetLimits()), func(limit *webv1.AccountUsageLimit) bool {
		return limit.GetKey() != "codex.primary"
	})) != 1 {
		t.Fatal("The duplicate update made a second row or a second window, so the bell would warn twice.")
	}

	// A fresh reading below the threshold clears the warning.
	f.setCodex(t, codexLimits(accountUsageCodexA, codexBucket("codex", 20, accountUsageHours(4), 55, accountUsageHours(120))))
	f.rescan(t)
	f.account(t, "codex", "the fresh Codex reading below the threshold", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "codex.primary").GetUsedBasisPoints() == 2000
	})

	// A changed sign-in of Claude Code cannot inherit the earlier account's readings.
	f.setClaude(t, accountUsageEmailB, claudeUsage(map[string]claudeWindow{"five_hour": {7, accountUsageHours(2)}}))
	f.rescan(t)
	changed := f.account(t, "claude", "the account of the changed sign-in", func(account *webv1.AccountUsage) bool {
		return account.GetAccountId() != "" && account.GetAccountId() != claudeAccount.GetAccountId()
	})
	if accountUsageLimit(changed, "five_hour").GetUsedBasisPoints() != 700 || accountUsageLimit(changed, "seven_day") != nil {
		t.Fatalf("The changed sign-in shows %v, want only its own five_hour window.", changed.GetLimits())
	}

	// A reconnect replays nothing into a second reading.
	before := f.rows(f.accounts(t), "claude")[0]
	f.cut(t)
	f.reopen(t)
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	after := f.rows(f.accounts(t), "claude")
	if len(after) != 1 || after[0].GetAccountId() != before.GetAccountId() ||
		!after[0].GetObservedAt().AsTime().Equal(before.GetObservedAt().AsTime()) || len(after[0].GetLimits()) != len(before.GetLimits()) {
		t.Fatal("The reconnect changed the Claude Code account's reading.")
	}
}

// A new start carries the account that the server bound. When the harness is signed in with
// another account at the start, the runner refuses the start with account changed, the agent fails
// with that fixed reason, and the server asks for a new description, which binds the new account.
func testAccountUsageAccountChanged(t *testing.T) {
	const goal = "account usage changed goal"
	f := newAccountUsageFixture(t)
	bound := f.rows(f.accounts(t), "claude")[0].GetAccountId()
	f.setClaude(t, accountUsageEmailB, claudeUsage(map[string]claudeWindow{"five_hour": {5, accountUsageHours(2)}}))
	lead, _, _ := f.createLead(t, goal)
	if _, start := f.startAgentOf(t, lead); start.GetAccountId() != bound {
		t.Fatal("The lead's start did not carry the bound Claude Code account.")
	}
	f.log.wait(t, sprintSixWait, "the lead to fail with account changed", lead, func(agent *webv1.Agent) bool {
		return agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_ACCOUNT_CHANGED
	})
	f.account(t, "claude", "the new description of the changed account", func(account *webv1.AccountUsage) bool {
		return account.GetAccountId() != "" && account.GetAccountId() != bound &&
			accountUsageLimit(account, "five_hour").GetUsedBasisPoints() == 500
	})
}

// A turn that ends with no usage left and no live rejection that explains it makes the runner read
// the account once more, and the server denies the account. A sparse reading cannot clear the
// denial; a complete reading below the exhaustion point does.
func testAccountUsageExhaustion(t *testing.T) {
	const goal = "account usage exhaustion goal"
	f := newAccountUsageFixture(t)
	if f.reads("usage-claude.log", "control_request get_usage") != 1 {
		t.Fatal("The description did not read the Claude Code limits exactly once.")
	}
	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{"five_hour": {100, accountUsageHours(2)}}))
	f.plan = func(_ string, start *linkv1.StartAgent) []accountUsageTurn {
		if openingGoal(start) != goal {
			return nil
		}
		return []accountUsageTurn{{NoUsageLeft: true}}
	}
	lead, _, _ := f.createLead(t, goal)
	denied := f.account(t, "claude", "the denied account with its reread", func(account *webv1.AccountUsage) bool {
		return account.OrdinaryUsageAllowed != nil && !account.GetOrdinaryUsageAllowed() &&
			accountUsageLimit(account, "five_hour").GetUsedBasisPoints() == 10000
	})
	if f.reads("usage-claude.log", "control_request get_usage") != 2 {
		t.Fatal("The exhaustion did not make exactly one reread of the Claude Code limits.")
	}
	if accountUsageLimit(denied, "seven_day") != nil {
		t.Fatal("The complete reread did not replace the windows of the description.")
	}
	if thread := f.thread(t, lead); len(thread) == 0 {
		t.Fatal("The lead's thread is empty after its turn.")
	}

	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{"five_hour": {5, accountUsageHours(2)}}))
	f.rescan(t)
	f.account(t, "claude", "the recovered account", func(account *webv1.AccountUsage) bool {
		return account.OrdinaryUsageAllowed == nil && accountUsageLimit(account, "five_hour").GetUsedBasisPoints() == 500
	})
}

// Issue 134. A lead's turn uses up the account until a reset two hours ahead, and the lead is idle.
// The owner's message to it is stored and waits: the stand-in receives no prompt, and the lead
// stays idle. Once a complete reading shows the account below its limit, the agent sweep sends
// the message as the lead's next turn. The fixture's sweep runs every 30 seconds, so this case
// waits up to a minute and a half for the release.
func testAccountUsageHold(t *testing.T) {
	const goal, message = "account usage hold goal", "account usage hold message"
	f := newAccountUsageFixture(t)
	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{"five_hour": {100, accountUsageHours(2)}}))
	f.plan = func(_ string, start *linkv1.StartAgent) []accountUsageTurn {
		if openingGoal(start) != goal {
			return nil
		}
		return []accountUsageTurn{{NoUsageLeft: true}}
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.account(t, "claude", "the used-up account", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "five_hour").GetUsedBasisPoints() == 10000
	})
	f.log.wait(t, sprintSixWait, "the lead to be idle after its used-up turn", lead, sprintFiveIdle)
	prompts := func() []sprintSixFrame { return sprintSixCalls(f.journal(t, leadStart), "session/prompt") }
	before := len(prompts())

	req := connect.NewRequest(&webv1.SendMessageRequest{AgentId: lead, Text: message})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.agents.SendMessage(t.Context(), req); err != nil {
		t.Fatalf("The owner's message to the idle lead of a used-up account was refused (%s).", connect.CodeOf(err))
	}
	waitFor(t, sprintSixWait, "the owner's message in the lead's thread", func() bool {
		return sprintSixItem(f.thread(t, lead), sprintSixUser(message)) != nil
	})
	// A message that was not held reaches the stand-in within a second.
	time.Sleep(3 * time.Second)
	if len(prompts()) != before || !sprintFiveIdle(f.log.latest(lead)) {
		t.Fatal("The idle lead of a used-up account received the owner's message before the reset.")
	}

	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{"five_hour": {5, accountUsageHours(2)}}))
	f.rescan(t)
	f.account(t, "claude", "the account after its reset", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "five_hour").GetUsedBasisPoints() == 500
	})
	waitFor(t, 90*time.Second, "the waiting message to reach the lead after the reset", func() bool {
		sent := prompts()
		return len(sent) == before+1 && strings.Contains(sent[before].text(t), message)
	})
}

// U2. Below the threshold a worker starts on its named harness. Above it, the same request with an
// allowed fallback starts the fallback, and the lead reads the harness that the worker received.
// When every permitted harness is close to its limit, the lead gets the typed usage refusal and no
// worker is stored.
func testAccountUsageFallback(t *testing.T) {
	const goal = "account usage fallback goal"
	f := newAccountUsageFixture(t)
	accounts := f.accounts(t)
	claudeAccount := f.rows(accounts, "claude")[0].GetAccountId()
	codexAccount := f.rows(accounts, "codex")[0].GetAccountId()
	arguments := func(task string) map[string]any {
		// The shipped medium debugging ladder tries Claude first and Codex second.
		return sprintSevenStartArguments("builder", task, map[string]any{"work_area": "debugging"})
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "below", Arguments: arguments("usage task below")}),
				sevenWait("claude-over"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "fallback", Arguments: arguments("usage task fallback")}),
				sevenWait("all-over"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "refused", Arguments: arguments("usage task refused")}),
				sevenText("the lead started its workers"),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)

	below := f.startedWorker(t, leadStart, "below")
	first := f.workerWithTask(t, lead, "usage task below")
	if below["harness"] != "claude" || first.GetHarness() != "claude" {
		t.Fatalf("Below the threshold the worker started on %v (%s), want its named harness claude.", below["harness"], first.GetHarness())
	}
	if _, start := f.startAgentOf(t, first.GetId()); start.GetAccountId() != claudeAccount {
		t.Fatal("The worker's start did not carry the Claude Code account whose usage was checked.")
	}

	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{"five_hour": {95, accountUsageHours(2)}}))
	f.rescan(t)
	f.account(t, "claude", "the Claude Code account above the threshold", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "five_hour").GetUsedBasisPoints() == 9500
	})
	f.release(t, leadStart, "claude-over")
	fallback := f.startedWorker(t, leadStart, "fallback")
	second := f.workerWithTask(t, lead, "usage task fallback")
	if fallback["harness"] != "codex" || second.GetHarness() != "codex" {
		t.Fatalf("Above the threshold the worker started on %v (%s), want the fallback codex.", fallback["harness"], second.GetHarness())
	}
	if _, start := f.startAgentOf(t, second.GetId()); start.GetAccountId() != codexAccount || start.GetHarness() != "codex" {
		t.Fatal("The fallback worker's start did not carry Codex and its account.")
	}
	f.log.wait(t, sprintSixWait, "the fallback worker to answer its task", second.GetId(), sprintFiveIdle)

	f.setCodex(t, codexLimits(accountUsageCodexA, codexBucket("codex", 96, accountUsageHours(2), 55, accountUsageHours(120))))
	f.rescan(t)
	f.account(t, "codex", "the Codex account above the threshold", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "codex.primary").GetUsedBasisPoints() == 9600
	})
	f.release(t, leadStart, "all-over")
	record := f.record(t, leadStart, "refused")
	requireSprintSevenGiven(t, record)
	if !record.refused() {
		t.Fatalf("The start of a worker with every harness above the threshold was not refused: %s", record.Result)
	}
	kind := f.toolRefusal(lead, func(request *linkv1.CallToolRequest) bool {
		return strings.Contains(request.String(), "usage task refused")
	})
	if kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ACCOUNT_USAGE_LIMIT {
		t.Fatalf("The refusal's kind is %s, want the usage limit.", kind)
	}
	f.log.wait(t, sprintSixWait, "the lead to end its turn", lead, sprintFiveIdle)
	if workers := f.agentsWhere(func(agent *webv1.Agent) bool { return agent.GetTask() == "usage task refused" }); len(workers) != 0 {
		t.Fatal("A refused start stored a worker.")
	}

	// A retry of the fallback call with its call identifier returns the accepted choice, although
	// every harness is now above the threshold and a new call is refused.
	var accepted *sprintSevenSideCall
	for _, call := range f.relay.sideCalls() {
		request, ok := call.request.(*linkv1.CallToolRequest)
		if call.method == "CallTool" && !call.failed && ok && request.GetStartWorker().GetTask() == "usage task fallback" {
			accepted = &call
		}
	}
	if accepted == nil {
		t.Fatal("The relay forwarded no answered call of start_worker for the fallback task.")
	}
	retry := connect.NewRequest(proto.Clone(accepted.request).(*linkv1.CallToolRequest))
	retry.Header().Set(sprintSevenTokenHeader, accepted.token)
	repeated, err := f.server.Link().CallTool(t.Context(), retry)
	if err != nil || !proto.Equal(repeated.Msg, accepted.reply) || repeated.Msg.GetStartWorker().GetHarness() != "codex" ||
		repeated.Msg.GetStartWorker().GetWorkerId() != second.GetId() {
		t.Fatalf("The retry of the fallback call returned %v (%s), want the first reply with the Codex worker.", repeated, sprintSevenErr(err))
	}
	if workers := f.agentsWhere(func(agent *webv1.Agent) bool { return agent.GetTask() == "usage task fallback" }); len(workers) != 1 {
		t.Fatalf("The retry left %d workers with the fallback task, want one.", len(workers))
	}
}

// U2, a reviewer. With the Codex account above the threshold and the workflow's rule "other
// required", the review of a Claude Code test writer's tests has no harness of another vendor
// below its limit. The lead's start_worker gets the usage refusal, which it can wait out, not the
// refusal of a vendor, and no reviewer is stored.
func testAccountUsageReviewer(t *testing.T) {
	f := newAccountUsageFixture(t)
	board := &partThreeBFixture{partThreeAFixture: &partThreeAFixture{sprintSevenFixture: f.sprintSevenFixture,
		work: lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)}}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language."}}),
				sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "added", ArgumentsFile: "tasks"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "writer-started", ArgumentsFile: "start-writer"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "reviewer", ArgumentsFile: "start-reviewer"}),
				sevenText("the lead tried to start the review"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished", ArgumentsFile: "finish"}),
				sevenText("the test writer finished its tests"),
			}}
		}
		return config
	}
	lead, leadStart, project := board.createLead(t, "account usage reviewer goal")
	board.agree(t, project, leadStart)
	sprintID := partThreeAText(board.succeeded(t, leadStart, "plan"), "sprint_id")
	board.withoutTestRuns(t, sprintID)
	build := partThreeATask("Lexer", "build", []string{"lexer.go"})
	build["tests_task_id"] = "#1"
	board.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Lexer tests", "tests", []string{"lexer_test.go"}), build}})
	tests := partThreeATaskIDs(t, board.succeeded(t, leadStart, "added"))["1.1"]
	start := partThreeAStartOnTask(tests)
	start["role"] = "test_writer"
	board.writeArguments(t, leadStart, "start-writer", start)
	writer := partThreeAText(board.succeeded(t, leadStart, "writer-started"), "worker_id")
	writerStart, writerCommand := board.startAgentOf(t, writer)
	if writerCommand.GetHarness() != "claude" {
		t.Fatalf("The test writer started on %q, want Claude Code.", writerCommand.GetHarness())
	}
	board.writeArguments(t, writerStart, "finish", map[string]any{"task_id": tests, "outcome": "complete",
		"summary": "The lexer's tests are written.", "commit": sprintSevenGit(t, board.checkout, "rev-parse", "HEAD")})
	if state := partThreeAText(board.succeeded(t, writerStart, "finished"), "state"); state != "review" {
		t.Fatalf("finish_task of the tests task returned the state %q, want review.", state)
	}
	review := board.reviewOf(t, project, tests)

	f.setCodex(t, codexLimits(accountUsageCodexA, codexBucket("codex", 95, accountUsageHours(2), 55, accountUsageHours(120))))
	f.rescan(t)
	f.account(t, "codex", "the Codex account above the threshold", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "codex.primary").GetUsedBasisPoints() == 9500
	})
	board.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		partThreeBSetReviewVendor(t, workflow, webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED)
	})
	board.writeArguments(t, leadStart, "start-reviewer", map[string]any{"role": "reviewer", "task_id": review.GetId()})
	board.refusedWith(t, leadStart, lead, "reviewer", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ACCOUNT_USAGE_LIMIT,
		func(request *linkv1.CallToolRequest) bool {
			return request.GetStartWorker().GetTaskId() == review.GetId()
		})
	f.log.wait(t, sprintSixWait, "the lead to end its turn", lead, sprintFiveIdle)
	if reviewers := f.agentsWhere(func(agent *webv1.Agent) bool {
		return agent.GetRole() == webv1.AgentRole_AGENT_ROLE_REVIEWER
	}); len(reviewers) != 0 {
		t.Fatal("A refused start of a reviewer stored a reviewer.")
	}
	if task := partThreeALabel(board.tasks(t, project), review.GetLabel()); task.GetState() != webv1.TaskState_TASK_STATE_QUEUED ||
		task.GetHolderAgentId() != "" {
		t.Fatalf("The review task is %s held by %q after the refusal, want it queued without a holder.", task.GetState(), task.GetHolderAgentId())
	}
}

// U4, with the live readings of Claude Code and the turn usage of both harnesses. The two stand-ins
// finish turns for two projects. The totals and the account shares match the counts they sent, and
// drilling through project, stage, account and agent shows the same counts. An unknown model counts
// its tokens with a partial price. A reconnect changes none of them. A live rate-limit event of
// Claude Code changes its window and keeps the other. Each project enters 1 Define when it is
// created, so the first turns count in 1 Define (issue 1894). The owner's agreement of the Claude
// Code project's end result moves the project on to 2 Design, whose message the lead reads in a
// turn after that. That turn counts under 2 Design, so the stages show two groups.
func testAccountUsageLedger(t *testing.T) {
	const claudeGoal, codexGoal = "account usage claude ledger goal", "account usage codex ledger goal"
	f := newAccountUsageFixture(t)
	accounts := f.accounts(t)
	claudeAccount := f.rows(accounts, "claude")[0].GetAccountId()
	codexAccount := f.rows(accounts, "codex")[0].GetAccountId()
	sevenDayReset := accountUsageHours(90)
	f.plan = func(_ string, start *linkv1.StartAgent) []accountUsageTurn {
		switch openingGoal(start) {
		case claudeGoal:
			return []accountUsageTurn{{
				Quota: []map[string]any{quotaRow(accountUsageOpus, 100, 2000, 300, 40), quotaRow(accountUsageUnknown, 10, 0, 0, 5)},
				RateLimits: []map[string]any{claudeRateLimit("overage", "rejected", 1, sevenDayReset),
					claudeRateLimit("seven_day", "allowed_warning", 0.93, sevenDayReset)},
			}, {
				// The turn of the message that the project entered 2 Design: 25 tokens.
				Quota: []map[string]any{quotaRow(accountUsageOpus, 20, 0, 0, 5)},
			}}
		case codexGoal:
			// Codex counts its cached input inside its input: 600 new, 400 cached, 60 out.
			return []accountUsageTurn{{Quota: []map[string]any{quotaRow(accountUsageSol, 1000, 400, 0, 60)}}}
		}
		return nil
	}
	// A finished turn with a sign-in also asks the companion for a complete reading, which replaces
	// every window. The companion gives none until the live event was checked.
	f.setClaude(t, accountUsageEmailA, map[string]any{"rate_limits_available": false})
	const codexTokens, designTokens = 1060, 25
	claudeTokens, claudePriced := uint64(2455), uint64(2440)
	// stages are the expected tokens of each stage key. Both first turns begin in 1 Define.
	stages := map[string]uint64{"define": claudeTokens + codexTokens}
	claudeLead, _, claudeProject := f.createLead(t, claudeGoal)
	codexLead, _ := f.createCodexLead(t, codexGoal)
	codexProject := f.log.wait(t, sprintSixWait, "the Codex lead's project", codexLead, func(agent *webv1.Agent) bool {
		return agent.GetProjectId() != ""
	}).GetProjectId()
	f.log.wait(t, sprintSixWait, "the Claude Code lead to answer its goal", claudeLead, sprintFiveIdle)
	f.log.wait(t, sprintSixWait, "the Codex lead to answer its goal", codexLead, sprintFiveIdle)

	waitFor(t, sprintSixWait, "the ledger to hold both turns", func() bool {
		return f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_UNSPECIFIED).GetPeriodTotal().GetTokens() == claudeTokens+codexTokens
	})
	check := func(when string) {
		t.Helper()
		total := f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_UNSPECIFIED).GetPeriodTotal()
		if total.GetTokens() != claudeTokens+codexTokens || total.GetPricedTokens() != claudePriced+codexTokens ||
			total.GetTurnsWithoutTokenCounts() != 0 {
			t.Fatalf("%s the period total is %v, want %d tokens of which %d priced.", when, total, claudeTokens+codexTokens, claudePriced+codexTokens)
		}
		byProject := f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_PROJECT)
		projects := usageGroups(byProject)
		if len(projects) != 2 || projects[claudeProject].GetTokens() != claudeTokens || projects[codexProject].GetTokens() != codexTokens ||
			byProject.GetParentTotal().GetTokens() != claudeTokens+codexTokens {
			t.Fatalf("%s the projects show %v, want %d and %d tokens.", when, byProject.GetGroups(), claudeTokens, codexTokens)
		}
		if claude := projects[claudeProject]; claude.GetPricedTokens() != claudePriced || claude.EstimatedUsdMicros != nil && claude.GetEstimatedUsdMicros() == 0 {
			t.Fatalf("%s the project with the unknown model shows %v, want a partial price.", when, claude)
		}
		if codex := projects[codexProject]; codex.GetPricedTokens() != codexTokens || codex.GetEstimatedUsdMicros() == 0 {
			t.Fatalf("%s the Codex project shows %v, want a complete price.", when, codex)
		}
		byAccount := usageGroups(f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_ACCOUNT))
		if len(byAccount) != 2 || byAccount[claudeAccount].GetTokens() != claudeTokens || byAccount[codexAccount].GetTokens() != codexTokens {
			t.Fatalf("%s the accounts show %v, want each account's share of the tokens.", when, byAccount)
		}
		byStage := usageGroups(f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_STAGE))
		if len(byStage) != len(stages) {
			t.Fatalf("%s the stages show %v, want %v tokens by stage.", when, byStage, stages)
		}
		for key, tokens := range stages {
			if byStage[key].GetTokens() != tokens {
				t.Fatalf("%s the stages show %v, want %v tokens by stage.", when, byStage, stages)
			}
		}
		agents := usageGroups(f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_AGENT,
			usageFilter(webv1.UsageDimension_USAGE_DIMENSION_PROJECT, claudeProject)))
		if len(agents) != 1 || agents[claudeLead].GetTokens() != claudeTokens {
			t.Fatalf("%s the agents of the Claude Code project show %v, want its lead with %d tokens.", when, agents, claudeTokens)
		}
		drilled := f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_PROJECT,
			usageFilter(webv1.UsageDimension_USAGE_DIMENSION_ACCOUNT, codexAccount))
		if groups := usageGroups(drilled); len(groups) != 1 || groups[codexProject].GetTokens() != codexTokens ||
			drilled.GetParentTotal().GetTokens() != codexTokens {
			t.Fatalf("%s the Codex account's projects show %v, want its project with %d tokens.", when, drilled.GetGroups(), codexTokens)
		}
	}
	check("After both turns")

	claude := f.account(t, "claude", "the live seven_day reading of Claude Code", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "seven_day").GetUsedBasisPoints() == 9300
	})
	if limit := accountUsageLimit(claude, "seven_day"); limit.GetSignal() != webv1.AccountLimitSignal_ACCOUNT_LIMIT_SIGNAL_WARNING ||
		limit.GetResetsAt().GetSeconds() != sevenDayReset.Unix() || accountUsageLimit(claude, "five_hour").GetUsedBasisPoints() != 4200 ||
		accountUsageLimit(claude, "overage") != nil {
		t.Fatalf("The live reading shows %v, want seven_day warned at 93 percent, five_hour kept and no overage.", claude.GetLimits())
	}

	// Restore the normal reading before asking the lead to take another turn.
	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{
		"five_hour": {42, accountUsageHours(3)}, "seven_day": {10, accountUsageHours(100)}}))
	f.rescan(t)
	f.account(t, "claude", "the seven-day reading below the warning threshold", func(account *webv1.AccountUsage) bool {
		return accountUsageLimit(account, "seven_day").GetUsedBasisPoints() == 1000
	})

	// The owner agrees the Claude Code project's end result. The project moves from 1 Define to
	// 2 Design, where its lead's next turn begins.
	work := lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := work.AgreeEndResult(t.Context(), partThreeBKeyed(&webv1.AgreeEndResultRequest{ProjectId: claudeProject})); err != nil {
		t.Fatalf("The owner could not agree the Claude Code project's end result (%s).", connect.CodeOf(err))
	}
	claudeTokens, claudePriced = claudeTokens+designTokens, claudePriced+designTokens
	stages["design"] = designTokens
	waitFor(t, sprintSixWait, "the ledger to hold the turn in 2 Design", func() bool {
		return f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_UNSPECIFIED).GetPeriodTotal().GetTokens() == claudeTokens+codexTokens
	})
	f.log.wait(t, sprintSixWait, "the Claude Code lead to answer the agreement", claudeLead, sprintFiveIdle)
	check("After the turn in 2 Design")

	f.cut(t)
	f.reopen(t)
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	check("After a reconnect")
}

// U5. Three closed rounds of one product review make one usage finding, which opens its measured
// breakdown. A dismissed finding is listed as handled and can be reopened. Applied for its
// repository, the finding's guardrail makes round 3 of another project's product review on that
// repository wait for the owner. Applied for all repositories, it makes a project on a second
// repository wait as well.
//
// The case runs on the fixture of sprint C of part 3, with one reviewer per lead.
func TestAccountUsageFindings(t *testing.T) {
	t.Parallel()
	f := newPartThreeCFixture(t)
	usage := lgtmv1connect.NewUsageServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	call := func(tool, result string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: tool, Result: result, ArgumentsFile: result + "-args"})
	}
	// Each lead plans one sprint and runs its product review. The first lead closes three rounds. The
	// two later leads close two rounds and then try round 3.
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n%2 == 1 {
			for round := 1; round <= 3; round++ {
				config.Turns = append(config.Turns, []sprintSevenAction{call("finish_task", fmt.Sprintf("p%d-pass", round)), sevenText("Reviewed.")})
			}
			return config
		}
		closes := 3
		if n > 0 {
			closes = 2
		}
		turn := []sprintSevenAction{sevenWait(partThreeAAgreed),
			partThreeANoScreenChanges(),
			sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
				"name": "Parser", "goal": "Parse the language."}})}
		for _, phase := range []string{"build", "verify", "review"} {
			turn = append(turn, call("move_sprint", phase))
		}
		for round := 1; round <= closes; round++ {
			worker := "assign_task"
			if round == 1 {
				worker = "start_worker"
			}
			turn = append(turn, call("start_review_round", fmt.Sprintf("p%d", round)),
				call("add_tasks", fmt.Sprintf("p%d-added", round)), call(worker, fmt.Sprintf("p%d-worker", round)),
				call("close_review_round", fmt.Sprintf("p%d-closed", round)))
		}
		if n > 0 {
			turn = append(turn, call("start_review_round", "p3"))
		}
		config.Turns = [][]sprintSevenAction{append(turn, sevenText("the lead ran its product review"))}
		return config
	}
	// review agrees the project's end result and closes the product review's rounds, each clean.
	review := func(project, leadStart string, closes int) (sprintID, seriesID string) {
		t.Helper()
		f.agree(t, project, leadStart)
		sprintID = partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
		for _, phase := range []string{"build", "verify", "review"} {
			f.writeArguments(t, leadStart, phase+"-args", map[string]any{"sprint_id": sprintID, "to_phase_id": phase})
			f.succeeded(t, leadStart, phase)
		}
		reviewer := passingReviewer{}
		for round := 1; round <= closes; round++ {
			name := fmt.Sprintf("p%d", round)
			f.writeArguments(t, leadStart, name+"-args", map[string]any{"sprint_id": sprintID, "kind": "product"})
			seriesID = partThreeAText(f.succeeded(t, leadStart, name), "series_id")
			reviewer.pass(t, f, leadStart, sprintID, name, round, false)
			f.writeArguments(t, leadStart, name+"-closed-args", map[string]any{"series_id": seriesID, "round": round})
			if state := partThreeAText(f.succeeded(t, leadStart, name+"-closed"), "state"); state != "clean" {
				t.Fatalf("close_review_round %s returned the state %q, want clean.", name, state)
			}
		}
		f.stopAgent(t, reviewer.id)
		f.log.wait(t, sprintSixWait, "the independent reviewer to stop", reviewer.id, lifecycleStopped)
		return sprintID, seriesID
	}
	// waits checks that round 3 of a product review waits, with the guardrail's reason, and that
	// WatchReviews shows no round 3.
	waits := func(lead, leadStart, project, sprintID, seriesID, what string) {
		t.Helper()
		f.writeArguments(t, leadStart, "p3-args", map[string]any{"sprint_id": sprintID, "kind": "product"})
		sentence := f.refusedWith(t, leadStart, lead, "p3", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL,
			func(request *linkv1.CallToolRequest) bool {
				return request.GetStartReviewRound().GetSprintId() == sprintID
			})
		if !strings.Contains(sentence, "usage guardrail") || !strings.Contains(sentence, "2 automated rounds") {
			t.Fatalf("Round 3 of %s was refused with %q, want the usage guardrail and its 2 rounds named.", what, sentence)
		}
		series := f.series(t, project, seriesID, what+" waiting for the owner", func(s *webv1.ReviewSeries) bool {
			return s.GetState() == webv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL
		})
		if len(series.GetRounds()) != 2 || partThreeCRound(series, 3) != nil {
			t.Fatalf("WatchReviews showed %d rounds of %s, want 2 and no round 3.", len(series.GetRounds()), what)
		}
	}
	list := func(handled bool) []*webv1.UsageFinding {
		t.Helper()
		reply, err := usage.ListUsageFindings(t.Context(), connect.NewRequest(&webv1.ListUsageFindingsRequest{Handled: handled}))
		if err != nil {
			t.Fatalf("ListUsageFindings failed (%s).", connect.CodeOf(err))
		}
		return reply.Msg.GetFindings()
	}
	act := func(findingID string, action webv1.UsageFindingAction, scope webv1.UsageGuardrailScope) *webv1.UsageFinding {
		t.Helper()
		reply, err := usage.ActOnUsageFinding(t.Context(), partThreeBKeyed(&webv1.ActOnUsageFindingRequest{
			FindingId: findingID, Action: action, Scope: scope}))
		if err != nil {
			t.Fatalf("ActOnUsageFinding %s failed (%s).", action, connect.CodeOf(err))
		}
		return reply.Msg.GetFinding()
	}
	projectOf := func(lead string) string {
		t.Helper()
		return scalar[string](t, f.db, "SELECT project_id FROM agents WHERE id = $1", lead)
	}

	// Three closed rounds of the first project's product review make one open finding, with its
	// rounds, its project, its repository and the proposed guardrail. Its breakdown answers.
	_, firstStart, firstProject := f.createLead(t, "account usage findings first goal")
	review(firstProject, firstStart, 3)
	open := list(false)
	if len(open) != 1 {
		t.Fatalf("ListUsageFindings showed %d open findings after three rounds, want 1.", len(open))
	}
	finding := open[0]
	if finding.GetCompletedReviewRounds() != 3 || finding.GetProjectId() != firstProject ||
		finding.GetRepositoryId() != f.repositoryID || finding.GetState() != webv1.UsageFindingState_USAGE_FINDING_STATE_OPEN ||
		finding.GetGuardrail().GetWorkflowStepKey() != "product_review" || finding.GetGuardrail().GetMaxAutomatedReviewRounds() != 2 {
		t.Fatalf("The finding is %v, want 3 rounds of the product review of the first project, open, with a guardrail of 2 rounds.", finding)
	}
	if _, err := usage.GetUsage(t.Context(), connect.NewRequest(&webv1.GetUsageRequest{
		From: finding.GetFrom(), Until: finding.GetUntil(), FindingId: &finding.Id})); err != nil {
		t.Fatalf("GetUsage with the finding and its interval failed (%s).", connect.CodeOf(err))
	}

	// The owner dismisses the finding, which moves to the handled list, and reopens it.
	if state := act(finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_DISMISS,
		webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_UNSPECIFIED).GetState(); state != webv1.UsageFindingState_USAGE_FINDING_STATE_DISMISSED {
		t.Fatalf("The dismissed finding is %s.", state)
	}
	if handled := list(true); len(handled) != 1 || handled[0].GetId() != finding.GetId() || len(list(false)) != 0 {
		t.Fatal("The dismissed finding is not the one handled finding.")
	}
	act(finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_REOPEN, webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_UNSPECIFIED)
	if open := list(false); len(open) != 1 || open[0].GetId() != finding.GetId() || len(list(true)) != 0 {
		t.Fatal("The reopened finding is not the one open finding.")
	}

	// Applied for its repository, the guardrail makes round 3 of a second project on the same
	// repository wait.
	if state := act(finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY,
		webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_REPOSITORY).GetState(); state != webv1.UsageFindingState_USAGE_FINDING_STATE_APPLIED {
		t.Fatalf("The applied finding is %s.", state)
	}
	secondLead, secondStart, secondProject := f.createLead(t, "account usage findings second goal")
	sprintID, seriesID := review(secondProject, secondStart, 2)
	waits(secondLead, secondStart, secondProject, sprintID, seriesID, "the second project's product review")

	// Applied for all repositories, it makes a project on a second repository wait as well.
	act(finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY, webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_ALL_REPOSITORIES)
	folder, _, _ := gitCheckout(t)
	repository := requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), folder), f.id, folder).GetRepository().GetId()
	thirdLead := f.createLeadOn(t, repository, "account usage findings third goal", nil)
	thirdStart, _ := f.startAgentOf(t, thirdLead)
	thirdProject := projectOf(thirdLead)
	sprintID, seriesID = review(thirdProject, thirdStart, 2)
	waits(thirdLead, thirdStart, thirdProject, sprintID, seriesID, "the product review on the second repository")
	if open := list(false); len(open) != 0 {
		t.Fatalf("ListUsageFindings showed %d open findings, want none: no other review closed three rounds.", len(open))
	}
}
