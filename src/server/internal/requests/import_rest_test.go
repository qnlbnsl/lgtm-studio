package requests

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

const (
	causeOther = webv1.StalledWorkCause_STALLED_WORK_CAUSE_OTHER
	causeIdle  = webv1.StalledWorkCause_STALLED_WORK_CAUSE_LEAD_IDLE
)

// phase moves an import on. Its work is done in every phase after define.
func (f *stallFixture) phase(t *testing.T, phase string, at time.Duration) {
	t.Helper()
	f.exec(t, "UPDATE tasks SET state='done'")
	f.exec(t, "UPDATE sprints SET phase_id='done'")
	f.exec(t, "UPDATE project_stages SET phase_id=$2,phase_entered_at=$3,delivery_problem='',end_result_agreed=true WHERE project_id=$1", f.project, phase, f.now.Add(at))
}

func (f *stallFixture) refuse(t *testing.T, problem string, at time.Duration) {
	t.Helper()
	f.phase(t, "delivery", at)
	f.exec(t, "UPDATE project_stages SET delivery_problem=$2 WHERE project_id=$1", f.project, problem)
}

func (f *stallFixture) finishes(t *testing.T) (n int) {
	t.Helper()
	for _, text := range f.wakes(f.lead.id) {
		if strings.Contains(text, "Call finish_import") {
			n++
		}
	}
	return n
}

func (f *stallFixture) actionRun(t *testing.T, agent, machine string) {
	t.Helper()
	f.exec(t, `INSERT INTO action_runs(id,repository_id,path,name,commit,branch,machine_id,checkout_path,starter,starter_agent_id,state)
 SELECT $1,repository_id,'check.yml','Check',$2,'main',$3,'/work','agent',$4,1 FROM projects WHERE id=$5`, newID(t), strings.Repeat("a", 40), machine, agent, f.project)
}

func (f *stallFixture) testRun(t *testing.T, agent, machine string) {
	t.Helper()
	f.exec(t, `INSERT INTO test_runs(id,repository_id,agent_id,agent_machine_id,class,scope,tree_id,with_changes,source_bytes,source_sha256,definition,definition_sha256,definition_differs,state)
 SELECT 'tests',repository_id,$1,$2,'check',1,'tree',false,1,$3,'',$3,false,'queued' FROM projects WHERE id=$4`, agent, f.machine, make([]byte, 32), f.project)
	f.exec(t, "INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms) VALUES('tests','unit','linux',1,'waiting',1000)")
	f.exec(t, "INSERT INTO test_jobs(id,run_id,suite_key,os,kind,machine_id,state) VALUES('job','tests','unit','linux','part',$1,'queued')", machine)
}

// An import rests in no phase without a wake of its lead, a notice, or a question that rings.
func TestImportRestNotices(t *testing.T) {
	slots := make(chan struct{}, 8)
	for name, run := range map[string]func(*testing.T, *stallFixture){
		"handoverIdle": func(t *testing.T, f *stallFixture) {
			// An opened pull request of the owner's choice still waits for its merge.
			f.exec(t, "INSERT INTO project_merges(project_id,state,target,requested_at) VALUES($1,'waiting','main',$2)", f.project, f.now)
			f.phase(t, "handover", 0)
			f.quiet(t, 0, 10*time.Minute)
			if f.finishes(t) == 0 {
				t.Fatalf("Nobody asked the lead to finish: %v", f.wakes(f.lead.id))
			}
			f.want(t, 0, 0, "The lead was woken")
			f.quiet(t, 11*time.Minute, 3*time.Hour)
			f.want(t, 1, 1, "The lead does not finish")
			f.wantState(t, "The lead does not finish", causeIdle, actWake, f.lead.id, f.lead.id)
			if text := f.text(t); !strings.Contains(text, "The import is delivered, and its lead did not finish it.") {
				t.Fatal(text)
			}
			f.exec(t, "UPDATE projects SET import_status=2 WHERE id=$1", f.project)
			f.sweep(t, 181*time.Minute)
			f.want(t, 1, 0, "The import is finished")
		},
		"handoverDied": func(t *testing.T, f *stallFixture) {
			f.phase(t, "handover", 0)
			f.crashes = 3
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='process_ended' WHERE id=$1", f.lead.id)
			f.resumable(t, f.lead.id)
			f.sweep(t, time.Minute)
			if n := f.started(f.lead.id); n != 1 {
				t.Fatalf("Studio restarted the lead %d times", n)
			}
		},
		"handoverErrored": func(t *testing.T, f *stallFixture) {
			f.phase(t, "handover", 0)
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='process_ended' WHERE id=$1", f.lead.id)
			f.resumable(t, f.lead.id)
			f.quiet(t, 0, time.Hour)
			f.want(t, 1, 1, "The lead errored before it finished")
			f.wantState(t, "The lead errored before it finished", causeErrored, actResume, f.lead.id, f.lead.id)
		},
		"handoverPreviews": func(t *testing.T, f *stallFixture) {
			f.phase(t, "handover", 0)
			f.exec(t, "INSERT INTO import_options(project_id) VALUES($1)", f.project)
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return importscope.SaveExtras(ctx, tx, f.project, &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_NOW}}})
			})
			f.exec(t, "UPDATE import_options SET setup_policy='skip' WHERE project_id=$1", f.project)
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 1, 1, "Only the owner can settle the previews")
			f.wantState(t, "Only the owner can settle the previews", causeOther, actNone, "", "")
			if n := f.commands.count(); n != 0 {
				t.Fatalf("Studio woke a lead that has nothing to do: %v", f.commands.commands)
			}
			f.exec(t, "UPDATE projects SET import_extras='' WHERE id=$1", f.project)
			f.quiet(t, 2*time.Hour, 2*time.Hour+10*time.Minute)
			f.want(t, 1, 0, "The owner settled the previews")
			if f.finishes(t) == 0 {
				t.Fatal("Nobody asked the lead to finish")
			}
		},
		"importErrored": func(t *testing.T, f *stallFixture) {
			f.phase(t, "import", 0)
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='process_ended' WHERE id=$1", f.lead.id)
			f.quiet(t, 0, time.Hour)
			f.want(t, 1, 1, "The lead errored before the delivery")
			f.wantStalled(t, "The lead errored before the delivery", "import/"+f.lead.id)
		},
		"deliveryRefused": func(t *testing.T, f *stallFixture) {
			f.refuse(t, "The base branch changed.", 0)
			f.sweep(t, 0)
			f.want(t, 1, 1, "The refusal")
			f.wantStalled(t, "The refusal", "owner/delivery/"+f.project)
			f.wantState(t, "The refusal", causeOther, actNone, "", "")
			if text := f.text(t); text != "The base branch changed." {
				t.Fatal(text)
			}
			f.quiet(t, time.Minute, 2*time.Hour)
			f.exec(t, "INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES($1,'',$2)", f.project, f.now)
			f.sweep(t, 121*time.Minute)
			f.exec(t, "DELETE FROM project_pauses")
			f.sweep(t, 122*time.Minute)
			f.want(t, 1, 1, "The same refusal")
			// Two more refusals come between two sweeps.
			f.refuse(t, "The sign-in of GitHub is missing.", 122*time.Minute+10*time.Second)
			f.refuse(t, "GitHub blocks the branch.", 122*time.Minute+20*time.Second)
			f.sweep(t, 122*time.Minute+30*time.Second)
			f.want(t, 1, 1, "Newer refusals")
			if text := f.text(t); text != "GitHub blocks the branch." {
				t.Fatal(text)
			}
			f.phase(t, "publishing", 123*time.Minute)
			f.sweep(t, 123*time.Minute)
			f.want(t, 1, 0, "The owner tries again")
			f.refuse(t, "GitHub blocks it.", 124*time.Minute)
			f.sweep(t, 124*time.Minute)
			f.want(t, 2, 1, "The next refusal")
			if n := f.commands.count(); n != 0 {
				t.Fatalf("Studio woke a lead that has nothing to do: %v", f.commands.commands)
			}
		},
		"deliverablePaused": func(t *testing.T, f *stallFixture) {
			f.output(t, "verify", "Independent review paused. The page is empty.", f.now)
			f.exec(t, "UPDATE sprints SET phase_id='paused' WHERE id=$1", f.sprint)
			// Other work of the import goes on.
			other, _, _ := f.nextTeam(t, 2)
			f.work(t, other.id)
			f.writing, f.hung = []string{other.id}, []string{other.id}
			f.sweep(t, 0)
			f.want(t, 1, 1, "The pause of a deliverable")
			f.wantStalled(t, "The pause of a deliverable", "owner/review/"+f.sprint)
			f.wantState(t, "The pause of a deliverable", causeOther, actNone, "", "")
			if text := f.text(t); !strings.Contains(text, "The page is empty.") {
				t.Fatal(text)
			}
			f.quiet(t, time.Minute, time.Hour)
			f.want(t, 1, 1, "The same pause")
			f.exec(t, "UPDATE sprints SET phase_id='execute' WHERE id=$1", f.sprint)
			f.sweep(t, 61*time.Minute)
			f.want(t, 1, 0, "The owner allowed another repair")
			f.output(t, "verify", "Independent review paused. The page is empty.", f.now)
			f.exec(t, "UPDATE sprints SET phase_id='paused' WHERE id=$1", f.sprint)
			f.sweep(t, 62*time.Minute)
			f.want(t, 2, 1, "The next pause")
		},
		"publishing": func(t *testing.T, f *stallFixture) {
			f.exec(t, "INSERT INTO project_merges(project_id,state,target,requested_at,delivery_phase,delivery_error) VALUES($1,'waiting','main',$2,'open','GitHub does not answer.')", f.project, f.now)
			f.phase(t, "publishing", 0)
			f.quiet(t, 0, 29*time.Minute)
			f.want(t, 0, 0, "Studio tries again")
			f.quiet(t, 30*time.Minute, 2*time.Hour)
			f.want(t, 1, 1, "No try succeeds")
			f.wantStalled(t, "No try succeeds", "publishing/"+f.project)
			if text := f.text(t); text != "GitHub does not answer." {
				t.Fatal(text)
			}
		},
		"publishingAway": func(t *testing.T, f *stallFixture) {
			f.exec(t, "INSERT INTO project_merges(project_id,state,target,requested_at,delivery_phase) VALUES($1,'waiting','main',$2,'pushing')", f.project, f.now)
			f.phase(t, "publishing", 0)
			f.commands.setHeld(f.machine, false)
			f.quiet(t, 0, time.Hour)
			f.want(t, 1, 1, "The machine of the push is away")
			f.wantStalled(t, "The machine of the push is away", "machine/"+f.project+"/"+f.machine)
		},
		"awayInOwnerStep": func(t *testing.T, f *stallFixture) {
			f.commands.setHeld(f.machine, false)
			f.exec(t, "UPDATE projects SET import_start_commit='abc' WHERE id=$1", f.project)
			f.exec(t, "INSERT INTO import_discovery(project_id,part,state,single_product) VALUES($1,'architecture','mapped',true)", f.project)
			at := time.Duration(0)
			for _, step := range []struct {
				name string
				open int
				set  func()
			}{
				{"define with Extras", 0, func() {
					f.phase(t, "define", at)
					f.exec(t, "UPDATE project_stages SET end_result_agreed=false WHERE project_id=$1", f.project)
				}},
				{"define by the lead", 1, func() { f.exec(t, "UPDATE projects SET import_extras='{}' WHERE id=$1", f.project) }},
				{"approval", 0, func() { f.exec(t, "UPDATE projects SET import_scope_ready=true WHERE id=$1", f.project) }},
				{"import", 1, func() { f.phase(t, "import", at) }},
				{"approval again", 0, func() { f.exec(t, "UPDATE project_stages SET end_result_agreed=false WHERE project_id=$1", f.project) }},
				{"delivery choice", 0, func() { f.phase(t, "delivery", at) }},
				{"handover", 1, func() { f.phase(t, "handover", at) }},
				{"stopped lead", 0, func() { f.exec(t, "UPDATE agents SET owner_stopped_start=start_id WHERE id=$1", f.lead.id) }},
			} {
				step.set()
				f.quiet(t, at, at+time.Hour)
				if _, open := f.notices(t); open != step.open {
					t.Errorf("While the machine is away in the step %q, %d notices are open, want %d: %v", step.name, open, step.open, f.stalled(t))
				}
				at += time.Hour + time.Minute
			}
		},
		"signedOut": func(t *testing.T, f *stallFixture) {
			f.phase(t, "import", 0)
			f.signedOut = "Codex is signed out."
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 1, 1, "The sign-in expired")
			f.wantState(t, "The sign-in expired", causeOther, actNone, f.lead.id, "")
			if text := f.text(t); !strings.HasPrefix(text, "Codex is signed out. A new sign-in lets the work go on.") || strings.Contains(text, "A message to") {
				t.Fatal(text)
			}
			f.signedOut = ""
			f.sweep(t, 121*time.Minute)
			f.want(t, 1, 1, "The sign-in works again")
			f.wantState(t, "The sign-in works again", causeIdle, actWake, f.lead.id, f.lead.id)
			if text := f.text(t); strings.Contains(text, "sign") || !strings.Contains(text, "A message to") {
				t.Fatal(text)
			}
		},
		"actionOnAwayMachine": func(t *testing.T, f *stallFixture) {
			away := f.addMachine(t)
			f.actionRun(t, f.builder(t, "idle").id, away)
			f.quiet(t, 0, time.Hour)
			f.want(t, 0, 0, "The action can run")
			f.commands.setHeld(away, false)
			f.quiet(t, time.Hour, 2*time.Hour)
			f.want(t, 1, 1, "The machine of the action is away")
			f.wantStalled(t, "The machine of the action is away", "machine/"+f.project+"/"+away)
		},
		"testsOnAwayMachine": func(t *testing.T, f *stallFixture) {
			away := f.addMachine(t)
			f.testRun(t, f.builder(t, "idle").id, away)
			f.quiet(t, 0, time.Hour)
			f.want(t, 0, 0, "The tests can run")
			f.commands.setHeld(away, false)
			f.quiet(t, time.Hour, 2*time.Hour)
			f.want(t, 1, 1, "The machine of the tests is away")
			f.wantStalled(t, "The machine of the tests is away", "machine/"+f.project+"/"+away)
		},
	} {
		for _, backend := range filingDatabases {
			t.Run(backend+"/"+name, func(t *testing.T) {
				t.Parallel()
				slots <- struct{}{}
				t.Cleanup(func() { <-slots })
				f := newStallFixture(t, backend)
				f.importing(t)
				run(t, f)
			})
		}
	}
}

// One import goes through every phase and rests in each for an hour.
func TestImportRestsInNoPhase(t *testing.T) {
	for _, backend := range filingDatabases {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			parts := append(filingParts(), notify.Migrations())
			var db *store.Store
			if backend == "SQLite" {
				db = migrated.OpenSQLite(t, parts...)
			} else {
				db = migrated.NewStore(t, "import_rest", parts...)
			}
			f := newStallFixtureOn(t, db)
			bells := func(title string) (n int) {
				t.Helper()
				follower, err := store.StartFollower(t.Context(), db, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer follower.Close()
				ctx, stop := context.WithCancel(t.Context())
				done := make(chan struct{})
				go func() {
					defer close(done)
					notify.New(notify.Options{Store: db, Follower: follower, Shutdown: ctx, Limits: notify.Limits{Poll: 20 * time.Millisecond}}).Run(ctx)
				}()
				for until := time.Now().Add(10 * time.Second); n == 0 && time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						return tx.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE title LIKE $1", "%"+title+"%").Scan(&n)
					})
				}
				stop()
				<-done
				return n
			}
			f.importing(t)
			var at time.Duration
			for _, step := range []struct {
				name, bell string
				enter      func()
			}{
				{"define", "", func() {
					f.exec(t, "UPDATE projects SET import_start_commit='abc' WHERE id=$1", f.project)
					f.exec(t, "INSERT INTO import_discovery(project_id,part,state) VALUES($1,'architecture','mapped'),($1,'products','reported')", f.project)
					f.phase(t, "define", at)
					f.exec(t, "UPDATE project_stages SET end_result_agreed=false WHERE project_id=$1", f.project)
				}},
				{"approval", "wait for your approval.", func() { f.exec(t, "UPDATE projects SET import_scope_ready=true WHERE id=$1", f.project) }},
				{"queued", "", func() {
					f.phase(t, "import", at)
					f.exec(t, "UPDATE sprints SET phase_id='queued'")
					f.exec(t, "UPDATE tasks SET state='queued'")
				}},
				{"execute", "", func() { f.exec(t, "UPDATE sprints SET phase_id='execute'") }},
				{"verify", "", func() {
					f.exec(t, "UPDATE tasks SET state='done'")
					f.output(t, "collect", "Evidence.", f.now.Add(at))
					f.exec(t, "UPDATE sprints SET phase_id='verify'")
				}},
				{"paused", "", func() {
					f.output(t, "verify", "Independent review paused. The page is empty.", f.now.Add(at))
					f.exec(t, "UPDATE sprints SET phase_id='paused'")
				}},
				{"verified", "", func() { f.phase(t, "import", at) }},
				{"reopened", "wait for your approval.", func() {
					f.exec(t, "UPDATE project_stages SET end_result_agreed=false,end_result_revision=end_result_revision+1 WHERE project_id=$1", f.project)
				}},
				{"choice", "waits for your choice of the delivery.", func() { f.phase(t, "delivery", at) }},
				{"publishing", "", func() { f.phase(t, "publishing", at) }},
				{"refused", "", func() { f.refuse(t, "GitHub blocks it.", at) }},
				{"handover", "", func() { f.phase(t, "handover", at) }},
			} {
				f.exec(t, "DELETE FROM notifications")
				step.enter()
				wakes := f.commands.count()
				f.quiet(t, at, at+time.Hour)
				_, open := f.notices(t)
				switch {
				case step.bell == "":
					if f.commands.count() == wakes && open == 0 {
						t.Errorf("The import rested for an hour in the step %s", step.name)
					}
				case bells(step.bell) != 1:
					t.Errorf("The question of the step %s rang no bell", step.name)
				}
				t.Logf("%s: %d wakes, %v", step.name, f.commands.count()-wakes, slices.Clone(f.stalled(t)))
				at += time.Hour + time.Minute
			}
		})
	}
}
