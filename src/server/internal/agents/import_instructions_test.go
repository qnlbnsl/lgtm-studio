package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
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
	t.Parallel()
	f := newActionsFixture(t)
	setupImportInstructions(t, f)
	f.service.commands = resumeCommandFixture{f.commands}
	work := board.New(f.db, nil, workflow.NewService(f.db))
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
			i, _, err := f.service.composeStart(ctx, tx, role, "Lead", lead.project, "claude", start, "")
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
    import_extras='{"cells":[{"component":"Root","part":"IMPORT_PART_TESTS","timing":"TIMING_NOW"}],"suites":["unit"]}',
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
	t.Parallel()
	f := newWorkersFixture(t, 10)
	setupImportInstructions(t, f.actionsFixture)
	lead := f.leadReport
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='import' WHERE id=$1", lead.project)
		return err
	})
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256) SELECT id,repository_id,'define',$2 FROM projects WHERE id=$1`, lead.project, make([]byte, 32))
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
		if request.DiscoveryPart == "" {
			request.TaskID = part
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE project_stages SET phase_id='import',end_result_agreed=true"); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES('sprint',$1,(SELECT repository_id FROM projects WHERE id=$1),1,'Guide','Document the commands.',1,'build',1,1,$3,'',$2) ON CONFLICT DO NOTHING`, lead.project, make([]byte, 32), []string{}); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner,files_changed)
 VALUES($1,$2,'sprint',(SELECT count(*)+1 FROM tasks),'Commands','Read the commands.',1,$3,$3,'',1,'queued',false,$3)`, part, lead.project, []string{})
				return err
			})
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
	t.Parallel()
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
			t.Parallel()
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
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	called := 0
	f.service.LeadChanged = func(ctx context.Context, tx *store.Tx, change WorkerChange) error {
		if change.Kind != WorkerTurnEnded || change.Outcome != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			t.Fatal("hook ran for another change", change)
		}
		id := change.WorkerID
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

func sqliteImportLead(t *testing.T) (*architectureChatFixture, string) {
	t.Helper()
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

	return f, lead
}

func importTestStage(t *testing.T, f *architectureChatFixture, phase string) {
	t.Helper()
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE project_stages(project_id text,phase_id text,end_result_agreed boolean)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO project_stages SELECT id,$1,true FROM projects", phase)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteImportRegistrationUnderAsk(t *testing.T) {
	t.Parallel()
	f, lead := sqliteImportLead(t)
	importTestStage(t, f, "import")
	const ask = webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	f.service.RegisterRequestHooks(RequestHooks{WorkerLevel: func(context.Context, *store.Tx) (webv1.PermissionLevel, error) { return ask, nil }})
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE sprints (id text PRIMARY KEY, goal text);
INSERT INTO sprints VALUES
 ('archive','- [design:design/archive.fig] The original is registered and opens unchanged.'),
 ('original','- [design:design/original.pen] The source is registered.'),
 ('placeholder','- [design:*] The design record includes the existing file.'),
 ('guide','Document the commands.');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, sprint := range []string{"archive", "original", "placeholder", "guide"} {
		before := len(f.starts(t))
		err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := f.service.StartWorker(ctx, tx, f.machine, WorkerStart{
				LeadID: lead, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask, AssignmentSprintID: sprint,
			})
			return err
		})
		starts := f.starts(t)
		if err != nil || len(starts) != before+1 || starts[before].GetPermissionLevel() != linkv1.PermissionLevel(ask) {
			t.Errorf("%s should launch once under Ask, got %d starts and %v", sprint, len(starts)-before, err)
		}
	}
}

func TestSQLiteImportWorkerPermissions(t *testing.T) {
	t.Parallel()
	f, lead := sqliteImportLead(t)
	importTestStage(t, f, "define")
	setting := levelReadOnly
	f.service.RegisterRequestHooks(RequestHooks{WorkerLevel: func(context.Context, *store.Tx) (webv1.PermissionLevel, error) { return setting, nil }})
	start := func(request WorkerStart, want webv1.PermissionLevel) string {
		t.Helper()
		request.Task = workerTestTask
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
	start(WorkerStart{LeadID: lead, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, PermissionLevel: levelReadOnly}, 0)

	// The approved goal determines whether the team needs OpenPencil.
	// A caller cannot bypass that decision by changing the task text.
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE sprints (id text PRIMARY KEY, goal text);
UPDATE project_stages SET phase_id='import';
INSERT INTO sprints VALUES
 ('placeholder','- [design-edit:*] The drawing includes a new page.'),
 ('mixed','- [screen:home] The home screen opens.
- [design-edit:design/app.fig] The drawing includes the new home screen.'),
 ('drawing','Capture the interface.
- [design-edit:design/app.fig] The drawing includes all states.');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	setting = webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	team.AssignmentSprintID = "drawing"
	blockedDrawing := func() {
		t.Helper()
		before := len(f.starts(t))
		err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			request := team
			request.Task = workerTestTask
			_, err := f.service.StartWorker(ctx, tx, f.machine, request)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "OpenPencil") || !strings.Contains(err.Error(), "owner") || len(f.starts(t)) != before {
			t.Fatalf("Expected a drawing permission decision before assigning the team, got %v", err)
		}
	}
	blockedDrawing()
	team.PermissionLevel = 0
	blockedDrawing()
	team.AssignmentSprintID = "placeholder"
	blockedDrawing()
	team.AssignmentSprintID = "mixed"
	blockedDrawing()
	team.AssignmentSprintID = "drawing"
	setting = levelEdit
	team.PermissionLevel = webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	blockedDrawing()
	team.PermissionLevel = 0
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET requested_level=2,level_command_id='lower' WHERE id=$1", lead)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	blockedDrawing()
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET requested_level=NULL,level_command_id=NULL WHERE id=$1", lead)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	start(team, levelEdit)
	for _, role := range []webv1.AgentRole{webv1.AgentRole_AGENT_ROLE_BUILDER, webv1.AgentRole_AGENT_ROLE_REVIEWER} {
		before := len(f.starts(t))
		err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := f.service.StartWorker(ctx, tx, f.machine, WorkerStart{LeadID: lead, Role: role, Task: workerTestTask, PermissionLevel: levelReadOnly})
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "approved task") || len(f.starts(t)) != before {
			t.Fatalf("Expected an assignment refusal for %v, got %v", role, err)
		}
	}
}

// A board task that may only read starts its worker in an import at read only, whatever the setting
// for workers is and whether or not the lead repeats the boundary. Any other task still needs to write.
func TestImportStartsAReadOnlyTask(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, service *Service, machine, lead, project string, write func(func(context.Context, *store.Tx) error) error) {
		t.Helper()
		setting := levelAutomatic
		service.RegisterRequestHooks(RequestHooks{WorkerLevel: func(context.Context, *store.Tx) (webv1.PermissionLevel, error) { return setting, nil }})
		service.WorkerBoard = board.New(service.store, service.registry, workflow.NewService(service.store))
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='import' WHERE id=$1", project); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO project_stages(project_id,repository_id,phase_id,end_result_agreed,workflow_sha256)
 SELECT id,repository_id,'define',false,$2 FROM projects WHERE id=$1 ON CONFLICT(project_id) DO UPDATE SET phase_id='define',end_result_agreed=false`, project, make([]byte, 32)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES('sprint',$1,(SELECT repository_id FROM projects WHERE id=$1),1,'Guide','Document the commands.',1,'build',1,1,$3,'',$2)`, project, make([]byte, 32), []string{}); err != nil {
				return err
			}
			for number, id := range []string{"inspect", "edit"} {
				if _, err := tx.Exec(ctx, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner,files_changed,read_only_boundary)
 VALUES($1,$2,'sprint',$3,'Commands','Read the commands.',$4,$6,$6,'',1,'queued',false,$6,$5)`,
					id, project, number+1, int32(linkv1.TaskKind_TASK_KIND_BUILD), id == "inspect", []string{}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		start := func(task string, level webv1.PermissionLevel, repeat bool) (id string, err error) {
			request := WorkerStart{LeadID: lead, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude", InLeadCheckout: true, TaskID: task, PermissionLevel: level, ReadOnlyBoundary: repeat}
			saved := write(func(ctx context.Context, tx *store.Tx) error {
				var worker StartedWorker
				worker, err = service.StartWorker(ctx, tx, machine, request)
				id = worker.ID
				return err
			})
			if err == nil {
				err = saved
			}
			return id, err
		}
		if _, err := start("", 0, false); err == nil {
			t.Fatal("Unassigned builder started in Define")
		}
		if _, err := start("edit", 0, false); err == nil {
			t.Fatal("Builder started before approval")
		}
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE project_stages SET phase_id='import',end_result_agreed=true WHERE project_id=$1", project)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := start("", 0, false); err == nil {
			t.Fatal("Unassigned builder started after approval")
		}
		for _, setting = range []webv1.PermissionLevel{levelAutomatic, levelReadOnly} {
			for _, request := range []struct {
				level  webv1.PermissionLevel
				repeat bool
			}{{levelReadOnly, false}, {0, false}, {levelReadOnly, true}} {
				id, err := start("inspect", request.level, request.repeat)
				if err != nil {
					t.Fatalf("The task that may only read, with the level %v: %v", request.level, err)
				}
				if err := write(func(ctx context.Context, tx *store.Tx) error {
					var level int32
					if err := tx.QueryRow(ctx, "SELECT permission_level FROM agents WHERE id=$1", id).Scan(&level); err != nil {
						return err
					}
					if webv1.PermissionLevel(level) != levelReadOnly {
						t.Errorf("The worker runs at %v.", webv1.PermissionLevel(level))
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		setting = levelAutomatic
		if _, err := start("inspect", levelEdit, false); err != errWorkerLevelTooHigh {
			t.Errorf("A worker that may edit started on a task that may only read: %v", err)
		}
		if _, err := start("edit", levelReadOnly, false); err != errImportReadOnly {
			t.Errorf("A read-only worker started on a task that writes: %v", err)
		}
		// The task that a worker holds limits a later change of its level too, until the worker releases it.
		worker, err := start("inspect", 0, false)
		if err != nil {
			t.Fatal(err)
		}
		raise := func(holder *string, state string) error {
			var changed error
			if err := write(func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE tasks SET holder_agent_id=$1,state=$2 WHERE id='inspect'", holder, state); err != nil {
					return err
				}
				changed = service.setAgentLevel(ctx, tx, worker, levelEdit)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			return changed
		}
		if err := raise(&worker, "claimed"); err == nil || err.Error() != `The task "Commands" only reads, so the agent that holds it works only at the read-only level.` {
			t.Errorf("The change of the level of a worker with a task that only reads returned %v.", err)
		}
		if err := raise(nil, "queued"); err != nil {
			t.Errorf("The change of the level after the task was released returned %v.", err)
		}
		// The raise is not applied yet, and the board already counts it.
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			effective, err := EffectiveLevel(ctx, tx, worker)
			if err != nil {
				return err
			}
			highest, err := HighestLevel(ctx, tx, worker)
			if effective != levelReadOnly || highest != levelEdit {
				t.Errorf("With a raise that waits, the levels are %v and %v.", effective, highest)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		// Neither a released task nor an earlier start grants a new start in Define.
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE agents SET state='stopped',holds_folder=false WHERE id=$1", worker); err != nil {
				return err
			}
			for _, phase := range []string{"import", "define"} {
				if _, err := tx.Exec(ctx, "UPDATE project_stages SET phase_id=$1 WHERE project_id=$2", phase, project); err != nil {
					return err
				}
				if _, err := service.resumeLocked(ctx, tx, machine, worker, resumeRequest{}); err != errResumeImportWork {
					t.Errorf("Resuming a builder without an approved assignment in %s returned %v", phase, err)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// Outside an import the saved task decides the level of its worker too.
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE projects SET import_request_id=NULL WHERE id=$1", project)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if worker, err = start("inspect", 0, false); err != nil {
			t.Fatal(err)
		}
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			level, err := HighestLevel(ctx, tx, worker)
			if level != levelReadOnly {
				t.Errorf("The worker of a task that only reads starts at %v.", level)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		f := newWorkersFixture(t, 10)
		setupImportInstructions(t, f.actionsFixture)
		check(t, f.service, f.leadReport.machine, f.leadReport.agent, f.leadReport.project, func(change func(context.Context, *store.Tx) error) error {
			return f.db.Write(t.Context(), change)
		})
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		f, lead := sqliteImportLead(t)
		if err := f.db.Migrate(t.Context(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations(), settings.Migrations(), board.Migrations()); err != nil {
			t.Fatal(err)
		}
		var project string
		if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if err := f.registry.ApplyFacts(ctx, tx, f.machine, &linkv1.Facts{Os: "Linux", AgentLimit: 10}); err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT project_id FROM agents WHERE id=$1", lead).Scan(&project)
		}); err != nil {
			t.Fatal(err)
		}
		check(t, f.service, f.machine, lead, project, func(change func(context.Context, *store.Tx) error) error { return f.write(t, change) })
	})
}

func TestSQLiteImportWorkerModelPolicy(t *testing.T) {
	t.Parallel()
	f, lead := sqliteImportLead(t)
	importTestStage(t, f, "import")
	setupImportBuilderPolicy(t, f)
	request := WorkerStart{
		LeadID: lead, Role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask, AssignmentSprintID: "team",
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
		ComplexityReason: "Check one bounded import.",
	}
	start := func(r WorkerStart) (w StartedWorker, err error) {
		err = f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var e error
			w, e = f.service.StartWorker(ctx, tx, f.machine, r)
			return e
		})
		return
	}
	model, effort := "gpt-6.1-sol", "medium"
	for _, field := range []string{"harness", "model_id", "effort_id", "fallback_harnesses"} {
		exact := request
		switch field {
		case "harness":
			exact.Harness = "codex"
		case "model_id":
			exact.ModelID = &model
		case "effort_id":
			exact.EffortID = &effort
		case "fallback_harnesses":
			exact.FallbackHarnesses = []string{"claude"}
		}
		if _, err := start(exact); err != errWorkerChoice {
			t.Fatalf("Ungranted %s: %v", field, err)
		}
	}
	teamLead, err := start(request)
	if err != nil {
		t.Fatal("teamLead", err)
	}
	res := teamLead.Resolution
	report := reportLead{agent: teamLead.ID, start: teamLead.StartID}
	started := report.started(recordsID(t))
	started.ModelId, started.EffortId = &teamLead.ModelID, &teamLead.EffortID
	started.ObservedSelection = &webv1.ModelObservedSelection{ResolutionId: res.Id, Selection: res.Selection, Placement: res.Placement}
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.machine, started)
	}); err != nil {
		t.Fatal("observation", err)
	}
	request.Role = webv1.AgentRole_AGENT_ROLE_REVIEWER
	request.AssignmentSprintID = ""
	request.ReviewedSubjectID = res.AssignmentId
	request.PermissionLevel = levelReadOnly
	reviewer, err := start(request)
	if err != nil {
		t.Fatal("reviewer", err)
	}
	if res.UserModelGrantId != "" || reviewer.Resolution.UserModelGrantId != "" || res.Selection.Vendor == reviewer.Resolution.Selection.Vendor || len(f.starts(t)) != 2 {
		t.Fatal("Expected two independent launches without an owner grant")
	}
}

func setupImportPolicyMachine(t *testing.T, f *architectureChatFixture) {
	t.Helper()
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyIsolation(ctx, tx, f.machine, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"},
		}, time.Now()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO link_connections(machine_id,stream_id,generation,connected_at,last_heard_at,agent_starts_received,start_agent_policy_version)
		        VALUES($1,$2,1,clock_timestamp(),clock_timestamp(),true,1)`, f.machine, recordsID(t))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	for _, harness := range []string{"codex", "claude"} {
		choice := &webv1.HarnessChoice{Id: recordsID(t), RunnerId: f.machine, Harness: harness,
			Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{AdapterVersion: "1.0.0", SignedIn: true, Levels: []webv1.PermissionLevel{levelReadOnly, levelEdit, levelAutomatic}}}}
		savedChoiceDouble(t, f.leadRecordsFixture, choice, true, choice)

	}
}

func setupImportBuilderPolicy(t *testing.T, f *architectureChatFixture) {
	t.Helper()
	if err := f.db.Migrate(t.Context(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	setupImportPolicyMachine(t, f)
	var placements []md.Placement
	for _, option := range []struct{ harness, model string }{{"codex", "gpt-6.1-sol"}, {"claude", "claude-sonnet-5-5"}} {
		harness, model := option.harness, option.model
		placements = append(placements, md.Placement{
			MachineID: f.machine, SignInID: "local:" + f.machine + ":" + harness, CredentialRevision: 1,
			Harness: harness, RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true,
			Models: []md.AdvertisedModel{{ModelID: model, Canonical: model, Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}},
		})
	}
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "snapshot", Placements: placements}, nil
	}}))
}

func TestSQLiteImportRepairWorker(t *testing.T) {
	t.Parallel()
	f, lead := sqliteImportLead(t)
	importTestStage(t, f, "import")
	setupImportBuilderPolicy(t, f)
	level := levelReadOnly
	f.service.RegisterRequestHooks(RequestHooks{WorkerLevel: func(context.Context, *store.Tx) (webv1.PermissionLevel, error) { return level, nil }})
	commit := strings.Repeat("a", 40)
	repair := &linkv1.ImportRepairAssignment{Id: "repair", Area: "guide", Brief: "Repair the command in the guide.", Outputs: []string{"guide"}}
	pending, err := proto.Marshal(&linkv1.ImportReviewProgress{Manifest: "manifest", Commit: commit, Repairs: []*linkv1.ImportRepairAssignment{repair}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest,pending,review,problem)
 SELECT id,$1,'inputs','scope','manifest',$2,$3,'Rejected' FROM projects WHERE lead_agent_id=$4`, commit, pending, []byte("rejected"), lead); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO import_repair_workers(project_id,manifest,assignment_id,area)
 SELECT id,'manifest',$1,$2 FROM projects WHERE lead_agent_id=$3`, repair.Id, repair.Area, lead)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	request := WorkerStart{LeadID: lead, Queued: true, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, ImportRepairID: repair.Id, Task: repair.Brief, StartPoint: commit, StartPointAgent: lead,
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_DEBUGGING, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH, ComplexityReason: "Repair a rejected candidate.", RequiredCapabilities: []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE}}
	start := func(r WorkerStart) (w StartedWorker, err error) {
		err = f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var e error
			w, e = f.service.StartWorker(ctx, tx, f.machine, r)
			return e
		})
		return
	}
	if _, err := start(request); err != errImportReadOnly {
		t.Fatalf("expected read-only refusal, got %v", err)
	}
	level = levelEdit
	for _, change := range []func(*WorkerStart){
		func(r *WorkerStart) { r.ImportRepairID = "" },
		func(r *WorkerStart) { r.ImportRepairID = "wrong" },
		func(r *WorkerStart) { r.Queued = false },
		func(r *WorkerStart) { r.Task += " Other work." },
		func(r *WorkerStart) { r.StartPoint = "other" },
		func(r *WorkerStart) { r.StartPointAgent = "other" },
		func(r *WorkerStart) { r.Branch = proto.String("other") },
		func(r *WorkerStart) { r.InLeadCheckout = true },
	} {
		r := request
		change(&r)
		if _, err := start(r); err == nil {
			t.Fatal("accepted unauthorized repair", r)
		}
	}
	// A release returns only the process. The checkout still supports a queued
	// start, and the combined notice will wake the lead when the repairs end.
	for _, stopped := range []bool{true, false} {
		if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE agents SET state='idle',active_turn=NULL,idle_release='released',run_id=NULL,
 owner_stopped_start=CASE WHEN $2 THEN start_id END WHERE id=$1`, lead, stopped)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if stopped {
			if _, err := start(request); err != errImportRepair {
				t.Fatalf("owner stop did not block repair: %v", err)
			}
		}
	}
	w, err := start(request)
	if err != nil {
		t.Fatal(err)
	}
	starts := f.starts(t)
	if len(starts) != 1 || w.Resolution == nil || w.Branch == nil || *w.Branch == "" {
		t.Fatal("missing isolated launch", w, starts)
	}
	a := starts[0]
	if a.GetWorktreeStartPoint() != commit || a.GetWorktreeBranch() != *w.Branch || a.GetSharedClaimAgentId() != "" || a.GetPermissionLevel() != linkv1.PermissionLevel(levelEdit) || a.GetGoal() != repair.Brief || !a.GetImportWorker() || a.GetLaunchPolicy() == nil {
		t.Fatal("wrong repair start", a)
	}
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE import_repair_workers SET worker_id=$1,branch=$2`, w.ID, *w.Branch)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := start(request); err == nil {
		t.Fatal("launched a second worker for the same assignment")
	}
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var coordinated bool
		if err := tx.QueryRow(ctx, "SELECT "+importReviewWorker+" FROM agents a WHERE a.id=$1", w.ID).Scan(&coordinated); err != nil {
			return err
		}
		if !coordinated {
			t.Fatal("builder eligible for independent restart")
		}
		for _, tc := range []struct {
			state              string
			handedOff, waiting bool
		}{
			{"idle", false, true},
			{"idle", true, false},
			{"failed", false, false},
			{"stopped", false, false},
		} {
			if _, err := tx.Exec(ctx, "UPDATE import_repair_workers SET handed_off=$1", tc.handedOff); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE agents SET state=$2, idle_release=CASE WHEN $2='idle' THEN 'released' END,
 holds_folder=$2='idle',failure_reason=CASE WHEN $2='failed' THEN 'other' END WHERE id=$1`, lead, tc.state); err != nil {
				return err
			}
			var waiting bool
			if err := tx.QueryRow(ctx, "SELECT "+idleDuringRepairs+" FROM agents a JOIN projects p ON p.id=a.project_id WHERE a.id=$1", lead).Scan(&waiting); err != nil {
				return err
			}
			if waiting != tc.waiting {
				t.Fatalf("lead %s, handed off %t, suppressed recovery %t", tc.state, tc.handedOff, waiting)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
