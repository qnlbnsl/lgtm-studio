package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestGuardRefusalNamesCauseOnStartAndHarness(t *testing.T) {
	t.Parallel()
	const cause = "An adapter file is group-writable or world-writable."
	f := newAccountUsageFixture(t)
	requireDiagnostic := watchDiagnosticFailure(t, f)
	bound := f.rows(f.accounts(t), "claude")[0].GetAccountId()
	if err := os.Chmod(f.tools.AdapterPath, 0o770); err != nil {
		t.Fatal(err)
	}
	reply, err := f.createProject(t.Context(), newPairedID(), "Start with an adapter the guard refuses.")
	if err != nil {
		t.Fatal(err)
	}
	lead := reply.GetLeadAgentId()
	if _, start := f.startAgentOf(t, lead); start.GetAccountId() != bound {
		t.Fatal("The start did not check the bound account.")
	}
	failed := f.log.wait(t, sprintSixWait, "the guard-refused start to fail", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED
	}).GetFailure()
	if !failed.GetBeforeStart() || failed.GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_OTHER {
		t.Fatalf("The guard refusal was reported as %v.", failed)
	}
	f.waitThread(t, lead, "the adapter diagnostic on the failed start", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			note := item.GetNote()
			return note.GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED && note.GetSubject() == cause
		})
	})
	requireDiagnostic(lead, "agent_start_failed", "account_check_refused", 0)
	if logs := f.opts.Stderr.(*diagnostics); !logs.has("Agent start refused during the account check", "") {
		t.Fatal("The runner did not log the start refusal.")
	}
	waitFor(t, sprintSixWait, "the automatically refreshed harness choice to show the adapter refusal", func() bool {
		ctx, cancel := fixtureContext(t, 5*time.Second)
		defer cancel()
		watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		return watch.Receive() && slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
			return choice.GetRunnerId() == f.id && choice.GetHarness() == "claude" &&
				choice.GetFailure() == webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING &&
				choice.GetAdapterRefusal() == cause
		})
	})
}

func TestActionRunReportsMissingNode(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixtureNode(t, false, false)
	const path = ".github/workflows/missing-node.yml"
	const workflow = `name: Local JavaScript action
on: workflow_dispatch
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: ./fixture-action
        env:
          PATH: /fixture-missing-node
`
	const action = "name: Fixture\nruns:\n  using: node20\n  main: index.js\n"
	for file, content := range map[string]string{
		path: workflow, "fixture-action/action.yml": action, "fixture-action/index.js": "console.log('fixture')\n",
	} {
		full := filepath.Join(f.checkout, file)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sprintNineCommit(t, f.checkout, "Add a local action with no node on its search path")
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	run := f.run(t, &webv1.RunActionRequest{RepositoryId: f.repositoryID, Path: path})
	ended := runs.ended(t, run.GetId())
	if ended.GetState() != webv1.RunState_RUN_STATE_FAILED ||
		ended.GetReason() != "Node.js (node) is not on the action's search path." {
		t.Fatalf("The action ended with state %v and reason %q.", ended.GetState(), ended.GetReason())
	}
}
