package testruns

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestBaseFailureTask(t *testing.T) {
	for _, backend := range []string{"postgres", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			var f *fixture
			if backend == "sqlite" {
				f = newSQLiteFixture(t)
			} else {
				f = newFixture(t, "base_failure")
			}
			f, source, req, finish := taskGateFixture(t, f, linkv1.TaskKind_TASK_KIND_BUILD)
			base := strings.Repeat("c", 40)
			source.BaseCommit = base
			source.Commit = req.Commit
			source.ChangedPathsKnown = true
			source.ChangedPaths = []string{"pkg/change.go"}
			req.FilesChanged = source.ChangedPaths
			req.BaseCommit = base
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path)
 SELECT folder_id,repository_id,machine_id,'/checkout' FROM projects WHERE id=$1`, f.project)
				return err
			})
			runner := f.addMachine(t, "alpha", "linux", "amd64", true)
			failPart := func() {
				t.Helper()
				if err := f.part.pass(t.Context()); err != nil {
					t.Fatal(err)
				}
				job := f.commands.take(runner)[0].GetRunTestPart()
				f.report(t, runner, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
					JobId: job.GetJobId(), Results: []*linkv1.TestItemResult{{Item: "pkg TestOld", Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED}},
				}}})
				f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{JobId: job.GetJobId(), ResultCount: 1}}})
			}
			id := startPoolLeg(t, f, source, runner, []string{"pkg TestOld"})
			failPart()
			if err := finish(); err == nil {
				t.Fatal("accepted without the base")
			}
			checkAccount := func(want string) {
				t.Helper()
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					text, err := runAccount(ctx, tx, id, false)
					if err == nil && !strings.Contains(text, want) {
						t.Fatalf("missing %s in %s", want, text)
					}
					return err
				})
			}
			checkAccount("comparison is pending")
			commands := f.commands.take(f.agentMachine)
			if len(commands) != 1 || commands[0].GetPackTestSource().GetCommit() != base {
				t.Fatalf("wanted a single pack of the starting commit, got %v", commands)
			}
			pack := commands[0].GetPackTestSource()
			id = startPoolLeg(t, f, source, runner, []string{"pkg TestOld"})
			failPart()
			if more := f.commands.take(f.agentMachine); len(more) != 0 {
				t.Fatalf("duplicate comparison %v", more)
			}
			tree := strings.Repeat("d", 40)
			data := []byte("base")
			header := f.header(tree, data)
			header.Owner = &linkv1.TestSourceHeader_RunId{RunId: pack.RunId}
			if _, err := f.upload(t, header, data); err != nil {
				t.Fatal(err)
			}
			f.report(t, f.agentMachine, f.part.testSourcePacked, &linkv1.Event{Report: &linkv1.Event_TestSourcePacked{TestSourcePacked: &linkv1.TestSourcePacked{RunId: pack.RunId, Result: &linkv1.TestSourcePacked_Source{Source: &linkv1.TestSource{TreeId: tree, Commit: &base}}}}})
			if err := f.part.pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			job := f.commands.take(runner)[0].GetListTests()
			f.report(t, runner, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{JobId: job.GetJobId(), Pages: 1, ItemCount: 1, Items: []string{"pkg TestOld"}}}})
			failPart()
			checkAccount("verified that every current failure also failed")
			req.BaseCommit = strings.Repeat("e", 40)
			if err := finish(); err == nil {
				t.Fatal("accepted a different base")
			}
			req.BaseCommit = base
			if err := finish(); err != nil {
				t.Fatal(err)
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				result, err := board.New(f.store, nil, nil).ReadTask(ctx, tx, f.agent, &linkv1.ReadTaskRequest{TaskId: req.TaskId})
				if err != nil {
					return err
				}
				a := result.AcceptedTestFailures
				if len(a) != 1 || a[0].RunId != id || a[0].BaseRunId != pack.RunId || a[0].BaseCommit != base || a[0].SuiteKey != "unit" || a[0].Os != "linux" || strings.Join(a[0].Tests, ",") != "pkg TestOld" {
					t.Fatalf("wrong task evidence %v", a)
				}
				var brief string
				if err := tx.QueryRow(ctx, "SELECT brief FROM tasks WHERE subject_task_id=$1", req.TaskId).Scan(&brief); err != nil {
					return err
				}
				if !strings.Contains(brief, pack.RunId) || !strings.Contains(brief, "pkg TestOld") || strings.Contains(brief, "run "+id+" passed") {
					t.Fatal(brief)
				}
				return nil
			})
		})
	}
}

// The full project check can reuse a prior clean suite (including an import
// baseline), but a more recent incomplete or changed result holds the merge.
func TestBaseFailureProject(t *testing.T) {
	for _, backend := range []string{"postgres", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			var f *fixture
			if backend == "sqlite" {
				f = newSQLiteFixture(t)
			} else {
				f = newFixture(t, "base_project")
			}
			base := strings.Repeat("a", 40)
			head := strings.Repeat("b", 40)
			def := `{"full_run":"before_merge","suites":[{"key":"unit","kind":"go"}]}`
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				exec := func(sql string, args ...any) {
					t.Helper()
					if _, err := tx.Exec(ctx, sql, args...); err != nil {
						t.Fatal(err)
					}
				}
				exec("INSERT INTO test_definitions(repository_id,definition,sha256) VALUES ($1,$2,$3)", f.repository, def, make([]byte, 32))
				exec("INSERT INTO project_merges(project_id,state,target,requested_at) VALUES($1,'waiting','main',clock_timestamp())", f.project)
				seed := func(id, commit, branch, ancestor, class string, results map[string]int) {
					t.Helper()
					exec(`INSERT INTO test_runs(id,repository_id,project_id,class,scope,commit,tree_id,with_changes,source_bytes,source_sha256,definition,definition_sha256,
 definition_differs,state,full_branch,base_commit)
 SELECT $1,repository_id,$2,$3,2,$4,$4,false,1,sha256,definition,sha256,false,'running',$5,$6 FROM test_definitions`, id, f.project, class, commit, branch, ancestor)
					exec(`INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms,items) VALUES($1,'unit','linux',0,'failed',5000,$2)`, id, len(results))
					for item, outcome := range results {
						exec(`INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms) VALUES($1,'unit','linux',$2,'job',$3,$4,1,5000)`, id, item, f.agentMachine, outcome)
					}
					if err := f.part.finishRunIfDone(ctx, tx, id); err != nil {
						t.Fatal(err)
					}
				}
				seed("baseline", base, "", "", "check", map[string]int{"old": 2, "existing": 1})
				for i, tc := range []struct {
					name  string
					items map[string]int
					allow bool
				}{
					{"same", map[string]int{"old": 2, "existing": 1, "new": 1}, true},
					{"different failure", map[string]int{"old": 1, "existing": 2}, false},
					{"new failure", map[string]int{"old": 2, "existing": 2}, false},
					{"vanished pass", map[string]int{"old": 2}, false},
					{"skipped", map[string]int{"old": 2, "existing": 3}, false},
					{"timed out", map[string]int{"old": 2, "existing": 4}, false},
					{"missing", map[string]int{"old": 2, "existing": 5}, false},
					{"only failed beside others", map[string]int{"old": 2, "existing": 6}, false},
					{"memory cap", map[string]int{"old": 2, "existing": 7}, false},
				} {
					id := strings.Repeat("x", i+1)
					seed(id, head, "work", base, "full", tc.items)
					var bell bool
					if err := tx.QueryRow(ctx, "SELECT bell FROM test_runs WHERE id=$1", id).Scan(&bell); err != nil || bell == tc.allow {
						t.Fatalf("%s: bell=%v err=%v", tc.name, bell, err)
					}
					got, required, err := f.part.MergeTestHead(ctx, tx, f.project)
					if err != nil || !required || (got == head) != tc.allow {
						t.Fatalf("%s gave %q required=%v err=%v", tc.name, got, required, err)
					}
				}
				exec("UPDATE test_results SET outcome=2 WHERE run_id='baseline' AND item='existing'")
				seed("repair", head, "work", base, "full", map[string]int{"old": 2, "existing": 1})
				if got, _, err := f.part.MergeTestHead(ctx, tx, f.project); err != nil || got != head {
					t.Fatalf("repaired failure blocked: %q %v", got, err)
				}
				seed("skip-failure", head, "work", base, "full", map[string]int{"old": 2, "existing": 3})
				if got, _, err := f.part.MergeTestHead(ctx, tx, f.project); err != nil || got != "" {
					t.Fatalf("failed to skipped counted: %q %v", got, err)
				}
				exec("UPDATE test_results SET outcome=3 WHERE run_id='baseline' AND item='existing'")
				seed("skip-both", head, "work", base, "full", map[string]int{"old": 2, "existing": 3})
				if got, _, err := f.part.MergeTestHead(ctx, tx, f.project); err != nil || got != head {
					t.Fatalf("unchanged skip blocked: %q %v", got, err)
				}
				exec("UPDATE test_results SET outcome=1 WHERE run_id='baseline' AND item='existing'")
				// Each invalid baseline must block an otherwise exact match.
				for i, change := range []string{
					"UPDATE test_legs SET items=3 WHERE run_id='baseline'",
					"UPDATE test_legs SET state='stopped' WHERE run_id='baseline'",
					"UPDATE test_legs SET os='macos' WHERE run_id='baseline'",
					"UPDATE test_results SET duration_ms=6000 WHERE run_id='baseline'",
					"UPDATE test_runs SET with_changes=true WHERE id='baseline'",
					"UPDATE test_runs SET state='errored' WHERE id='baseline'",
					"UPDATE test_runs SET definition='{}' WHERE id='baseline'",
				} {
					exec(change)
					seed(strings.Repeat("z", i+1), head, "work", base, "full", map[string]int{"old": 2, "existing": 1})
					if got, _, err := f.part.MergeTestHead(ctx, tx, f.project); err != nil || got != "" {
						t.Fatalf("accepted %s: %q %v", change, got, err)
					}
					exec("UPDATE test_legs SET items=2,state='failed',os='linux' WHERE run_id='baseline'")
					exec("UPDATE test_results SET duration_ms=1 WHERE run_id='baseline'")
					exec("UPDATE test_runs SET with_changes=false,state='failed',definition=$1 WHERE id='baseline'", def)
				}
				for i, unnamed := range []struct{ definition, item string }{
					{def, "pkg [build failed]"},
					{`{"full_run":"before_merge","suites":[{"key":"unit","kind":"command","command":{"whole":"test"}}]}`, "unit"},
				} {
					exec("UPDATE test_definitions SET definition=$1", unnamed.definition)
					exec("UPDATE test_runs SET definition=$1 WHERE id='baseline'", unnamed.definition)
					exec("UPDATE test_results SET item=$1 WHERE run_id='baseline' AND outcome=2", unnamed.item)
					id := strings.Repeat("zzzzzzzz", i+1)
					seed(id, head, "work", base, "full", map[string]int{unnamed.item: 2, "existing": 1})
					if got, _, err := f.part.MergeTestHead(ctx, tx, f.project); err != nil || got != "" {
						t.Fatalf("accepted synthetic item %s: %q %v", unnamed.item, got, err)
					}
				}
				return nil
			})
		})
	}
}

func TestBaseFailureCannotCatchAMutation(t *testing.T) {
	t.Parallel()
	f := newSQLiteFixture(t)
	def, err := ParseDefinition(mutationGoDefinition)
	if err != nil {
		t.Fatal(err)
	}
	sel, err := def.Select([]string{"logic.go", "other.go"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		for _, id := range []string{"original", "edit"} {
			if _, err := tx.Exec(ctx, `INSERT INTO test_runs(id,repository_id,class,scope,tree_id,with_changes,source_bytes,
 source_sha256,definition,definition_sha256,definition_differs,state,finished_at)
 VALUES($1,$2,'check',1,'tree',true,1,$3,$4,$3,false,'failed',clock_timestamp())`, id, f.repository, make([]byte, 32), mutationGoDefinition); err != nil {
				return err
			}
			for _, item := range []string{"TestHigher", "TestOther"} {
				outcome := 2
				if item == "TestOther" && id == "original" {
					outcome = 1
				}
				if _, err := tx.Exec(ctx, `INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,output,duration_ms,budget_ms)
 VALUES($1,'unit','linux',$2,'job',$3,$4,$5,1,5000)`, id, "fixture "+item, f.agentMachine, outcome, "--- FAIL: "+item+" (0.01s)"); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE test_runs SET accepted_failures='[{"suite_key":"unit","os":"linux","tests":["fixture TestHigher"]}]' WHERE id='original'`); err != nil {
			return err
		}
		verdict, caught, err := mutationVerdict(ctx, tx, "original", "edit", legFailed, sel, def)
		if err != nil || verdict != "caught" || strings.Join(caught, ",") != "unit linux fixture TestOther" {
			t.Fatalf("mixed failures gave %s %v %v", verdict, caught, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE test_results SET outcome=1 WHERE run_id='edit' AND item='fixture TestOther'`); err != nil {
			return err
		}
		verdict, caught, err = mutationVerdict(ctx, tx, "original", "edit", legFailed, sel, def)
		if err != nil || verdict == "caught" || len(caught) > 0 {
			t.Fatalf("credited old failure: %s %v %v", verdict, caught, err)
		}
		return nil
	})
}

func TestBaseFailureIndexedCatalog(t *testing.T) {
	t.Parallel()
	f, source, req, finish := indexedGate(t, []string{"src/a"})
	base := strings.Repeat("f", 40)
	req.BaseCommit = base
	source.BaseCommit = base
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO test_runs(id,repository_id,class,scope,tree_id,commit,with_changes,source_bytes,source_sha256,
 definition,definition_sha256,definition_differs,state,finished_at)
 SELECT 'base',repository_id,'check',2,'tree',$1,false,1,sha256,definition,sha256,false,'failed',now() FROM test_definitions`, base); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms,items,archived_items_done)
 VALUES('base','unit','linux',0,'failed',5000,2,2);
 INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms)
 VALUES('base','unit','linux','alpha','job','machine',2,1,5000),('base','unit','linux','beta','job','machine',1,1,5000)`)
		return err
	})
	for _, listed := range [][]string{{"alpha"}, {"alpha", "beta"}} {
		startPoolLeg(t, f, source, runner, listed)
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		job := f.commands.take(runner)[0].GetRunTestPart()
		if strings.Join(job.Items, ",") != "alpha" {
			t.Fatal("wrong selection", job.Items)
		}
		f.report(t, runner, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
			JobId: job.JobId, Results: []*linkv1.TestItemResult{{Item: "alpha", Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED}},
		}}})
		f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{JobId: job.JobId, ResultCount: 1}}})
		if err := finish(); len(listed) == 1 {
			requireTestHold(t, err, "required tests")
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

// A failed pack, a stopped job and missing evidence must not poison a
// repository's base. Each request gets one final answer, even across retries.
func TestBaseRunRecovery(t *testing.T) {
	onBothDatabases(t, "base recovery", func(t *testing.T, f *fixture) {
		f, _, req, _ := taskGateFixture(t, f, linkv1.TaskKind_TASK_KIND_BUILD)
		var builder string
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if err := tx.QueryRow(ctx, "SELECT holder_agent_id FROM tasks WHERE id=$1", req.TaskId).Scan(&builder); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path)
 SELECT folder_id,repository_id,machine_id,'/checkout' FROM projects WHERE id=$1`, f.project)
			return err
		})
		notices := map[string][]string{}
		f.part.SetNotice(func(_ context.Context, _ *store.Tx, _, agent, text string) error {
			notices[agent] = append(notices[agent], text)
			return nil
		})
		pending := func(want bool) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				got, err := RunPending(ctx, tx, []string{builder}, nil)
				if err == nil && got != want {
					t.Fatalf("pending=%v, want %v", got, want)
				}
				return err
			})
		}
		deliver := func() {
			t.Helper()
			for range 2 {
				if err := f.part.deliverNotices(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
		}
		leg := func(ctx context.Context, tx *store.Tx, id, state, item string) error {
			if _, err := tx.Exec(ctx, `INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms,items)
 VALUES($1,'unit','linux',0,$2,5000,1)`, id, state); err != nil {
				return err
			}
			if item != "" {
				if _, err := tx.Exec(ctx, `INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms)
 VALUES($1,'unit','linux',$2,'job',$3,2,1,5000)`, id, item, f.agentMachine); err != nil {
					return err
				}
			}
			return f.part.finishRunIfDone(ctx, tx, id)
		}
		start := func(base string, pack bool) (string, string) {
			t.Helper()
			clear(notices)
			id := newID(t)
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO test_runs(id,repository_id,project_id,agent_id,agent_machine_id,class,scope,commit,tree_id,with_changes,
 source_bytes,source_sha256,definition,definition_sha256,definition_differs,state,base_commit)
 VALUES($1,$2,$3,$4,$5,'full',2,'head','tree',false,1,$6,'{"suites":[{"key":"unit","kind":"go"}]}',$6,false,'running',$7)`,
					id, f.repository, f.project, builder, f.agentMachine, make([]byte, 32), base); err != nil {
					return err
				}
				return leg(ctx, tx, id, legFailed, "TestOld")
			})
			cmds := f.commands.take(f.agentMachine)
			if !pack {
				if len(cmds) != 0 {
					t.Fatal("unexpected pack", cmds)
				}
				return id, ""
			}
			if len(cmds) != 1 || cmds[0].GetPackTestSource().GetCommit() != base {
				t.Fatalf("wanted one pack at %s, got %v", base, cmds)
			}
			deliver()
			if got := notices[builder]; len(got) != 1 || !strings.Contains(got[0], "comparison is pending") || !strings.Contains(got[0], "TestOld") || len(notices[f.agent]) != 0 {
				t.Fatalf("wanted a single immediate failure notice for the builder: %v", notices)
			}
			clear(notices)
			pending(true)
			return id, cmds[0].GetPackTestSource().RunId
		}
		check := func(want string, limited bool) {
			t.Helper()
			deliver()
			if got := notices[builder]; len(got) != 1 || !strings.Contains(got[0], want) {
				t.Fatalf("wanted one builder notice containing %q, got %v", want, got)
			}
			if got := notices[f.agent]; limited && (len(got) != 1 || !strings.Contains(got[0], "no machine fits")) || !limited && len(got) != 0 {
				t.Fatalf("lead notices %v", got)
			}
			pending(false)
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				var bell bool
				err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM test_runs WHERE comparison_suite<>'' AND bell)").Scan(&bell)
				if bell {
					t.Fatal("base rang the owner's bell")
				}
				return err
			})
		}
		end := func(id, state, item string) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE test_runs SET tree_id='packed',packing_machine_id=NULL,state='running' WHERE id=$1", id); err != nil {
					return err
				}
				return leg(ctx, tx, id, state, item)
			})
		}
		base := strings.Repeat("a", 40)
		_, id := start(base, true)
		f.write(t, func(ctx context.Context, tx *store.Tx) error { return f.part.stopRun(ctx, tx, id, "") })
		check("stopped", false)
		_, id = start(base, true)
		f.report(t, f.agentMachine, f.part.testSourcePacked, &linkv1.Event{Report: &linkv1.Event_TestSourcePacked{TestSourcePacked: &linkv1.TestSourcePacked{RunId: id}}})
		check("errored", false)
		_, id = start(base, true)
		end(id, legNoMachineFits, "")
		check("Limit reached", true)
		start(base, false)
		check("Limit reached", true)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE test_runs SET created_at=$1 WHERE comparison_suite<>''", time.Now().Add(-2*time.Hour))
			return err
		})
		_, id = start(base, true)
		end(id, legErrored, "")
		check("errored", false)
		candidate, id := start(base, true)
		end(id, legFailed, "TestOld")
		check("every current failure", false)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var bell bool
			if err := tx.QueryRow(ctx, "SELECT bell FROM test_runs WHERE id=$1", candidate).Scan(&bell); err != nil {
				return err
			}
			if bell {
				t.Fatal("accepted run remained on the bell")
			}
			_, err := tx.Exec(ctx, "DELETE FROM test_results WHERE run_id=$1", id)
			return err
		})
		_, id = start(base, true)
		end(id, legFailed, "TestOther")
		check("did not fail on the base", false)
		start(base, false)
		check("did not fail on the base", false)
		_, id = start(strings.Repeat("d", 40), true)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE test_runs SET created_at=$2 WHERE id=$1", id, time.Now().Add(-2*commandLifetime))
			return err
		})
		if err := f.part.expirePackingRuns(t.Context()); err != nil {
			t.Fatal(err)
		}
		check("errored", false)
		_, id = start(strings.Repeat("d", 40), true)
		end(id, legFailed, "TestOld")
		check("every current failure", false)
	})
}

// A known blocker releases the builder even if another suite is still running.
func TestBaseDefinitiveFailures(t *testing.T) {
	onBothDatabases(t, "definitive failures", func(t *testing.T, f *fixture) {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path)
 SELECT folder_id,repository_id,machine_id,'/checkout' FROM projects WHERE id=$1`, f.project)
			return err
		})
		start := func(id string, item string, outcome int) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO test_runs(id,repository_id,project_id,agent_id,agent_machine_id,class,scope,commit,tree_id,with_changes,
 source_bytes,source_sha256,definition,definition_sha256,definition_differs,state,base_commit)
 VALUES($1,$2,$3,$4,$5,'check',1,'head','tree',false,1,$6,'{"suites":[{"key":"one","kind":"go"},{"key":"two","kind":"go"}]}',$6,false,'running',$7)`,
					id, f.repository, f.project, f.agent, f.agentMachine, make([]byte, 32), strings.Repeat("a", 40)); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms,items)
 VALUES($1,'one','linux',0,'failed',5000,1),($1,'two','linux',1,'failed',5000,2)`, id); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms)
 VALUES($1,'one','linux','TestFirst','job',$2,2,1,5000),($1,'two','linux','TestOther','job',$2,2,1,5000),
 ($1,'two','linux',$3,'job',$2,$4,1,5000)`, id, f.agentMachine, item, outcome); err != nil {
					return err
				}
				return f.part.finishRunIfDone(ctx, tx, id)
			})
		}
		notice := func(waiting bool, words ...string) {
			t.Helper()
			for range 2 {
				if err := f.part.deliverNotices(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if len(f.notices) != 1 || strings.Contains(f.notices[0], "comparison is pending") != waiting {
				t.Fatalf("waiting=%t, got %v", waiting, f.notices)
			}
			for _, word := range words {
				if !strings.Contains(f.notices[0], word) {
					t.Fatalf("missing %q in %s", word, f.notices[0])
				}
			}
			f.notices = nil
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				got, err := RunPending(ctx, tx, []string{f.agent}, nil)
				if err == nil && got != waiting {
					t.Fatalf("pending=%t want %t", got, waiting)
				}
				return err
			})
		}
		start("timeout", "TestTimeout", 4)
		notice(false, "TestTimeout", "cannot excuse")
		start("build", "pkg [build failed]", 2)
		notice(false, "pkg [build failed]", "individual test names")
		if cmds := f.commands.take(f.agentMachine); len(cmds) != 0 {
			t.Fatalf("unnecessary base runs: %v", cmds)
		}

		start("new", "TestNew", 2)
		notice(true, "TestFirst", "TestOther", "TestNew")
		if cmds := f.commands.take(f.agentMachine); len(cmds) != 2 {
			t.Fatalf("expected two comparison runs: %v", cmds)
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var id string
			if err := tx.QueryRow(ctx, `UPDATE test_runs SET tree_id='packed',packing_machine_id=NULL,state='running' WHERE comparison_suite='two' RETURNING id`).Scan(&id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms,items)
 VALUES($1,'two','linux',0,'failed',5000,1)`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms)
 VALUES($1,'two','linux','TestOther','job',$2,2,1,5000)`, id, f.agentMachine); err != nil {
				return err
			}
			return f.part.finishRunIfDone(ctx, tx, id)
		})
		notice(false, "did not fail on the base", "TestNew")
		start("skipped", "TestAdded", 3)
		notice(false, "TestAdded", "cannot show whether its own code skipped it from the start")
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var id string
			if err := tx.QueryRow(ctx, "SELECT id FROM test_runs WHERE comparison_suite='one'").Scan(&id); err != nil {
				return err
			}
			return f.part.stopRun(ctx, tx, id, "")
		})
		if err := f.part.deliverNotices(t.Context()); err != nil || len(f.notices) != 0 {
			t.Fatalf("duplicate verdicts %v, error %v", f.notices, err)
		}
	})
}
