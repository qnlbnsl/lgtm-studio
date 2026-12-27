package agents

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// usageCommands is the command double of the workers fixture with the Usage part's account binding
// of starts, as Link provides it when the Usage part is registered.
type usageCommands struct {
	resumeCommandFixture
	usage *usage.Service
}

func (c usageCommands) PrepareAgentStart(ctx context.Context, tx *store.Tx, machineID string, start *linkv1.StartAgent) error {
	return c.usage.PrepareAgentStart(ctx, tx, machineID, start)
}

func (c usageCommands) AgentStartEnqueued(ctx context.Context, tx *store.Tx, machineID, startID string, start *linkv1.StartAgent) error {
	return c.usage.AgentStartEnqueued(ctx, tx, machineID, startID, start)
}

var (
	claudeAccount = strings.Repeat("a", 64)
	codexAccount  = strings.Repeat("c", 64)
)

// newUsageWorkersFixture is a workers fixture whose machine describes Claude Code and Codex, with
// the Usage part's schema and binding, and a signed-in account of each harness without a reading.
func newUsageWorkersFixture(t *testing.T) *workersFixture {
	t.Helper()
	f := newWorkersFixture(t, 32)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), usage.Migrations()), "The Usage schema could not be added.")
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE sign_ins(id text PRIMARY KEY,harness text,kind text)")
		return err
	})
	f.service.commands = usageCommands{resumeCommandFixture{f.commands}, usage.NewService(f.db, nil, nil, t.Context())}
	f.service.SetAccountUsage(func(ctx context.Context, tx *store.Tx, machineID, harness string) (string, selection.Usage, bool, error) {
		account, found, err := usage.ReadAccount(ctx, tx, machineID, harness)
		return account.AccountID, account, found, err
	})
	all := []string{"medium", "high", "xhigh"}
	f.selectionDescription(t, "claude", map[string][]string{"sonnet": all, "opus": all}, "sonnet", "opus")
	f.selectionDescription(t, "codex", map[string][]string{"gpt-6.2-sol": all}, "gpt-6.2-sol")
	f.addUsageAccount(t, "claude", claudeAccount)
	f.addUsageAccount(t, "codex", codexAccount)
	return f
}

func (f *workersFixture) addUsageAccount(t *testing.T, harness, account string) {
	t.Helper()
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in, observed_at) VALUES ($1, $2, $3, $4, true, now())`,
			usage.SlotID(f.connected, harness), f.connected, harness, account)
		return err
	})
}

// limit stores one window of a harness's account. An empty model is a bucket of the whole account.
func (f *workersFixture) limit(t *testing.T, harness, key, model string, used uint32, resets time.Time) {
	t.Helper()
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO usage_limits (account_row, key, model_id, window_minutes, used_basis_points, observed_at, resets_at, signal)
VALUES ($1, $2, $3, 300, $4, now(), $5, $6)
ON CONFLICT (account_row, key, model_id) DO UPDATE SET used_basis_points = EXCLUDED.used_basis_points,
    resets_at = EXCLUDED.resets_at`,
			usage.SlotID(f.connected, harness), key, model, int32(used), resets, int16(linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED))
		return err
	})
}

// A worker starts on the named harness while its account is below the skip point, and on the lead's
// first fallback when every offered choice of the named harness is close to a limit. A
// model-specific bucket skips only that model and the default. A reading whose reset passed is
// history. When usage excluded every permitted choice the lead gets the usage refusal and nothing is
// stored. The start expects the checked account, and the Usage part records the binding.
func TestStartWorkerUsageFallback(t *testing.T) {
	t.Parallel()
	f := newUsageWorkersFixture(t)
	lead := f.leadReport
	builder := func(complexity linkv1.WorkerComplexity, fallbacks ...string) WorkerStart {
		return WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
			Harness: "claude", Complexity: complexity, FallbackHarnesses: fallbacks}
	}
	medium := linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM
	expect := func(t *testing.T, request WorkerStart, harness, model, account string) {
		t.Helper()
		worker, err := f.start(t, request)
		if err != nil {
			t.Fatalf("The worker was refused: %v", err)
		}
		start := f.lastStart(t)
		if worker.Harness != harness || worker.ModelID != model || start.GetHarness() != harness ||
			start.GetModelId() != model || f.record(t, worker.ID).GetHarness() != harness {
			t.Fatalf("The worker started with %q on %q (start %q on %q), want %q on %q.",
				worker.ModelID, worker.Harness, start.GetModelId(), start.GetHarness(), model, harness)
		}
		if start.GetAccountId() != account {
			t.Fatalf("The start expects the account %q, want %q.", start.GetAccountId(), account)
		}
		if bound := storetest.Scalar[string](t, f.observer, "SELECT account_id FROM usage_starts WHERE start_id = $1",
			worker.StartID); bound != account {
			t.Fatalf("The Usage part bound the start to %q, want %q.", bound, account)
		}
	}
	refused := func(t *testing.T, request WorkerStart, kind linkv1.ToolRefusalKind) {
		t.Helper()
		before := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agents")
		_, err := f.start(t, request)
		var refusal *WorkerRefusal
		if !errors.As(err, &refusal) || refusal.Kind != kind {
			t.Fatalf("The start returned %v, want a refusal of kind %v.", err, kind)
		}
		if after := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agents"); after != before {
			t.Fatalf("A refused start stored %d agents.", after-before)
		}
	}
	future := time.Now().Add(2 * time.Hour)

	// Below the skip point, the named harness starts.
	f.limit(t, "claude", "five_hour", "", 8999, future)
	expect(t, builder(medium, "codex"), "claude", "opus", claudeAccount)

	// A model-specific bucket skips that model and the adapter's default, but not another model.
	f.limit(t, "claude", "weekly_opus", "opus", 9500, future)
	expect(t, builder(linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW, "codex"), "claude", "sonnet", claudeAccount)
	expect(t, builder(medium, "codex"), "codex", "gpt-6.2-sol", codexAccount)
	f.limit(t, "claude", "weekly_opus", "opus", 9500, time.Now().Add(-time.Minute))

	// At the skip point of the whole account, the first fallback starts.
	f.limit(t, "claude", "five_hour", "", 9000, future)
	expect(t, builder(medium, "codex"), "codex", "gpt-6.2-sol", codexAccount)

	// Without a fallback, or with every fallback close to its limit, the lead gets the usage refusal.
	refused(t, builder(medium), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ACCOUNT_USAGE_LIMIT)
	f.limit(t, "codex", "primary", "", 10_000, future)
	refused(t, builder(medium, "codex"), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ACCOUNT_USAGE_LIMIT)

	// The first available fallback wins even when its model has no effort.
	antigravityAccount, cursorAccount := strings.Repeat("e", 64), strings.Repeat("f", 64)
	f.selectionDescription(t, "antigravity", map[string][]string{"gemini-4-hydrogen": {"high"}}, "gemini-4-hydrogen")
	f.selectionDescription(t, "cursor", nil, "default[]")
	f.addUsageAccount(t, "antigravity", antigravityAccount)
	f.addUsageAccount(t, "cursor", cursorAccount)
	expect(t, builder(medium, "codex", "antigravity", "cursor"), "antigravity", "gemini-4-hydrogen", antigravityAccount)
	expect(t, builder(medium, "codex", "cursor", "antigravity"), "cursor", "default[]", cursorAccount)

	// A fallback list with a named model, a repeat or an unknown harness is invalid.
	withModel := builder(medium, "codex")
	withModel.ModelID = proto.String("opus")
	refused(t, withModel, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	refused(t, builder(medium, "codex", "codex"), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	refused(t, builder(medium, "unknown"), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)

	// After the reset passes, the reading is history and the named harness starts again.
	f.limit(t, "claude", "five_hour", "", 9900, time.Now().Add(-time.Minute))
	expect(t, builder(medium, "codex"), "claude", "opus", claudeAccount)
}

// A named harness that offers no choice keeps the refusal of the choice, even with a fallback whose
// account is usable: a fallback is taken only for a usage limit.
func TestStartWorkerFallbackOnlyForUsage(t *testing.T) {
	t.Parallel()
	f := newUsageWorkersFixture(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM harness_choices WHERE machine_id = $1 AND harness = 'claude'", f.connected)
		return err
	})
	_, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
		Harness: "claude", FallbackHarnesses: []string{"codex"}})
	var refusal *WorkerRefusal
	if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE {
		t.Fatalf("The start returned %v, want the refusal of the choice.", err)
	}
}

// Finding m1 of review s1-conform-account-usage. A reviewer under "other required" whose only
// harness of another vendor is close to its usage limit gets the usage refusal, not the refusal of
// a vendor, and nothing is stored. This holds for a reviewer that the server places and for one
// whose named harness was skipped for usage in favour of a fallback of the subject's vendor.
// "Other preferred" still starts the reviewer on the subject's vendor with the mark.
func TestStartReviewerUsageRefusal(t *testing.T) {
	t.Parallel()
	f := newUsageWorkersFixture(t)
	review := func(rule webv1.ReviewVendorRule, harness string, fallbacks ...string) WorkerStart {
		return WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask,
			Harness: harness, FallbackHarnesses: fallbacks,
			Review: &ReviewChoice{SubjectVendor: "anthropic", Rule: rule, StartPoint: strings.Repeat("c", 40)}}
	}
	required := webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED
	refused := func(t *testing.T, request WorkerStart) {
		t.Helper()
		before := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agents")
		_, err := f.start(t, request)
		var refusal *WorkerRefusal
		if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ACCOUNT_USAGE_LIMIT {
			t.Fatalf("The start returned %v, want the usage refusal.", err)
		}
		if after := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agents"); after != before {
			t.Fatalf("A refused start stored %d agents.", after-before)
		}
	}

	f.limit(t, "codex", "primary", "", 9500, time.Now().Add(2*time.Hour))
	refused(t, review(required, ""))
	refused(t, review(required, "codex", "claude"))
	worker, err := f.start(t, review(webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_PREFERRED, ""))
	if err != nil || worker.Harness != "claude" || !worker.SameVendor {
		t.Fatalf("The reviewer under other preferred started %+v with %v, want claude with the mark.", worker, err)
	}

	// After the reset, the reviewer under "other required" runs on Codex.
	f.limit(t, "codex", "primary", "", 9500, time.Now().Add(-time.Minute))
	if worker, err := f.start(t, review(required, "")); err != nil || worker.Harness != "codex" || worker.SameVendor {
		t.Fatalf("The reviewer after the reset started %+v with %v, want codex.", worker, err)
	}
}

func TestGovernedWorkerQuotaRefusal(t *testing.T) {
	t.Parallel()
	const quota = webv1.ModelRejectionCode_MODEL_REJECTION_CODE_QUOTA_EXHAUSTED
	rejected := &webv1.ModelRungRejection{Code: quota}
	r := &webv1.ModelResolution{ScopeFallbacks: []*webv1.ModelScopeFallback{{Rejections: []*webv1.ModelRungRejection{rejected}}}}
	if workerRejectedFor(r, quota) {
		t.Fatal("An earlier policy scope changed the final refusal.")
	}
	r.Rejections = []*webv1.ModelRungRejection{rejected}
	if !workerRejectedFor(r, quota) {
		t.Fatal("The worker did not explain the account limit.")
	}
	r.UnavailableShippedSuggestions, r.Rejections = r.Rejections, nil
	if !workerRejectedFor(r, quota) {
		t.Fatal("Prefill suppressed the account limit.")
	}
	r.Selection = &webv1.ModelSelection{}
	if workerRejectedFor(r, quota) {
		t.Fatal("The worker reported a refusal despite finding a fallback.")
	}
}
