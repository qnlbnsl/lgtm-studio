package app

import (
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestReviewsAppRegistration checks that the assembled server mounts the review calls of
// WorkService: a watch of a project's reviews sends its snapshot, and the owner's decision about a
// series that does not exist is not_found, not unimplemented.
func TestReviewsAppRegistration(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	client := lgtmv1connect.NewWorkServiceClient(f.http, f.cfg.PublicURL)
	watch, err := client.WatchReviews(t.Context(), connect.NewRequest(&webv1.WatchReviewsRequest{ProjectId: "project-1"}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		t.Fatalf("The watch of reviews sent no snapshot: %v.", watch.Err())
	}
	req := connect.NewRequest(&webv1.DecideStatementRequest{SeriesId: "series-1", Statement: "E2",
		Decision: webv1.StatementDecision_STATEMENT_DECISION_KEEP})
	req.Header().Set(store.RequestKeyHeader, "0190a000-0000-7000-8000-00000000c001")
	if _, err := client.DecideStatement(t.Context(), req); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("DecideStatement of an unknown series returned %v, want not_found from the Reviews part.", err)
	}
}
