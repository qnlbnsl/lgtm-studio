package settings

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestRecommendations(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			var db *store.Store
			if engine == "SQLite" {
				var err error
				db, err = store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "scope.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(db.Close)
				if err = db.Migrate(ctx, Migrations()); err != nil {
					t.Fatal(err)
				}
			} else {
				db = migrated.NewStore(t, "recommendations", Migrations())
			}
			write := func(fn func(context.Context, *store.Tx) error) {
				t.Helper()
				if err := db.Write(ctx, fn); err != nil {
					t.Fatal(err)
				}
			}
			write(func(ctx context.Context, tx *store.Tx) error {
				for _, q := range []string{
					"CREATE TABLE projects(id text PRIMARY KEY,repository_id text)",
					closingAgents, closingItems,
					"CREATE TABLE chats(agent_id text PRIMARY KEY,repository_id text)",
					"CREATE TABLE machines(id text PRIMARY KEY,approval text,runs_agents boolean)",
					"INSERT INTO machines VALUES('computer','approved',true)",
					"INSERT INTO projects VALUES('one','repo-a'),('two','repo-b')",
					"INSERT INTO agents(id,project_id,machine_id,start_id,state,role,active_turn,last_turn) VALUES('agent','one','computer','start','working','builder',1,1)",
				} {
					if _, err := tx.Exec(ctx, q); err != nil {
						return err
					}
				}
				return nil
			})
			svc := NewService(db, nil, nil, ctx, Options{})
			list := func(repo string, approved bool) *v1.ListSessionReportsResponse {
				t.Helper()
				resp, err := svc.ListSessionReports(ctx, connect.NewRequest(&v1.ListSessionReportsRequest{RepositoryId: repo, Approved: approved}))
				if err != nil {
					t.Fatal(err)
				}
				return resp.Msg
			}
			submit := func(request string, want bool) {
				t.Helper()
				write(func(ctx context.Context, tx *store.Tx) error {
					refusal, err := SubmitAgentReport(ctx, tx, &linkv1.CallToolRequest{AgentId: "agent", StartId: "start", ClosingRequestId: request, Tool: &linkv1.CallToolRequest_SubmitSessionReport{SubmitSessionReport: &linkv1.SubmitSessionReportRequest{Outcome: "Timeout in A", Improvement: "Check setup", Category: "rule"}}})
					if (refusal == "") != want {
						t.Fatalf("refusal %q, want saved %v, err %v", refusal, want, err)
					}
					return err
				})
			}
			submit("request", false)
			cfg := connect.NewRequest(&v1.ConfigureSessionReportsRequest{Enabled: true, ReviewRunnerId: "computer"})
			cfg.Header().Set(store.RequestKeyHeader, "choose-model")
			if _, err := svc.ConfigureSessionReports(ctx, cfg); err != nil {
				t.Fatal(err)
			}
			submit("", false)
			submit("request", false)
			write(func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "INSERT INTO session_closings(id,agent_id,project_id,repository_id,state,ask_turn) VALUES('request','agent','one','repo-a','asked',1)")
				return err
			})
			submit("request", true)
			write(func(ctx context.Context, tx *store.Tx) error {
				for _, r := range []*v1.AddSessionReportRequest{
					{Outcome: "Another timeout in A", ProjectId: "one", Category: "rule", Improvement: "Check setup"},
					{Outcome: "Problem in B", ProjectId: "two", Category: "rule", Improvement: "Check setup"},
				} {
					if err := insertReport(ctx, tx, r, false, nil); err != nil {
						return err
					}
				}
				if err := ScopeExistingReports(ctx, tx); err != nil {
					return err
				}
				return reviewReports(ctx, tx, false)
			})
			a, b := list("repo-a", false), list("repo-b", false)
			if a.SuggestionCount != 1 || len(a.Reports) != 2 || len(a.Suggestions[0].ReportIds) != 2 || a.Suggestions[0].EvidenceCount != 2 || len(b.Reports) != 1 || list("", false).SuggestionCount != 2 {
				t.Fatal(a, b)
			}
			if !a.Reports[0].AgentSubmitted && !a.Reports[1].AgentSubmitted {
				t.Fatal("missing agent retrospective")
			}
			wrong, err := svc.ListSessionReports(ctx, connect.NewRequest(&v1.ListSessionReportsRequest{RepositoryId: "repo-a", ReportId: b.Reports[0].Id}))
			if err != nil || len(wrong.Msg.Reports) > 0 {
				t.Fatal(err, wrong)
			}
			calls := 0
			svc.options.ReviewText = func(_ context.Context, client, repo, prompt string) (string, error) {
				calls++
				if client != "computer" || strings.Contains(prompt, "repo-a") {
					t.Fatal("unexpected target or identifying context")
				}
				if repo == "repo-b" {
					if strings.Contains(prompt, "Timeout in A") {
						t.Fatal("A leaked to B")
					}
					// The owner dismisses the only source while the provider is thinking.
					req := connect.NewRequest(&v1.DismissSessionSuggestionRequest{Id: b.Suggestions[0].Id, Suggestion: "Check setup"})
					req.Header().Set(store.RequestKeyHeader, "decision-during-call")
					if _, err := svc.DismissSessionSuggestion(ctx, req); err != nil {
						t.Fatal(err)
					}
					return `[{"reports":[0],"category":"skill","change":"Late answer"}]`, nil
				}
				if repo != "repo-a" || strings.Contains(prompt, "Problem in B") || !strings.Contains(prompt, "Timeout in A") {
					t.Fatal("mixed scope")
				}
				return `[{"reports":[0,1],"category":"product","change":"Add setup diagnostics"}]`, nil
			}
			svc.runModelReviews(ctx, func(err error) { t.Fatal(err) })
			all := list("", false)
			if calls != 2 || all.SuggestionCount != 1 || len(all.Suggestions) != 1 || all.ModelReviewState != "completed" {
				t.Fatal(calls, all)
			}
			item := all.Suggestions[0]
			if item.Suggestion != "Add setup diagnostics" || !item.Synthesized || item.Category != "product" || item.EvidenceCount != 2 {
				t.Fatal(item)
			}
			approve := func(text, key string) error {
				req := connect.NewRequest(&v1.ApproveSessionSuggestionRequest{Id: item.Id, Suggestion: text})
				req.Header().Set(store.RequestKeyHeader, key)
				_, err := svc.ApproveSessionSuggestion(ctx, req)
				return err
			}
			if err := approve("Check setup", "stale"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("accepted stale action: %v", err)
			}
			for range 2 {
				if err := approve(item.Suggestion, "approve"); err != nil {
					t.Fatal(err)
				}
			}
			if list("", false).SuggestionCount != 0 || list("repo-b", true).SuggestionCount != 0 || list("repo-a", true).SuggestionCount != 1 {
				t.Fatal("decision crossed scopes")
			}
			// An approved suggestion can become a version of a profile. A rewritten one cannot.
			write(func(ctx context.Context, tx *store.Tx) error {
				if reports, err := ApplySuggestion(ctx, tx, item.Id, item.Suggestion); err != nil || len(reports) != 2 || !slices.Contains(reports, item.Id) {
					t.Fatalf("reports %v, %v", reports, err)
				}
				if _, err := ApplySuggestion(ctx, tx, item.Id, "Check setup"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Fatalf("applied a rewritten suggestion: %v", err)
				}
				return nil
			})
			write(func(ctx context.Context, tx *store.Tx) error {
				if err := insertReport(ctx, tx, &v1.AddSessionReportRequest{RepositoryId: "repo-a", Outcome: "Again", Improvement: "Keep the original"}, false, nil); err != nil {
					return err
				}
				return reviewReports(ctx, tx, false)
			})
			svc.options.ReviewText = func(context.Context, string, string, string) (string, error) {
				return `[{"reports":[999],"category":"rule","change":"Bad evidence"}]`, nil
			}
			svc.runModelReviews(ctx, func(err error) { t.Fatal(err) })
			got := list("", false)
			if got.ModelReviewState != "unavailable" || got.SuggestionCount != 1 || got.Suggestions[0].Suggestion != "Keep the original" {
				t.Fatal(got)
			}
		})
	}
}

func TestRecommendationEvidenceValidation(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"invalid", "null", `[{"reports":[0,0],"category":"rule","change":"duplicate"}]`, `[{"reports":[-1],"category":"rule","change":"bad"}]`, `[{"reports":[0],"category":"file","change":"bad"}]`} {
		if _, ok := parseProposals(input, 1); ok {
			t.Fatal(input)
		}
	}
}
