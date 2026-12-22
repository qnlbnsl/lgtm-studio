package link

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	usageTestAgent  = "018f0bab-b00f-7a1c-8abc-000000000001"
	usageTestStart  = "018f0bab-b00f-7a1c-8abc-000000000002"
	usageTestRun    = "018f0bab-b00f-7a1c-8abc-000000000003"
	usageTestSecret = "planted-usage-secret-value"
)

var usageTestAccount = strings.Repeat("ab", 32)

func usageTestReading() *linkv1.AccountUsageObserved {
	return &linkv1.AccountUsageObserved{
		Harness: "codex", AccountId: usageTestAccount, Complete: true, ObservedAt: timestamppb.Now(),
		Limits: []*linkv1.AccountLimitReading{
			{Key: "codex.primary", WindowMinutes: proto.Uint32(300), UsedBasisPoints: proto.Uint32(4000), ResetsAt: timestamppb.Now()},
			{Key: "codex_other.primary", ModelId: proto.String("gpt-fixture"), Signal: linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED},
		},
	}
}

func usageTestEvent(observed *linkv1.AccountUsageObserved) *linkv1.Event {
	return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: observed}}
}

// The link accepts a reading within the contract's bounds and refuses one beyond them.
func TestAccountUsageReportValidation(t *testing.T) {
	t.Parallel()
	if !isUnnumberedReport(usageTestEvent(usageTestReading())) {
		t.Fatal("A valid reading was refused.")
	}
	sparse := usageTestReading()
	sparse.Complete, sparse.Limits = false, nil
	if !isUnnumberedReport(usageTestEvent(sparse)) {
		t.Fatal("A sparse reading without windows was refused.")
	}
	for name, change := range map[string]func(*linkv1.AccountUsageObserved){
		"revision without sign-in": func(o *linkv1.AccountUsageObserved) { o.CredentialRevision = 1 },
		"oversized revision":       func(o *linkv1.AccountUsageObserved) { o.SignInId = new("fixture"); o.CredentialRevision = 1 << 63 },
		"account":                  func(o *linkv1.AccountUsageObserved) { o.AccountId = strings.ToUpper(o.AccountId) },
		"harness":                  func(o *linkv1.AccountUsageObserved) { o.Harness = "gemini" },
		"sample time":              func(o *linkv1.AccountUsageObserved) { o.ObservedAt = nil },
		"key":                      func(o *linkv1.AccountUsageObserved) { o.Limits[0].Key = "Codex Primary" },
		"long key":                 func(o *linkv1.AccountUsageObserved) { o.Limits[0].Key = strings.Repeat("k", 65) },
		"repeated key":             func(o *linkv1.AccountUsageObserved) { o.Limits[1].Key = o.Limits[0].Key },
		"basis points":             func(o *linkv1.AccountUsageObserved) { o.Limits[0].UsedBasisPoints = proto.Uint32(10001) },
		"model":                    func(o *linkv1.AccountUsageObserved) { o.Limits[1].ModelId = proto.String(strings.Repeat("m", 129)) },
		"window":                   func(o *linkv1.AccountUsageObserved) { o.Limits[0].WindowMinutes = proto.Uint32(0) },
		"signal":                   func(o *linkv1.AccountUsageObserved) { o.Limits[0].Signal = 9 },
		"seventeen": func(o *linkv1.AccountUsageObserved) {
			o.Limits = nil
			for i := range 17 {
				o.Limits = append(o.Limits, &linkv1.AccountLimitReading{Key: "k" + strings.Repeat("x", i)})
			}
		},
	} {
		observed := usageTestReading()
		change(observed)
		if isUnnumberedReport(usageTestEvent(observed)) {
			t.Errorf("A reading with a wrong %s was accepted.", name)
		}
	}
}

// A description's reading is complete and names the description's harness and account. A turn's
// end carries at most 16 rows of distinct models. Account changed is a reason of a start failure.
func TestDescriptionTurnAndStartUsageValidation(t *testing.T) {
	t.Parallel()
	described := func(change func(*linkv1.HarnessDescription)) *linkv1.Event {
		description := &linkv1.HarnessDescription{
			AdapterVersion: "1", SignedIn: true, AccountId: proto.String(usageTestAccount), AccountUsage: usageTestReading(),
		}
		change(description)
		return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
			CommandId: usageTestStart, Harness: "codex", Result: &linkv1.HarnessDescribed_Description{Description: description},
		}}}
	}
	if !isUnnumberedReport(described(func(*linkv1.HarnessDescription) {})) {
		t.Fatal("A description with its account and reading was refused.")
	}
	if !isUnnumberedReport(described(func(d *linkv1.HarnessDescription) { d.AccountId, d.AccountUsage = nil, nil })) {
		t.Fatal("A description without an account was refused.")
	}
	// Finding M1 of review s1-conform-account-usage: an empty identifier is a sign-in without a
	// readable identity.
	if !isUnnumberedReport(described(func(d *linkv1.HarnessDescription) { d.AccountId, d.AccountUsage = proto.String(""), nil })) {
		t.Fatal("A description with an empty account identifier was refused.")
	}
	for name, change := range map[string]func(*linkv1.HarnessDescription){
		"account":            func(d *linkv1.HarnessDescription) { d.AccountId = proto.String("short") },
		"reading of another": func(d *linkv1.HarnessDescription) { d.AccountUsage.AccountId = strings.Repeat("cd", 32) },
		"reading only":       func(d *linkv1.HarnessDescription) { d.AccountId = nil },
		"reading of none":    func(d *linkv1.HarnessDescription) { d.AccountId = proto.String("") },
		"sparse reading":     func(d *linkv1.HarnessDescription) { d.AccountUsage.Complete = false },
		"other harness":      func(d *linkv1.HarnessDescription) { d.AccountUsage.Harness = "claude" },
	} {
		if isUnnumberedReport(described(change)) {
			t.Errorf("A description with a wrong %s was accepted.", name)
		}
	}

	ended := func(rows ...*linkv1.TurnModelUsage) *linkv1.Event {
		return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
			AgentId: usageTestAgent, StartId: usageTestStart, RunId: usageTestRun, Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, Usage: rows,
		}}}
	}
	named := func(model string) *linkv1.TurnModelUsage {
		return &linkv1.TurnModelUsage{ModelId: proto.String(model), InputTokens: proto.Uint64(1)}
	}
	if !isUnnumberedReport(ended(named("a"), named("b"), &linkv1.TurnModelUsage{OutputTokens: proto.Uint64(2)})) {
		t.Fatal("A turn with distinct model rows was refused.")
	}
	if isUnnumberedReport(ended(named("a"), named("a"))) || isUnnumberedReport(ended(&linkv1.TurnModelUsage{}, &linkv1.TurnModelUsage{})) {
		t.Fatal("A turn with a repeated model was accepted.")
	}
	var many []*linkv1.TurnModelUsage
	for i := range 17 {
		many = append(many, named(strings.Repeat("m", i+1)))
	}
	if isUnnumberedReport(ended(many...)) {
		t.Fatal("A turn with 17 model rows was accepted.")
	}

	failed := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{
		AgentId: usageTestAgent, StartId: usageTestStart, RunId: usageTestRun,
		Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED,
	}}}
	if !isUnnumberedReport(failed) {
		t.Fatal("A start that failed with account changed was refused.")
	}
}

// The outgoing filter drops a window whose model holds a secret, and moves the counts of such a
// turn row into the row without a model.
func TestUsageOutgoingFilter(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets(usageTestSecret)
	reading := usageTestReading()
	reading.Limits[1].ModelId = proto.String("gpt-" + usageTestSecret)
	screened, err := filter.filterReport(usageTestEvent(reading))
	if err != nil || len(screened.GetAccountUsageObserved().GetLimits()) != 1 ||
		screened.GetAccountUsageObserved().GetLimits()[0].GetKey() != "codex.primary" {
		t.Fatalf("The reading was screened to %v (%v).", screened, err)
	}

	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
		AgentId: usageTestAgent, StartId: usageTestStart, RunId: usageTestRun, Turn: 1,
		Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED,
		Usage: []*linkv1.TurnModelUsage{
			{ModelId: proto.String("claude-fixture"), InputTokens: proto.Uint64(10)},
			{ModelId: proto.String("claude-" + usageTestSecret), InputTokens: proto.Uint64(3), OutputTokens: proto.Uint64(4)},
			{InputTokens: proto.Uint64(5), OutputTokens: proto.Uint64(6)},
		},
	}}}
	screened, err = filter.filterReport(event)
	rows := screened.GetTurnEnded().GetUsage()
	if err != nil || len(rows) != 2 || rows[0].GetModelId() != "claude-fixture" ||
		rows[1].ModelId != nil || rows[1].GetInputTokens() != 8 || rows[1].GetOutputTokens() != 10 {
		t.Fatalf("The turn's usage was screened to %v (%v).", rows, err)
	}
	if !isUnnumberedReport(screened) {
		t.Fatal("The screened turn was refused.")
	}
}
