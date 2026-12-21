package agents

import (
	"strings"
	"testing"
	"time"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Finding m2 of review s1-conform2-teams-tasks. Under the rule "any", a reviewer started without a
// harness runs on the first harness of the registry whose vendor differs from the subject holder's,
// as under every rule. Only without one does "any" take the lead's harness, and when usage excludes
// the lead's harness, the first available harness.
func TestStartReviewerUnderAny(t *testing.T) {
	t.Parallel()
	f := newUsageWorkersFixture(t)
	if harness := f.record(t, f.leadReport.agent).GetHarness(); harness != "claude" {
		t.Fatalf("The fixture's lead runs on %q, want claude.", harness)
	}
	review := func(subjectVendor string) WorkerStart {
		return WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask,
			Review: &ReviewChoice{SubjectVendor: subjectVendor, Rule: webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_ANY,
				StartPoint: strings.Repeat("c", 40)}}
	}

	// Both harnesses can start a reviewer: the reviewer of a Claude Code builder runs on Codex.
	worker, err := f.start(t, review("anthropic"))
	if err != nil || worker.Harness != "codex" || worker.SameVendor {
		t.Fatalf("The reviewer under any started %+v with %v, want codex of another vendor.", worker, err)
	}
	// The reviewer of a Codex builder runs on Claude Code, of another vendor and the lead's.
	if worker, err = f.start(t, review("openai")); err != nil || worker.Harness != "claude" || worker.SameVendor {
		t.Fatalf("The reviewer of a Codex builder under any started %+v with %v, want claude.", worker, err)
	}

	// Usage excludes the lead's Claude Code. The reviewer of a Claude Code builder runs on Codex, and
	// the reviewer of a Codex builder runs on Codex too, with the mark of the same vendor.
	f.limit(t, "claude", "primary", "", 9500, time.Now().Add(2*time.Hour))
	if worker, err = f.start(t, review("anthropic")); err != nil || worker.Harness != "codex" || worker.SameVendor {
		t.Fatalf("With the lead's harness out of usage, the reviewer started %+v with %v, want codex.", worker, err)
	}
	if worker, err = f.start(t, review("openai")); err != nil || worker.Harness != "codex" || !worker.SameVendor {
		t.Fatalf("With only Codex available, the reviewer of a Codex builder started %+v with %v, want codex with the mark.", worker, err)
	}
}
