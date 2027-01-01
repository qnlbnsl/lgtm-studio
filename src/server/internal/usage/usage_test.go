package usage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func count(n uint64) *uint64  { return &n }
func text(s string) *string   { return &s }
func points(n uint32) *uint32 { return &n }

// TestPriceTable checks the shipped table and the rules of a priced row.
func TestPriceTable(t *testing.T) {
	t.Parallel()
	if prices.Version == "" || len(prices.models) == 0 {
		t.Fatal("The shipped price table is empty.")
	}
	// Opus 5.5: 4, 0.20, 5 and 20 dollars per million tokens.
	row := prices.price(&linkv1.TurnModelUsage{
		ModelId: text("claude-opus-5-5"), InputTokens: count(1_000_000), CacheReadTokens: count(2_000_000),
		CacheWriteTokens: count(100_000), OutputTokens: count(10_000),
	})
	const wantMicros = 4_000_000 + 400_000 + 500_000 + 200_000
	if !row.priced || row.tokens != 3_110_000 || row.costPico.Int64() != wantMicros*1_000_000 {
		t.Fatalf("An Opus row priced as %v, %d tokens and %v; want 3,110,000 tokens at %d micros.", row.priced, row.tokens, row.costPico, wantMicros)
	}
	missingWrite := prices.price(&linkv1.TurnModelUsage{ModelId: text("claude-opus-5-5"), InputTokens: count(5), CacheReadTokens: count(5), OutputTokens: count(5)})
	if missingWrite.priced || missingWrite.tokens != 15 {
		t.Error("A Claude row without its cache writes was priced, or its tokens were not counted.")
	}
	codex := prices.price(&linkv1.TurnModelUsage{ModelId: text("gpt-6.2-sol"), InputTokens: count(1_000_000), CacheReadTokens: count(1_000_000), OutputTokens: count(1_000_000)})
	if !codex.priced || codex.costPico.Int64() != (2_000_000+100_000+10_000_000)*1_000_000 {
		t.Errorf("A Codex row without cache writes priced as %v at %v.", codex.priced, codex.costPico)
	}
	for _, unpriced := range []*linkv1.TurnModelUsage{
		{ModelId: text("an-unknown-model"), InputTokens: count(7), OutputTokens: count(1)},
		{InputTokens: count(7), OutputTokens: count(1)},
	} {
		if row := prices.price(unpriced); row.priced || row.tokens != 8 {
			t.Errorf("A row of model %q was priced, or lost its tokens.", unpriced.GetModelId())
		}
	}
	if _, err := parsePrices([]byte(`{"version":"x","models":{"m":{"input":"-1","cache_read":null,"cache_write":null,"output":"1"}}}`)); err == nil {
		t.Error("A negative rate was accepted.")
	}
}

// TestAccountBlocks checks the selection rules of a stored account at controlled times.
func TestAccountBlocks(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	earlier := now.Add(-time.Minute)
	allowed, refused := true, false
	cases := []struct {
		name    string
		account Account
		model   string
		blocks  bool
	}{
		{"no reading", Account{SignedIn: true}, "", false},
		{"below the threshold", Account{Limits: []Limit{{UsedBasisPoints: points(9899), ResetsAt: &later, ObservedAt: now}}}, "", false},
		{"at the threshold", Account{Limits: []Limit{{UsedBasisPoints: points(9900), ResetsAt: &later, ObservedAt: now}}}, "", true},
		{"after its reset", Account{Limits: []Limit{{UsedBasisPoints: points(10000), ResetsAt: &earlier, ObservedAt: now.Add(-2 * time.Hour)}}}, "", false},
		{"no reset, fresh", Account{Limits: []Limit{{UsedBasisPoints: points(9950), ObservedAt: now.Add(-29 * time.Minute)}}}, "", true},
		{"no reset, unread", Account{Limits: []Limit{{UsedBasisPoints: points(9950), ObservedAt: now.Add(-31 * time.Minute)}}}, "", false},
		{"warning only", Account{Limits: []Limit{{Signal: linkv1.LimitSignal_LIMIT_SIGNAL_WARNING, UsedBasisPoints: points(8000), ResetsAt: &later, ObservedAt: now}}}, "", false},
		{"rejection without reset", Account{Limits: []Limit{{Signal: linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED, ObservedAt: now.Add(-24 * time.Hour)}}}, "", true},
		{"other model's bucket", Account{Limits: []Limit{{ModelID: "opus", UsedBasisPoints: points(10000), ResetsAt: &later, ObservedAt: now}}}, "sonnet", false},
		{"own model's bucket", Account{Limits: []Limit{{ModelID: "opus", UsedBasisPoints: points(10000), ResetsAt: &later, ObservedAt: now}}}, "opus", true},
		{"unresolved default", Account{Limits: []Limit{{ModelID: "opus", UsedBasisPoints: points(10000), ResetsAt: &later, ObservedAt: now}}}, "", true},
		{"denied", Account{Denied: true}, "", true},
		{"provider refuses", Account{OrdinaryUsageAllowed: &refused}, "", true},
		{"provider allows", Account{OrdinaryUsageAllowed: &allowed}, "", false},
	}
	for _, c := range cases {
		if got := c.account.Blocks(now, c.model); got != c.blocks {
			t.Errorf("%s: Blocks returned %v, want %v.", c.name, got, c.blocks)
		}
	}
	for used, warns := range map[uint32]bool{8999: false, 9000: true} {
		near := Account{Limits: []Limit{{UsedBasisPoints: points(used), ResetsAt: &later, ObservedAt: now}}}
		if near.Warns(now, "") != warns || near.Blocks(now, "") {
			t.Errorf("An account at %d basis points does not warn from 90 percent and start below 99 percent.", used)
		}
	}
}

type usageFixture struct {
	db      *store.Store
	service *Service
	machine string
}

func newUsageFixture(t *testing.T, schema string) *usageFixture {
	t.Helper()
	db := migrated.NewStore(t, schema, machines.Migrations(), link.Migrations(), projects.Migrations(), agents.Migrations(), Migrations())
	f := &usageFixture{db: db, service: NewService(db, nil, nil, t.Context()), machine: newID(t)}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id)
VALUES ($1, $2, 'host', 'Workbench', 'approved', 1, 'token')`, f.machine, make([]byte, 32))
		return err
	})
	return f
}

func newID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func accountID() string {
	random := make([]byte, 32)
	_, _ = rand.Read(random)
	return hex.EncodeToString(random)
}

func (f *usageFixture) write(t *testing.T, op func(context.Context, *store.Tx) error) {
	t.Helper()
	if err := f.db.Write(t.Context(), op); err != nil {
		t.Fatalf("The write failed: %v", err)
	}
}

// describe stores a newest description command for the pair and applies the description to it.
func (f *usageFixture) describe(t *testing.T, harness string, description *linkv1.HarnessDescription) {
	t.Helper()
	command := newID(t)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO harness_choices (id, machine_id, harness, present, describe_command_id) VALUES ($1, $2, $3, true, $4)
ON CONFLICT (machine_id, harness) DO UPDATE SET describe_command_id = EXCLUDED.describe_command_id, present = true`,
			newID(t), f.machine, harness, command); err != nil {
			return err
		}
		return f.service.ApplyHarnessDescribed(ctx, tx, f.machine, &linkv1.HarnessDescribed{
			CommandId: command, Harness: harness, Result: &linkv1.HarnessDescribed_Description{Description: description},
		})
	})
}

func (f *usageFixture) observe(t *testing.T, reading *linkv1.AccountUsageObserved) {
	t.Helper()
	if !link.ValidAccountUsage(reading) {
		t.Fatal("The scripted reading breaks the link's bounds.")
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAccountUsageObserved(ctx, tx, f.machine, &linkv1.Event{
			Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: reading},
		})
	})
}

func (f *usageFixture) account(t *testing.T, harness string) Account {
	t.Helper()
	var account Account
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		account, _, err = ReadAccount(ctx, tx, f.machine, harness)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return account
}

func window(key string, used uint32, resets time.Time) *linkv1.AccountLimitReading {
	return &linkv1.AccountLimitReading{Key: key, UsedBasisPoints: points(used), ResetsAt: timestamppb.New(resets)}
}

func usedOf(account Account, key string) (uint32, bool) {
	for _, limit := range account.Limits {
		if limit.Key == key && limit.UsedBasisPoints != nil {
			return *limit.UsedBasisPoints, true
		}
	}
	return 0, false
}

// TestAccountReadings follows one slot through a described account, a sparse update, an older
// sample, a changed sign-in and the removal of the machine.
func TestAccountReadings(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_accounts")
	first, second := accountID(), accountID()
	resets := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	sampled := time.Now().Add(-time.Minute)

	f.describe(t, "codex", &linkv1.HarnessDescription{
		AdapterVersion: "1", SignedIn: true, AccountId: &first,
		AccountUsage: &linkv1.AccountUsageObserved{
			Harness: "codex", AccountId: first, Complete: true, ObservedAt: timestamppb.New(sampled),
			Limits: []*linkv1.AccountLimitReading{window("codex:primary", 4000, resets), window("codex:secondary", 1000, resets)},
		},
	})
	account := f.account(t, "codex")
	if account.AccountID != first || !account.SignedIn || len(account.Limits) != 2 || account.ID != SlotID(f.machine, "codex") {
		t.Fatalf("The described account is %+v.", account)
	}
	if got := account.Limits[0].ResetsAt; got == nil || !got.Equal(resets) {
		t.Errorf("The reset time is %v, want %v.", got, resets)
	}

	f.observe(t, &linkv1.AccountUsageObserved{
		Harness: "codex", AccountId: first, ObservedAt: timestamppb.New(sampled.Add(time.Second)),
		Limits: []*linkv1.AccountLimitReading{window("codex:primary", 9950, resets)},
	})
	account = f.account(t, "codex")
	if used, _ := usedOf(account, "codex:primary"); used != 9950 {
		t.Errorf("A sparse update left the primary window at %d.", used)
	}
	if used, ok := usedOf(account, "codex:secondary"); !ok || used != 1000 {
		t.Error("A sparse update did not preserve the other window.")
	}
	if !account.Blocks(time.Now(), "") {
		t.Error("A window at 99.5 percent did not block a new start.")
	}

	f.observe(t, &linkv1.AccountUsageObserved{
		Harness: "codex", AccountId: first, Complete: true, ObservedAt: timestamppb.New(sampled.Add(-time.Hour)),
		Limits: []*linkv1.AccountLimitReading{window("codex:primary", 100, resets)},
	})
	if used, _ := usedOf(f.account(t, "codex"), "codex:primary"); used != 9950 {
		t.Error("An older sample replaced a newer reading.")
	}

	f.describe(t, "codex", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &second})
	account = f.account(t, "codex")
	if account.AccountID != second || len(account.Limits) != 0 || account.ObservedAt != nil {
		t.Fatalf("A changed sign-in inherited the earlier account's reading: %+v.", account)
	}
	f.observe(t, &linkv1.AccountUsageObserved{
		Harness: "codex", AccountId: first, Complete: true, ObservedAt: timestamppb.New(time.Now()),
		Limits: []*linkv1.AccountLimitReading{window("codex:primary", 5000, resets)},
	})
	if len(f.account(t, "codex").Limits) != 0 {
		t.Error("A reading of the earlier account changed the new binding.")
	}

	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: false})
	if claude := f.account(t, "claude"); claude.SignedIn || claude.AccountID != "" {
		t.Errorf("A signed-out description left %+v.", claude)
	}

	f.write(t, func(ctx context.Context, tx *store.Tx) error { return f.service.RemoveMachine(ctx, tx, f.machine) })
	if account := f.account(t, "codex"); account.ID != "" {
		t.Error("The removal of the machine kept its account row.")
	}
	var removed int
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM feed WHERE topic = $1 AND change = 'removed'`, accountTopic).Scan(&removed)
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Errorf("The removal recorded %d removed rows for the watch, want 2.", removed)
	}
}

type ledgerAgent struct {
	agent, start, run, project, repository string
}

// seedAgent stores a repository, a project and a working lead in its first turn.
func (f *usageFixture) seedAgent(t *testing.T, harness, name string) ledgerAgent {
	t.Helper()
	a := ledgerAgent{agent: newID(t), start: newID(t), run: newID(t), project: newID(t), repository: newID(t)}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'repo', 'main', false)`, a.repository); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES ($1, $2, $3, $4, $5, $6, 'goal')`,
			a.project, a.repository, newID(t), f.machine, a.agent, name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, run_id,
    active_turn, last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision)
VALUES ($1, $2, $3, $4, $5, 3, 'working', $6, $7, 1, 1, true, 1, 1, 1)`,
			a.agent, a.project, f.machine, "Lead of "+name, harness, a.start, a.run); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text) VALUES ($1, 1, 1, now(), 1, 'user', 'goal')`, a.agent)
		return err
	})
	return a
}

// bind binds the agent's start to the slot's current account, as a stored start command does.
func (f *usageFixture) bind(t *testing.T, a ledgerAgent, harness string) *linkv1.StartAgent {
	t.Helper()
	start := &linkv1.StartAgent{AgentId: a.agent, Harness: harness}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.PrepareAgentStart(ctx, tx, f.machine, start); err != nil {
			return err
		}
		return f.service.AgentStartEnqueued(ctx, tx, f.machine, a.start, start)
	})
	return start
}

func (f *usageFixture) endTurn(t *testing.T, a ledgerAgent, outcome linkv1.TurnOutcome, rows ...*linkv1.TurnModelUsage) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.machine, &linkv1.TurnEnded{
			AgentId: a.agent, StartId: a.start, RunId: a.run, Turn: 1, Outcome: outcome, Usage: rows,
		})
	})
}

func (f *usageFixture) usage(t *testing.T, req *webv1.GetUsageRequest) *webv1.GetUsageResponse {
	t.Helper()
	response, err := f.service.GetUsage(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("GetUsage failed: %v", err)
	}
	return response.Msg
}

// TestTurnLedger records the turns of two projects on two accounts, reads the period, the account
// shares and a drill-down, pages with a token, and denies an account after an unexplained
// exhaustion until a complete reading confirms availability.
func TestTurnLedger(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_ledger")
	claudeAccount, codexAccount := accountID(), accountID()
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &claudeAccount})
	f.describe(t, "codex", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &codexAccount})

	alpha, beta := f.seedAgent(t, "claude", "Alpha"), f.seedAgent(t, "codex", "Beta")
	if start := f.bind(t, alpha, "claude"); start.GetAccountId() != claudeAccount {
		t.Fatalf("A new start expected account %q, want the slot's binding.", start.GetAccountId())
	}
	f.bind(t, beta, "codex")

	f.endTurn(t, alpha, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, &linkv1.TurnModelUsage{
		ModelId: text("claude-opus-5-5"), InputTokens: count(1_000_000), CacheReadTokens: count(0),
		CacheWriteTokens: count(0), OutputTokens: count(100_000),
	})
	// A replay of the same turn end, and a turn end of another run, change nothing.
	f.endTurn(t, alpha, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, &linkv1.TurnModelUsage{ModelId: text("claude-opus-5-5"), InputTokens: count(1)})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.machine, &linkv1.TurnEnded{
			AgentId: beta.agent, StartId: beta.start, RunId: newID(t), Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, Usage: []*linkv1.TurnModelUsage{{InputTokens: count(99)}},
		})
	})
	f.endTurn(t, beta, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, &linkv1.TurnModelUsage{
		ModelId: text("an-unknown-model"), InputTokens: count(300_000), OutputTokens: count(0),
	})

	period := &webv1.GetUsageRequest{From: timestamppb.New(time.Now().Add(-time.Hour)), Until: timestamppb.New(time.Now().Add(time.Hour))}
	totals := f.usage(t, period)
	want := &webv1.UsageAmount{Tokens: 1_400_000, PricedTokens: 1_100_000, EstimatedUsdMicros: count(4_000_000 + 2_000_000)}
	if !proto.Equal(totals.GetPeriodTotal(), want) || !proto.Equal(totals.GetParentTotal(), want) || len(totals.GetGroups()) != 0 {
		t.Fatalf("The period reads %v, want %v without groups.", totals, want)
	}

	byAccount := proto.Clone(period).(*webv1.GetUsageRequest)
	byAccount.GroupBy = webv1.UsageDimension_USAGE_DIMENSION_ACCOUNT
	groups := f.usage(t, byAccount).GetGroups()
	if len(groups) != 2 || groups[0].GetKey() != claudeAccount || groups[0].GetAmount().GetTokens() != 1_100_000 ||
		groups[0].GetLabel() != "claude · Workbench" || groups[1].GetKey() != codexAccount ||
		groups[1].GetAmount().GetTokens() != 300_000 || groups[1].GetAmount().EstimatedUsdMicros != nil {
		t.Fatalf("The account shares read %v.", groups)
	}

	drill := proto.Clone(period).(*webv1.GetUsageRequest)
	drill.GroupBy = webv1.UsageDimension_USAGE_DIMENSION_AGENT
	drill.Filters = []*webv1.UsageFilter{{Dimension: webv1.UsageDimension_USAGE_DIMENSION_PROJECT, Key: beta.project}}
	drilled := f.usage(t, drill)
	if drilled.GetParentTotal().GetTokens() != 300_000 || drilled.GetPeriodTotal().GetTokens() != 1_400_000 ||
		len(drilled.GetGroups()) != 1 || drilled.GetGroups()[0].GetLabel() != "Lead of Beta" {
		t.Fatalf("The drill-down into a project reads %v.", drilled)
	}

	byProject := proto.Clone(period).(*webv1.GetUsageRequest)
	byProject.GroupBy, byProject.PageSize = webv1.UsageDimension_USAGE_DIMENSION_PROJECT, 1
	page := f.usage(t, byProject)
	if len(page.GetGroups()) != 1 || page.GetGroups()[0].GetLabel() != "Alpha" || page.GetNextPageToken() == "" {
		t.Fatalf("The first page reads %v.", page)
	}
	// A turn recorded after the first page does not move the continued page.
	gamma := f.seedAgent(t, "claude", "Gamma")
	f.bind(t, gamma, "claude")
	f.endTurn(t, gamma, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, &linkv1.TurnModelUsage{ModelId: text("x"), InputTokens: count(5_000_000)})
	byProject.PageToken = page.GetNextPageToken()
	next := f.usage(t, byProject)
	if len(next.GetGroups()) != 1 || next.GetGroups()[0].GetLabel() != "Beta" || next.GetNextPageToken() != "" ||
		next.GetPeriodTotal().GetTokens() != 1_400_000 {
		t.Fatalf("The continued page reads %v.", next)
	}
	byProject.GroupBy = webv1.UsageDimension_USAGE_DIMENSION_AGENT
	if _, err := f.service.GetUsage(t.Context(), connect.NewRequest(byProject)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("A page token of another query returned %v.", err)
	}
	tooLong := &webv1.GetUsageRequest{From: timestamppb.New(time.Now().Add(-33 * 24 * time.Hour)), Until: timestamppb.New(time.Now())}
	if _, err := f.service.GetUsage(t.Context(), connect.NewRequest(tooLong)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("A period of 33 days returned %v.", err)
	}

	// An exhaustion that no stored window explains denies the bound account.
	delta := f.seedAgent(t, "codex", "Delta")
	f.bind(t, delta, "codex")
	f.endTurn(t, delta, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	if !f.account(t, "codex").Denied {
		t.Fatal("An unexplained exhaustion did not deny the account.")
	}
	resets := time.Now().Add(time.Hour)
	f.observe(t, &linkv1.AccountUsageObserved{
		Harness: "codex", AccountId: codexAccount, ObservedAt: timestamppb.New(time.Now()),
		Limits: []*linkv1.AccountLimitReading{window("codex:primary", 100, resets)},
	})
	if !f.account(t, "codex").Denied {
		t.Error("A sparse reading cleared the denial.")
	}
	f.observe(t, &linkv1.AccountUsageObserved{
		Harness: "codex", AccountId: codexAccount, Complete: true, ObservedAt: timestamppb.New(time.Now()),
		Limits: []*linkv1.AccountLimitReading{window("codex:primary", 100, resets)},
	})
	if f.account(t, "codex").Denied {
		t.Error("A complete reading below the limits did not clear the denial.")
	}
	if totals := f.usage(t, period).GetPeriodTotal(); totals.GetTurnsWithoutTokenCounts() != 1 {
		t.Errorf("The turn without counts was counted %d times.", totals.GetTurnsWithoutTokenCounts())
	}
}

// TestFailedAccountReadKeepsTheDenial covers finding M1 of review s1-review-server-usage-api. A
// signed-in description whose account read failed carries no account identifier. It must keep the
// slot's binding, the provider's refusal and an exhaustion denial, so that selection still skips
// the account, and a new start still expects the bound account.
func TestFailedAccountReadKeepsTheDenial(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_failed_read")
	refused := false
	codexAccount, claudeAccount, other := accountID(), accountID(), accountID()

	f.describe(t, "codex", &linkv1.HarnessDescription{
		AdapterVersion: "1", SignedIn: true, AccountId: &codexAccount,
		AccountUsage: &linkv1.AccountUsageObserved{
			Harness: "codex", AccountId: codexAccount, Complete: true, OrdinaryUsageAllowed: &refused,
			ObservedAt: timestamppb.New(time.Now()),
		},
	})
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &claudeAccount})
	lead := f.seedAgent(t, "claude", "Exhausted")
	f.bind(t, lead, "claude")
	f.endTurn(t, lead, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	if !f.account(t, "claude").Denied {
		t.Fatal("An unexplained exhaustion did not deny the account.")
	}

	// The owner rescans, and both account reads fail.
	f.describe(t, "codex", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true})
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true})
	codex := f.account(t, "codex")
	if codex.AccountID != codexAccount || codex.OrdinaryUsageAllowed == nil || *codex.OrdinaryUsageAllowed || !codex.Blocks(time.Now(), "") {
		t.Errorf("A failed account read cleared the provider's refusal: %+v.", codex)
	}
	claude := f.account(t, "claude")
	if claude.AccountID != claudeAccount || !claude.Denied || !claude.Blocks(time.Now(), "") {
		t.Errorf("A failed account read cleared the exhaustion denial: %+v.", claude)
	}
	if start := f.bind(t, f.seedAgent(t, "claude", "Next"), "claude"); start.GetAccountId() != claudeAccount {
		t.Errorf("A new start after a failed read expected the account %q, want the kept binding.", start.GetAccountId())
	}

	// A reading inside a description without an identifier does not reach the kept binding.
	f.describe(t, "codex", &linkv1.HarnessDescription{
		AdapterVersion: "1", SignedIn: true,
		AccountUsage: &linkv1.AccountUsageObserved{
			Harness: "codex", AccountId: codexAccount, Complete: true, OrdinaryUsageAllowed: proto.Bool(true),
			ObservedAt: timestamppb.New(time.Now()),
		},
	})
	if codex := f.account(t, "codex"); codex.OrdinaryUsageAllowed == nil || *codex.OrdinaryUsageAllowed {
		t.Errorf("A reading of a description without an account cleared the refusal: %+v.", codex)
	}

	// A changed account carries its own identifier and starts without the earlier denial.
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &other})
	if claude := f.account(t, "claude"); claude.AccountID != other || claude.Denied {
		t.Errorf("A changed account inherited the earlier binding: %+v.", claude)
	}

	// Finding M1 of review s1-conform-account-usage. A read that succeeded and found no identity,
	// as with an interface key, sends an empty identifier. It ends the binding, its readings and
	// the provider's refusal, so a new start carries no account and the harness stays selectable.
	f.describe(t, "codex", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: proto.String("")})
	if codex := f.account(t, "codex"); codex.AccountID != "" || !codex.SignedIn || codex.OrdinaryUsageAllowed != nil ||
		codex.Blocks(time.Now(), "") {
		t.Errorf("A sign-in without an identity kept the earlier account's binding: %+v.", codex)
	}
	if start := f.bind(t, f.seedAgent(t, "codex", "Unknown"), "codex"); start.AccountId != nil {
		t.Errorf("A new start after a sign-in without an identity expected the account %q.", start.GetAccountId())
	}
}

// TestContinuedPageIgnoresTurnsCommittedOutOfOrder covers finding m3 of review
// s1-review-server-usage-api. Turn A takes its number first and commits last, while turn B of
// another machine commits between them. The first page is read while A is still open, so the
// continued page must count neither turn, and both pages must show the same totals.
func TestContinuedPageIgnoresTurnsCommittedOutOfOrder(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_commit_order")
	claudeAccount := accountID()
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &claudeAccount})
	alpha, beta, gamma, delta := f.seedAgent(t, "claude", "Alpha"), f.seedAgent(t, "claude", "Beta"),
		f.seedAgent(t, "claude", "Gamma"), f.seedAgent(t, "claude", "Delta")
	for _, a := range []ledgerAgent{alpha, beta, gamma, delta} {
		f.bind(t, a, "claude")
	}
	tokens := func(n uint64) *linkv1.TurnModelUsage {
		return &linkv1.TurnModelUsage{ModelId: text("x"), InputTokens: count(n)}
	}
	f.endTurn(t, alpha, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, tokens(1000))
	f.endTurn(t, beta, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, tokens(500))
	ended := func(a ledgerAgent, n uint64) *linkv1.TurnEnded {
		return &linkv1.TurnEnded{AgentId: a.agent, StartId: a.start, RunId: a.run, Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, Usage: []*linkv1.TurnModelUsage{tokens(n)}}
	}

	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseA := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseA)
	doneA, doneB := make(chan error, 1), make(chan error, 1)
	go func() {
		doneA <- f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if err := f.service.ApplyTurnEnded(ctx, tx, f.machine, ended(gamma, 300)); err != nil {
				return err
			}
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	go func() {
		doneB <- f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyTurnEnded(ctx, tx, f.machine, ended(delta, 200))
		})
	}()
	// Turn B either commits or waits behind turn A.
	storetest.Poll(t, "turn B committed or waiting behind turn A", func() bool {
		select {
		case err := <-doneB:
			doneB <- err
			return true
		default:
		}
		var waiting bool
		err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM pg_locks WHERE NOT granted AND locktype = 'relation' AND relation = 'usage_turns'::regclass)`).Scan(&waiting)
		})
		return err == nil && waiting
	})

	byProject := &webv1.GetUsageRequest{
		From: timestamppb.New(time.Now().Add(-time.Hour)), Until: timestamppb.New(time.Now().Add(time.Hour)),
		GroupBy: webv1.UsageDimension_USAGE_DIMENSION_PROJECT, PageSize: 1,
	}
	first := f.usage(t, byProject)
	if first.GetNextPageToken() == "" {
		t.Fatalf("The first page reads %v, want a next page.", first)
	}
	releaseA()
	for _, done := range []chan error{doneA, doneB} {
		if err := <-done; err != nil {
			t.Fatalf("A turn end failed: %v", err)
		}
	}
	byProject.PageToken = first.GetNextPageToken()
	next := f.usage(t, byProject)
	if !proto.Equal(next.GetPeriodTotal(), first.GetPeriodTotal()) {
		t.Errorf("The continued page reads the period total %v, the first page read %v.", next.GetPeriodTotal(), first.GetPeriodTotal())
	}
}

// TestTurnStage covers finding M2 of review s1-conform-account-usage. A turn counts under the
// workflow stage that its opening reported, even when a later turn opens in another stage before
// its end is recorded. A turn whose opening was not reported is unassigned, and the stage filter
// drills into the stage's turns.
func TestTurnStage(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_turn_stage")
	alpha, beta := f.seedAgent(t, "claude", "Alpha"), f.seedAgent(t, "codex", "Beta")
	opened := func(a ledgerAgent, turn int64, stage string) {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return TurnOpened(ctx, tx, a.agent, a.start, turn, stage)
		})
	}
	opened(alpha, 1, "build")
	// Beta's report names a turn that is not its active one, so beta's turn has no known stage.
	opened(beta, 2, "plan")
	f.endTurn(t, alpha, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, &linkv1.TurnModelUsage{InputTokens: count(700)})
	f.endTurn(t, beta, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, &linkv1.TurnModelUsage{InputTokens: count(300)})

	byStage := &webv1.GetUsageRequest{
		From: timestamppb.New(time.Now().Add(-time.Hour)), Until: timestamppb.New(time.Now().Add(time.Hour)),
		GroupBy: webv1.UsageDimension_USAGE_DIMENSION_STAGE,
	}
	groups := f.usage(t, byStage).GetGroups()
	if len(groups) != 2 || groups[0].GetKey() != "build" || groups[0].GetLabel() != "build" ||
		groups[0].GetAmount().GetTokens() != 700 || groups[1].GetKey() != "" || groups[1].GetAmount().GetTokens() != 300 {
		t.Fatalf("The breakdown by stage reads %v, want build with 700 tokens and the unassigned row with 300.", groups)
	}
	drill := proto.Clone(byStage).(*webv1.GetUsageRequest)
	drill.GroupBy = webv1.UsageDimension_USAGE_DIMENSION_AGENT
	drill.Filters = []*webv1.UsageFilter{{Dimension: webv1.UsageDimension_USAGE_DIMENSION_STAGE, Key: "build"}}
	if drilled := f.usage(t, drill); drilled.GetParentTotal().GetTokens() != 700 || len(drilled.GetGroups()) != 1 ||
		drilled.GetGroups()[0].GetKey() != alpha.agent {
		t.Fatalf("The drill-down into the stage build reads %v.", drilled)
	}
}

// TestRestartBinding covers finding M1 of review s1-conform2-account-usage. The owner signs the
// harness in with another account after the lead's start. A resume of the lead's session keeps the
// start's account, because the runner checks nothing for it. A restart that opens a new session is
// checked like a new start, so it expects the slot's current account; with the earlier account, it
// would fail with "account changed" on every restart.
func TestRestartBinding(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_restart_binding")
	first, second := accountID(), accountID()
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &first})
	lead := f.seedAgent(t, "claude", "Restarted")
	f.bind(t, lead, "claude")
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &second})

	prepare := func(start *linkv1.StartAgent) string {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.PrepareAgentStart(ctx, tx, f.machine, start)
		})
		return start.GetAccountId()
	}
	if got := prepare(&linkv1.StartAgent{AgentId: lead.agent, Harness: "claude", ResumeSessionId: proto.String("session")}); got != first {
		t.Errorf("A resume of the session expected the account %q, want the start's account.", got)
	}
	if got := prepare(&linkv1.StartAgent{AgentId: lead.agent, Harness: "claude"}); got != second {
		t.Errorf("A restart in a new session expected the account %q, want the slot's current account.", got)
	}
}

func TestSparseStatusRetainsOnlySameWindowMeasurement(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_sparse_status")
	id := accountID()
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &id})
	sampled := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	reset := sampled.Add(2 * time.Hour)
	send := func(at time.Time, limit *linkv1.AccountLimitReading) {
		limit.WindowMinutes = points(300)
		f.observe(t, &linkv1.AccountUsageObserved{Harness: "claude", AccountId: id, ObservedAt: timestamppb.New(at), Limits: []*linkv1.AccountLimitReading{limit}})
	}
	send(sampled, window("five_hour", 2600, reset))
	status := &linkv1.AccountLimitReading{Key: "five_hour", ResetsAt: timestamppb.New(reset), Signal: linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED}
	send(sampled.Add(time.Second), status)
	a := f.account(t, "claude")
	if used, ok := usedOf(a, "five_hour"); !ok || used != 2600 || !a.Limits[0].ObservedAt.Equal(sampled) {
		t.Fatalf("Lost or re-dated the last reading: %+v", a.Limits)
	}
	status.ResetsAt = timestamppb.New(reset.Add(5 * time.Hour))
	send(sampled.Add(2*time.Second), status)
	if _, ok := usedOf(f.account(t, "claude"), "five_hour"); ok {
		t.Fatal("Carried a previous percentage into another window")
	}
}
