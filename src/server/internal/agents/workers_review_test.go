package agents

import (
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// LB5 and LB6 in the Agents part: a reviewer started without a harness runs on the first harness of
// the registry whose vendor differs from the subject holder's, in a worktree made from the subject's
// commit. Without a harness of another vendor, "other preferred" starts it on the same vendor with
// the mark, and "other required" refuses it. A harness that the lead names follows the same rule.
// Any other worker without a harness runs on its lead's harness.
func TestStartReviewerOfOtherVendor(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 32)
	lead := f.leadReport
	all := []string{"medium", "high", "xhigh"}
	f.selectionDescription(t, "claude", map[string][]string{"sonnet": all, "opus": all}, "sonnet", "opus")
	commit := strings.Repeat("c", 40)
	review := func(subjectVendor string, rule webv1.ReviewVendorRule, harness string) WorkerStart {
		return WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask, Harness: harness,
			Review: &ReviewChoice{SubjectVendor: subjectVendor, Rule: rule, StartPoint: commit}}
	}
	preferred := webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_PREFERRED
	required := webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED
	refusal := func(t *testing.T, err error, kind linkv1.ToolRefusalKind) {
		t.Helper()
		var refused *WorkerRefusal
		if !errors.As(err, &refused) || refused.Kind != kind {
			t.Fatalf("The start returned %v, want the refusal %v.", err, kind)
		}
	}

	// Only Claude Code is signed in. A review of a Claude Code builder runs on Claude Code with the
	// mark under "other preferred", and is refused under "other required".
	worker, err := f.start(t, review("anthropic", preferred, ""))
	if err != nil {
		t.Fatalf("The reviewer under other preferred was refused: %v", err)
	}
	if worker.Harness != "claude" || !worker.SameVendor {
		t.Fatalf("The reviewer runs on %q with same vendor %v, want claude and true.", worker.Harness, worker.SameVendor)
	}
	if start := f.lastStart(t); start.GetWorktreeStartPoint() != commit || start.GetWorktreeBranch() == "" {
		t.Fatalf("The reviewer's worktree starts from %q on %q, want the subject's commit on a branch of the server.",
			start.GetWorktreeStartPoint(), start.GetWorktreeBranch())
	}
	_, err = f.start(t, review("anthropic", required, ""))
	refusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR)

	// With Codex signed in, the reviewer of a Claude Code builder runs on Codex.
	f.selectionDescription(t, "codex", map[string][]string{"gpt-6.2-sol": all}, "gpt-6.2-sol")
	worker, err = f.start(t, review("anthropic", required, ""))
	if err != nil {
		t.Fatalf("The reviewer under other required was refused: %v", err)
	}
	if worker.Harness != "codex" || worker.SameVendor || f.lastStart(t).GetHarness() != "codex" {
		t.Fatalf("The reviewer runs on %q with same vendor %v, want codex and false.", worker.Harness, worker.SameVendor)
	}
	// The reviewer of a Codex builder runs on Claude Code, the first of the file's order.
	if worker, err = f.start(t, review("openai", preferred, "")); err != nil || worker.Harness != "claude" || worker.SameVendor {
		t.Fatalf("The reviewer of a Codex builder runs on %q, same vendor %v (%v), want claude.", worker.Harness, worker.SameVendor, err)
	}
	// A harness that the lead names of the subject's vendor is refused while another is available.
	_, err = f.start(t, review("anthropic", preferred, "claude"))
	refusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	if worker, err = f.start(t, review("anthropic", preferred, "codex")); err != nil || worker.Harness != "codex" {
		t.Fatalf("A named harness of another vendor was refused or changed: %q, %v.", worker.Harness, err)
	}
	// A reviewer in the lead's checkout has no worktree and so no start point.
	inCheckout := review("anthropic", preferred, "")
	inCheckout.InLeadCheckout = true
	if _, err := f.start(t, inCheckout); err != nil {
		t.Fatalf("A reviewer in the lead's checkout was refused: %v", err)
	}
	if start := f.lastStart(t); start.WorktreeStartPoint != nil {
		t.Fatalf("A reviewer in the lead's checkout starts from %q.", start.GetWorktreeStartPoint())
	}

	// A builder without a harness runs on its lead's harness.
	worker, err = f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask})
	if err != nil || worker.Harness != f.record(t, lead.agent).GetHarness() || worker.SameVendor {
		t.Fatalf("The builder without a harness runs on %q (%v), want the lead's %q.", worker.Harness, err, f.record(t, lead.agent).GetHarness())
	}
}

// Only the machine of the builder has the reviewed commit, so the reviewer starts there, whatever machine the
// owner chose for new agents.
func TestReviewerStartsWhereTheReviewedCommitIs(t *testing.T) {
	t.Parallel()
	f, builder, request := newRemoteWorker(t, 4, "")
	storetest.Exec(t, f.observer, "UPDATE projects SET new_agents_machine_id = NULL WHERE id = $1", f.leadReport.project)
	request.Role = webv1.AgentRole_AGENT_ROLE_REVIEWER
	request.Review = &ReviewChoice{SubjectVendor: "openai", StartPoint: strings.Repeat("b", 40), SubjectAgent: builder.agent}
	reviewer, err := f.start(t, request)
	if err != nil {
		t.Fatal(err)
	}
	if machine := storetest.Scalar[string](t, f.observer, "SELECT machine_id FROM agents WHERE id = $1", reviewer.ID); machine != builder.machine {
		t.Errorf("The reviewer works on the machine %s, and the commit is on %s.", machine, builder.machine)
	}
	// Nobody has the commit after that machine was removed.
	storetest.Exec(t, f.observer, "DELETE FROM machines WHERE id = $1", builder.machine)
	if _, err := f.start(t, request); !errors.Is(err, errWorkerWorkGone) {
		t.Errorf("The start without the machine was answered with %v.", err)
	}
}
