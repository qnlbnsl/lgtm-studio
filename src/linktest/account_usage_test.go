package linktest

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks of account usage (U1 to U4 of docs/specs/2026-12-01-account-usage-design.md).
// Each case starts its own server, client and database, so a case takes longer than 20 seconds:
// the fixture of sprint 8 builds the client and the stand-in, joins and approves a machine, and
// describes both harnesses twice.

// TestAccountUsageAccounts checks the readings of the accounts, the bell's warning, a changed
// account at a start, and the reread after an exhaustion.
func TestAccountUsageAccounts(t *testing.T) {
	t.Run("Readings", parallel(testAccountUsageReadings))
	t.Run("AccountChanged", parallel(testAccountUsageAccountChanged))
	t.Run("Exhaustion", parallel(testAccountUsageExhaustion))
}

// TestAccountUsageWork checks a worker's fallback and the ledger of turns with its breakdown.
func TestAccountUsageWork(t *testing.T) {
	t.Run("Fallback", parallel(testAccountUsageFallback))
	t.Run("Ledger", parallel(testAccountUsageLedger))
}

// U1 and U3. The machine describes two signed-in harnesses, and Usage shows their distinct readings
// and reset times. A Codex limit update during a turn travels through the client's relay as a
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
	waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	after := f.rows(f.accounts(t), "claude")
	if len(after) != 1 || after[0].GetAccountId() != before.GetAccountId() ||
		!after[0].GetObservedAt().AsTime().Equal(before.GetObservedAt().AsTime()) || len(after[0].GetLimits()) != len(before.GetLimits()) {
		t.Fatal("The reconnect changed the Claude Code account's reading.")
	}
}

// A new start carries the account that the server bound. When the harness is signed in with
// another account at the start, the client refuses the start with account changed, the agent fails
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

// A turn that ends with no usage left and no live rejection that explains it makes the client read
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
		if start.GetGoal() != goal {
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
		return sprintSevenStartArguments("builder", task, map[string]any{"fallback_harnesses": []string{"codex"}})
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
}

// U4, with the live readings of Claude Code and the turn usage of both harnesses. The two stand-ins
// finish turns for two projects. The totals and the account shares match the counts they sent, and
// drilling through project, stage, account and agent shows the same counts. An unknown model counts
// its tokens with a partial price. A reconnect changes none of them. A live rate-limit event of
// Claude Code changes its window and keeps the other.
func testAccountUsageLedger(t *testing.T) {
	const claudeGoal, codexGoal = "account usage claude ledger goal", "account usage codex ledger goal"
	f := newAccountUsageFixture(t)
	accounts := f.accounts(t)
	claudeAccount := f.rows(accounts, "claude")[0].GetAccountId()
	codexAccount := f.rows(accounts, "codex")[0].GetAccountId()
	sevenDayReset := accountUsageHours(90)
	f.plan = func(_ string, start *linkv1.StartAgent) []accountUsageTurn {
		switch start.GetGoal() {
		case claudeGoal:
			return []accountUsageTurn{{
				Quota: []map[string]any{quotaRow(accountUsageOpus, 100, 2000, 300, 40), quotaRow(accountUsageUnknown, 10, 0, 0, 5)},
				RateLimits: []map[string]any{claudeRateLimit("overage", "rejected", 1, sevenDayReset),
					claudeRateLimit("seven_day", "allowed_warning", 0.93, sevenDayReset)},
			}}
		case codexGoal:
			// Codex counts its cached input inside its input: 600 new, 400 cached, 60 out.
			return []accountUsageTurn{{Quota: []map[string]any{quotaRow(accountUsageSol, 1000, 400, 0, 60)}}}
		}
		return nil
	}
	const claudeTokens, claudePriced, codexTokens = 2455, 2440, 1060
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
		stages := f.breakdown(t, webv1.UsageDimension_USAGE_DIMENSION_STAGE)
		if len(stages.GetGroups()) != 1 || stages.GetGroups()[0].GetAmount().GetTokens() != claudeTokens+codexTokens {
			t.Fatalf("%s the stages show %v, want one unassigned stage with every token.", when, stages.GetGroups())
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

	f.cut(t)
	f.reopen(t)
	waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	check("After a reconnect")
}
