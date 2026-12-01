package linktest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The check T6 of sprint 7: a role file replaces the shipped instructions.
//
// The server's settings name the replacing folder. The check sets it through the field
// RolesFolder of servertest.Options, and names the builder's file builder.md.
func TestSprintSevenRoles(t *testing.T) {
	t.Run("ReplacingFile", parallel(testSprintSevenRoleFile))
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

// T6. A builder file in the replacing folder reaches the next builder's session. An oversized
// file and a link in its place fall back to the shipped text.
func testSprintSevenRoleFile(t *testing.T) {
	roles := t.TempDir()
	if !setSprintSevenServerField(&servertest.Options{}, roles, "RolesFolder") {
		t.Fatal("servertest.Options has no text RolesFolder, so the check cannot name the replacing folder of role files.")
	}
	replacing := "Sprint seven replacing builder instructions " + newPairedID()
	oversized := "Sprint seven oversized builder instructions " + newPairedID()
	linked := "Sprint seven linked builder instructions " + newPairedID()
	builder := filepath.Join(roles, "builder.md")
	if os.WriteFile(builder, []byte(replacing+"\n"), 0o600) != nil {
		t.Fatal("Could not write the replacing builder file.")
	}
	f := newSprintSevenFixture(t, lifecycleOptions{server: func(o *servertest.Options) {
		setSprintSevenServerField(o, roles, "RolesFolder")
	}})
	tasks := []string{"the first builder's task", "the second builder's task", "the third builder's task"}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			for index, task := range tasks {
				config.Turns = append(config.Turns, []sprintSevenAction{
					sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started-" + string(rune('1'+index)),
						Arguments: sprintSevenStartArguments("builder", task, nil)}),
					sevenText("the lead started a builder"),
				})
			}
		} else {
			// Each builder keeps working, so that no notice begins a turn of the lead.
			config.Turns = [][]sprintSevenAction{{sevenText("the builder begins"), {Stall: true}}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "sprint seven role file goal")
	f.started(t, leadStart, "started-1")
	if text := f.builderInstructions(t, lead, tasks[0]); !strings.Contains(text, replacing) {
		t.Fatal("The builder file of the replacing folder did not reach the next builder's session.")
	}

	// A file of more than 24 kibibytes falls back to the shipped text.
	if os.WriteFile(builder, []byte(oversized+"\n"+strings.Repeat("x", 24<<10)+"\n"), 0o600) != nil {
		t.Fatal("Could not write the oversized builder file.")
	}
	f.nextBuilder(t, lead, leadStart, "started-2")
	if text := f.builderInstructions(t, lead, tasks[1]); strings.Contains(text, oversized) || strings.Contains(text, replacing) {
		t.Fatal("An oversized builder file did not fall back to the shipped instructions.")
	}

	// A link in the file's place falls back to the shipped text.
	target := filepath.Join(t.TempDir(), "builder.md")
	if os.WriteFile(target, []byte(linked+"\n"), 0o600) != nil || os.Remove(builder) != nil || os.Symlink(target, builder) != nil {
		t.Fatal("Could not put a link in the builder file's place.")
	}
	f.nextBuilder(t, lead, leadStart, "started-3")
	if text := f.builderInstructions(t, lead, tasks[2]); strings.Contains(text, linked) || strings.Contains(text, replacing) {
		t.Fatal("A link in the builder file's place did not fall back to the shipped instructions.")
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
