package teams_test

import (
	"context"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
)

// fallbackWorkers answers a start on the harness that the test sets, as the Agents part answers
// when usage sent the worker to a fallback.
type fallbackWorkers struct {
	fakeWorkers
	harness string
}

func (f *fallbackWorkers) StartWorker(_ context.Context, _ *store.Tx, _ string, request agents.WorkerStart) (agents.StartedWorker, error) {
	f.starts = append(f.starts, request)
	return agents.StartedWorker{ID: testWorker, Name: "Builder 1", Harness: f.harness, ModelID: "gpt-6.2-sol", EffortID: "high"}, nil
}

// start_worker passes the lead's ordered fallbacks to the Agents part and names the harness that the
// worker starts on. A retry of the call returns the stored choice, even when the next choice would
// differ. A failed start for a changed account has a fixed sentence.
func TestToolStartWorkerFallbacks(t *testing.T) {
	t.Parallel()
	workers := &fallbackWorkers{harness: "codex"}
	f := newToolsFixture(t, "teams_usage_fallbacks", workers)
	call := toolCall(testStart, "0190a000-0000-7000-8000-000000000301", &linkv1.StartWorkerRequest{
		Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Task: "Build the parser.", Harness: "claude",
		FallbackHarnesses: []string{"codex"},
	})
	reply, err := f.call(t, call)
	if err != nil || reply.GetStartWorker().GetHarness() != "codex" || reply.GetStartWorker().GetModelId() != "gpt-6.2-sol" {
		t.Fatalf("start_worker returned %v, %v; want the fallback harness.", reply, err)
	}
	if len(workers.starts) != 1 || workers.starts[0].Harness != "claude" ||
		!slices.Equal(workers.starts[0].FallbackHarnesses, []string{"codex"}) {
		t.Fatalf("The Agents part received %+v; want claude with the fallback codex.", workers.starts)
	}

	workers.harness = "claude"
	again, err := f.call(t, call)
	if err != nil || again.GetStartWorker().GetHarness() != "codex" || len(workers.starts) != 1 {
		t.Fatalf("The retry returned %v, %v after %d starts; want the stored choice on codex.", again, err, len(workers.starts))
	}

	if sentence := teams.FailureSentence("account_changed"); sentence == teams.FailureSentence("") {
		t.Fatalf("A start for a changed account has the general sentence %q.", sentence)
	}
}
