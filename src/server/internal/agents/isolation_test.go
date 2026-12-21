package agents

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestIsolationFailureReasons checks rules 39 and 51i of part 12: a start that the machine's
// sandbox refused, and a harness that the memory limit ended, are stored with reasons that the
// watch publishes as AGENT_FAILURE_REASON_ISOLATION_UNAVAILABLE and AGENT_FAILURE_REASON_MEMORY_LIMIT.
func TestIsolationFailureReasons(t *testing.T) {
	t.Parallel()
	public := func(reason string) webv1.AgentFailureReason {
		return webv1.AgentFailureReason(webv1.AgentFailureReason_value["AGENT_FAILURE_REASON_"+upperASCII(reason)])
	}
	if got := startFailureReason(linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE); public(got) !=
		webv1.AgentFailureReason_AGENT_FAILURE_REASON_ISOLATION_UNAVAILABLE {
		t.Errorf("A start refused for isolation is stored as %q.", got)
	}
	if got := startFailureReason(linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT); public(got) !=
		webv1.AgentFailureReason_AGENT_FAILURE_REASON_MEMORY_LIMIT {
		t.Errorf("A start ended at the memory limit is stored as %q.", got)
	}
	if got := leadEndReason(linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT); public(got) !=
		webv1.AgentFailureReason_AGENT_FAILURE_REASON_MEMORY_LIMIT {
		t.Errorf("An agent ended at the memory limit is stored as %q.", got)
	}
}

func upperASCII(text string) string {
	out := []byte(text)
	for i, c := range out {
		if 'a' <= c && c <= 'z' {
			out[i] = c - 'a' + 'A'
		}
	}
	return string(out)
}

// TestWorkerStartIsolation checks rules 28 and 51d of part 12: a worker's start carries its
// project's read-only folders, and the selection skips Codex below "Full access" on a machine
// whose probe found neither nested nor external isolation for Codex.
func TestWorkerStartIsolation(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 32)
	lead := f.leadReport
	f.selectionDescription(t, "claude", map[string][]string{"sonnet": {"medium"}}, "sonnet")
	f.selectionDescription(t, "codex", map[string][]string{"gpt": {"medium"}}, "gpt")
	folders := []string{"~/.cargo", "/opt/tools"}
	setIsolation := func(nested ...string) {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.registry.ApplyIsolation(ctx, tx, f.connected, &linkv1.Isolation{
				Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
				NestedHarnesses: nested}, time.Now())
		})
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET read_only_folders = $2 WHERE id = $1", lead.project, folders); err != nil {
			return err
		}
		// The lead works at "Full access", so that a worker may too.
		_, err := tx.Exec(ctx, "UPDATE agents SET permission_level = $2 WHERE id = $1",
			lead.agent, int32(webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS))
		return err
	})
	start := func(harness string, level webv1.PermissionLevel) error {
		_, err := f.start(t, WorkerStart{LeadID: lead.agent, Harness: harness, Task: workerTestTask,
			Role: webv1.AgentRole_AGENT_ROLE_BUILDER, PermissionLevel: level})
		return err
	}

	setIsolation()
	if err := start("claude", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW); err != nil {
		t.Fatalf("A Claude Code worker was refused: %v", err)
	}
	if got := f.lastStart(t).GetReadOnlyFolders(); !slices.Equal(got, folders) {
		t.Errorf("The worker's start carried the folders %v, want %v.", got, folders)
	}
	if err := start("codex", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW); !errors.Is(err, errWorkerChoice) {
		t.Errorf("A Codex worker below Full access on a machine where Codex's sandbox does not nest got %v, want the refusal of the choice.", err)
	}
	if err := start("codex", webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS); err != nil {
		t.Errorf("A Codex worker at Full access was refused: %v", err)
	}
	setIsolation("codex")
	if err := start("codex", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW); err != nil {
		t.Errorf("A Codex worker below Full access on a machine where Codex's sandbox nests was refused: %v", err)
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyIsolation(ctx, tx, f.connected, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_SEATBELT, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
			CodexExternalSandbox: true}, time.Now())
	})
	if err := start("codex", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW); err != nil {
		t.Fatalf("A Codex worker under Seatbelt was refused: %v", err)
	}
	if got := f.lastStart(t).GetPermissionLevel(); got != linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW {
		t.Errorf("The worker under Seatbelt got %v, want automatic review.", got)
	}
}
