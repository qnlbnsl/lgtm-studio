package testruns

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const indexedCommand = `{"waivers":["generated/file"],"non_logic":["docs"],"suites":[
{"key":"unit","kind":"command","command":{"list":"echo list","run":"run {item}"},
"index":[{"paths":["src/a"],"items":["alpha"],"tests":["checks/a"]},
{"paths":["src/b"],"items":["beta"],"tests":["checks/b"]}]}]}`

func TestIndexCatalog(t *testing.T) {
	t.Parallel()
	listed := []string{"alpha", "beta", "unindexed"}
	want := []string{"beta"}
	for _, scoped := range []bool{true, false} {
		names, reason := selectedItems(listed, want, scoped)
		if reason != "" || (scoped && !slices.Equal(names, want)) || (!scoped && !slices.Equal(names, listed)) {
			t.Fatalf("selected %v with %q", names, reason)
		}
		if _, reason := selectedItems(listed, []string{"absent"}, scoped); !strings.Contains(reason, "absent") {
			t.Fatal(reason)
		}
	}
	if _, err := archiveFiles((mutationFixture{files: map[string]string{"../elsewhere": "bad"}}).archive(t)); err == nil {
		t.Fatal("An unsafe archive became evidence.")
	}
}

func indexedGate(t *testing.T, changed []string) (*fixture, *linkv1.TestSource, *linkv1.FinishTaskRequest, func() error) {
	t.Helper()
	f, source, req, finish := newTaskGate(t, linkv1.TaskKind_TASK_KIND_BUILD)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE test_definitions SET definition=$1,sha256=sha256(convert_to($1,'UTF8'))", indexedCommand)
		return err
	})
	data := (mutationFixture{files: map[string]string{"src/a": "a", "src/b": "b", "checks/a": "test a", "checks/b": "test b"}}).archive(t)
	source.TreeId = strings.Repeat("e", 40)
	if _, err := f.upload(t, f.header(source.TreeId, data), data); err != nil {
		t.Fatal(err)
	}
	source.ChangedPathsKnown = true
	source.ChangedPaths = changed
	// This proposed replacement would select the wrong item if it were trusted.
	proposed := strings.ReplaceAll(indexedCommand, "alpha", "unapproved")
	source.Definition = &proposed
	req.TreeId = &source.TreeId
	req.FilesChanged = changed[:1]
	return f, source, req, finish
}

func requireTestHold(t *testing.T, err error, contains string) {
	t.Helper()
	var refused *board.Refusal
	if !errors.As(err, &refused) || refused.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED || !strings.Contains(refused.Sentence, contains) {
		t.Fatalf("Expected a test hold mentioning %q, got %v", contains, err)
	}
}

func TestIndexedEvidenceAndInvalidation(t *testing.T) {
	t.Parallel()
	f, source, req, finish := indexedGate(t, []string{"src/a"})
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	startPoolLeg(t, f, source, runner, []string{"beta"})
	requireTestHold(t, finish(), "alpha")
	id := startPoolLeg(t, f, source, runner, []string{"alpha", "beta", "unapproved"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	part := f.commands.take(runner)[0].GetRunTestPart()
	if !slices.Equal(part.GetItems(), []string{"alpha"}) || strings.Contains(part.Definition, "index") || strings.Contains(part.Definition, "unapproved") {
		t.Fatal(part)
	}
	finishPoolPart(t, f, runner, part, 1)
	if !strings.Contains(f.run(t, id).GetProofStatus(), "unavailable") {
		t.Fatal("A manual suite hid its lack of mutation proof.")
	}
	change := func(sql string) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql, id); return err })
	}
	for _, state := range []string{"pending", "failed", "inconclusive"} {
		change("UPDATE test_runs SET mutation_state='" + state + "' WHERE id=$1")
		requireTestHold(t, finish(), state)
	}
	change("UPDATE test_runs SET mutation_state='unavailable' WHERE id=$1")
	change("UPDATE test_results SET outcome=3 WHERE run_id=$1")
	requireTestHold(t, finish(), "required tests")
	change("UPDATE test_results SET outcome=1, item='beta' WHERE run_id=$1")
	requireTestHold(t, finish(), "required tests")
	change("UPDATE test_results SET item='alpha' WHERE run_id=$1")
	if err := finish(); err != nil {
		t.Fatal(err)
	}

	// Exercise a genuine review settlement and a later stage move.
	reviewer := newID(t)
	var sprint, review string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT sprint_id,id FROM tasks WHERE subject_task_id=$1`, req.TaskId).Scan(&sprint, &review); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agents (id,project_id,machine_id,name,harness,permission_level,state,start_id,run_id,
 active_turn,last_turn,holds_folder,last_item_number,thread_revision,state_thread_revision,role,task,started_by_agent_id)
VALUES ($1,$2,$3,'Reviewer','codex',3,'idle',$4,$5,NULL,1,true,1,1,1,'reviewer','Verify.',$6)`, reviewer, f.project, f.agentMachine, newID(t), newID(t), f.agent); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE id=$2", reviewer, review)
		return err
	})
	b := board.New(f.store, nil, nil)
	reviewPass := func() error {
		var blocked error
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, blocked = b.FinishTask(ctx, tx, reviewer, &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: reviewEvidence(t, ctx, tx, review), Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS})
			var refused *board.Refusal
			if errors.As(blocked, &refused) {
				return nil
			}
			return blocked
		})
		return blocked
	}
	change("UPDATE test_definitions SET sha256=sha256('new') WHERE repository_id=(SELECT repository_id FROM test_runs WHERE id=$1)")
	requireTestHold(t, reviewPass(), "definition")
	change("UPDATE test_definitions SET sha256=sha256(convert_to(definition,'UTF8')) WHERE repository_id=(SELECT repository_id FROM test_runs WHERE id=$1)")
	if err := reviewPass(); err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var frozen map[string]string
		if err := tx.QueryRow(ctx, "SELECT frozen_tests FROM test_task_runs WHERE task_id=$1", req.TaskId).Scan(&frozen); err != nil {
			return err
		}
		if len(frozen) != 1 || len(frozen["checks/a"]) != 64 {
			t.Fatalf("Wrong frozen tests %v", frozen)
		}
		if _, err := tx.Exec(ctx, "UPDATE test_definitions SET sha256=sha256('new')"); err != nil {
			return err
		}
		_, err := b.MoveSprint(ctx, tx, f.agent, &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: "verify"})
		var refusal *board.Refusal
		if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET || !strings.Contains(refusal.Sentence, "definition") {
			t.Fatalf("Stale sprint evidence gave %v", err)
		}
		return nil
	})
}

func TestHeldChangeCannotOmitUncoveredFile(t *testing.T) {
	t.Parallel()
	f, source, _, finish := indexedGate(t, []string{"src/a", "generated/other"})
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	startPoolLeg(t, f, source, runner, []string{"alpha", "beta"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, runner, f.commands.take(runner)[0].GetRunTestPart(), 1)
	requireTestHold(t, finish(), "generated/other")
}

func TestOnlyExemptPathsNeedNoRunner(t *testing.T) {
	t.Parallel()
	f, source, _, finish := indexedGate(t, []string{"docs/intro", "generated/file"})
	if _, err := f.runTests(t, source); err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
}

func TestChangedFrozenTestRequiresReview(t *testing.T) {
	t.Parallel()
	f, source, req, finish := indexedGate(t, []string{"src/a"})
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	id := startPoolLeg(t, f, source, runner, []string{"alpha", "beta"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, runner, f.commands.take(runner)[0].GetRunTestPart(), 1)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_task_runs (task_id,run_id,test_ms,wall_ms,frozen_tests)
 VALUES ($1,$2,1,1,'{"checks/a":"previous"}')`, req.TaskId, id)
		return err
	})
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var brief string
		if err := tx.QueryRow(ctx, "SELECT brief FROM tasks WHERE subject_task_id=$1", req.TaskId).Scan(&brief); err != nil {
			return err
		}
		if !strings.Contains(brief, "changed an accepted test") || !strings.Contains(brief, "checks/a") {
			t.Fatal(brief)
		}
		return nil
	})
}

func TestFirstIndexRequiresApproval(t *testing.T) {
	t.Parallel()
	const text = `{"full_run":"scheduled","interval_hours":1,"suites":[{"key":"unit","kind":"go"}]}`
	f := newFullFixture(t, text)
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	id := f.scheduled(t, "main")
	fixture := mutationFixtures()[0]
	source := &linkv1.TestSource{TreeId: strings.Repeat("d", 40), Commit: proto.String(strings.Repeat("b", 40)), Definition: proto.String(text)}
	data := fixture.archive(t)
	header := f.header(source.TreeId, data)
	header.Owner = &linkv1.TestSourceHeader_RunId{RunId: id}
	if _, err := f.upload(t, header, data); err != nil {
		t.Fatal(err)
	}
	f.report(t, f.agentMachine, f.part.testSourcePacked, &linkv1.Event{Report: &linkv1.Event_TestSourcePacked{
		TestSourcePacked: &linkv1.TestSourcePacked{RunId: id, Result: &linkv1.TestSourcePacked_Source{Source: source}},
	}})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	list := f.commands.take(runner)[0].GetListTests()
	f.report(t, runner, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
		JobId: list.JobId, Pages: 1, ItemCount: 1, Items: []string{fixture.item},
	}}})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, runner, f.commands.take(runner)[0].GetRunTestPart(), 1)
	settings := getPresetSettings(t, f)
	if settings.GetDefinition() != text || len(settings.Proposals) != 1 || !strings.Contains(settings.Proposals[0].Definition, fixture.item) || !strings.Contains(settings.Proposals[0].Definition, "logic_test.go") {
		t.Fatalf("Expected a pending draft and unmodified settings, got %v", settings)
	}
}

func TestIndexedTaskNeedsKnownBase(t *testing.T) {
	t.Parallel()
	f, source, _, finish := indexedGate(t, []string{"src/a"})
	source.ChangedPathsKnown, source.ChangedPaths = false, nil
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	startPoolLeg(t, f, source, runner, []string{"alpha", "beta"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	part := f.commands.take(runner)[0].GetRunTestPart()
	if len(part.GetItems()) != 2 {
		t.Fatal("An unknown base narrowed the catalog.")
	}
	finishPoolPart(t, f, runner, part, 1)
	requireTestHold(t, finish(), "recorded base")
}

func TestIndexedRenameRequiresDestinationProof(t *testing.T) {
	t.Parallel()
	f, source, req, finish := newTaskGate(t, linkv1.TaskKind_TASK_KIND_BUILD)
	m := mutationFixtures()[0]
	m.files["new.go"] = m.files[m.path]
	delete(m.files, m.path)
	definition := strings.Replace(m.definition, `["logic.go"]`, `["logic.go","new.go"]`, 1)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE test_definitions SET definition=$1,sha256=sha256(convert_to($1,'UTF8'))`, definition)
		return err
	})
	source.TreeId = strings.Repeat("d", 40)
	source.ChangedPathsKnown = true
	source.ChangedPaths = []string{m.path, "new.go"}
	source.DeletedPathIndices = []uint32{0}
	req.FilesChanged, req.TreeId = source.ChangedPaths, &source.TreeId
	archive := m.archive(t)
	if _, err := f.upload(t, f.header(source.TreeId, archive), archive); err != nil {
		t.Fatal(err)
	}
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	id := startPoolLeg(t, f, source, runner, []string{m.item, "fixture TestOther"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, runner, f.commands.take(runner)[0].GetRunTestPart(), 1)
	requireTestHold(t, finish(), "pending")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var hashes map[string]string
		var paths []string
		if err := tx.QueryRow(ctx, `SELECT logic_hashes, ARRAY(SELECT source_path FROM test_mutations WHERE parent_id=$1) FROM test_runs WHERE id=$1`, id).Scan(&hashes, &paths); err != nil {
			return err
		}
		if hashes[m.path] != "git-deleted" || len(hashes["new.go"]) != 64 || !slices.Equal(paths, []string{"new.go"}) {
			t.Fatalf("Wrong rename evidence %v, mutation paths %v", hashes, paths)
		}
		return nil
	})
}

func TestLegacyGateKeepsTaskCoverage(t *testing.T) {
	t.Parallel()
	f, source, req, finish := newTaskGate(t, linkv1.TaskKind_TASK_KIND_BUILD)
	const text = `{"suites":[{"key":"unit","kind":"command","paths":["api"],"command":{"whole":"check"}}]}`
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE test_definitions SET definition=$1,sha256=sha256(convert_to($1,'UTF8'))`, text)
		return err
	})
	source.ChangedPathsKnown = true
	source.ChangedPaths = []string{"api/entry", "prior/Makefile"}
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	startPoolLeg(t, f, source, runner, []string{"unit"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, runner, f.commands.take(runner)[0].GetRunTestPart(), 1)
	req.FilesChanged = source.ChangedPaths
	requireTestHold(t, finish(), "prior/Makefile")
	req.FilesChanged = source.ChangedPaths[:1]
	requireTestHold(t, finish(), "prior/Makefile")
	req.FilesChanged = nil
	requireTestHold(t, finish(), "prior/Makefile")
}

func TestExemptTaskNamesUncoveredPath(t *testing.T) {
	t.Parallel()
	f, source, req, finish := newTaskGate(t, linkv1.TaskKind_TASK_KIND_BUILD)
	const text = `{"non_logic":["docs"],"suites":[{"key":"unit","kind":"command","paths":["api"],"command":{"whole":"check"}}]}`
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE test_definitions SET definition=$1,sha256=sha256(convert_to($1,'UTF8'))`, text)
		return err
	})
	source.ChangedPathsKnown = true
	source.ChangedPaths = []string{"docs/intro", "prior/Makefile"}
	req.FilesChanged = source.ChangedPaths[:1]
	if _, err := f.runTests(t, source); err != nil {
		t.Fatal(err)
	}
	requireTestHold(t, finish(), "prior/Makefile")
}

func TestExportIgnoredNonLogicDoesNotHideChanges(t *testing.T) {
	t.Parallel()
	f, source, _, finish := indexedGate(t, []string{"src/a", "docs/intro.md"})
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	id := startPoolLeg(t, f, source, runner, []string{"alpha", "beta"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	part := f.commands.take(runner)[0].GetRunTestPart()
	if !slices.Equal(part.GetItems(), []string{"alpha"}) {
		t.Fatal(part)
	}
	finishPoolPart(t, f, runner, part, 1)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var hashes map[string]string
		if err := tx.QueryRow(ctx, "SELECT logic_hashes FROM test_runs WHERE id=$1", id).Scan(&hashes); err != nil {
			return err
		}
		if _, deleted := hashes["docs/intro.md"]; deleted {
			t.Errorf("An omitted document was marked deleted: %v", hashes)
		}
		return nil
	})
	if err := finish(); err != nil {
		t.Fatal(err)
	}
}

func TestDeletedPathsRequireKnownPositions(t *testing.T) {
	t.Parallel()
	source := &linkv1.TestSource{ChangedPaths: []string{"a", "b", "c"}}
	source.DeletedPathIndices = []uint32{0}
	if _, ok := deletedPaths(source); ok {
		t.Fatal("An unknown diff claimed a deletion.")
	}
	source.ChangedPathsKnown = true
	for _, indices := range [][]uint32{{3}, {2, 1}, {1, 1}, {0, 1, 2, 3}, {^uint32(0)}} {
		source.DeletedPathIndices = indices
		if _, ok := deletedPaths(source); ok {
			t.Errorf("Accepted invalid deletion positions %v", indices)
		}
	}
	source.DeletedPathIndices = []uint32{0, 2}
	if got, ok := deletedPaths(source); !ok || len(got) != 2 || !got["a"] || !got["c"] {
		t.Fatalf("Wrong deletion set %v", got)
	}
	source.ChangedPaths = []string{"a", "a", "c"}
	if _, ok := deletedPaths(source); ok {
		t.Fatal("A path was both deleted and present.")
	}
}

func TestDeletionCannotOverrideHeldContent(t *testing.T) {
	t.Parallel()
	f, source, _, _ := indexedGate(t, []string{"src/a"})
	source.DeletedPathIndices = []uint32{0}
	run, err := f.runTests(t, source)
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var hashes map[string]string
		if err := tx.QueryRow(ctx, "SELECT logic_hashes FROM test_runs WHERE id=$1", run.GetRunId()).Scan(&hashes); err != nil {
			return err
		}
		if len(hashes["src/a"]) != 64 {
			t.Fatalf("A deletion claim hid the held file: %v", hashes)
		}
		return nil
	})
}

func TestIndexedSymlinkEvidence(t *testing.T) {
	t.Parallel()
	f, source, req, finish := indexedGate(t, []string{"src/a"})
	const target = "b"
	data := (mutationFixture{files: map[string]string{"src/b": "source", "checks/a": "test a", "checks/b": "test b"}}).archive(t,
		&tar.Header{Name: "src/a", Typeflag: tar.TypeSymlink, Linkname: target, Mode: 0777})
	source.TreeId = strings.Repeat("c", 40)
	req.TreeId = &source.TreeId
	if _, err := f.upload(t, f.header(source.TreeId, data), data); err != nil {
		t.Fatal(err)
	}
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	id := startPoolLeg(t, f, source, runner, []string{"alpha", "beta"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, runner, f.commands.take(runner)[0].GetRunTestPart(), 1)
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var hashes map[string]string
		if err := tx.QueryRow(ctx, "SELECT logic_hashes FROM test_runs WHERE id=$1", id).Scan(&hashes); err != nil {
			return err
		}
		if hashes["src/a"] != fmt.Sprintf("symlink:%x", sha256.Sum256([]byte(target))) {
			t.Fatal("The evidence must identify the link itself, distinct from a regular file or deletion.")
		}
		return nil
	})
}
