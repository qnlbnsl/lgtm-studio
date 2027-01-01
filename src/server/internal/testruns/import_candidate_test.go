package testruns

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// unitExtras is a saved Extras decision for the suite unit of the definition that the owner confirmed.
func unitExtras(definition string) string {
	return `{"cells":[{"component":"apps/web","part":"IMPORT_PART_TESTS","timing":"TIMING_NOW"}],"suites":["unit"],"testDefinitionSha256":"` + DefinitionDigest(definition) + `"}`
}

const selectedUnitDefinition = `{"suites":[{"key":"unit","kind":"go","go":{"packages":["./apps/web/..."]},"needs":{"tools":["go>=1.22"]}}]}`

func TestImportBaselineIsPrivateAndPinned(t *testing.T) {
	t.Parallel()
	testImportBaselineIsPrivateAndPinned(t, newFixture(t, "candidate"))
}

func TestSQLiteImportBaselineIsPrivateAndPinned(t *testing.T) {
	t.Parallel()
	testImportBaselineIsPrivateAndPinned(t, newSQLiteFixture(t))
}

func testImportBaselineIsPrivateAndPinned(t *testing.T, f *fixture) {
	head := strings.Repeat("a", 40)
	data := []byte("candidate")
	if _, err := f.upload(t, f.header(head, data), data); err != nil {
		t.Fatal(err)
	}
	definition := selectedUnitDefinition
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_deliverables='[\"Verify configured test suites\"]', import_request_id=$2,import_start_commit=$3, import_extras=$4 WHERE id=$1", f.project, newID(t), head, unitExtras(selectedUnitDefinition)); err != nil {
			return err
		}
		if err := StageImport(ctx, tx, f.project, &definition, nil, nil, ""); err != nil {
			return err
		}
		if err := KeepPriorSettings(ctx, tx, f.project); err != nil {
			return err
		}
		source := &link.TestSource{TreeId: head, Commit: &head, Definition: &definition, BaseCommit: strings.Repeat("f", 40)}
		req := &link.RunTestsRequest{Source: source, Suites: []string{"unit"}, Scope: link.TestScope_TEST_SCOPE_ALL}
		run := func() (*link.RunTestsResult, error) {
			return f.part.RunTests(ctx, tx, f.agentMachine, f.agent, f.start, req)
		}
		if _, err := run(); err == nil {
			t.Fatal("discovery triggered execution")
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET testing='baseline' WHERE project_id=$1", f.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part) VALUES($1,'tests')", f.project); err != nil {
			return err
		}
		worker := newID(t)
		if _, err := tx.Exec(ctx, `INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,start_id,run_id,last_turn,holds_folder,last_item_number,thread_revision,state_thread_revision,role,started_by_agent_id,task)
VALUES ($1,$2,$3,'Builder','claude',3,'idle',$4,$5,1,false,1,1,1,'builder',$6,'Read tests')`, worker, f.project, f.agentMachine, newID(t), newID(t), f.agent); err != nil {
			return err
		}
		if _, _, err := importBaseline(ctx, tx, f.project, worker, f.agentMachine, req); err == nil {
			t.Fatal("A non-lead could start the authorized import baseline")
		}
		failure := &link.CallToolRequest{AgentId: f.agent, Tool: &link.CallToolRequest_RunTests{RunTests: &link.RunTestsRequest{
			Suites: []string{"unit"}, Scope: link.TestScope_TEST_SCOPE_ALL, Commit: &head, SourcePreparationFailure: "upload_failed",
		}}}
		if response, err := f.part.CallTool(ctx, tx, f.agentMachine, failure); err != nil || response.GetRefusal() == nil {
			t.Fatal("Missing upload failure", err)
		}
		// Only the exact suites of Extras run, whatever the requirements ask for.
		for _, suites := range [][]string{nil, {"other"}, {"unit", "other"}} {
			req.Suites = suites
			if _, err := run(); err == nil {
				t.Fatalf("the suites %v ran", suites)
			}
		}
		req.Suites = []string{"unit"}
		stale := definition + " "
		source.Definition = &stale
		if _, err := run(); err == nil {
			t.Fatal("stale settings accepted")
		}
		// Even an exact copy of a staged definition needs the owner's confirmation of that definition.
		replace := func(text string) {
			if _, err := tx.Exec(ctx, "UPDATE import_options SET test_definition=$2 WHERE project_id=$1", f.project, text); err != nil {
				t.Fatal(err)
			}
		}
		replace(stale)
		if _, err := run(); err == nil {
			t.Fatal("a definition ran that the owner never confirmed")
		}
		if msg, err := CheckImportSettings(ctx, tx, f.project, &stale, nil); err != nil || !strings.Contains(msg, "did not confirm") {
			t.Fatalf("delivery of an unconfirmed definition: %q %v", msg, err)
		}
		// Without a definition there is nothing that the owner confirmed.
		replace("")
		source.Definition = nil
		if _, err := run(); err == nil {
			t.Fatal("tests ran without a definition")
		}
		replace(definition)
		source.Definition = &definition
		result, err := run()
		if err != nil {
			return err
		}
		// A fresh or retried job always gets the same approved source bytes
		// and the same test selection, even when there was no online runner.
		for _, kind := range []string{"list", "part"} {
			job := newID(t)
			if _, err := tx.Exec(ctx, `INSERT INTO test_jobs(id,run_id,suite_key,os,kind,state)
   SELECT $1,run_id,suite_key,os,$2,'stopped' FROM test_legs WHERE run_id=$3 LIMIT 1`, job, kind, result.RunId); err != nil {
				return err
			}
			commands, err := f.part.jobCommands(ctx, tx, job, 1)
			if err != nil || len(commands) != 1 {
				t.Fatal(kind, commands, err)
			}
			cmd := commands[0]
			text, selection := cmd.GetListTests().GetDefinition(), cmd.GetListTests().GetImportSelection()
			if kind == "part" {
				text, selection = cmd.GetRunTestPart().GetDefinition(), cmd.GetRunTestPart().GetImportSelection()
			}
			if text != definition || selection.GetTestDefinitionSha256() != DefinitionDigest(definition) || len(selection.GetCells()) != 1 || selection.Cells[0].Component != "apps/web" || len(selection.Suites) != 1 || selection.Suites[0] != "unit" {
				t.Fatal("lost authorization", kind, text, selection)
			}
			replace(stale)
			if _, err := f.part.jobCommands(ctx, tx, job, 1); err != errImportConsent {
				t.Fatal("changed baseline dispatched", err)
			}
			replace(definition)
		}
		read := &link.ReadTestRunRequest{RunId: result.RunId}
		if _, err := f.part.ReadTestRun(ctx, tx, worker, read); err == nil {
			t.Fatal("An import worker read the baseline")
		}
		if _, err := f.part.ReadTestRun(ctx, tx, f.agent, read); err != nil {
			t.Fatalf("The import lead could not read its baseline: %v", err)
		}
		var failed string
		if err := tx.QueryRow(ctx, "SELECT failed_baseline_commit FROM import_options WHERE project_id=$1", f.project).Scan(&failed); err != nil || failed != "" {
			t.Fatal("Successful retry retained failure", failed, err)
		}
		if _, err := f.part.CallTool(ctx, tx, f.agentMachine, failure); err == nil {
			t.Fatal("Late failure replaced a run")
		}
		again, err := run()
		if err != nil || again.RunId != result.RunId || again.BaselineNotice == "" || result.BaselineNotice != "" {
			t.Fatal("repeat scheduled a second run", err)
		}
		if _, found, err := readApproved(ctx, tx, f.repository); found || err != nil {
			t.Fatal("changed live settings", err)
		}
		if msg, err := CheckImportSettings(ctx, tx, f.project, &stale, nil); err != nil || msg == "" {
			t.Fatal("missing delivery check", err)
		}
		if msg, err := CheckImportSettings(ctx, tx, f.project, &definition, nil); err != nil || msg != "" {
			t.Fatal(msg, err)
		}
		if pending, err := PendingBaseline(ctx, tx, f.project); err != nil || !pending {
			t.Fatal("unavailable runner not deferred", err)
		}
		// A completed baseline reports failures to the owner without requiring
		// a second, unapproved run or a repair during import.
		if tag, err := tx.Exec(ctx, "UPDATE test_runs SET state='running',finished_at=NULL WHERE id=$1 AND base_commit=''", result.RunId); err != nil || tag.RowsAffected() != 1 {
			t.Fatal("import inherited a worktree comparison", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE test_legs SET state='failed',items=1 WHERE run_id=$1", result.RunId); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms)
		 SELECT run_id,suite_key,os,'pkg TestExisting','job',$2,2,1,1000 FROM test_legs WHERE run_id=$1`, result.RunId, f.agentMachine); err != nil {
			return err
		}
		if err := f.part.finishRunIfDone(ctx, tx, result.RunId); err != nil {
			return err
		}
		if pending, err := PendingBaseline(ctx, tx, f.project); err != nil || pending {
			t.Fatal("completed failures held the import", err)
		}
		if msg, err := CheckImportSettings(ctx, tx, f.project, &definition, nil); err != nil || msg != "" {
			t.Fatal(msg, err)
		}
		if err := PromoteImport(ctx, tx, f.project); err != nil {
			return err
		}
		if d, found, err := readApproved(ctx, tx, f.repository); err != nil || !found || d.Text != definition {
			t.Fatal("promotion lost settings", err)
		}
		return nil
	})
}

func TestImportBaselineOutcomes(t *testing.T) {
	t.Parallel()
	if baselineState("passed", 1, 0, 0, 1, 0) != "not run" ||
		baselineState("failed", 4, 2, 1, 0, 1) != "partial" ||
		baselineState("failed", 4, 2, 1, 1, 0) != "executed" ||
		baselineState("errored", 0, 0, 0, 0, 0) != "not run" ||
		baselineState("passed", 2, 1, 0, 0, 0) != "partial" {
		t.Fatal("baseline coverage misreported")
	}
}

func TestImportBaselinePreparationRecovery(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			var f *fixture
			if engine == "SQLite" {
				f = newSQLiteFixture(t)
			} else {
				f = newFixture(t, "baseline_failure")
			}
			head, def := strings.Repeat("a", 40), selectedUnitDefinition
			deferReq := &link.CallToolRequest{AgentId: f.agent, Tool: &link.CallToolRequest_DeferImportBaseline{DeferImportBaseline: &link.DeferImportBaselineRequest{Commit: head}}}
			failedReq := &link.CallToolRequest{AgentId: f.agent, Tool: &link.CallToolRequest_RunTests{RunTests: &link.RunTestsRequest{Suites: []string{"unit"}, Scope: link.TestScope_TEST_SCOPE_ALL, Commit: &head, SourcePreparationFailure: "too_large"}}}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id=$2,import_start_commit=$3, import_extras=$4 WHERE id=$1", f.project, newID(t), head, unitExtras(selectedUnitDefinition)); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part) VALUES($1,'tests')", f.project); err != nil {
					return err
				}
				if err := StageImport(ctx, tx, f.project, &def, nil, nil, ""); err != nil {
					return err
				}
				if _, err := f.part.CallTool(ctx, tx, f.agentMachine, failedReq); err == nil {
					t.Fatal("Failure recorded without baseline authorization")
				}
				if _, err := tx.Exec(ctx, "UPDATE import_options SET testing='baseline' WHERE project_id=$1", f.project); err != nil {
					return err
				}
				if _, err := f.part.CallTool(ctx, tx, f.agentMachine, deferReq); err == nil {
					t.Fatal("Skipped baseline without an attempt")
				}
				if _, err := f.part.CallTool(ctx, tx, "another-machine", failedReq); err == nil {
					t.Fatal("Accepted a report from another machine")
				}
				result, err := f.part.CallTool(ctx, tx, f.agentMachine, failedReq)
				if err != nil || !strings.Contains(result.GetRefusal().GetSentence(), "256 MiB") {
					t.Fatalf("snapshot failure: %v %v", result, err)
				}
				return nil
			})
			// Resume from durable state in a separate transaction.
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if msg, err := CheckImportSettings(ctx, tx, f.project, &def, nil); err != nil || !strings.Contains(msg, "defer_import_baseline") {
					t.Fatalf("recovery: %q %v", msg, err)
				}
				deferReq.GetDeferImportBaseline().Commit = strings.Repeat("b", 40)
				if _, err := f.part.CallTool(ctx, tx, f.agentMachine, deferReq); err == nil {
					t.Fatal("Deferred a different commit")
				}
				deferReq.GetDeferImportBaseline().Commit = head
				result, err := f.part.CallTool(ctx, tx, f.agentMachine, deferReq)
				if err != nil || result.GetDeferImportBaseline() == nil {
					t.Fatalf("deferral: %v %v", result, err)
				}
				return nil
			})
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if msg, err := CheckImportSettings(ctx, tx, f.project, &def, nil); err != nil || msg != "" {
					t.Fatalf("delivery blocked: %q %v", msg, err)
				}
				if pending, err := PendingBaseline(ctx, tx, f.project); err != nil || !pending {
					t.Fatal("lost pending tests", err)
				}
				var detail string
				if err := tx.QueryRow(ctx, "SELECT detail FROM import_discovery WHERE project_id=$1 AND part='tests'", f.project).Scan(&detail); err != nil {
					return err
				}
				if !strings.Contains(detail, head+" · not run") || !strings.Contains(detail, "Deferred") || !strings.Contains(detail, "256 MiB") {
					t.Fatal(detail)
				}
				if _, _, err := importBaseline(ctx, tx, f.project, f.agent, f.agentMachine, &link.RunTestsRequest{Suites: []string{"unit"}, Scope: link.TestScope_TEST_SCOPE_ALL, Source: &link.TestSource{Commit: &head, Definition: &def}}); err == nil {
					t.Fatal("Deferred baseline started")
				}
				return PromoteImport(ctx, tx, f.project)
			})
		})
	}
}

func TestImportPromotionKeepsOrdinaryRunsInScope(t *testing.T) {
	t.Parallel()
	checkImportPromotion(t, newFixture(t, "promotion"))
}

func TestSQLiteImportPromotionKeepsOrdinaryRunsInScope(t *testing.T) {
	t.Parallel()
	checkImportPromotion(t, newSQLiteFixture(t))
}

func checkImportPromotion(t *testing.T, f *fixture) {
	head, data := strings.Repeat("b", 40), []byte("two suites")
	if _, err := f.upload(t, f.header(head, data), data); err != nil {
		t.Fatal(err)
	}
	candidate := `{"suites":[{"key":"unit","kind":"go","go":{"packages":["./apps/web/..."],"race":true}},{"key":"mobile","kind":"go","go":{"packages":["./apps/mobile/..."]}}],"full_run":"scheduled","interval_hours":1}`
	prior := `{"suites":[{"key":"unit","kind":"go"},{"key":"existing","kind":"go"}],"full_run":"before_merge"}`
	source := &link.TestSource{TreeId: head, Commit: &head, Definition: &candidate}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		digest := sha256.Sum256([]byte(prior))
		if _, err := tx.Exec(ctx, "INSERT INTO test_definitions(repository_id,definition,sha256) VALUES($1,$2,$3)", f.repository, prior, digest[:]); err != nil {
			return err
		}
		if err := RegisterDefinition(ctx, tx, f.repository, candidate); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id=$2,import_start_commit=$3,import_extras=$4 WHERE id=$1", f.project, newID(t), head, unitExtras(candidate)); err != nil {
			return err
		}
		if err := StageImport(ctx, tx, f.project, &candidate, nil, nil, ""); err != nil {
			return err
		}
		if err := KeepPriorSettings(ctx, tx, f.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET testing='baseline' WHERE project_id=$1", f.project); err != nil {
			return err
		}
		run, err := f.part.RunTests(ctx, tx, f.agentMachine, f.agent, f.start, &link.RunTestsRequest{Source: source, Scope: link.TestScope_TEST_SCOPE_ALL, Suites: []string{"unit"}})
		if err != nil || len(run.Legs) != 1 || run.Legs[0].SuiteKey != "unit" {
			t.Fatal(run, err)
		}
		if message, err := CheckImportSettings(ctx, tx, f.project, &candidate, nil); err != nil || message != "" {
			t.Fatal(message, err)
		}
		if err := PromoteImport(ctx, tx, f.project); err != nil {
			return err
		}
		// Return the fixture's work project to ordinary scheduling.
		_, err = tx.Exec(ctx, "UPDATE projects SET import_request_id=NULL WHERE id=$1", f.project)
		return err
	})
	run, err := f.runTests(t, source)
	if err != nil || len(run.Legs) != 2 || run.Legs[0].SuiteKey != "unit" || run.Legs[1].SuiteKey != "existing" {
		t.Fatal("wrong suites on the next unfiltered run", run, err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		got, _, err := readApproved(ctx, tx, f.repository)
		if err != nil || !strings.Contains(got.Text, `"race":true`) || !strings.Contains(got.Text, `"full_run":"before_merge"`) {
			t.Fatal(got.Text, err)
		}
		var pending bool
		if err := tx.QueryRow(ctx, "SELECT decision IS NULL FROM test_proposals WHERE repository_id=$1 AND definition=$2", f.repository, candidate).Scan(&pending); err != nil || !pending {
			t.Fatal("full replacement should still require approval", err)
		}
		return nil
	})
}

func TestImportSuiteMergeWithoutPriorSettings(t *testing.T) {
	t.Parallel()
	candidate := `{"suites":[{"key":"web","kind":"go"},{"key":"mobile","kind":"go"}],"full_run":"before_merge"}`
	got, err := mergeImportSuites("", candidate, []string{"web"})
	if err != nil || got != `{"suites":[{"key":"web","kind":"go"}]}` {
		t.Fatal("the first selection must not set unrelated suites or policy", got, err)
	}
	if _, err := mergeImportSuites("", candidate, []string{"missing"}); err == nil {
		t.Fatal("unmatched key accepted")
	}
}

// A definition that the owner did not confirm in Extras reaches Tests as a proposal.
func TestImportPromotionNeedsTheConfirmedDefinition(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			var f *fixture
			if engine == "SQLite" {
				f = newSQLiteFixture(t)
			} else {
				f = newFixture(t, "confirmed")
			}
			changed := selectedUnitDefinition + " "
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id=$2,import_start_commit=$3,import_extras=$4 WHERE id=$1", f.project, newID(t), strings.Repeat("a", 40), unitExtras(selectedUnitDefinition)); err != nil {
					return err
				}
				if err := StageImport(ctx, tx, f.project, &changed, nil, nil, ""); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "UPDATE import_options SET testing='baseline' WHERE project_id=$1", f.project); err != nil {
					return err
				}
				if err := PromoteImport(ctx, tx, f.project); err != nil {
					return err
				}
				if _, found, err := readApproved(ctx, tx, f.repository); err != nil || found {
					t.Fatal("an unconfirmed definition was approved", err)
				}
				var waiting bool
				if err := tx.QueryRow(ctx, "SELECT decision IS NULL FROM test_proposals WHERE repository_id=$1 AND definition=$2", f.repository, changed).Scan(&waiting); err != nil || !waiting {
					t.Fatal("the owner cannot decide about the changed definition", err)
				}
				return nil
			})
		})
	}
}
