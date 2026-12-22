package testruns

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestOwnerSettings proves the owner's calls: a proposal with an error cannot be approved, budgets
// keep their bounds and reach later parts, and a stopped run ends at once while its jobs wait.
func TestOwnerSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "testruns_service")
	runnerID := f.addMachine(t, "runner", "Linux", "amd64", true)
	f.commands.offline[runnerID] = true
	broken := `{"suites":[{"key":"unit","kind":"go","budget":5}]}`
	sum := sha256.Sum256([]byte(broken))
	var proposalID string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := proposeDefinition(ctx, tx, f.repository, "", broken, nil)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT id FROM test_proposals WHERE sha256 = $1`, sum[:]).Scan(&proposalID)
	})
	_, err := f.part.DecideTestProposal(t.Context(), request(f, &lgtmv1.DecideTestProposalRequest{ProposalId: proposalID, Approve: true}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Approving a proposal with an error returned %v, want failed_precondition.", err)
	}

	tooLong := &lgtmv1.TestBudget{SuiteKey: "unit", TestBudgetSeconds: 3601}
	if _, err := f.part.SetTestBudgets(t.Context(), request(f, &lgtmv1.SetTestBudgetsRequest{RepositoryId: f.repository, Budget: tooLong})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A test budget of 3,601 seconds returned %v, want invalid_argument.", err)
	}
	suite := uint32(600)
	budget := &lgtmv1.TestBudget{SuiteKey: "unit", TestBudgetSeconds: 5, SuiteBudgetSeconds: &suite,
		Exceptions: []*lgtmv1.TestBudgetItem{{Item: "pkg/TestSlow", BudgetSeconds: 90}}}
	if _, err := f.part.SetTestBudgets(t.Context(), request(f, &lgtmv1.SetTestBudgetsRequest{RepositoryId: f.repository, Budget: budget})); err != nil {
		t.Fatalf("SetTestBudgets failed: %v", err)
	}
	settings, err := f.part.GetTestSettings(t.Context(), connect.NewRequest(&lgtmv1.GetTestSettingsRequest{RepositoryId: f.repository}))
	if err != nil || len(settings.Msg.GetBudgets()) != 1 || settings.Msg.GetBudgets()[0].GetTestBudgetSeconds() != 5 ||
		len(settings.Msg.GetBudgets()[0].GetExceptions()) != 1 {
		t.Fatalf("The settings are %v (%v).", settings, err)
	}

	definition := `{"suites":[{"key":"unit","kind":"go"}]}`
	approved := sha256.Sum256([]byte(definition))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, $3)`, f.repository, definition, approved[:])
		return err
	})
	data := []byte("source")
	tree := strings.Repeat("d", 40)
	if _, err := f.upload(t, f.header(tree, data), data); err != nil {
		t.Fatal(err)
	}
	result, err := f.runTests(t, &linkv1.TestSource{TreeId: tree})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.part.StopTestRun(t.Context(), request(f, &lgtmv1.StopTestRunRequest{RunId: result.GetRunId()})); err != nil {
		t.Fatalf("StopTestRun failed: %v", err)
	}
	run := f.run(t, result.GetRunId())
	if run.GetState() != lgtmv1.TestRunState_TEST_RUN_STATE_STOPPED || run.GetLegs()[0].GetSuiteBudgetMilliseconds() != 600000 {
		t.Fatalf("The stopped run is %v with legs %v.", run.GetState(), run.GetLegs())
	}
}
