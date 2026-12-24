package linktest

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The check T6 of sprint 7 uses the role texts of stage 2, part 10.
func TestSprintSevenRoles(t *testing.T) {
	t.Parallel()
	t.Run("StoredText", parallel(testSprintSevenRoleText))
}

// builderInstructions waits for the builder with the task and returns the instructions that its
// session received.
func (f *sprintSevenFixture) builderInstructions(t *testing.T, lead, task string) string {
	t.Helper()
	worker := f.workerWithTask(t, lead, task)
	startID, start := f.startAgentOf(t, worker.GetId())
	f.workingWorker(t, worker.GetId())
	text := sprintSevenInstructions(t, sprintSevenOpening(t, f.journal(t, startID)), start.GetInstructionsSha256())
	if text == "" {
		t.Fatal("The builder's session did not receive the instructions of its start.")
	}
	return text
}

// A saved role text reaches the next project's builders, survives a refused oversized edit, and can be
// restored. A project's run keeps the text that it began with.
func testSprintSevenRoleText(t *testing.T) {
	f := newSprintSevenFixture(t, lifecycleOptions{})
	configureGovernedLead(t, f.sprintSixFixture, false)
	files := lgtmv1connect.NewAgentFilesServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	save := func(text *string) (*webv1.SaveRoleTextResponse, error) {
		reply, err := files.SaveRoleText(t.Context(), keyed(&webv1.SaveRoleTextRequest{
			Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Text: text,
		}))
		if err != nil {
			return nil, err
		}
		return reply.Msg, nil
	}
	replacing := "Sprint seven replacing builder instructions " + newPairedID()
	reply, err := save(&replacing)
	if err != nil {
		t.Fatalf("Saving the builder text failed: %v.", err)
	}
	shipped := reply.GetRole().GetShippedText()
	if shipped == "" {
		t.Fatal("The builder has no shipped text.")
	}
	tasks := []string{"the first builder's task", "the second builder's task", "the third builder's task", "the fourth builder's task"}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		// The first lead starts three builders. The lead of the second project starts the fourth.
		if n == 0 || n == 4 {
			for index, task := range tasks {
				if (index == 3) != (n == 4) {
					continue
				}
				config.Turns = append(config.Turns, []sprintSevenAction{
					sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started-" + string(rune('1'+index)),
						Arguments: modelPolicyWorkerArguments("builder", task)}),
					sevenText("the lead started a builder"),
				})
			}
		} else {
			// Each builder keeps working, so that no notice begins a turn of the lead.
			config.Turns = [][]sprintSevenAction{{sevenText("the builder begins"), {Stall: true}}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "sprint seven stored role text goal")
	f.started(t, leadStart, "started-1")
	if text := f.builderInstructions(t, lead, tasks[0]); !strings.Contains(text, replacing) || strings.Contains(text, shipped) {
		t.Fatal("The saved text did not replace the shipped text in the next builder's session.")
	}

	oversized := strings.Repeat("x", (24<<10)+1)
	if _, err := save(&oversized); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("Saving oversized role text answered %v, want invalid_argument.", err)
	}
	f.nextBuilder(t, lead, leadStart, "started-2")
	if text := f.builderInstructions(t, lead, tasks[1]); !strings.Contains(text, replacing) || strings.Contains(text, shipped) {
		t.Fatal("The refused edit changed the text of the next builder.")
	}

	if _, err := save(nil); err != nil {
		t.Fatalf("Restoring the shipped builder text failed: %v.", err)
	}
	f.nextBuilder(t, lead, leadStart, "started-3")
	if text := f.builderInstructions(t, lead, tasks[2]); !strings.Contains(text, replacing) || strings.Contains(text, shipped) {
		t.Fatal("The restored text changed a run that had begun with the saved text.")
	}
	// The first project's four agents still hold their places.
	if _, err := f.page.SetRunnerAgentLimit(t.Context(), partThreeBKeyed(&webv1.SetRunnerAgentLimitRequest{Id: f.id, Limit: 8})); err != nil {
		t.Fatalf("Could not raise the machine's limit: %v.", err)
	}
	later, laterStart, _ := f.createLead(t, "sprint seven restored role text goal")
	f.started(t, laterStart, "started-4")
	if text := f.builderInstructions(t, later, tasks[3]); !strings.Contains(text, shipped) || strings.Contains(text, replacing) {
		t.Fatal("The restored shipped text did not reach the next project's builder.")
	}
}

// nextBuilder asks the idle lead for its next turn, which starts the next builder.
func (f *sprintSevenFixture) nextBuilder(t *testing.T, lead, leadStart, name string) {
	t.Helper()
	f.idle(t, lead)
	if _, err := f.message(t, lead, "start the next builder"); err != nil {
		t.Fatalf("The owner's message to the idle lead was refused (%s).", connect.CodeOf(err))
	}
	f.started(t, leadStart, name)
}
