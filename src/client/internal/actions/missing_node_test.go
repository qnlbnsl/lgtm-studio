package actions

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestMissingNodeNamesProgramOnRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, line, jobResult, reason string
		outcome                       linkv1.RunState
	}{
		{"runner error", `{"jobID":"check","stepID":["0"],"level":"error","msg":"Cannot find: node in PATH"}`,
			"failure", "Node.js (node) is not on the action's search path.", linkv1.RunState_RUN_STATE_FAILED},
		{"step output", `{"jobID":"check","level":"info","raw_output":true,"msg":"Cannot find: node in PATH"}`,
			"failure", "The job check errored.", linkv1.RunState_RUN_STATE_FAILED},
		{"continued", `{"jobID":"check","stepID":["0"],"level":"error","msg":"Cannot find: node in PATH"}`,
			"success", "", linkv1.RunState_RUN_STATE_PASSED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &run{id: testRunID, events: newQueue(), keyed: make(map[string]int), counts: NewCounts(t.TempDir())}
			workflow := Parse(".github/workflows/check.yml", []byte("on: workflow_dispatch\njobs:\n  check:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/local@v1\n"))
			plan, reason := c.makePlan(workflow)
			if reason != "" {
				t.Fatal(reason)
			}
			logs, err := openLogs(t.TempDir(), c.id, plan)
			if err != nil {
				t.Fatal(err)
			}
			defer logs.close()
			c.logs = logs
			c.handle([]byte(tc.line))
			c.endJob(0, tc.jobResult, false)
			end := c.finish(nil)
			if end.GetOutcome() != tc.outcome || end.GetReason() != tc.reason {
				t.Fatalf("The run ended with %v and reason %q.", end.GetOutcome(), end.GetReason())
			}
		})
	}
}
