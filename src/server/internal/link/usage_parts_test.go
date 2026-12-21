package link

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestUsagePartHooks checks the hooks of stage 1, part 4: an observer of another part's report
// runs before the owner's route, an account reading has its own route, and the start binding is
// one paired provider.
func TestUsagePartHooks(t *testing.T) {
	t.Parallel()
	state := NewState(nil, machines.NewRegistry(), NewHub())
	var calls []string
	hook := func(name string) func(context.Context, *store.Tx, string, *linkv1.Event) error {
		return func(context.Context, *store.Tx, string, *linkv1.Event) error {
			calls = append(calls, name)
			return nil
		}
	}
	if err := state.RegisterPart(PartHooks{
		ReportApplied: map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{ReportTurnEnded: hook("owner")},
	}); err != nil {
		t.Fatal(err)
	}
	account := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var bound string
	usage := PartHooks{
		ReportApplied:  map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{ReportAccountUsageObserved: hook("reading")},
		ReportObserved: map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{ReportTurnEnded: hook("observer")},
		PrepareAgentStart: func(_ context.Context, _ *store.Tx, _ string, start *linkv1.StartAgent) error {
			start.AccountId = &account
			return nil
		},
		AgentStartEnqueued: func(_ context.Context, _ *store.Tx, _, startID string, _ *linkv1.StartAgent) error {
			bound = startID
			return nil
		},
	}
	half := usage
	half.AgentStartEnqueued = nil
	if err := state.RegisterPart(half); !errors.Is(err, errPartOwnerSet) {
		t.Fatalf("A start binding without its second hook registered with %v.", err)
	}
	if err := state.RegisterPart(usage); err != nil {
		t.Fatal(err)
	}
	if err := state.RegisterPart(PartHooks{PrepareAgentStart: usage.PrepareAgentStart, AgentStartEnqueued: usage.AgentStartEnqueued}); !errors.Is(err, errDuplicatePartRoute) {
		t.Errorf("A second start binding registered with %v.", err)
	}

	ctx := t.Context()
	if err := state.dispatchReport(ctx, nil, ReportTurnEnded, "machine", &linkv1.Event{}); err != nil {
		t.Fatal(err)
	}
	if err := state.dispatchReport(ctx, nil, ReportAccountUsageObserved, "machine", &linkv1.Event{}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "observer,owner,reading" {
		t.Errorf("The reports reached %v, want the observer before the owner, then the reading's route.", calls)
	}
	start := &linkv1.StartAgent{}
	if err := state.PrepareAgentStart(ctx, nil, "machine", start); err != nil || start.GetAccountId() != account {
		t.Errorf("The start binding set %q with %v.", start.GetAccountId(), err)
	}
	if err := state.AgentStartEnqueued(ctx, nil, "machine", "start", start); err != nil || bound != "start" {
		t.Errorf("The enqueued start was bound to %q with %v.", bound, err)
	}
}

// TestUsageReportBounds checks the link's own bounds of account readings, descriptions with an
// account, turn token counts and the account of a start command.
func TestUsageReportBounds(t *testing.T) {
	t.Parallel()
	account := strings.Repeat("ab", 32)
	reading := func() *linkv1.AccountUsageObserved {
		used, minutes := uint32(9000), uint32(300)
		return &linkv1.AccountUsageObserved{
			Harness: "claude", AccountId: account, Complete: true, ObservedAt: timestamppb.Now(),
			Limits: []*linkv1.AccountLimitReading{{
				Key: "five_hour", UsedBasisPoints: &used, WindowMinutes: &minutes,
				ResetsAt: timestamppb.New(time.Now().Add(time.Hour)), Signal: linkv1.LimitSignal_LIMIT_SIGNAL_WARNING,
			}},
		}
	}
	if !ValidAccountUsage(reading()) {
		t.Fatal("A valid reading was refused.")
	}
	over := uint32(10_001)
	for name, change := range map[string]func(*linkv1.AccountUsageObserved){
		"revision without sign-in": func(r *linkv1.AccountUsageObserved) { r.CredentialRevision = 1 },
		"oversized revision":       func(r *linkv1.AccountUsageObserved) { r.SignInId = new("fixture"); r.CredentialRevision = 1 << 63 },
		"an unknown harness":       func(r *linkv1.AccountUsageObserved) { r.Harness = "unknown" },
		"an upper-case account":    func(r *linkv1.AccountUsageObserved) { r.AccountId = strings.ToUpper(account) },
		"no sample time":           func(r *linkv1.AccountUsageObserved) { r.ObservedAt = nil },
		"more than 10,000 basis":   func(r *linkv1.AccountUsageObserved) { r.Limits[0].UsedBasisPoints = &over },
		"a key with spaces":        func(r *linkv1.AccountUsageObserved) { r.Limits[0].Key = "five hour" },
		"a repeated window":        func(r *linkv1.AccountUsageObserved) { r.Limits = append(r.Limits, r.Limits[0]) },
		"an unknown signal":        func(r *linkv1.AccountUsageObserved) { r.Limits[0].Signal = 9 },
		"seventeen windows": func(r *linkv1.AccountUsageObserved) {
			for i := range 16 {
				r.Limits = append(r.Limits, &linkv1.AccountLimitReading{Key: "w" + string(rune('a'+i))})
			}
		},
	} {
		broken := reading()
		change(broken)
		if ValidAccountUsage(broken) {
			t.Errorf("A reading with %s was accepted.", name)
		}
		if ordinaryReportKind(&linkv1.Event{Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: broken}}) != "" {
			t.Errorf("A reading with %s found a route.", name)
		}
	}
	if ordinaryReportKind(&linkv1.Event{Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: reading()}}) != ReportAccountUsageObserved {
		t.Error("A valid reading found no route.")
	}
	for _, harness := range []string{"antigravity", "cursor"} {
		rejected := &linkv1.AccountUsageObserved{
			Harness: harness, AccountId: account, ObservedAt: timestamppb.Now(),
			Limits: []*linkv1.AccountLimitReading{{Key: "quota", Signal: linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED}},
		}
		event := &linkv1.Event{Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: rejected}}
		if !ValidAccountUsage(rejected) || ordinaryReportKind(event) != ReportAccountUsageObserved {
			t.Errorf("A windowless quota rejection for %s was refused or found no route.", harness)
		}
	}

	described := func(description *linkv1.HarnessDescription) bool {
		return validHarnessDescribed(&linkv1.HarnessDescribed{
			CommandId: "01937b2e-7d3c-7a1b-8c4d-5e6f70819203", Harness: "claude",
			Result: &linkv1.HarnessDescribed_Description{Description: description},
		})
	}
	other := strings.Repeat("cd", 32)
	if !described(&linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &account, AccountUsage: reading()}) {
		t.Error("A description with its own first reading was refused.")
	}
	if described(&linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &other, AccountUsage: reading()}) {
		t.Error("A description whose first reading names another account was accepted.")
	}
	// Finding M1 of review s1-conform-account-usage: an empty identifier is a sign-in without a
	// readable identity, and it carries no reading.
	empty := ""
	if !described(&linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &empty}) {
		t.Error("A description with an empty account identifier was refused.")
	}
	if described(&linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &empty, AccountUsage: reading()}) {
		t.Error("A description with an empty account identifier and a reading was accepted.")
	}
	sparse := reading()
	sparse.Complete = false
	if described(&linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &account, AccountUsage: sparse}) {
		t.Error("A description whose first reading is sparse was accepted.")
	}

	big, model := uint64(1<<50+1), "claude-opus-5-5"
	if !ValidTurnUsage([]*linkv1.TurnModelUsage{{ModelId: &model}, {}}) {
		t.Error("Two distinct model rows were refused.")
	}
	if ValidTurnUsage([]*linkv1.TurnModelUsage{{ModelId: &model}, {ModelId: &model}}) ||
		ValidTurnUsage([]*linkv1.TurnModelUsage{{InputTokens: &big}}) {
		t.Error("A repeated model row or an oversized count was accepted.")
	}

	start := &linkv1.StartAgent{
		AgentId: "01937b2e-7d3c-7a1b-8c4d-5e6f70819203", Harness: "claude", ResolvedPath: "/work",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, Goal: "goal", AccountId: &account,
	}
	kind, clean, err := agentCommandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}})
	if err != nil || kind != string(CommandStartAgent) || clean.GetStartAgent().GetAccountId() != account {
		t.Fatalf("A start with an account was cleaned to %v with %v.", clean, err)
	}
	start.AccountId = &model
	if _, _, err := agentCommandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}); err == nil {
		t.Error("A start with a malformed account was accepted.")
	}
}
