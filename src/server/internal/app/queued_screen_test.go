package app

import (
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

// A builder that waited for a place can need an answer of a machine about a new screen. The queue asks for
// it without the lock of the machine. The start keeps its place until the answer arrives, and the rules
// are read again then.
func TestQueuedStartAsksAboutItsScreen(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		r, repo := startImportRunner(t, w)
		account := claudeAccount
		created, err := w.web.CreateProject(t.Context(), projectRequest(&webv1.CreateProjectRequest{RunnerId: r.machine.ID, RepositoryId: repo.Id, Harness: "claude",
			Kind: webv1.ProjectKind_PROJECT_KIND_WORK, Goal: "Sort the books.", ModelId: proto.String("opus"), EffortId: proto.String("high"), SignInId: &account}, "work"))
		sqliteCheck(t, err)
		lead := r.start()
		r.started(lead, proto.String("/work/books"))
		r.write(`INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_start_commit,import_extras)
 SELECT '01900000-0000-7000-8000-000000000001',repository_id,folder_id,machine_id,'importer','Import','Import it.','import','import','main',$2,
 '{"cells":[{"component":"src","part":"IMPORT_PART_INTERFACE","timing":"TIMING_AS_YOU_GO"}]}' FROM projects WHERE id=$1`, created.Msg.ProjectId, r.head)

		// answers holds the object of each file at the starting commit. The checkout lacks the commit without
		// one. A file on hold waits for the test.
		var mu sync.Mutex
		answers := map[string]string{"src/Second.tsx": "", "src/Cancelled.tsx": "", "src/Tracked.tsx": strings.Repeat("b", 40)}
		hold, asked := map[string]chan struct{}{}, make(chan string)
		set := func(file, object string) { mu.Lock(); defer mu.Unlock(); answers[file] = object }
		r.objects = func(question *linkv1.ResolveObjects) *linkv1.CallReply {
			found := &linkv1.ResolvedObjects{}
			for _, file := range question.Paths {
				mu.Lock()
				release := hold[file]
				mu.Unlock()
				if release != nil {
					asked <- file
					<-release
				}
				mu.Lock()
				object, known := answers[file]
				mu.Unlock()
				if !known {
					return &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: "The commit does not exist."}}}
				}
				found.Objects = append(found.Objects, object)
			}
			return &linkv1.CallReply{Result: &linkv1.CallReply_ResolveObjects{ResolveObjects: found}}
		}
		// during runs while the question about a file waits for its answer.
		during := func(file string, before, then func()) {
			t.Helper()
			release := make(chan struct{})
			mu.Lock()
			hold[file] = release
			mu.Unlock()
			before()
			select {
			case <-asked:
			case <-time.After(testtime.Wait(t, 20*time.Second)):
				t.Fatalf("Nobody asks about %s.", file)
			}
			then()
			mu.Lock()
			delete(hold, file)
			mu.Unlock()
			close(release)
		}

		r.write("UPDATE project_stages SET phase_id='running',end_result_agreed=true,screens_change=false WHERE project_id=$1", created.Msg.ProjectId)
		plan := r.tool(lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_PlanSprint{PlanSprint: &linkv1.PlanSprintRequest{Name: "Books", Goal: "Show the books."}}})
		files := []string{"src/First.tsx", "src/plain.go", "src/Second.tsx", "src/other.go", "src/Cancelled.tsx", "src/Tracked.tsx"}
		var specs []*linkv1.TaskSpec
		for _, file := range files {
			specs = append(specs, &linkv1.TaskSpec{Title: file, Brief: "Build it.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Files: []string{file},
				Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "It is one file."})
		}
		added := r.tool(lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AddTasks{AddTasks: &linkv1.AddTasksRequest{SprintId: plan.GetPlanSprint().GetSprintId(), Tasks: specs}}}).GetAddTasks().GetTasks()
		if len(added) != len(files) {
			t.Fatalf("The lead added %v after %v.", added, plan)
		}
		limit := func(agents uint32) {
			t.Helper()
			r.event(&linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Fixture", Cores: 8, AgentLimit: agents, Isolation: &linkv1.Isolation{
				Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"}}}}})
		}
		// queue asks for a builder while the machine has no room.
		queue := func(i int) string {
			t.Helper()
			reply := r.tool(lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: &linkv1.StartWorkerRequest{
				Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, TaskId: &added[i].TaskId}}})
			id := reply.GetStartWorker().GetQueuedStartId()
			if id == "" {
				t.Fatalf("The start for %s does not wait: %v", files[i], reply)
			}
			return id
		}
		reaches := func(id, want string) {
			t.Helper()
			deadline := time.Now().Add(testtime.Wait(t, 20*time.Second))
			for {
				var got string
				r.read("SELECT state || ' ' || reason FROM workflow_queued_starts WHERE id=$1", []any{id}, &got)
				if strings.HasPrefix(got, strings.Fields(want)[0]) && strings.Contains(got, strings.Join(strings.Fields(want)[1:], " ")) {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("The waiting start is %q, want %q.", got, want)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		builderOf := func(command *linkv1.Command) (task string) {
			t.Helper()
			r.read("SELECT title FROM tasks WHERE holder_agent_id=$1", []any{command.GetStartAgent().AgentId}, &task)
			r.started(command, proto.String("/work/"+command.Id))
			return task
		}

		begins := func(file string) {
			t.Helper()
			if got := builderOf(r.start()); got != file {
				t.Fatalf("The builder of %s started, want that of %s.", got, file)
			}
		}
		up := func() {
			t.Helper()
			r.write("UPDATE link_connections SET resource_window=8,worker_cores=16,load_at=clock_timestamp(),cpu_percent=10,memory_percent=20,disk_pressure_percent=0 WHERE machine_id=$1", r.machine.ID)
			limit(8)
		}

		// Without an answer the start waits with the reason. It holds back no other start.
		limit(1)
		set(files[0], "")
		first, plain := queue(0), queue(1)
		mu.Lock()
		delete(answers, files[0])
		mu.Unlock()
		up()
		reaches(first, "waiting The commit does not exist.")
		reaches(plain, "started")
		begins(files[1])
		// The question holds no lock, so the machine can report meanwhile.
		during(files[0], func() {}, func() { up(); set(files[0], "") })
		reaches(first, "started")
		begins(files[0])

		// A younger start of the same place keeps behind the one that asks.
		limit(1)
		second, other := queue(2), queue(3)
		during(files[2], up, func() { up(); reaches(other, "waiting") })
		reaches(second, "started")
		reaches(other, "started")
		begins(files[2])
		begins(files[3])

		// A start that ends during its question does not begin after it.
		limit(1)
		cancelled := queue(4)
		during(files[4], up, func() { r.write("UPDATE workflow_queued_starts SET state='cancelled' WHERE id=$1", cancelled) })
		// A tracked screen without its original is refused, and the lead hears why.
		limit(1)
		set(files[5], "")
		tracked := queue(5)
		set(files[5], strings.Repeat("b", 40))
		up()
		reaches(tracked, "refused Before editing")
		reaches(cancelled, "cancelled")
		var held int
		r.read("SELECT count(*) FROM tasks WHERE holder_agent_id IS NOT NULL", nil, &held)
		if held != 4 {
			t.Errorf("%d tasks are held, want 4.", held)
		}
	})
}
