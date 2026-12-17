package testruns

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestMemoryCapNoticeKeepsTheReasonAndWallTime(t *testing.T) {
	f := newFixture(t, "testruns_memory_notice")
	data, tree := []byte("source"), strings.Repeat("a", 40)
	if _, err := f.upload(t, f.header(tree, data), data); err != nil {
		t.Fatal(err)
	}
	definition := `{"suites":[{"key":"unit","kind":"command","command":{"whole":"true"}}]}`
	sum := sha256.Sum256([]byte(definition))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, $3)`,
			f.repository, definition, sum[:])
		return err
	})
	runner := f.addMachine(t, "runner", "Linux", "amd64", true)
	run, err := f.runTests(t, &linkv1.TestSource{TreeId: tree})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	list := f.commands.take(runner)[0].GetListTests()
	f.report(t, runner, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
		JobId: list.GetJobId(), Pages: 1, ItemCount: 1, Items: []string{"unit"},
	}}})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	part := f.commands.take(runner)[0].GetRunTestPart()
	const reason = "Ended at the memory cap"
	const lastOutput = "the last output line"
	output := strings.Repeat("x", 3000) + "\n" + lastOutput + "\n" + reason
	f.report(t, runner, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
		JobId: part.GetJobId(), Results: []*linkv1.TestItemResult{
			{Item: "unit", Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MEMORY_CAP, Output: &output},
		},
	}}})
	f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
		JobId: part.GetJobId(), ResultCount: 1,
	}}})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.notices) != 1 {
		t.Fatalf("Want one notice, got %d.", len(f.notices))
	}
	notice := f.notices[0]
	wallTime := fmt.Sprintf("Wall time %d ms.", f.run(t, run.GetRunId()).GetWallMilliseconds())
	if !strings.Contains(notice, wallTime) || !strings.Contains(notice, lastOutput+"\n"+reason) {
		t.Errorf("The notice should include %q and the end of the test output.\n%q", wallTime, notice)
	}
}

func TestFailedListKeepsScreenedDiagnostic(t *testing.T) {
	f := newFixture(t, "testruns_failed_list")
	data, tree := []byte("source"), strings.Repeat("a", 40)
	if _, err := f.upload(t, f.header(tree, data), data); err != nil {
		t.Fatal(err)
	}
	definition := `{"suites":[{"key":"unit","kind":"command","command":{"whole":"true"}}]}`
	sum := sha256.Sum256([]byte(definition))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, $3)`,
			f.repository, definition, sum[:])
		return err
	})
	runner := f.addMachine(t, "runner", "Linux", "amd64", true)
	run, err := f.runTests(t, &linkv1.TestSource{TreeId: tree})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	list := f.commands.take(runner)[0].GetListTests()

	fault := linkv1.TestJobFault_TEST_JOB_FAULT_PREPARE_FAILED
	f.report(t, runner, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{JobId: list.GetJobId(), Pages: 1, Fault: &fault}}})
	if err := f.part.pass(t.Context()); err != nil || len(f.notices) != 0 {
		t.Fatal("premature diagnostic", err, f.notices)
	}
	for _, out := range []string{"missing dependency", "replayed error"} {
		f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{JobId: list.GetJobId(), Fault: fault, Output: &out}}})
	}
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	leg := f.run(t, run.GetRunId()).Legs[0]
	if !strings.Contains(leg.SetupError, "missing dependency") || len(f.notices) != 1 || !strings.Contains(f.notices[0], "missing dependency") {
		t.Fatal(leg, f.notices)
	}
}
