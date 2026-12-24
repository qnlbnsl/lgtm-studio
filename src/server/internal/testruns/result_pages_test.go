package testruns

import (
	"context"
	"fmt"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A result that arrives between two pages neither repeats nor hides another result.
func TestResultPagesStayInOrderWhileResultsArrive(t *testing.T) {
	t.Parallel()
	f := newFullFixture(t, `{"suites":[{"key":"unit","kind":"go"}]}`)
	id := newID(t)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO test_runs (id, repository_id, project_id, class, scope, tree_id, with_changes, source_bytes,
    source_sha256, definition, definition_sha256, definition_differs, state, changed_paths_known, changed_paths, selection)
SELECT $3, repository_id, $2, 'check', 1, 'tree', false, 1, '', definition, sha256, false, 'running', true,
    ARRAY['a.go'], '{}' FROM test_definitions WHERE repository_id = $1`, f.repository, f.project, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO test_legs (run_id, suite_key, os, position, state, test_budget_ms)
VALUES ($1, 'unit', 'linux', 1, 'running', 10)`, id)
		return err
	})
	insert := func(items ...string) {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			for _, item := range items {
				if _, err := tx.Exec(ctx, `INSERT INTO test_results (run_id, suite_key, os, item, job_id, machine_id, outcome, duration_ms, budget_ms)
VALUES ($1, 'unit', 'linux', $2, 'part', 'runner', 1, 1, 10)`, id, item); err != nil {
					return err
				}
			}
			return nil
		})
	}
	page := func(token string) *lgtmv1.ListTestResultsResponse {
		t.Helper()
		read, err := f.part.ListTestResults(t.Context(), connect.NewRequest(&lgtmv1.ListTestResultsRequest{RunId: id, PageSize: 3, PageToken: token}))
		if err != nil {
			t.Fatal(err)
		}
		return read.Msg
	}
	for i := range 7 {
		insert(fmt.Sprintf("%d", i+1))
	}
	var seen string
	read := page("")
	insert("0", "8")
	for {
		for _, result := range read.GetResults() {
			seen += result.GetItem()
		}
		if read.GetNextPageToken() == "" {
			break
		}
		read = page(read.GetNextPageToken())
	}
	if seen != "12345678" {
		t.Fatalf("The pages hold the results %s, want each later one once.", seen)
	}
	if _, err := f.part.ListTestResults(t.Context(), connect.NewRequest(&lgtmv1.ListTestResultsRequest{RunId: id, PageToken: "3"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("An unknown page token returned %v.", err)
	}
}
