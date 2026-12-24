package testruns

import (
	"bytes"
	"context"
	"crypto/sha256"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

const poolDefinition = `{"suites":[{"key":"unit","kind":"go","paths":["**/*.go"]}]}`

func poolSource(t *testing.T, f *fixture) *linkv1.TestSource {
	t.Helper()
	tree := strings.Repeat("a", 40)
	if _, err := f.upload(t, f.header(tree, []byte("source")), []byte("source")); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(poolDefinition))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_definitions (repository_id, definition, sha256)
VALUES ($1, $2, $3)`, f.repository, poolDefinition, sum[:])
		return err
	})
	return &linkv1.TestSource{TreeId: tree}
}

func startPoolLeg(t *testing.T, f *fixture, source *linkv1.TestSource, lister string, items []string) string {
	t.Helper()
	run, err := f.runTests(t, source)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	commands := f.commands.take(lister)
	if len(commands) != 1 || commands[0].GetListTests() == nil {
		t.Fatalf("The lister received %v.", commands)
	}
	f.report(t, lister, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
		JobId: commands[0].GetListTests().GetJobId(), Pages: 1, ItemCount: uint32(len(items)), Items: items,
	}}})
	return run.GetRunId()
}

func finishPoolPart(t *testing.T, f *fixture, machine string, part *linkv1.RunTestPart, duration uint32) {
	t.Helper()
	finishMeasuredPart(t, f, machine, part, duration, 0, 0)
}
func finishMeasuredPart(t *testing.T, f *fixture, machine string, part *linkv1.RunTestPart, duration uint32, peak uint64, workers uint32) {
	t.Helper()
	results := make([]*linkv1.TestItemResult, 0, len(part.GetItems()))
	for _, item := range part.GetItems() {
		results = append(results, &linkv1.TestItemResult{Item: item, DurationMilliseconds: duration, Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED})
	}
	f.report(t, machine, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
		JobId: part.GetJobId(), Results: results,
	}}})
	f.report(t, machine, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
		JobId: part.GetJobId(), ResultCount: uint32(len(results)), WallMilliseconds: uint64(duration), PeakMemoryBytes: peak, PeakWorkers: workers,
	}}})
}

func TestPoolUsesMeasuredItemTimes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_measured_pool")
	lister := f.addMachine(t, "alpha", "linux", "amd64", true)
	source := poolSource(t, f)
	items := []string{"pkg TestA", "pkg TestB", "pkg TestC", "pkg TestD"}
	first := startPoolLeg(t, f, source, lister, items)
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, lister, f.commands.take(lister)[0].GetRunTestPart(), 40000)
	if got := f.run(t, first).GetState(); got != webv1.TestRunState_TEST_RUN_STATE_OVER_BUDGET {
		t.Fatalf("First run state was %v.", got)
	}
	other := f.addMachine(t, "beta", "linux", "amd64", true)
	second := startPoolLeg(t, f, source, lister, items)
	parts := f.run(t, second).GetLegs()[0].GetParts()
	if len(parts) != 2 {
		t.Fatalf("Measured work should make a second runner worthwhile. Got %v.", parts)
	}
	planned := map[string]uint64{}
	for _, part := range parts {
		planned[part.GetRunnerId()] = part.GetPlannedMilliseconds()
	}
	if planned[lister] != 120000 || planned[other] != 100000 {
		t.Fatalf("Planned times were %v. Want 120 seconds on the lister and 100 seconds on the other runner.", planned)
	}
}

func TestChangedScopeExcludesUnmatchedLeg(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_pool_changed")
	f.addMachine(t, "alpha", "linux", "amd64", true)
	source := poolSource(t, f)
	source.ChangedPathsKnown = true
	source.ChangedPaths = []string{"README.md"}
	run, err := f.runTests(t, source)
	if err != nil {
		t.Fatal(err)
	}
	if got := run.GetLegs()[0].GetState(); got != "not_affected" {
		t.Fatalf("A documentation-only change left the Go leg %q.", got)
	}
}

func TestFullRunProposesBudgetAndAppearsInTrend(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_pool_proposed_budget")
	lister := f.addMachine(t, "alpha", "linux", "amd64", true)
	source := poolSource(t, f)
	runID := startPoolLeg(t, f, source, lister, []string{"pkg TestA", "pkg TestB"})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE test_runs SET class = 'full', scope = 2, agent_id = NULL, agent_machine_id = NULL WHERE id = $1`, runID)
		return err
	})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, lister, f.commands.take(lister)[0].GetRunTestPart(), 20000)
	settings, err := f.part.GetTestSettings(t.Context(), connect.NewRequest(&webv1.GetTestSettingsRequest{RepositoryId: f.repository}))
	if err != nil {
		t.Fatal(err)
	}
	budget := settings.Msg.GetBudgets()[0]
	if budget.GetProposedSuiteBudgetSeconds() != 60 || budget.GetProposedFromRunId() != runID || budget.SuiteBudgetSeconds != nil {
		t.Errorf("The budget was %v. Want a proposal of 60 seconds and no enforced budget.", budget)
	}
	trend, err := f.part.GetTestTrend(t.Context(), connect.NewRequest(&webv1.GetTestTrendRequest{RepositoryId: f.repository, SuiteKey: "unit"}))
	if err != nil || len(trend.Msg.GetPoints()) != 1 || trend.Msg.GetPoints()[0].GetTestMilliseconds() != 40000 {
		t.Fatalf("The trend was %v, %v.", trend, err)
	}
}

func TestOwnerRunWaitsForItsOwnPackedSource(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_owner_pool_pack")
	source := poolSource(t, f)
	source.Commit = proto.String(strings.Repeat("b", 40))
	runner := f.addMachine(t, "alpha", "linux", "amd64", true)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
SELECT folder_id, repository_id, machine_id, '/checkout' FROM projects WHERE id = $1`, f.project); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE projects SET kind = 'repository', merge_target = NULL WHERE id = $1`, f.project)
		return err
	})
	req := request(f, &webv1.StartTestRunRequest{RepositoryId: f.repository})
	started, err := f.part.StartTestRun(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	runID := started.Msg.GetRun().GetId()
	again, err := f.part.StartTestRun(t.Context(), req)
	if err != nil || again.Msg.GetRun().GetId() != runID {
		t.Fatalf("Retry returned %v, %v.", again, err)
	}
	commands := f.commands.take(f.agentMachine)
	if len(commands) != 1 || commands[0].GetPackTestSource().GetBranch() != "main" ||
		commands[0].GetPackTestSource().GetRunId() != runID {
		t.Fatalf("The main checkout received %v.", commands)
	}
	header := f.header(source.GetTreeId(), []byte("source"))
	packed := &linkv1.Event{Report: &linkv1.Event_TestSourcePacked{TestSourcePacked: &linkv1.TestSourcePacked{
		RunId: runID, Result: &linkv1.TestSourcePacked_Source{Source: source},
		SizeBytes: header.GetSizeBytes(), Sha256: header.GetSha256(),
	}}}
	f.report(t, f.agentMachine, f.part.testSourcePacked, packed)
	if run := f.run(t, runID); run.GetTreeId() != "" || len(run.GetLegs()) != 0 {
		t.Fatalf("The run used a tree that the checkout never held for this run. Got %v.", run)
	}

	header.Owner = &linkv1.TestSourceHeader_RunId{RunId: runID}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		// The upload hook supplies the header after verifying its digest.
		return holdPackingSource(ctx, tx, header)
	})
	f.report(t, runner, f.part.testSourcePacked, packed)
	f.report(t, f.agentMachine, f.part.testSourcePacked, packed)
	run := f.run(t, runID)
	if run.GetCommit() != source.GetCommit() || run.GetTreeId() != source.GetTreeId() ||
		run.GetScope() != webv1.TestScope_TEST_SCOPE_ALL || len(run.GetLegs()) != 1 {
		t.Fatalf("The packed base branch did not start the full run. Got %v.", run)
	}
}

// A tree that the server already holds from an agent's run serves an owner's run, although this
// packing's bytes differ: git archive stamps the time of the packing (rule 19). The run keeps the
// stored byte count and digest, which the runners check (rule 21).
func TestOwnerRunTakesAHeldTreeWithOtherBytes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_owner_pool_held")
	source := poolSource(t, f)
	source.Commit = proto.String(strings.Repeat("b", 40))
	stored := f.header(source.GetTreeId(), []byte("source"))
	f.addMachine(t, "alpha", "linux", "amd64", true)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
SELECT folder_id, repository_id, machine_id, '/checkout' FROM projects WHERE id = $1`, f.project); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE projects SET kind = 'repository', merge_target = NULL WHERE id = $1`, f.project)
		return err
	})
	started, err := f.part.StartTestRun(t.Context(), request(f, &webv1.StartTestRunRequest{RepositoryId: f.repository}))
	if err != nil {
		t.Fatal(err)
	}
	runID := started.Msg.GetRun().GetId()
	header := f.header(source.GetTreeId(), []byte("source packed a second later"))
	header.Owner = &linkv1.TestSourceHeader_RunId{RunId: runID}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		held, err := f.part.HasTestSource(ctx, tx, f.agentMachine, header)
		if err != nil || !held {
			t.Fatalf("HasTestSource of a held tree with other bytes returned %v, %v. Want held.", held, err)
		}
		return nil
	})
	f.report(t, f.agentMachine, f.part.testSourcePacked, &linkv1.Event{Report: &linkv1.Event_TestSourcePacked{
		TestSourcePacked: &linkv1.TestSourcePacked{
			RunId: runID, Result: &linkv1.TestSourcePacked_Source{Source: source},
			SizeBytes: header.GetSizeBytes(), Sha256: header.GetSha256(),
		}}})
	if run := f.run(t, runID); run.GetTreeId() != source.GetTreeId() || len(run.GetLegs()) != 1 {
		t.Fatalf("The packed base branch did not start the full run on the held tree. Got %v.", run)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var size int64
		var digest []byte
		if err := tx.QueryRow(ctx, "SELECT source_bytes, source_sha256 FROM test_runs WHERE id = $1", runID).
			Scan(&size, &digest); err != nil {
			return err
		}
		if size != int64(stored.GetSizeBytes()) || !bytes.Equal(digest, stored.GetSha256()) {
			t.Fatalf("The run holds %d bytes with digest %x. Want the stored source's %d bytes and digest %x.",
				size, digest, stored.GetSizeBytes(), stored.GetSha256())
		}
		return nil
	})
}

func TestOwnerPackingLink(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "testruns_owner_link")
	cached := poolSource(t, f)
	runner := f.addMachine(t, "alpha", "linux", "amd64", true)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
SELECT folder_id, repository_id, machine_id, '/checkout' FROM projects WHERE id = $1`, f.project); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE projects SET kind = 'repository', merge_target = NULL WHERE id = $1`, f.project)
		return err
	})
	state := link.NewState(f.store, f.part.registry, link.NewHub())
	if err := f.part.Register(state); err != nil {
		t.Fatal(err)
	}
	stream, err := state.BecomeCurrent(t.Context(), f.agentMachine, newID(t), "127.0.0.1",
		link.RunAnnouncement{ID: newID(t), FirstEventNumber: 1})
	if err != nil {
		t.Fatal(err)
	}

	startRun := func(t *testing.T) string {
		t.Helper()
		response, err := f.part.StartTestRun(t.Context(), request(f, &webv1.StartTestRunRequest{RepositoryId: f.repository}))
		if err != nil {
			t.Fatal(err)
		}
		return response.Msg.GetRun().GetId()
	}
	applyPacked := func(t *testing.T, report *linkv1.TestSourcePacked) {
		t.Helper()
		stream.Mark++
		result, err := state.ApplyEvent(t.Context(), f.agentMachine, stream.ID, &linkv1.Event{
			Number: stream.Mark, Report: &linkv1.Event_TestSourcePacked{TestSourcePacked: report},
		})
		if err != nil || !result.Applied || result.Mark != stream.Mark {
			t.Fatalf("Applying the packing report returned %v, %v.", result, err)
		}
	}
	hasSource := func(t *testing.T, machine string, header *linkv1.TestSourceHeader) (bool, error) {
		t.Helper()
		var held bool
		var callErr error
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			held, callErr = f.part.HasTestSource(ctx, tx, machine, header)
			return nil
		})
		return held, callErr
	}

	t.Run("RegisteredFaultReport", func(t *testing.T) {
		// Serial. The cases share a runner and its recorded work.
		runID := startRun(t)
		applyPacked(t, &linkv1.TestSourcePacked{
			RunId: runID, Result: &linkv1.TestSourcePacked_Fault{Fault: linkv1.TestJobFault_TEST_JOB_FAULT_SOURCE_UNAVAILABLE},
		})
		if got := f.run(t, runID).GetState(); got != webv1.TestRunState_TEST_RUN_STATE_ERRORED {
			t.Fatalf("The packing fault left the owner run %v. Want errored.", got)
		}
	})

	t.Run("FolderFaults", func(t *testing.T) {
		// Serial. The cases share a runner and its recorded work.
		// Review m1 of issue 1718 and issue 2033: a source not packed from its attached folder keeps
		// the reason that says which fault the folder has, and the run's account gives its sentence.
		for _, tc := range []struct {
			fault    linkv1.TestJobFault
			failure  webv1.TestRunFailure
			sentence string
		}{
			{linkv1.TestJobFault_TEST_JOB_FAULT_FOLDER_GONE, webv1.TestRunFailure_TEST_RUN_FAILURE_FOLDER_GONE,
				"The folder at this path is gone."},
			{linkv1.TestJobFault_TEST_JOB_FAULT_NOT_A_GIT_REPOSITORY, webv1.TestRunFailure_TEST_RUN_FAILURE_NOT_A_GIT_REPOSITORY,
				"The folder at this path is not a Git repository."},
			{linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY, webv1.TestRunFailure_TEST_RUN_FAILURE_OTHER_REPOSITORY,
				"The folder at this path holds another repository."},
		} {
			runID := startRun(t)
			applyPacked(t, &linkv1.TestSourcePacked{
				RunId: runID, Result: &linkv1.TestSourcePacked_Fault{Fault: tc.fault},
			})
			run := f.run(t, runID)
			if run.GetState() != webv1.TestRunState_TEST_RUN_STATE_ERRORED || run.GetFailure() != tc.failure {
				t.Fatalf("The run is %v with the failure %v. Want errored with %v.", run.GetState(), run.GetFailure(), tc.failure)
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				account, err := runAccount(ctx, tx, runID, true)
				if err != nil || !strings.Contains(account, tc.sentence) {
					t.Errorf("The run's account lacks the sentence %q (%v):\n%s", tc.sentence, err, account)
				}
				return nil
			})
		}
	})

	for _, tc := range []struct {
		name, tree, data string
		cached           bool
	}{
		{"CacheHit", cached.GetTreeId(), "source", true},
		{"Upload", strings.Repeat("c", 40), "new source", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share a runner and its recorded work.
			runID := startRun(t)
			data := []byte(tc.data)
			header := f.header(tc.tree, data)
			header.Owner = &linkv1.TestSourceHeader_RunId{RunId: runID}

			if _, err := hasSource(t, runner, header); connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("A different machine checked the source with %v. Want permission_denied.", err)
			}
			if _, err := f.part.StoreTestSource(t.Context(), runner, header, func() ([]byte, bool, error) {
				t.Fatal("A different machine was allowed to send source bytes.")
				return nil, false, nil
			}); connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("A different machine uploaded the source with %v. Want permission_denied.", err)
			}
			if held, err := hasSource(t, f.agentMachine, header); err != nil || held != tc.cached {
				t.Fatalf("The packing machine's cache check returned %v, %v. Want %v and no error.", held, err, tc.cached)
			}
			if !tc.cached {
				if stored, err := f.upload(t, header, data); err != nil || !stored {
					t.Fatalf("The packing machine's upload returned %v, %v.", stored, err)
				}
			}

			commit := strings.Repeat("b", 40)
			applyPacked(t, &linkv1.TestSourcePacked{
				RunId: runID, SizeBytes: header.GetSizeBytes(), Sha256: header.GetSha256(),
				Result: &linkv1.TestSourcePacked_Source{Source: &linkv1.TestSource{TreeId: tc.tree, Commit: &commit}},
			})
			run := f.run(t, runID)
			if run.GetTreeId() != tc.tree || run.GetCommit() != commit || len(run.GetLegs()) != 1 ||
				run.GetLegs()[0].GetState() != webv1.TestLegState_TEST_LEG_STATE_WAITING {
				t.Fatalf("The owner run did not queue its test leg after packing. Got %v.", run)
			}
			if _, err := hasSource(t, f.agentMachine, header); connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("A completed packing job still grants access. Got %v.", err)
			}
		})
	}
}

func TestLearnedMemoryAcrossRunners(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		checkLearnedMemory(t, newFixtureFromStore(t, db))
	})
	t.Run("Postgres", func(t *testing.T) {
		t.Parallel()
		checkLearnedMemory(t, newFixture(t, "test_memory_dispatch"))
	})
}
func checkLearnedMemory(t *testing.T, f *fixture) {
	a := f.addMachine(t, "alpha", "linux", "amd64", true)
	src := poolSource(t, f)
	items := []string{"pkg TestA", "pkg TestB", "pkg TestC", "pkg TestD"}
	startPoolLeg(t, f, src, a, items)
	pass := func() {
		t.Helper()
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	pass()
	finishMeasuredPart(t, f, a, f.commands.take(a)[0].GetRunTestPart(), 1000, 2<<30, 1)
	b := f.addMachine(t, "beta", "linux", "amd64", true)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE machines SET test_slots=8 WHERE id IN ($1,$2)", a, b)
		return err
	})
	f.commands.memory = map[string]*uint32{a: proto.Uint32(96), b: proto.Uint32(50)}
	startPoolLeg(t, f, src, b, items)
	pass()
	if got := f.commands.take(a); len(got) != 0 {
		t.Fatalf("Pressured runner got work: %v", got)
	}
	cmds := f.commands.take(b)
	if len(cmds) != 1 || cmds[0].GetRunTestPart().GetMaxParallel() != 2 {
		t.Fatalf("Expected two workers after learning a 2 GiB cost, got %v", cmds)
	}
}

func TestMemoryPressureReassignsQueuedPart(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_memory_moves")
	a := f.addMachine(t, "alpha", "linux", "amd64", true)
	b := f.addMachine(t, "beta", "linux", "amd64", true)
	startPoolLeg(t, f, poolSource(t, f), a, []string{"pkg TestA"})
	f.commands.memory = map[string]*uint32{a: proto.Uint32(98)}
	for range 2 {
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	cmds := f.commands.take(b)
	if len(cmds) != 1 || cmds[0].GetRunTestPart() == nil || cmds[0].GetRunTestPart().ListJobId != nil {
		t.Fatalf("Expected a cold reassignment: %v", cmds)
	}
}

func TestContinuousMemoryPressure(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		checkMemoryWait(t, newFixtureFromStore(t, db))
	})
	t.Run("Postgres", func(t *testing.T) {
		t.Parallel()
		checkMemoryWait(t, newFixture(t, "test_memory_wait"))
	})
}

func checkMemoryWait(t *testing.T, f *fixture) {
	m := f.addMachine(t, "alpha", "linux", "amd64", true)
	src := poolSource(t, f)
	items := []string{"pkg TestA"}
	pass := func() {
		t.Helper()
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	startPoolLeg(t, f, src, m, items)
	pass()
	finishMeasuredPart(t, f, m, f.commands.take(m)[0].GetRunTestPart(), 1000, 12<<30, 1)
	f.commands.memory = map[string]*uint32{m: proto.Uint32(51)}
	next, err := f.runTests(t, src)
	if err != nil {
		t.Fatal(err)
	}
	checkWait := func(id string) {
		t.Helper()
		for _, pct := range []uint32{51, 50} {
			f.commands.memory[m] = proto.Uint32(pct)
			pass()
			if len(f.commands.take(m)) != 0 {
				t.Fatalf("Dispatched a 12 GiB worker at %d%% load on a 16 GiB machine", pct)
			}
			leg := f.run(t, id).GetLegs()[0]
			if len(leg.GetUnmet()) != 1 || leg.GetUnmet()[0].GetKind() != webv1.TestNeedKind_TEST_NEED_KIND_MEMORY {
				t.Fatalf("Missing memory wait on %v", leg)
			}
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE test_jobs SET memory_wait_since=$1 WHERE run_id=$2 AND state='queued'", time.Now().Add(-2*f.part.limits.OnlineWait), id)
			return err
		})
		pass()
		got := f.run(t, id)
		if got.GetState() != webv1.TestRunState_TEST_RUN_STATE_NO_MACHINE_FITS || got.GetLegs()[0].GetUnmet()[0].GetKind() != webv1.TestNeedKind_TEST_NEED_KIND_MEMORY {
			t.Fatalf("Expected a memory deadline, got %v", got)
		}
	}
	checkWait(next.GetRunId())
	f.commands.memory[m] = proto.Uint32(0)
	run := startPoolLeg(t, f, src, m, items)
	checkWait(run)
	next, err = f.runTests(t, src)
	if err != nil {
		t.Fatal(err)
	}
	pass()
	f.commands.memory[m] = proto.Uint32(0)
	pass()
	if len(f.commands.take(m)) != 1 || len(f.run(t, next.GetRunId()).GetLegs()[0].GetUnmet()) != 0 {
		t.Fatal("Work did not resume when memory became available")
	}
}

// The list and the part of a command suite get the same number of workers, and an old reading
// of the memory never widens them.
func TestCommandSuiteUsesTheMachine(t *testing.T) {
	t.Parallel()
	const definition = `{"suites":[{"key":"unit","kind":"command","command":{"list":"list","run":"run {item}"}}]}`
	for _, tc := range []struct {
		name string
		age  time.Duration
		used uint32
		want uint32
	}{{"current", 0, 66, 19}, {"old", time.Minute, 66, 2}, {"full", 0, 99, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "test_command_width_"+tc.name)
			machine := f.addMachine(t, "alpha", "linux", "amd64", true)
			source := poolSource(t, f)
			facts, err := proto.Marshal(&linkv1.Facts{Os: "linux", Arch: proto.String("amd64"), Cores: 78, MemoryBytes: 204 << 30})
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256([]byte(definition))
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE machines SET test_slots = 0, facts = $2 WHERE id = $1", machine, facts); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, "UPDATE test_definitions SET definition = $1, sha256 = $2", definition, sum[:])
				return err
			})
			f.commands.memory = map[string]*uint32{machine: proto.Uint32(tc.used)}
			f.commands.loadAge = tc.age
			if _, err := f.runTests(t, source); err != nil {
				t.Fatal(err)
			}
			if err := f.part.pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			commands := f.commands.take(machine)
			if tc.want == 0 {
				if len(commands) != 0 {
					t.Fatalf("A full machine received %v.", commands)
				}
				return
			}
			list := commands[0].GetListTests()
			f.report(t, machine, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
				JobId: list.GetJobId(), Pages: 1, ItemCount: 2, Items: []string{"a", "b"},
			}}})
			if err := f.part.pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			part := f.commands.take(machine)[0].GetRunTestPart()
			if list.GetMaxParallel() != tc.want || part.GetMaxParallel() != tc.want {
				t.Errorf("The list got %d workers and the part %d, want %d.", list.GetMaxParallel(), part.GetMaxParallel(), tc.want)
			}
		})
	}
}
