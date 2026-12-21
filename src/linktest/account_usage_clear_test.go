package linktest

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestAccountUsageOwnerClear runs the real server and client for G1. It allows for their
// startup and machine approval, which can take longer than 20 seconds.
func TestAccountUsageOwnerClear(t *testing.T) {
	t.Parallel()
	const goal = "Check the account clear."
	const workerTask = "Start after the owner clears the restriction."
	f := newAccountUsageFixture(t)
	reset := accountUsageHours(2)
	f.plan = func(_ string, start *linkv1.StartAgent) []accountUsageTurn {
		if openingGoal(start) == goal {
			return nil
		}
		return []accountUsageTurn{{RateLimits: []map[string]any{claudeRateLimit("five_hour", "rejected", 1, reset)}}}
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{
				sevenWait("account-restricted"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "refused",
					Arguments: sprintSevenStartArguments("builder", "Try the restricted account.", nil)}),
				sevenWait("account-cleared"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started",
					Arguments: sprintSevenStartArguments("builder", workerTask, nil)}),
			}}
		}
		return config
	}
	lead, start, _ := f.createLead(t, goal)
	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{"five_hour": {95, reset}}))
	// Keep the fallback above its limit throughout. Only clearing Claude
	// should make it possible for the worker to start.
	f.setCodex(t, codexLimits(accountUsageCodexA, codexBucket("codex", 96, reset, 55, accountUsageHours(120))))
	f.rescan(t)
	f.account(t, "codex", "the fallback restriction", func(row *webv1.AccountUsage) bool {
		return accountUsageLimit(row, "codex.primary").GetUsedBasisPoints() == 9600
	})
	blocked := f.account(t, "claude", "the restriction before the owner's clear", func(row *webv1.AccountUsage) bool {
		return accountUsageLimit(row, "five_hour").GetUsedBasisPoints() == 9500
	})
	f.release(t, start, "account-restricted")
	if record := f.record(t, start, "refused"); !record.refused() {
		t.Fatalf("The ordinary selection returned %s before the clear.", record.Result)
	}
	if kind := f.toolRefusal(lead, func(req *linkv1.CallToolRequest) bool {
		return req.GetStartWorker().GetTask() == "Try the restricted account."
	}); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ACCOUNT_USAGE_LIMIT {
		t.Fatalf("The selection was refused with %s. Want the usage limit.", kind)
	}

	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	watch, err := f.usage.WatchAccountUsage(ctx, connect.NewRequest(&webv1.WatchAccountUsageRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	next := func(want func(*webv1.AccountUsage) bool) *webv1.AccountUsage {
		t.Helper()
		for watch.Receive() {
			rows := watch.Msg().GetAll().GetAccounts()
			if saved := watch.Msg().GetSaved(); saved != nil {
				rows = []*webv1.AccountUsage{saved}
			}
			for _, row := range rows {
				if row.GetId() == blocked.GetId() && want(row) {
					return row
				}
			}
		}
		t.Fatalf("The open usage watch did not publish the expected account: %v.", watch.Err())
		return nil
	}
	blocked = next(func(row *webv1.AccountUsage) bool {
		return accountUsageLimit(row, "five_hour").GetUsedBasisPoints() == 9500
	})
	clear := func(key string) (*webv1.ClearAccountUsageRestrictionResponse, error) {
		req := connect.NewRequest(&webv1.ClearAccountUsageRestrictionRequest{
			AccountRowId: blocked.GetId(), AccountId: blocked.GetAccountId(), ObservationRevision: blocked.GetObservationRevision(),
		})
		req.Header().Set("Lgtm-Request-Key", key)
		resp, err := f.usage.ClearAccountUsageRestriction(t.Context(), req)
		if err != nil {
			return nil, err
		}
		return resp.Msg, nil
	}
	receipt, err := clear("g1-clear")
	if err != nil || !receipt.GetCleared() {
		t.Fatalf("The owner clear returned %v, %v.", receipt, err)
	}
	next(func(row *webv1.AccountUsage) bool {
		return row.GetAccountId() == blocked.GetAccountId() && row.GetObservationRevision() != blocked.GetObservationRevision() &&
			accountUsageLimit(row, "five_hour") == nil
	})

	// The stand-in will answer a fresh read below the limit, then report a rejection in its
	// actual worker turn. The server has received no new reading when it selects the worker.
	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{"five_hour": {5, reset}}))
	f.release(t, start, "account-cleared")
	accepted := f.startedWorker(t, start, "started")
	if accepted["harness"] != "claude" {
		t.Fatalf("The accepted worker used %v. Want the cleared Claude Code account.", accepted["harness"])
	}
	next(func(row *webv1.AccountUsage) bool {
		return accountUsageLimit(row, "five_hour").GetSignal() == webv1.AccountLimitSignal_ACCOUNT_LIMIT_SIGNAL_REJECTED
	})
	if replay, err := clear("g1-clear"); err != nil || !proto.Equal(receipt, replay) {
		t.Fatalf("The lost receipt replay returned %v, %v.", replay, err)
	}
	if _, err := clear("g1-stale"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The stale observation returned %v. Want a failed precondition.", err)
	}
	f.account(t, "claude", "the later provider rejection to remain after both stale calls", func(row *webv1.AccountUsage) bool {
		return accountUsageLimit(row, "five_hour").GetSignal() == webv1.AccountLimitSignal_ACCOUNT_LIMIT_SIGNAL_REJECTED
	})
}
