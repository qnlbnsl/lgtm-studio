package board

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestImportWorkersAndCompleteness(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"missing", "browser", "outage", "preview-failed", "scoped", "progress", "unavailable", "library", "shared"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			testImportInventory(t, newFixture(t), scenario)
		})
	}
}

func TestSQLiteImportTaskReviewsThroughVerification(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "automatic")
}

func TestSQLiteReviewBrowserOutage(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "outage")
}

func TestSQLiteUnavailableVerification(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "unavailable")
}

func TestSQLiteSharedScreenProgress(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "shared")
}

func TestSQLiteImportReviewProgress(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "progress")
}

type frameReview struct{ ImportRound }

func (r *frameReview) RecordImportRound(_ context.Context, _ *store.Tx, round ImportRound) (string, error) {
	r.ImportRound = round
	return "", nil
}

func TestBlockedFrameReview(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { testImportInventory(t, personalWorkflow(t), "frame") })
	t.Run("PostgreSQL", func(t *testing.T) { testImportInventory(t, newFixture(t), "frame") })
}

func testImportInventory(t *testing.T, f *fixture, scenario string) {
	b := f.board
	goal, inventory := "- [screens:2] Save both pages.", "Screens: home, settings"
	if scenario == "library" {
		goal, inventory = libraryGoal, "Screens: none\nComponents: home, settings"
	}
	if scenario == "shared" {
		goal = "Import apps/web and packages/buttons.\n- [screen:home] Home opens.\n- [components:linked] The controls work.\n" + libraryGoal
		inventory = "Screens: home\nScreen path: home = apps/web\nScreen path: home = packages/buttons\nComponents: button"
	}
	var id string
	var tasks []string
	f.write("split the import", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
 CREATE TABLE agent_waiting_notices(lead_id text);
 CREATE TABLE requests(id text,project_id text,open boolean);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 UPDATE projects SET import_request_id='import',import_deliverables='["Record workspace pages"]' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 UPDATE agents SET role='team_lead' WHERE id='builder-1';
 UPDATE agents SET started_by_agent_id='builder-1' WHERE id='builder-2';
 INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES
 ('builder-3','p1','m1','Third builder','builder','builder-1','claude-code','sonnet','medium','idle'),
 ('reviewer-1','p1','m1','Task reviewer','reviewer','builder-1','codex','gpt','high','idle'),
 ('reviewer-2','p1','m1','Import reviewer','reviewer','lead-1','codex','gpt','high','idle');
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);`)
		if err != nil {
			return err
		}
		if scenario == "library" {
			if _, err := tx.Exec(ctx, `UPDATE projects SET import_deliverables='["Record sample-data mockups"]' WHERE id='p1'`); err != nil {
				return err
			}
		}
		if scenario == "shared" {
			if _, err := tx.Exec(ctx, `
 ALTER TABLE agents ADD COLUMN branch text;
 ALTER TABLE agents ADD COLUMN holds_folder boolean DEFAULT false;
 UPDATE projects SET import_extras='{"cells":[
 {"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
 {"component":"packages/buttons","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"}]}' WHERE id='p1'`); err != nil {
				return err
			}
		}
		if _, err = b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		draft, err := b.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{
			Statements: []*linkv1.StatementSpec{{Number: proto.Uint32(1), Text: goal}},
		})
		if err != nil {
			return err
		}
		if err = b.AgreeEndResult(ctx, tx, "p1", draft.Revision); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1' AND goal=$1", goal).Scan(&id); err != nil {
			return err
		}
		if err = b.StartTeam(ctx, tx, lead, builder1, id, ""); err != nil {
			return err
		}
		move := func(to, text string) error {
			_, e := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: to, Output: text})
			return e
		}
		if err = move("decompose", "Screens: home, home"); err == nil {
			t.Fatal("duplicate inventory accepted")
		}
		if scenario == "shared" {
			brief, err := TeamBrief(ctx, tx, id, "")
			if err != nil || !strings.Contains(brief, "Screen path: home, settings = apps/web") {
				t.Fatal("missing selected path instructions", err)
			}
			if move("decompose", "Screens: home\nComponents: button") == nil {
				t.Fatal("accepted a screen without any selected path")
			}
		}
		advanceImport(t, b, ctx, tx, id, "decompose", inventory)
		if scenario == "shared" {
			checkSharedProgress(t, ctx, tx, id, 0, 0, false)
		}
		if err = move("execute", "I will handle this myself."); err == nil {
			t.Fatal("unexplained solo work")
		}
		if err = move("verify", "Already done."); err == nil {
			t.Fatal("skipped task split")
		}
		names := []string{"home", "settings"}
		if scenario == "shared" {
			names[1] = "button"
		}
		for _, name := range names {
			spec := build(name, []string{name + ".html"})
			spec.DoneWhen = "The " + name + " page responds."
			result, err := b.AddTasks(ctx, tx, builder1, &linkv1.AddTasksRequest{SprintId: id, Tasks: []*linkv1.TaskSpec{spec}})
			if err != nil {
				return err
			}
			tasks = append(tasks, result.Tasks[0].TaskId)
			if len(tasks) == 1 && move("execute", "Only one task.") == nil {
				t.Fatal("one task for multiple screens")
			}
		}
		advanceImport(t, b, ctx, tx, id, "execute", "Two workers, one per page.")
		return nil
	})
	for i, worker := range []string{"builder-2", "builder-3"} {
		if _, err := f.claim(worker, &tasks[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i, worker := range []string{"builder-2", "builder-3"} {
		f.finish(worker, &linkv1.FinishTaskRequest{TaskId: tasks[i], Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Opened the page and clicked its control."})
		f.passReview(tasks[i])
	}
	f.write("check the integrated inventory", func(ctx context.Context, tx *store.Tx) error {
		var posts int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM posts WHERE task_id IS NOT NULL").Scan(&posts); err != nil || posts != 8 {
			t.Fatal("missing task channel activity", posts, err)
		}
		advanceImport(t, b, ctx, tx, id, "collect", "Integrated both pages.")
		advanceImport(t, b, ctx, tx, id, "verify", "Checked both states.")
		second := "other"
		if scenario != "missing" {
			second = "settings"
		}
		record := &linkv1.RecordMocksRequest{Screens: []*linkv1.MockScreenRecord{{Id: "home", Path: "home.html"}, {Id: second, Path: "other.html"}}}
		if scenario == "frame" {
			record.Screens[0].States = []*linkv1.MockStateRecord{{Name: "Plan", Path: "plan.html"}}
		}
		if scenario == "library" {
			record.Screens = nil
			for _, key := range []string{"home", "settings"} {
				record.Components = append(record.Components, &linkv1.MockComponentRecord{Id: key, Name: key, SourcePath: "kit/src/" + key + ".tsx", DemoPath: "samples/" + key + ".html"})
			}
		} else if scenario == "shared" {
			record.Screens = []*linkv1.MockScreenRecord{{Id: "home", Path: "design/mockups/home.html"}}
			record.Components = []*linkv1.MockComponentRecord{
				{Id: "header", SourcePath: "apps/web/header/view.ts", DemoPath: "samples/header.html", ScreenIds: []string{"home"}},
				{Id: "button", SourcePath: "packages/buttons/src/button.ts", DemoPath: "samples/button.html", ScreenIds: []string{"home"}},
			}
		} else if scenario == "automatic" || scenario == "progress" {
			record.Screens[0].Path = "design/mockups/home.html"
			record.Components = []*linkv1.MockComponentRecord{
				{Id: "header", SourcePath: "apps/web/header/view.ts", ScreenIds: []string{"home"}},
				{Id: "buttons", SourcePath: "apps/web/buttons/view.ts", ScreenIds: []string{"home", "settings"}},
			}
		}
		pages, err := proto.Marshal(record)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES ('project:p1',1,$1)", pages); err != nil {
			return err
		}
		if scenario == "scoped" {
			// A combined inventory protects the other team's pages. It must
			// not require this reviewer to repeat the other team's browser work.
			if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 SELECT 'peer',project_id,repository_id,2,'Peer','- [screen:settings] Settings.',priority,phase_id,lane,rank+1,depends_on,plan,workflow_sha256 FROM sprints WHERE id=$1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal=$2 WHERE id=$1", id, "- [screens:2] Keep both.\n- [screen:home] Verify home."); err != nil {
				return err
			}
		}
		r, err := PrepareImportReview(ctx, tx, lead, builder1)
		if err != nil || !strings.Contains(r.Brief, inventory) || strings.Count(r.Brief, "verified by review task") != 2 {
			t.Fatal("missing inventory", err)
		}
		if err := r.Bind(ctx, tx, "reviewer-2"); err != nil {
			return err
		}
		check := acceptance.Checks("sprint/"+id, goal, "")[0]
		verdict := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Both pages open."}],"findings":[]}`, check.Id)
		if scenario == "frame" {
			review := &frameReview{}
			b.SetImportRounds(review)
			if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES
 ($1,$2,$3,1,'screen:home','','desktop','reviewer-2',$4,$5,'viewed'),
 ($1,$2,$3,1,'screen:settings','','desktop','reviewer-2',$4,$5,'viewed'),
 ($1,$2,$3,1,'screen:home','Plan','desktop','reviewer-2',$4,$5,'blocked:2:interactive')`, id, r.Submission, r.Scope[:], []byte("x"), SweepAction()); err != nil {
				return err
			}
			gap, _, err := browserGap(ctx, tx, "p1", id, r.Submission, r.Scope[:], []*acceptance.Check{check})
			if err != nil || !strings.Contains(gap, "working interaction") {
				t.Fatal("a blocked frame excused a missing click", gap, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES
 ($1,$2,$3,1,'screen:home','Plan','desktop','reviewer-2',$4,$5,'blocked:2:changed')`, id, r.Submission, r.Scope[:], []byte("x"), []byte("b")); err != nil {
				return err
			}
			if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil {
				return err
			}
			if !review.Pass || len(review.Findings) != 1 || !strings.Contains(review.Findings[0].Text, "Plan") || !strings.Contains(review.Findings[0].Text, "frame 2") {
				t.Fatal("missing frame limitation", review.ImportRound)
			}
			var phase string
			if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil || phase != "done" {
				t.Fatal(phase, err)
			}
			return nil
		}
		if scenario == "scoped" {
			checks := acceptance.Checks("sprint/"+id, "- [screens:2] Keep both.\n- [screen:home] Verify home.", "")
			allClicks := acceptance.Checks("sprint/"+id, "- [screens:2] Click through every screen.\n- [screen:home] Verify home.", "")
			assigned, err := assignedScreens(ctx, tx, "p1", id, "Screens: home, settings", allClicks)
			if err != nil || !assigned["settings"] {
				t.Error("a combined interaction check lost the peer screen", err)
			}
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal='Other work' WHERE id='peer'"); err != nil {
				return err
			}
			reassigned, err := importSnapshot(ctx, tx, "p1", id, checks, "")
			if err != nil || reassigned == r.Scope {
				t.Error("the previous scope survived a transfer of responsibility", err)
			}
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal='- [screen:settings] Settings.' WHERE id='peer'"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES ($1,$2,$3,1,'screen:home','','desktop','reviewer-2','x','click','failed'),($1,$2,$3,1,'screen:settings','','desktop','reviewer-2','x','a','strict-console')`, id, r.Submission, r.Scope[:]); err != nil {
				return err
			}
			gap, repair, err := browserGap(ctx, tx, "p1", id, r.Submission, r.Scope[:], checks)
			if err != nil || repair || !strings.Contains(gap, "without clicks") || strings.Contains(gap, "settings") {
				t.Fatal(gap, repair, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES ($1,$2,$3,1,'screen:home','','desktop','reviewer-2','x','open','viewed')`, id, r.Submission, r.Scope[:]); err != nil {
				return err
			}
			if gap, _, err = browserGap(ctx, tx, "p1", id, r.Submission, r.Scope[:], checks); err != nil || !strings.Contains(gap, "preview_review") {
				t.Fatal("a manual open satisfied the link sweep", gap, err)
			}
			if _, err := tx.Exec(ctx, "UPDATE import_preview_observations SET action_sha256=$1 WHERE target='screen:home' AND outcome='viewed'", SweepAction()); err != nil {
				return err
			}
			// The progress counts the screen that the check passes, not each observation row.
			measured := &webv1.GetImportProgressResponse{}
			if err := screenMeasures(ctx, tx, "p1", nil, measured); err != nil {
				return err
			}
			if got := measured.ScreensRecorded; got.Count != 2 || got.TotalKnown {
				t.Fatal("wrong recorded screens", got)
			}
			if got := measured.ScreensVerified; got.Count != 1 || got.TotalKnown {
				t.Fatal("wrong verified screens", got)
			}
			if gap, _, err = browserGap(ctx, tx, "p1", id, r.Submission+1, r.Scope[:], checks); err != nil || gap == "" {
				t.Fatal("stale proof reused", err)
			}
			if !strings.Contains(r.Brief, "assigned screens and their states: home.") {
				t.Fatal("the brief includes peer screens")
			}
			// A peer-only change keeps the same named assignment and
			// observations. A combined count still checks the entire inventory.
			named := checks[1:]
			initial, err := importSnapshot(ctx, tx, "p1", id, named, "")
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES ($1,$2,$3,1,'screen:home','','desktop','reviewer-2','x',$4,'changed')`, id, r.Submission, initial[:], SweepAction()); err != nil {
				return err
			}
			for i, path := range []string{"home.html", "changed.html"} {
				raw, err := proto.Marshal(&linkv1.RecordMocksRequest{Screens: []*linkv1.MockScreenRecord{{Id: "home", Path: path}, {Id: "settings", Path: "changed-peer.html"}}})
				if err != nil {
					return err
				}
				if _, err = tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES ('project:p1',$1,$2)", 2+i, raw); err != nil {
					return err
				}
				current, err := importSnapshot(ctx, tx, "p1", id, named, "")
				if err != nil || (current == initial) != (i == 0) {
					t.Fatal("wrong named snapshot", i, err)
				}
				if gap, _, err := browserGap(ctx, tx, "p1", id, r.Submission, current[:], named); err != nil || (gap == "") != (i == 0) {
					t.Fatal("wrong reuse", i, gap, err)
				}
			}
			// A rejection can race an unrelated registration. A retry must
			// not inherit the evidence that was explicitly rejected.
			if _, err := tx.Exec(ctx, "INSERT INTO import_preview_passes(sprint_id,evidence) VALUES ($1,$2)", id, []byte("old")); err != nil {
				return err
			}
			handled, err := b.ApplyImportReview(ctx, tx, "reviewer-2", `{"pass":false,"checks":[],"findings":["Home failed to load."]}`)
			if err != nil || !handled {
				t.Fatal(handled, err)
			}
			var count int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM import_preview_passes WHERE sprint_id=$1", id).Scan(&count); err != nil || count != 0 {
				t.Fatal("rejection lost on scope change", count, err)
			}
			return nil
		}
		checkPermission := func() {
			t.Helper()
			ask := &modelpolicy.ReviewAsk{Lead: lead, Project: "p1", Subject: builder1,
				WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM}
			work, err := b.askedWork(ctx, tx, ask)
			if err != nil || work != r.Work || ask.Sprint != r.Sprint || ask.Label != r.Label || ask.ImageReview != r.VisualSweep {
				t.Fatal("the outage changed the work covered by the owner's permission", err)
			}
		}
		if scenario == "preview-failed" {
			if err := failImportPreview(ctx, tx, id); err != nil {
				return err
			}
			if handled, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil || !handled {
				t.Fatal("reviewer could not finish", handled, err)
			}
			recorded, err := importStageOutput(ctx, tx, id, "verify")
			if err != nil || !strings.HasPrefix(recorded, verificationHold) || !strings.Contains(recorded, "preview command ended") {
				t.Fatal(recorded, err)
			}
			if _, err = PrepareImportReview(ctx, tx, lead, builder1); err == nil || !strings.Contains(err.Error(), "preview command ended") {
				t.Fatal("review restarted during outage", err)
			}
			checkPermission()
			if _, err = tx.Exec(ctx, "UPDATE import_preview_launches SET failure_reason=0"); err != nil {
				return err
			}
			resumed, err := PrepareImportReview(ctx, tx, lead, builder1)
			if err != nil || resumed.Submission != r.Submission {
				t.Fatal("lost submission after recovery", err)
			}
			return nil
		}
		if scenario == "unavailable" {
			const verdict = `{"pass":false,"checks":[],"findings":[],"unavailable":"Missing video decoder"}`
			before := len(f.told)
			for attempt := 1; attempt <= 5; attempt++ {
				if attempt > 1 {
					if err := r.Bind(ctx, tx, "reviewer-2"); err != nil {
						return err
					}
				}
				if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil {
					return err
				}
				if got := len(f.told) - before; got != min(attempt, 3) {
					t.Fatalf("After %d identical failures the lead got %d handoffs", attempt, got)
				}
			}
			recorded, err := importStageOutput(ctx, tx, id, "verify")
			if err != nil || !strings.HasPrefix(recorded, verificationHold) || !strings.Contains(recorded, "video decoder") {
				t.Fatal(recorded, err)
			}
			before = len(f.told)
			if err := b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before {
				t.Fatal("stalled verification was retried", err)
			}
			if err := r.Bind(ctx, tx, "reviewer-2"); err != nil {
				return err
			}
			if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", strings.Replace(verdict, "video decoder", "browser driver", 1)); err != nil || len(f.told) != before+1 {
				t.Fatal("The lead missed a different failure", err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner)
 SELECT $1,max(number)+1,'collect','Updated evidence.',false FROM sprint_outputs WHERE sprint_id=$1`, id); err != nil {
				return err
			}
			resumed, err := PrepareImportReview(ctx, tx, lead, builder1)
			if err != nil {
				return err
			}
			if err := resumed.Bind(ctx, tx, "reviewer-2"); err != nil {
				return err
			}
			if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil || len(f.told) != before+2 {
				t.Fatal("The lead missed the failure of another submission", err)
			}
			return nil
		}
		if scenario == "library" {
			return checkLibraryReview(t, ctx, tx, b, id, r, check)
		}
		if scenario == "shared" {
			var evidence []string
			for _, c := range acceptance.Checks("sprint/"+id, goal, "") {
				evidence = append(evidence, fmt.Sprintf(`{"id":"%s","evidence":"Checked Home and both working demos."}`, c.Id))
			}
			pass := func(tx *store.Tx, r ImportReview) error {
				for _, target := range []string{"screen:home", "demo:header", "demo:button"} {
					if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES ($1,$2,$3,1,$4,'','desktop','reviewer-2',$5,$6,'changed')`, id, r.Submission, r.Scope[:], target, []byte("x"), SweepAction()); err != nil {
						return err
					}
				}
				_, err := b.ApplyImportReview(ctx, tx, "reviewer-2", `{"pass":true,"checks":[`+strings.Join(evidence, ",")+`],"findings":[]}`)
				return err
			}
			// With permission for previews, the last review cannot pass while no route shows Home.
			undo := errors.New("undo")
			if err := tx.Savepoint(ctx, func(tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `DELETE FROM import_reviews; DELETE FROM import_options WHERE project_id='p1'; INSERT INTO import_options(project_id,setup_policy) VALUES('p1','manual');`+progressItems); err != nil {
					return err
				}
				r, err := PrepareImportReview(ctx, tx, lead, builder1)
				if err != nil {
					return err
				}
				if err := r.Bind(ctx, tx, "reviewer-2"); err != nil {
					return err
				}
				if err := pass(tx, r); err != nil {
					return err
				}
				var phase string
				if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil {
					return err
				}
				recorded, err := importStageOutput(ctx, tx, id, "verify")
				if err != nil || phase == "done" || !strings.Contains(recorded, "Screens without a captured route: home (apps/web or packages/buttons).") {
					t.Fatal("the last review passed without a capture of Home", phase, recorded, err)
				}
				return undo
			}); err != undo {
				return err
			}
			// A statement against the test records gets a corrected verdict on the same submission.
			honest := evidence
			if err := tx.Savepoint(ctx, func(tx *store.Tx) error {
				if _, err := tx.Exec(ctx, evidenceRuns); err != nil {
					return err
				}
				evidence = append([]string{strings.Replace(honest[0], "Checked", "[test run=own result=passed] Checked", 1)}, honest[1:]...)
				if err := pass(tx, r); err != nil {
					return err
				}
				var phase string
				if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil {
					return err
				}
				recorded, err := importStageOutput(ctx, tx, id, "verify")
				if err != nil || phase != "verify" || !strings.HasPrefix(recorded, IncompleteReview) || !strings.Contains(recorded, "recorded the result failed for run own") {
					t.Fatal("the import review contradicted the test records", phase, recorded, err)
				}
				return undo
			}); err != undo {
				return err
			}
			evidence = honest
			if err := pass(tx, r); err != nil {
				return err
			}
			var phase string
			if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil || phase != "done" {
				t.Fatal(phase, err, f.told)
			}
			var saved string
			if err := tx.QueryRow(ctx, "SELECT acceptance_result FROM sprints WHERE id=$1", id).Scan(&saved); err != nil {
				return err
			}
			seen := acceptance.Checks("sprint/"+id, goal, "")
			if !acceptance.Restore(seen, saved) {
				t.Fatal("The import kept no result.", saved)
			}
			for _, c := range seen {
				if o := c.GetObservation(); o.GetMethod() != "preview" || !o.GetPreviewConfirmed() || o.GetMachineId() == "" || o.GetHarness() == "" {
					t.Fatal("Studio saw this preview and did not record it.", c)
				}
			}
			checkSharedProgress(t, ctx, tx, id, 1, 1, false)
			if _, err := tx.Exec(ctx, "UPDATE mockup_revisions SET revision=2"); err != nil {
				return err
			}
			checkSharedProgress(t, ctx, tx, id, 1, 0, true)
			return nil
		}
		checkOwners := func() {
			t.Helper()
			extras := &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{
				{Component: "apps/web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_NOW},
			}}
			var progress webv1.GetImportProgressResponse
			if err := screenMeasures(ctx, tx, "p1", extras, &progress); err != nil {
				t.Fatal(err)
			}
			if len(progress.Parts) != 2 || progress.Parts[0].Component != "apps/web" || progress.Parts[1].Component != "apps/web" ||
				progress.ScreensVerified.Count != 2 || progress.ScreensVerified.Total != 2 || !progress.ScreensVerified.TotalKnown {
				t.Fatal("verified screens lost their component", &progress)
			}
		}
		if scenario == "automatic" {
			for _, target := range []string{"screen:home", "screen:settings"} {
				if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES ($1,$2,$3,1,$4,'','desktop','reviewer-2',$5,$6,'changed')`, id, r.Submission, r.Scope[:], target, []byte("x"), SweepAction()); err != nil {
					t.Fatal("observations", err)
				}
			}
			if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil {
				t.Fatal("apply", err)
			}
			var phase string
			if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil || phase != "done" {
				t.Fatal(phase, err)
			}
			checkOwners()
			return nil
		}
		if scenario == "progress" {
			assertProgress := func(want uint32, stale bool) {
				t.Helper()
				var progress webv1.GetImportProgressResponse
				if err := screenMeasures(ctx, tx, "p1", nil, &progress); err != nil {
					t.Fatal(err)
				}
				if len(progress.Parts) != 2 || progress.Parts[0].AcceptanceStale != stale || progress.Parts[0].SprintId != id || progress.Parts[0].ScreensVerified.Count+progress.Parts[1].ScreensVerified.Count != want ||
					progress.ScreensVerified.Count != want || progress.ScreensVerified.Total != 2 || !progress.ScreensVerified.TotalKnown {
					t.Fatal("screen evidence did not follow the submission", &progress)
				}
			}
			original, scope := r.Submission, r.Scope
			for i, target := range []string{"screen:home", "screen:settings"} {
				if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", `{"pass":false,"checks":[],"findings":[],"incomplete":true}`); err != nil {
					return err
				}
				assertProgress(uint32(i), false)
				r, err = PrepareImportReview(ctx, tx, lead, builder1)
				if err != nil || r.Previous != "reviewer-2" || r.Submission != original || !strings.Contains(r.Brief, fmt.Sprintf("(%d remaining)", 2-i)) {
					t.Fatal("lost reviewer or progress", r.Previous, err)
				}
				advice := "Open the preview for " + target
				message, err := r.FirstMessage(advice)
				if err != nil || !strings.HasPrefix(message, r.Brief) || !strings.Contains(message, advice) || r.Scope != scope {
					t.Fatal("The retry must keep the submission scope and append the current advice.", err)
				}
				if err := r.Bind(ctx, tx, "reviewer-2"); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES ($1,$2,$3,1,$4,'','desktop','reviewer-2',$5,$6,'changed')`, id, r.Submission, r.Scope[:], target, []byte("x"), SweepAction()); err != nil {
					return err
				}
				assertProgress(uint32(i+1), false)
			}
			if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil {
				return err
			}
			var phase string
			if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil || phase != "done" {
				t.Fatal(phase, err)
			}
			assertProgress(2, false)
			checkOwners()
			if _, err := tx.Exec(ctx, "UPDATE mockup_revisions SET revision=2"); err != nil {
				return err
			}
			assertProgress(0, true)
			// Restore the accepted record and add a second assignment that
			// requires an interaction on home. Only settings is fully verified.
			if _, err := tx.Exec(ctx, "UPDATE mockup_revisions SET revision=1"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 SELECT 'peer',project_id,repository_id,2,'Shared','- [screens:1] Click the home page.',priority,'verify',lane,rank+1,depends_on,plan,workflow_sha256 FROM sprints WHERE id=$1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ('peer',1,'inventory','Screens: home',false)`); err != nil {
				return err
			}
			var shared webv1.GetImportProgressResponse
			if err := screenMeasures(ctx, tx, "p1", nil, &shared); err != nil {
				return err
			}
			if len(shared.Parts) != 3 || shared.ScreensVerified.Count != 1 || shared.ScreensVerified.Total != 2 || shared.ScreensRecorded.Count != 2 {
				t.Fatal("shared screen passed before both checks", &shared)
			}
			return nil
		}
		if scenario == "outage" {
			before := len(f.told)
			if _, err := tx.Exec(ctx, "UPDATE import_reviews SET browser_blocked=1"); err != nil {
				return err
			}
			if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil {
				return err
			}
			if len(f.told) != before {
				t.Fatal("browser outage woke the lead")
			}
			if _, err := PrepareImportReview(ctx, tx, lead, builder1); err == nil {
				t.Fatal("started another reviewer during outage")
			}
			checkPermission()
			return nil
		}
		if scenario == "browser" {
			if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil {
				return err
			}
			r, err = PrepareImportReview(ctx, tx, lead, builder1)
			if err != nil || r.Sprint != id {
				t.Fatal("text-only pass left verify", err)
			}
			if err := r.Bind(ctx, tx, "reviewer-2"); err != nil {
				return err
			}
			for _, target := range []string{"screen:home", "screen:settings"} {
				if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES ($1,$2,$3,1,$4,'','desktop','reviewer-2','x',$5,'changed')`, id, r.Submission, r.Scope[:], target, SweepAction()); err != nil {
					return err
				}
			}
			for _, outcome := range []string{"strict-console", "runtime-failure", "diagnostic:unchanged", "needs-image", "diagnostic:changed"} {
				if _, err := tx.Exec(ctx, "UPDATE import_preview_observations SET outcome=$1 WHERE target='screen:home'", outcome); err != nil {
					return err
				}
				gap, repair, err := browserGap(ctx, tx, "p1", id, r.Submission, r.Scope[:], []*acceptance.Check{check})
				if err != nil || (gap == "") != (outcome == "diagnostic:changed") || repair != (outcome == "strict-console" || outcome == "runtime-failure") {
					t.Fatal(outcome, gap, repair, err)
				}
			}
			if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil {
				return err
			}
			var phase string
			if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil || phase != "done" {
				t.Fatal(phase, err)
			}
			return nil
		}
		if gap, err := inventoryGap(ctx, tx, "p1", id, []*acceptance.Check{check}); err != nil || !strings.Contains(gap, "settings") {
			t.Fatal("substituted screen passed", gap, err)
		}
		if ok, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil || !ok {
			t.Fatal(ok, err)
		}
		var stage string
		if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&stage); err != nil || stage != "execute" {
			t.Fatal("false pass did not return to team", stage, err)
		}
		if !strings.Contains(strings.Join(f.told, " "), "missing inventory screen settings") {
			t.Fatal("team did not receive the specific missing screen")
		}

		if _, err := b.MoveSprint(ctx, tx, builder1, &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: "collect", Output: "No changes"}); err == nil || !strings.Contains(err.Error(), "repair") {
			t.Fatal("unchanged resubmission", err)
		}
		return nil
	})
	if scenario != "outage" {
		return
	}
	for i := 0; i < 3; i++ {
		before := len(f.told)
		for range 2 {
			if err := b.resumeBrowserReview(t.Context(), func(context.Context) bool { return true }); err != nil {
				t.Fatal(err)
			}
		}
		if len(f.told) != before+1 || !strings.HasPrefix(f.told[before], lead+": ") {
			t.Fatal("expected one reviewer retry after recovery", f.told[before:])
		}
		f.write("resume the original review", func(ctx context.Context, tx *store.Tx) error {
			r, err := PrepareImportReview(ctx, tx, lead, builder1)
			if err != nil || r.Sprint != id {
				t.Fatal("lost submission after outage", err)
			}
			var n int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM sprint_outputs WHERE sprint_id=$1 AND phase_id='verify'", id).Scan(&n); err != nil || n != 0 {
				t.Fatal("charged repair round", n, err)
			}
			if i == 2 {
				return nil
			}
			if err := r.Bind(ctx, tx, "reviewer-2"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE import_reviews SET browser_blocked=1"); err != nil {
				return err
			}
			_, err = b.ApplyImportReview(ctx, tx, "reviewer-2", "cannot reach browser")
			return err
		})
	}
}

func TestImportCapacityBeforeApproval(t *testing.T) {
	t.Parallel()
	items := map[int]statementRow{}
	for i := range importlimits.Screens + 1 {
		items[i] = statementRow{Text: fmt.Sprintf("- [screen:screen%d] Verify.", i)}
	}
	if checkImportCapacity(items, inventoryBudget{}) == nil {
		t.Fatal("accepted more distinct screens than a record holds")
	}
	items[importlimits.Screens] = items[0]
	if err := checkImportCapacity(items, inventoryBudget{}); err != nil {
		t.Fatal("counted shared screen twice", err)
	}
	items[0] = statementRow{Text: fmt.Sprintf("- [screens:%d] Combined.", importlimits.Screens+1)}
	if checkImportCapacity(items, inventoryBudget{}) == nil {
		t.Fatal("accepted impossible combined count")
	}
}

func TestInventoryWithoutScreens(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"Screens: none", "Screens: None.", "Screens: none (this assignment records no screens)."} {
		text := "Document the repository.\n" + line
		if got := inventoryScreens(text); len(got) != 0 {
			t.Fatalf("parsed %q as required identifiers %v", line, got)
		}
		if err := checkInventory("Write the repository guide.", text); err != nil {
			t.Fatal(err)
		}
		if checkInventory("- [screens:1] Save a page.", text) == nil {
			t.Fatal("an empty inventory satisfied an agreed screen count")
		}
	}
	for _, text := range []string{"Screens: none\nScreens: home, settings", "Screens: none, settings", "Screens: nonetheless, settings"} {
		ids := inventoryScreens(text)
		if len(ids) != 2 || ids[1] != "settings" {
			t.Fatalf("lost an identifier in %q: %v", text, ids)
		}
	}
}

const libraryGoal = "- [components:standalone] Each control has a source and a working demo."

func TestStandaloneComponentInventory(t *testing.T) {
	t.Parallel()
	if got := preserveRegistration(importStatement(importscope.Screens), libraryGoal); got != libraryGoal {
		t.Fatal("the default page minimum survived a library-only selection", got)
	}
	if got := preserveRegistration(libraryGoal, "The library is recorded."); !strings.Contains(got, "[components:standalone]") {
		t.Fatal("the component requirement disappeared", got)
	}
	for _, inventory := range []string{"Screens: none", "Components: none", "Components: button, button"} {
		if checkInventory(libraryGoal, inventory) == nil {
			t.Fatal("accepted incomplete inventory", inventory)
		}
	}
	const inventory = "Screens: none\nComponents: button, field"
	if err := checkInventory(libraryGoal, inventory); err != nil {
		t.Fatal(err)
	}
	if checkInventory(libraryGoal+"\n- [components:linked] Pages.", inventory) == nil {
		t.Fatal("standalone controls waived the linked page check")
	}
}

func TestSQLiteImportStandaloneComponents(t *testing.T) {
	t.Parallel()
	testImportInventory(t, personalWorkflow(t), "library")
}

func checkLibraryReview(t *testing.T, ctx context.Context, tx *store.Tx, b *Board, id string, r ImportReview, check *acceptance.Check) error {
	t.Helper()
	extras := &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{{Component: "kit", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_NOW}}}
	progress := func(want uint32, stale bool) {
		t.Helper()
		var out webv1.GetImportProgressResponse
		if err := screenMeasures(ctx, tx, "p1", extras, &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Parts) != 2 || out.ScreensRecorded.GetTotal() != 0 || out.ComponentsRecorded.GetCount() != 2 ||
			!out.ComponentsVerified.GetTotalKnown() || out.ComponentsVerified.Total != 2 || out.ComponentsVerified.Count != want {
			t.Fatal("unexpected standalone progress", &out)
		}
		for _, part := range out.Parts {
			if part.Component != "kit" || part.ComponentId == "" || part.ScreenId != "" || part.ScreensRecorded != nil || part.AcceptanceStale != stale {
				t.Fatal("incorrect standalone assignment", part)
			}
		}
	}
	for i, outcome := range []string{"viewed", "changed", "changed"} {
		action := SweepAction()
		if i == 1 {
			action = []byte("click")
		}
		target := "demo:home"
		if i == 2 {
			target = "demo:settings"
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_preview_observations (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome) VALUES ($1,$2,$3,1,$4,'','desktop','reviewer-2',$5,$6,$7)`, id, r.Submission, r.Scope[:], target, []byte("x"), action, outcome); err != nil {
			return err
		}
		progress(uint32(i), false)
		gap, repair, err := browserGap(ctx, tx, "p1", id, r.Submission, r.Scope[:], []*acceptance.Check{check})
		if err != nil || repair || (gap == "") != (i == 2) || i == 0 && !strings.Contains(gap, "working interaction on demo:home") {
			t.Fatal("demo verification did not require each interaction", gap, repair, err)
		}
	}
	verdict := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Checked both sources and observed changes in both demos."}],"findings":[]}`, check.Id)
	if _, err := b.ApplyImportReview(ctx, tx, "reviewer-2", verdict); err != nil {
		return err
	}
	var phase string
	if err := tx.QueryRow(ctx, "SELECT phase_id FROM sprints WHERE id=$1", id).Scan(&phase); err != nil || phase != "done" {
		t.Fatal(phase, err)
	}
	progress(2, false)
	if sprint, reason, err := staleImport(ctx, tx, "p1"); err != nil || sprint != "" || reason != "" {
		t.Fatal("delivery rejected the verified library", sprint, reason, err)
	}
	if _, err := tx.Exec(ctx, "UPDATE mockup_revisions SET revision=2"); err != nil {
		return err
	}
	progress(0, true)
	if _, err := tx.Exec(ctx, "UPDATE sprint_outputs SET text='Components: home, missing' WHERE sprint_id=$1 AND phase_id='inventory'", id); err != nil {
		return err
	}
	if gap, err := inventoryGap(ctx, tx, "p1", id, []*acceptance.Check{check}); err != nil || !strings.Contains(gap, "missing inventory component missing") {
		t.Fatal("a different demo replaced an agreed component", gap, err)
	}
	return nil
}

func checkSharedProgress(t *testing.T, ctx context.Context, tx *store.Tx, id string, recorded, verified uint32, stale bool) {
	t.Helper()
	var raw string
	if err := tx.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id='p1'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out webv1.GetImportProgressResponse
	if err := screenMeasures(ctx, tx, "p1", extras, &out); err != nil {
		t.Fatal(err)
	}
	// The inventory maps Home to both cells immediately. The demo has no
	// owner until the record supplies the component's source path.
	if len(out.Parts) != 2+int(recorded) || out.ScreensRecorded.GetCount() != recorded || out.ScreensVerified.GetTotal() != 1 ||
		!out.ScreensVerified.GetTotalKnown() || out.ScreensVerified.Count != verified || out.ComponentsVerified.GetTotal() != recorded || out.ComponentsVerified.Count != verified {
		t.Fatal("expected one shared screen and only mapped demos", &out)
	}
	owners := map[string]bool{}
	for _, part := range out.Parts {
		if part.SprintId != id || part.AcceptanceStale != stale {
			t.Fatal("wrong assignment or review", part)
		}
		if part.ComponentId == "button" && recorded == 1 && part.Component == "packages/buttons" {
			continue
		}
		if part.ScreenId != "home" || part.ScreensVerified.GetCount() != verified || part.ScreensRecorded.GetCount() != recorded {
			t.Fatal("wrong shared measure", part)
		}
		owners[part.Component] = true
	}
	if len(owners) != 2 || !owners["apps/web"] || !owners["packages/buttons"] {
		t.Fatal("missing Home owner", owners)
	}
}

func TestReviewSkipsTheRecordsOfOtherTeams(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testReviewSkipsTheRecordsOfOtherTeams(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testReviewSkipsTheRecordsOfOtherTeams(t, newFixture(t)) })
}

// Two teams share one mockup record. The team of settings has not finished its part yet, which is no
// finding against the team of home. Its own review still names the same gap.
func testReviewSkipsTheRecordsOfOtherTeams(t *testing.T, f *fixture) {
	const goal = "- [screens:1] The pages open.\n- [components:linked] The controls work."
	home, settings := f.plan(lead, "Home"), f.plan(lead, "Settings")
	f.write("review each part", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea)"); err != nil {
			return err
		}
		for id, screen := range map[string]string{home.SprintId: "home", settings.SprintId: "settings"} {
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal=$2 WHERE id=$1", id, goal); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", id, "Screens: "+screen); err != nil {
				return err
			}
		}
		record := &linkv1.RecordMocksRequest{
			Screens: []*linkv1.MockScreenRecord{{Id: "home", Path: "home.html"}, {Id: "settings", Path: "settings.html"}},
			Components: []*linkv1.MockComponentRecord{{Id: "header", SourcePath: "header.ts", DemoPath: "header.html", ScreenIds: []string{"home"}},
				{Id: "form", SourcePath: "form.ts", DemoPath: "form.html", ScreenIds: []string{"settings"}}},
			Fields: []*linkv1.MockFieldRecord{{Entity: "User", Name: "email", Match: linkv1.FieldMatch_FIELD_MATCH_UNCHECKED, ScreenIds: []string{"settings"}}},
		}
		checks := acceptance.Checks("s", goal, "")
		save := func() {
			t.Helper()
			raw, err := proto.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "DELETE FROM mockup_revisions"); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES('project:p1',1,$1)", raw); err != nil {
				t.Fatal(err)
			}
		}
		records := func(sprint, want string) {
			t.Helper()
			problem, err := validateImportRecords(ctx, tx, "p1", sprint, checks)
			if err != nil || (problem == "") != (want == "") || !strings.Contains(problem, want) {
				t.Fatalf("The records say %q, want %q: %v", problem, want, err)
			}
		}
		save()
		records(home.SprintId, "")
		records(settings.SprintId, "Check every recorded mockup field")
		record.Fields, record.Components = nil, record.Components[:1]
		save()
		records(home.SprintId, "")
		records(settings.SprintId, "Include the approved components")
		record.Components = append(record.Components, &linkv1.MockComponentRecord{Id: "form", SourcePath: "form.ts", DemoPath: "form.html", ScreenIds: []string{"settings"}})
		save()
		gap, repair, err := browserGap(ctx, tx, "p1", home.SprintId, 1, []byte("scope"), checks)
		if err != nil || repair || !strings.Contains(gap, "demo:header") || strings.Contains(gap, "demo:form") || strings.Contains(gap, "screen:settings") {
			t.Fatalf("The review of home needs %q: %v", gap, err)
		}

		// A third team has the components that both screens share, and the screens belong to the other two.
		shared, err := f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Shared", Goal: "- [components:linked] The controls work."})
		if err != nil {
			return err
		}
		for id, screen := range map[string]string{home.SprintId: "home", settings.SprintId: "settings"} {
			if _, err := tx.Exec(ctx, "UPDATE sprints SET goal=$2 WHERE id=$1", id, "- [screen:"+screen+"] The page opens.\n- [components:linked] The controls work."); err != nil {
				return err
			}
		}
		checks = acceptance.Checks("s", "- [components:linked] The controls work.", "")
		inventory := func(text string) {
			t.Helper()
			if _, err := tx.Exec(ctx, "DELETE FROM sprint_outputs WHERE sprint_id=$1", shared.SprintId); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", shared.SprintId, text); err != nil {
				t.Fatal(err)
			}
		}
		demos := func(want bool) {
			t.Helper()
			gap, repair, err := browserGap(ctx, tx, "p1", shared.SprintId, 1, []byte("scope"), checks)
			if err != nil || repair || strings.Contains(gap, "demo:header") != want || !want && gap != "" || strings.Contains(gap, "demo:form") || strings.Contains(gap, "screen:") {
				t.Fatalf("The review of the shared components needs %q: %v", gap, err)
			}
		}
		inventory("Screens: home, settings")
		records(shared.SprintId, "")
		demos(false)
		inventory("Screens: home, settings\nComponents: header")
		records(shared.SprintId, "")
		demos(true)
		record.Components[0].DemoPath = ""
		save()
		records(shared.SprintId, "separate interactive demo")
		record.Components[0].DemoPath = "header.html"
		// The components come first. Their screens and links follow with the other teams.
		screens, links := record.Screens, record.Components[0].ScreenIds
		record.Screens, record.Components[0].ScreenIds, record.Components[1].ScreenIds = nil, nil, nil
		save()
		records(shared.SprintId, "")
		demos(true)
		if gap, err := inventoryGap(ctx, tx, "p1", shared.SprintId, checks); err != nil || gap != "" {
			t.Fatalf("The team of the components misses %q: %v", gap, err)
		}
		// With all screens recorded, a component without a link is a finding.
		record.Screens = screens
		save()
		records(shared.SprintId, "unlinked components")
		record.Components[0].ScreenIds = links
		record.Components[1].ScreenIds = []string{"settings"}
		save()
		records(shared.SprintId, "")
		record.Components = nil
		save()
		records(shared.SprintId, "Include the approved components")
		return nil
	})
}
