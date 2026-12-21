package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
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
	// Approval checks outstanding scope questions. Requests itself imports Agents.
	requests := store.Migrations{Part: "requests", Files: os.DirFS("../requests/migrations")}
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), roles.Migrations(), agentfiles.Migrations(), workflow.Migrations(), board.Migrations(), requests),
		"migrate agent roles, board and requests")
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
		if _, err := tx.Exec(ctx, `UPDATE projects SET kind='import',branch='lgtm-studio-import',merge_target='main',
    import_request_id='request',import_deliverables='["Document products"]',import_start_commit=$2,goal=$3,
    import_extras='{"path":"PATH_CHOOSE_NOW","cells":[{"component":"Root","part":"IMPORT_PART_TESTS","selected":true}],"suites":["unit"]}',
    import_scope_ready=true WHERE id=$1`, lead.project, strings.Repeat("a", 40), original); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_options(project_id,testing,run_id) VALUES($1,'baseline','saved-run')", lead.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part,state,detail,single_product) VALUES($1,'products','reported','Selected products · Studio',true)", lead.project); err != nil {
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
		want, reject := "read-only import explorer for "+part, "finish_task"
		switch part {
		case "test_writer":
			request.Role = webv1.AgentRole_AGENT_ROLE_TEST_WRITER
			want, reject = "Do not write or run test suites", "You write the tests"
		case "board_builder":
			want, reject = "You write the code", "read-only import explorer"
		default:
			request.Role = webv1.AgentRole_AGENT_ROLE_EXPLORER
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
		if got := f.record(t, worker.ID); got.GetRole() != request.Role {
			t.Fatalf("watch reported %s, want %s", got.GetRole(), request.Role)
		}
		tools := linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
		if request.DiscoveryPart != "" {
			tools = linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED
			if !strings.HasPrefix(worker.Name, "Explorer ") || start.PermissionLevel != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY || worker.Branch != nil || start.MapTools {
				t.Fatal("wrong explorer identity or access", worker.Name)
			}
		}
		if !bytes.Equal(hash[:], start.InstructionsSha256) || !strings.Contains(text, want) || strings.Contains(text, reject) || start.ImportLead || start.ImportWorker != (request.DiscoveryPart == "") || start.ToolSet != tools {
			t.Fatal("wrong worker instruction or tool set", part, text)
		}
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			if request.DiscoveryPart != "" {
				if _, err := CheckArchitectureTool(ctx, tx, lead.machine, worker.ID, false); err != errExplorerTools {
					t.Fatalf("unexpected tool access: %v", err)
				}
				if err := f.service.setAgentLevel(ctx, tx, worker.ID, webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW); err != errExplorerLevel {
					t.Fatalf("unexpected permission change result: %v", err)
				}
				if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part,worker_id) VALUES($1,$2,$3)", lead.project, part, worker.ID); err != nil {
					return err
				}
			}
			resumed, _, err := f.service.composeResumeInstructions(ctx, tx, worker.ID, lead.project, "claude", start)
			if err == nil && (resumed.Text != text || resumed.Role != request.Role) {
				t.Fatal("changed assignment on resume", part)
			}
			return err
		})
	}
}

func TestExplorerRejectsOtherAssignments(t *testing.T) {
	// Invalid classifications must be refused before model selection or any database write.
	for name, edit := range map[string]func(*WorkerStart){
		"builder discovery": func(r *WorkerStart) { r.Role = webv1.AgentRole_AGENT_ROLE_BUILDER },
		"no discovery":      func(r *WorkerStart) { r.DiscoveryPart = "" },
		"invalid discovery": func(r *WorkerStart) { r.DiscoveryPart = "architecture" },
		"write permission":  func(r *WorkerStart) { r.PermissionLevel = webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW },
		"unbounded":         func(r *WorkerStart) { r.ReadOnlyBoundary = false },
		"write capability": func(r *WorkerStart) {
			r.RequiredCapabilities = append(r.RequiredCapabilities, webv1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE)
		},
		"missing capability": func(r *WorkerStart) { r.RequiredCapabilities = nil },
		"branch":             func(r *WorkerStart) { r.Branch = new(string) },
		"worktree":           func(r *WorkerStart) { r.InLeadCheckout = false },
		"board task":         func(r *WorkerStart) { r.TaskID = "task" },
		"review":             func(r *WorkerStart) { r.ReviewedSubjectID = "review" },
	} {
		t.Run(name, func(t *testing.T) {
			r := WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_EXPLORER, DiscoveryPart: "products", PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
				ReadOnlyBoundary: true, InLeadCheckout: true, Task: "Read tracked paths.", RequiredCapabilities: []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING}}
			edit(&r)
			if _, err := new(Service).startWorker(t.Context(), nil, "machine", r); err != errExplorerAssignment {
				t.Fatal(err)
			}
		})
	}
}

func TestDirectImportTurnEndReachesContinuation(t *testing.T) {
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	called := 0
	f.service.ContinueImport = func(ctx context.Context, tx *store.Tx, id string) error {
		called++
		var idle bool
		if err := tx.QueryRow(ctx, "SELECT state='idle' AND started_by_agent_id IS NULL FROM agents WHERE id=$1", id).Scan(&idle); err != nil {
			return err
		}
		if id != lead.agent || !idle {
			t.Fatal("hook ran for the wrong lead or before idle")
		}
		return nil
	}
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if called != 1 {
		t.Fatalf("got %d continuation calls", called)
	}
}

func TestSQLiteImportWorkerPermissions(t *testing.T) {
	f := newArchitectureChatFixture(t)
	lead := f.seedCountLead(t, f.machine, "working", true)
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES('repo','Catalog','main',true)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES('folder','repo',$1,'/work/catalog')", f.machine); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id)
 SELECT project_id,'repo','folder',machine_id,id,'Catalog','Import the guide','import','import','main','request' FROM agents WHERE id=$1`, lead)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	setting := levelReadOnly
	f.service.RegisterRequestHooks(RequestHooks{WorkerLevel: func(context.Context, *store.Tx) (webv1.PermissionLevel, error) { return setting, nil }})
	start := func(request WorkerStart, want webv1.PermissionLevel) string {
		t.Helper()
		request.Harness, request.Task = "claude", workerTestTask
		before := len(f.starts(t))
		var worker StartedWorker
		err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			worker, err = f.service.StartWorker(ctx, tx, f.machine, request)
			return err
		})
		starts := f.starts(t)
		if want == 0 {
			if refusal, ok := err.(*WorkerRefusal); !ok || !strings.Contains(refusal.Sentence, "read-only") || len(starts) != before {
				t.Fatalf("Expected a read-only refusal before launch, got %v and %d starts", err, len(starts)-before)
			}
			return ""
		}
		if err != nil || len(starts) != before+1 || starts[before].GetPermissionLevel() != linkv1.PermissionLevel(want) {
			t.Fatalf("Expected one launch at %v, got %v and %v", want, starts, err)
		}
		return worker.ID
	}
	team := WorkerStart{LeadID: lead, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD}
	start(team, 0)
	team.PermissionLevel = levelEdit
	start(team, 0)
	start(WorkerStart{LeadID: lead, Role: webv1.AgentRole_AGENT_ROLE_EXPLORER, InLeadCheckout: true, PermissionLevel: levelReadOnly,
		ReadOnlyBoundary: true, DiscoveryPart: "products", RequiredCapabilities: []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING}}, levelReadOnly)
	start(WorkerStart{LeadID: lead, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, PermissionLevel: levelReadOnly}, levelReadOnly)

	setting = levelEdit
	team.PermissionLevel = 0
	id := start(team, levelEdit)
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET state='working',active_turn=1,worktree_path='/work/team' WHERE id=$1", id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	builder := WorkerStart{LeadID: id, Role: webv1.AgentRole_AGENT_ROLE_BUILDER}
	setting = levelReadOnly
	start(builder, 0)
	scout := builder
	scout.ReadOnlyBoundary = true
	scout.RequiredCapabilities = []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING}
	start(scout, levelReadOnly)
	scout.TaskID = "build"
	start(scout, 0)
	setting = levelAutomatic
	start(builder, levelEdit)
	builder.PermissionLevel = levelReadOnly
	start(builder, 0)
	// A pending lowering already limits the team's new workers.
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET requested_level=1,level_command_id='lower' WHERE id=$1", id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	builder.PermissionLevel = 0
	start(builder, 0)
}
