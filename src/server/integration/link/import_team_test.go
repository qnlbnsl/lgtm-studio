package linktest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// importTeam is the import of the sample application with a team that has two tasks to build.
type importTeam struct {
	*uiFixture
	team  *uiActor
	tasks []string
}

func newImportTeam(t *testing.T) *importTeam {
	t.Helper()
	requirePostgres(t)
	f := newScriptedImport(t)
	// An import changes files only in design/, the mockups and docs/, so its sample work is a document.
	if err := os.MkdirAll(filepath.Join(f.checkout, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	restAWrite(t, f.checkout, "docs/service.md", []byte("The order service.\n"))
	sprintNineCommit(t, f.checkout, "Describe the order service")
	f.scripts.plan9 = func(id string, start *pb.StartAgent, _ bool) sprintNineConfig {
		config := f.scripts.base(id, start)
		steps := []sprintNineAction{nineWhere("place")}
		for i := range 64 {
			steps = append(steps, nineCall(sprintSevenCall{ArgumentsFile: fmt.Sprintf("args%d", i), Result: fmt.Sprintf("result%d", i)}))
		}
		config.Turns = [][]sprintNineAction{steps}
		return config
	}
	lead := f.startImport()
	lead.chooseExtras()
	f.sql("UPDATE sprints SET goal='Describe how the order service starts.' WHERE id=$1", f.sprint)
	team := f.actor(lead.call("start_worker", uiArgs{
		"role": "team_lead", "sprint_id": f.sprint, "work_area": "backend", "task": "Describe the start command.",
	}).GetStartWorker().GetWorkerId())
	team.call("move_sprint", uiArgs{"sprint_id": f.sprint, "to_phase_id": "decompose", "output": "One described command."})
	team.call("add_tasks", uiArgs{"sprint_id": f.sprint, "tasks": []any{
		partThreeATask("Start guide", "build", []string{"docs/START.md"}), partThreeATask("Stop guide", "build", []string{"docs/STOP.md"})}})
	team.call("move_sprint", uiArgs{"sprint_id": f.sprint, "to_phase_id": "execute", "output": "Two files, two builders."})
	return &importTeam{uiFixture: f, team: team, tasks: scalar[[]string](t, f.db, "SELECT array_agg(id ORDER BY number) FROM tasks WHERE sprint_id=$1", f.sprint)}
}

// builder starts the builder of a task.
func (f *importTeam) builder(task string) *uiActor {
	f.t.Helper()
	f.quietMachine(f.t)
	started := f.team.call("start_worker", uiArgs{"role": "builder", "task_id": task}).GetStartWorker()
	id := started.GetWorkerId()
	if queue := started.GetQueuedStartId(); id == "" && queue != "" {
		f.quietMachine(f.t)
		waitFor(f.t, 45*time.Second, "the queued builder to get a place", func() bool {
			id = scalar[string](f.t, f.db, "SELECT coalesce(agent_id,'') FROM workflow_queued_starts WHERE id=$1", queue)
			return id != ""
		})
	}
	if id == "" {
		f.t.Fatal("builder did not start", started)
	}
	return f.actor(id)
}

// The complete candidate includes only saved work. A builder must commit changed files before returning.
func TestImportFinishNeedsCommittedWork(t *testing.T) {
	t.Parallel()
	for name, file := range map[string]string{"changed": "docs/service.md", "new": "docs/START.md"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newImportTeam(t)
			task := f.tasks[0]
			builder := f.builder(task)
			start := sprintSevenGit(t, builder.dir, "rev-parse", "HEAD")
			if tracked := sprintSevenGit(t, builder.dir, "ls-files", "--", file) != ""; tracked != (name == "changed") {
				t.Fatalf("The sample repository tracks %s: %t.", file, tracked)
			}
			restAWrite(t, builder.dir, file, []byte("Run python3 product.py.\n"))
			finish := uiArgs{"task_id": task, "outcome": "complete", "summary": "The file describes the start."}
			builder.refused("finish_task", finish, "uncommitted changes")
			// An older commit in the finish does not hide the uncommitted file.
			finish["commit"] = start
			builder.refused("finish_task", finish, "uncommitted changes")
			finished := strings.TrimSpace(sprintNineCommit(t, builder.dir, "Describe the start"))
			// Nor does it stand for the work once the checkout is clean.
			builder.refused("finish_task", finish, "which is "+finished)
			if name == "changed" {
				finish["commit"] = finished
			} else {
				delete(finish, "commit")
			}
			builder.call("finish_task", finish)
			if head := scalar[string](t, f.db, "SELECT head_commit FROM tasks WHERE id=$1", task); head != finished {
				t.Fatalf("The task recorded %s, want %s.", head, finished)
			}
			if count := scalar[int](t, f.db, "SELECT count(*) FROM tasks WHERE subject_task_id=$1", task); count != 0 {
				t.Fatalf("Finishing one import task created %d review tasks.", count)
			}
		})
	}
}

// An inspection without edits records the commit it inspected.
func TestImportFinishWithoutAChange(t *testing.T) {
	t.Parallel()
	f := newImportTeam(t)
	builder := f.builder(f.tasks[0])
	head := sprintSevenGit(t, builder.dir, "rev-parse", "HEAD")
	builder.call("finish_task", uiArgs{"task_id": f.tasks[0], "outcome": "complete", "summary": "The guide is complete already."})
	if got := scalar[string](t, f.db, "SELECT coalesce(head_commit, 'none') FROM tasks WHERE id=$1", f.tasks[0]); got != head {
		t.Fatalf("The task holds the head %s, want %s.", got, head)
	}
}

// A builder that holds a task that only reads stays read-only: the owner's change of its level is refused with
// the reason. After the finish the owner can raise it.
func TestImportReadOnlyTaskLimitsTheLevel(t *testing.T) {
	t.Parallel()
	f := newImportTeam(t)
	f.sql("UPDATE tasks SET read_only_boundary=true WHERE id=$1", f.tasks[0])
	builder := f.builder(f.tasks[0])
	id := scalar[string](t, f.db, "SELECT id FROM agents WHERE start_id=$1", builder.start)
	raise := func() error {
		_, err := f.scripts.agents.SetAgentLevel(t.Context(), partThreeBKeyed(&web.SetAgentLevelRequest{AgentId: id, Level: web.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING}))
		return err
	}
	level := func() web.PermissionLevel {
		return web.PermissionLevel(scalar[int32](t, f.db, "SELECT coalesce(requested_level, permission_level) FROM agents WHERE id=$1", id))
	}
	if err := raise(); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), `The task "Start guide" only reads`) {
		t.Fatalf("The change of the level returned %v, want a refusal that names the task.", err)
	}
	if got := level(); got != web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatalf("The builder works at %v.", got)
	}
	builder.call("finish_task", uiArgs{"task_id": f.tasks[0], "outcome": "complete", "summary": "The guide is complete."})
	f.sql("UPDATE tasks SET holder_agent_id=NULL,state='done' WHERE id=$1", f.tasks[0])
	if err := raise(); err != nil {
		t.Fatal(err)
	}
}

// A builder that may edit gets no task that only reads, neither by its own claim nor from its lead. A worker
// that the lead starts for the task gets it at read only.
func TestImportReadOnlyTaskNeedsAReadOnlyWorker(t *testing.T) {
	t.Parallel()
	f := newImportTeam(t)
	reads, edits := f.tasks[0], f.tasks[1]
	f.sql("UPDATE tasks SET read_only_boundary=true WHERE id=$1", reads)
	builder := f.builder(edits)
	builder.call("finish_task", uiArgs{"task_id": edits, "outcome": "handoff", "summary": "Another builder describes the stop."})
	holder := func() string {
		return scalar[string](t, f.db, "SELECT coalesce((SELECT a.id || ' ' || a.permission_level FROM tasks t JOIN agents a ON a.id=t.holder_agent_id WHERE t.id=$1), '')", reads)
	}
	existing := scalar[string](t, f.db, "SELECT id FROM agents WHERE start_id=$1", builder.start)
	const way = "The lead starts a worker for the task with start_worker."
	builder.refused("claim_task", uiArgs{"task_id": reads}, way)
	f.team.refused("assign_task", uiArgs{"task_id": reads, "worker_id": existing}, way)
	if got := holder(); got != "" {
		t.Fatalf("The agent %s holds the task that only reads.", got)
	}
	if level := scalar[int32](t, f.db, "SELECT permission_level FROM agents WHERE id=$1", existing); web.PermissionLevel(level) <= web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatalf("The refusal lowered the builder to %v.", web.PermissionLevel(level))
	}
	started := scalar[string](t, f.db, "SELECT id FROM agents WHERE start_id=$1", f.builder(reads).start)
	if got, want := holder(), fmt.Sprintf("%s %d", started, web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY); got != want {
		t.Fatalf("The task is held by %q, want %q.", got, want)
	}
}

// The runner cannot read the checkout of a builder of an import. The completion is refused, because its
// review would have no commit, and the builder reports the task as blocked. The finish names its files,
// because the runner itself refuses one without them (TestFinishTreeOnlyForTheHead).
func TestImportFinishInAnUnreadableCheckout(t *testing.T) {
	t.Parallel()
	f := newImportTeam(t)
	builder := f.builder(f.tasks[0])
	index := sprintSevenGit(t, builder.dir, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err := os.WriteFile(index, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	finish := uiArgs{"task_id": f.tasks[0], "outcome": "complete", "summary": "The guide describes the start.",
		"files_changed": []string{"docs/START.md"}}
	builder.refused("finish_task", finish, "could not read your checkout")
	finish["outcome"], finish["summary"] = "blocked", "Git cannot read my checkout."
	builder.call("finish_task", finish)
	if got := scalar[string](t, f.db, "SELECT state || ' ' || (SELECT count(*) FROM tasks r WHERE r.subject_task_id=t.id) FROM tasks t WHERE id=$1", f.tasks[0]); got != "blocked 0" {
		t.Fatalf("The task is %q, want blocked without a review.", got)
	}
}

// The import has no finished map, so a claim of a screen file asks the real runner whether the file existed when
// the import started. A new file needs no original, and a tracked one does.
func TestClaimOfANewScreenAsksTheRunner(t *testing.T) {
	t.Parallel()
	f := newImportTeam(t)
	head := scalar[string](t, f.db, "SELECT import_start_commit FROM projects WHERE id=$1", f.project)
	var tracked string
	for _, file := range strings.Fields(sprintSevenGit(t, f.checkout, "ls-tree", "-r", "--name-only", head, "src/detail/")) {
		if importpaths.MayDrawScreen(file) {
			tracked = file
		}
	}
	if tracked == "" {
		t.Fatal("The sample application has no screen that waits for its first change.")
	}
	builder := f.builder(f.tasks[0])
	builder.call("finish_task", uiArgs{"task_id": f.tasks[0], "outcome": "handoff", "summary": "Another builder describes the start."})
	// The team now works in a later project, after the import without a map.
	f.sql(`UPDATE projects SET kind='work',import_request_id=NULL WHERE id=$1`, f.project)
	f.sql(`INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,branch,kind,merge_target,import_start_commit,import_extras)
 SELECT '01900000-0000-7000-8000-000000000001',repository_id,folder_id,machine_id,'importer','Import','Import it.','earlier','import',merge_target,import_start_commit,import_extras FROM projects WHERE id=$1`, f.project)
	claim := uiArgs{"task_id": f.tasks[1]}
	f.sql("UPDATE tasks SET files=ARRAY[$2::text] WHERE id=$1", f.tasks[1], tracked)
	builder.refused("claim_task", claim, "must record the original sample-data page")
	f.sql("UPDATE tasks SET files=ARRAY['src/detail/BrandNew.tsx'] WHERE id=$1", f.tasks[1])
	if got := builder.call("claim_task", claim).GetClaimTask().GetTask().GetTask().GetTaskId(); got != f.tasks[1] {
		t.Fatalf("The builder holds %q.", got)
	}
}
