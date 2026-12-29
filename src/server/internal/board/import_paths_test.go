package board

import (
	"context"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	serverlink "github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportPathsBeforeReview(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		f.exec(`ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN branch text;
 ALTER TABLE agents ADD COLUMN worktree_path text;
 ALTER TABLE agents ADD COLUMN holds_folder boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN resume_mark text;
 CREATE TABLE requests(id text,project_id text,open boolean);
 CREATE TABLE work_recoveries(request_id text);
 CREATE TABLE agent_waiting_notices(lead_id text);
 UPDATE projects SET import_request_id='import',import_deliverables='["Record the guide"]' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 UPDATE agents SET role='team_lead',worktree_path='/team',branch='team' WHERE id='builder-1';
 UPDATE agents SET started_by_agent_id='builder-1',worktree_path='/worker',branch='worker' WHERE id='builder-2';
 INSERT INTO agents(id,project_id,machine_id,name,role,started_by_agent_id,harness,model_id,effort_id,state) VALUES
 ('reviewer-1','p1','m1','Reviewer','reviewer','builder-1','codex','gpt','high','idle')`)
		brief := func(text string) {
			t.Helper()
			for _, path := range []string{"design/", "docs/", "src/frontend/mockups/"} {
				if strings.Count(text, path) != 1 {
					t.Errorf("Expected %s once in the brief, found it %d times", path, strings.Count(text, path))
				}
			}
		}
		b := f.board
		var sprint, task string
		f.write("prepare an import", func(ctx context.Context, tx *store.Tx) error {
			first, err := b.EnterFirstPhase(ctx, tx, "p1")
			if err != nil {
				return err
			}
			brief(first.Text)
			if err = b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
				return err
			}
			open, err := b.OpeningSteps(ctx, tx, lead)
			if err != nil {
				return err
			}
			brief(open.Text)
			if err = tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1'").Scan(&sprint); err != nil {
				return err
			}
			if err = b.StartTeam(ctx, tx, lead, builder1, sprint, ""); err != nil {
				return err
			}
			team, err := TeamBrief(ctx, tx, sprint, "")
			if err != nil {
				return err
			}
			brief(team)
			advanceImport(t, b, ctx, tx, sprint, "decompose", "One guide.")
			spec := build("Guide", []string{".lgtm/repository.md"})
			spec.DoneWhen = "The guide names the entry point."
			added, err := b.AddTasks(ctx, tx, builder1, &link.AddTasksRequest{SprintId: sprint, Tasks: []*link.TaskSpec{spec}})
			if err != nil {
				return err
			}
			task = added.Tasks[0].TaskId
			advanceImport(t, b, ctx, tx, sprint, "execute", "Write the guide.")
			worker, err := Brief(ctx, tx, task)
			if err != nil {
				return err
			}
			brief(worker)
			return nil
		})
		if _, err := f.claim(builder2, &task); err != nil {
			t.Fatal(err)
		}
		start, source, head := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
		f.exec("UPDATE projects SET import_start_commit='" + start + "',import_checked_commit='" + source + "' WHERE id='p1'")
		paths := []string{"notes/a.md", "notes/b.md"}
		reply := &link.ArchitectureProbeReply{Revision: head, Compared: true, ImportCompared: true, ChangedPaths: paths, ChangedFiles: 2}
		checkout := "/worker"
		var during func()
		b.ImportHistory = func(_ context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
			probe := req.Call.GetArchitecture().GetProbe()
			if machine != "m1" || req.Call.Changes || req.Call.CheckoutPath != checkout || probe.GetImportSince() != source || probe.GetRevision() != source {
				t.Fatalf("Wrong history probe: %s %v", machine, req.Call)
			}
			if during != nil {
				during()
			}
			return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_Architecture{Architecture: &link.ArchitectureCallReply{Result: &link.ArchitectureCallReply_Probe{Probe: reply}}}}}, nil
		}
		refused := func(err error) {
			t.Helper()
			for _, want := range []string{paths[0], paths[1], "design/", "docs/", "src/frontend/mockups/", ".lgtm/repository.md", ".lgtm/tests.json", ".lgtm/studio.json", "rebuild", "later", source, "import branch", "import lead"} {
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), want) {
					t.Fatalf("Missing %q in refusal: %v", want, err)
				}
			}
		}
		// The link asks outside the write and replays the tool with the answer.
		submit := func(run func(context.Context, *store.Tx) error) error {
			t.Helper()
			_, questions := serverlink.WithQuestions(t.Context())
			try := func() error {
				_, err := call(f, func(ctx context.Context, tx *store.Tx) (struct{}, error) {
					return struct{}{}, run(questions.In(ctx), tx)
				})
				return err
			}
			if err := try(); err == nil || !questions.Open() {
				t.Fatalf("Expected a question before submission, got %v", err)
			}
			questions.Answer(t.Context())
			return try()
		}
		finish := func(commit *string) error {
			return submit(func(ctx context.Context, tx *store.Tx) error {
				_, err := b.FinishTask(ctx, tx, builder2, &link.FinishTaskRequest{TaskId: task, Commit: commit, HeadCommit: &head, TreeId: &head, Summary: "Recorded the guide.", Outcome: link.TaskOutcome_TASK_OUTCOME_COMPLETE})
				return err
			})
		}
		refused(finish(&head))
		refused(finish(nil))
		checked := source
		source = strings.Repeat("d", 40)
		f.exec("INSERT INTO import_options(project_id,refresh_base) VALUES('p1','" + source + "')")
		refused(finish(&head))
		f.exec("UPDATE import_options SET refresh_base='' WHERE project_id='p1'")
		source = checked
		if state := f.task(task); state.State != web.TaskState_TASK_STATE_CLAIMED || len(state.GetReviewTaskIds()) != 0 {
			t.Fatal(state)
		}
		reply.ChangedPaths, reply.ChangedFiles = nil, 0
		reply.Revision = start
		if err := finish(nil); err == nil {
			t.Fatal("Another commit passed.")
		}
		reply.Revision = head
		during = func() { f.exec("UPDATE projects SET import_checked_commit='' WHERE id='p1'") }
		if err := finish(&head); err == nil {
			t.Fatal("A comparison against the earlier source passed.")
		}
		during = nil
		source = start
		f.exec("UPDATE agents SET worktree_path=NULL,branch=NULL WHERE id='builder-2'")
		checkout = "/team"
		if err := finish(&head); err != nil {
			t.Fatal(err)
		}
		review := f.task(task).GetReviewTaskIds()[0]
		if _, err := f.claim("reviewer-1", &review); err != nil {
			t.Fatal(err)
		}
		f.finish("reviewer-1", &link.FinishTaskRequest{TaskId: review, Commit: &head, Outcome: link.TaskOutcome_TASK_OUTCOME_COMPLETE,
			Summary: "Checked.", Verdict: link.ReviewVerdict_REVIEW_VERDICT_PASS})
		f.write("check the team's integration", func(ctx context.Context, tx *store.Tx) error {
			advanceImport(t, b, ctx, tx, sprint, "collect", "Integrated the guide.")
			return nil
		})
		verify := func() error {
			return submit(func(ctx context.Context, tx *store.Tx) error {
				_, err := b.MoveSprint(ctx, tx, builder1, &link.MoveSprintRequest{SprintId: sprint, ToPhaseId: "verify", Output: "Checked the guide."})
				return err
			})
		}
		reply.ChangedPaths, reply.ChangedFiles = paths, 2
		refused(verify())
		reply.ChangedPaths, reply.ChangedFiles = nil, 0
		reply.ImportCompared = false
		if verify() == nil {
			t.Fatal("An incomplete comparison passed.")
		}
		reply.ImportCompared = true
		if err := verify(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestImportPathExemptions(t *testing.T) {
	t.Parallel()
	for _, outcome := range []link.TaskOutcome{link.TaskOutcome_TASK_OUTCOME_BLOCKED, link.TaskOutcome_TASK_OUTCOME_HANDOFF, link.TaskOutcome_TASK_OUTCOME_COMPLETE} {
		t.Run(outcome.String(), func(t *testing.T) {
			bothStores(t, func(t *testing.T, f *fixture) {
				task := f.add(f.plan(lead, "Inspect").SprintId, build("Inspect", nil))[0].TaskId
				if _, err := f.claim(builder1, &task); err != nil {
					t.Fatal(err)
				}
				f.exec(`ALTER TABLE agents ADD COLUMN branch text;
 ALTER TABLE agents ADD COLUMN worktree_path text;
 UPDATE projects SET import_request_id='import',import_start_commit='` + buildCommit + `' WHERE id='p1'`)
				if outcome == link.TaskOutcome_TASK_OUTCOME_COMPLETE {
					f.exec("UPDATE tasks SET read_only_boundary=true WHERE id='" + task + "'")
				}
				f.finish(builder1, &link.FinishTaskRequest{TaskId: task, Commit: &testsCommit, Outcome: outcome, Summary: "Found a file outside the allowed folders."})
			})
		})
	}
}
