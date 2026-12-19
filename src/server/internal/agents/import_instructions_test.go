package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func setupImportInstructions(t *testing.T, f *actionsFixture) {
	t.Helper()
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), roles.Migrations(), agentfiles.Migrations(), workflow.Migrations(), board.Migrations()),
		"migrate agent roles and board")
	library := &roles.Library{}
	library.UseStartSetup(agentfiles.Starts{Record: link.RecordStartFiles})
	f.service.SetRoles(library)
}

func TestImportLeadMissingSessionKeepsApprovedWork(t *testing.T) {
	f := newActionsFixture(t)
	setupImportInstructions(t, f)
	f.service.commands = resumeCommandFixture{f.commands}
	work := board.New(f.db, nil, workflow.NewService(f.db, workflow.New("", nil)))
	f.service.SetOpeningSteps(work.OpeningSteps)
	lead := f.lead(t, f.connected, "failed", false)
	f.signedInChoice(t, lead)
	const role = webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD
	const original = "Begin Define. Start discovery workers."
	ordinary := "Use plan_sprint for this ordinary project."
	var sprint string
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if err := roles.SaveText(ctx, tx, role, &ordinary); err != nil {
			return err
		}
		for _, importing := range []bool{false, true} {
			start := &linkv1.StartAgent{AgentId: lead.agent, ImportLead: importing}
			i, _, err := f.service.composeStart(ctx, tx, role, "Lead", lead.project, "claude", start)
			if err != nil {
				return err
			}
			if strings.Contains(i.Text, ordinary) == importing || strings.Contains(i.Text, "# Repository import lead") != importing {
				t.Fatalf("wrong lead instructions for import=%t", importing)
			}
			if importing {
				if err := i.Save(ctx, tx, lead.machine, lead.agent, lead.start); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET failure_reason='session_missing',failure_before_start=true WHERE id=$1", lead.agent); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_request_id='request',import_deliverables='["Document products"]',import_start_commit=$2,goal=$3 WHERE id=$1`, lead.project, strings.Repeat("a", 40), original); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_options(project_id,testing,run_id) VALUES($1,'baseline','saved-run')", lead.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part,state,detail) VALUES($1,'products','reported','Selected products · Studio')", lead.project); err != nil {
			return err
		}
		if _, err := work.EnterFirstPhase(ctx, tx, lead.project); err != nil {
			return err
		}
		if err := work.AgreeEndResult(ctx, tx, lead.project, 1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id=$1 AND phase_id='queued'", lead.project).Scan(&sprint); err != nil {
			return err
		}
		_, err := f.service.resumeAgent(ctx, tx, lead.agent, "")
		return err
	})
	start := f.resumeStarts(t, lead.machine)[0].GetStartAgent()
	if start.GetResumeSessionId() != "" || !start.ImportLead || strings.Contains(start.Goal, original) || strings.Contains(start.Goal, "Begin Define") {
		t.Fatal(start.Goal)
	}
	for _, want := range []string{"sprint_id=" + sprint, "Selected products · Studio", "Reuse baseline run saved-run", "The project is in Import."} {
		if !strings.Contains(start.Goal, want) {
			t.Fatalf("missing %q in %s", want, start.Goal)
		}
	}
	text := storetest.Scalar[string](t, f.observer, "SELECT text FROM role_instructions WHERE agent_id=$1", lead.agent)
	if !strings.Contains(text, "# Repository import lead") || strings.Contains(text, ordinary) {
		t.Fatal("ordinary lead template replaced the import role after resume")
	}
}

func TestImportWorkerStartsAndResumes(t *testing.T) {
	f := newWorkersFixture(t, 10)
	setupImportInstructions(t, f.actionsFixture)
	lead := f.leadReport
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='import' WHERE id=$1", lead.project)
		return err
	})
	for _, part := range []string{"products", "dependencies", "interface", "tests", "test_writer", "board_builder"} {
		request := WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: "Report your findings.", Harness: "claude", InLeadCheckout: true}
		want, reject := "read-only import scout for "+part, "finish_task"
		switch part {
		case "test_writer":
			request.Role = webv1.AgentRole_AGENT_ROLE_TEST_WRITER
			want, reject = "Do not write or run test suites", "You write the tests"
		case "board_builder":
			want, reject = "You write the code", "read-only import scout"
		default:
			request.DiscoveryPart = part
			request.PermissionLevel = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
			request.ReadOnlyBoundary = true
			request.RequiredCapabilities = []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING}
		}
		worker, err := f.start(t, request)
		if err != nil {
			t.Fatal(part, err)
		}
		start := f.lastStart(t)
		text := storetest.Scalar[string](t, f.observer, "SELECT text FROM role_instructions WHERE agent_id=$1", worker.ID)
		hash := sha256.Sum256([]byte(text))
		if !bytes.Equal(hash[:], start.InstructionsSha256) || !strings.Contains(text, want) || strings.Contains(text, reject) || start.ImportLead || start.ToolSet != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
			t.Fatal("wrong worker instruction or tool set", part, text)
		}
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			if request.DiscoveryPart != "" {
				if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part,worker_id) VALUES($1,$2,$3)", lead.project, part, worker.ID); err != nil {
					return err
				}
			}
			resumed, _, err := f.service.composeResumeInstructions(ctx, tx, worker.ID, lead.project, "claude", start)
			if err == nil && resumed.Text != text {
				t.Fatal("changed assignment on resume", part)
			}
			return err
		})
	}
}
