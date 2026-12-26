package settings

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestSessionReportsDailyReview(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "reports.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx, Migrations()); err != nil {
		t.Fatal(err)
	}
	service := NewService(db, nil, nil, ctx, Options{})
	page := func(offset uint32) *v1.ListSessionReportsResponse {
		t.Helper()
		got, err := service.ListSessionReports(ctx, connect.NewRequest(&v1.ListSessionReportsRequest{Offset: offset}))
		if err != nil {
			t.Fatal(err)
		}
		return got.Msg
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE session_report_settings SET enabled = true"); err != nil {
			return err
		}
		for range reportPageSize + 1 {
			if err := insertReport(ctx, tx, &v1.AddSessionReportRequest{Outcome: "Failed", Prevention: "Check the toolchain."}, false, nil); err != nil {
				return err
			}
		}
		return reviewReports(ctx, tx, true)
	}); err != nil {
		t.Fatal(err)
	}
	first, second := page(0), page(reportPageSize)
	if len(first.Reports) != reportPageSize || !first.HasMore || len(second.Reports) != 1 || second.HasMore {
		t.Fatal("Reports did not span two pages.")
	}
	if first.LastReviewAt != nil || len(first.Suggestions) != 0 {
		t.Fatal("Automatic review requires separate consent.")
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE session_report_settings SET automatic_review = true"); err != nil {
			return err
		}
		return reviewReports(ctx, tx, true)
	}); err != nil {
		t.Fatal(err)
	}
	reviewed := page(0)
	if reviewed.LastReviewAt == nil || len(reviewed.Suggestions) != 1 || len(reviewed.Suggestions[0].ReportIds) != 20 {
		t.Fatal("A review must consolidate repeated evidence and bound the list of sources.")
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := insertReport(ctx, tx, &v1.AddSessionReportRequest{Outcome: "Failed", WhatWentWrong: "The release was missing a file."}, false, nil); err != nil {
			return err
		}
		return reviewReports(ctx, tx, true)
	}); err != nil {
		t.Fatal(err)
	}
	if got := page(0); len(got.Suggestions) != 1 || !got.LastReviewAt.AsTime().Equal(reviewed.LastReviewAt.AsTime()) {
		t.Fatal("A scheduled review ran twice in one day.")
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE session_report_settings SET last_review_at = $1", time.Now().Add(-25*time.Hour)); err != nil {
			return err
		}
		return reviewReports(ctx, tx, true)
	}); err != nil {
		t.Fatal(err)
	}
	if got := page(0); len(got.Suggestions) != 2 {
		t.Fatal("The next daily review missed a new lesson.")
	}
}

func TestSessionReportsSuggestionPagesAndLateEvidence(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"SQLite", "PostgreSQL"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			var db *store.Store
			if name == "SQLite" {
				var err error
				db, err = store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "reports.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(db.Close)
				if err = db.Migrate(ctx, Migrations()); err != nil {
					t.Fatal(err)
				}
			} else {
				db = migrated.NewStore(t, "report_pages", Migrations())
			}
			service := NewService(db, nil, nil, ctx, Options{})
			page := func(offset uint32) *v1.ListSessionReportsResponse {
				t.Helper()
				got, err := service.ListSessionReports(ctx, connect.NewRequest(&v1.ListSessionReportsRequest{SuggestionOffset: offset, Query: "échec"}))
				if err != nil {
					t.Fatal(err)
				}
				return got.Msg
			}
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE session_report_settings SET enabled = true"); err != nil {
					return err
				}
				for i := range reportPageSize + 1 {
					if _, err := tx.Exec(ctx, `INSERT INTO session_reports (id, created_at, agent_id, project_id, outcome, what_went_wrong, prevention, improvement, automatic)
                    VALUES ($1,$2,'','','ÉCHEC','','',$3,false)`, fmt.Sprint(i), time.Unix(int64(i+1), 0), fmt.Sprintf("Fix %03d", i)); err != nil {
						return err
					}
				}
				return reviewReports(ctx, tx, false)
			}); err != nil {
				t.Fatal(err)
			}
			first, second := page(0), page(reportPageSize)
			if len(first.Reports) != 100 || !first.HasMore || len(first.Suggestions) != 100 || !first.HasMoreSuggestions || first.Suggestions[0].Id != "100" ||
				len(second.Suggestions) != 1 || second.HasMoreSuggestions || second.Suggestions[0].Id != "0" {
				t.Fatalf("Unexpected report or suggestion pages: %d reports, %d and %d suggestions", len(first.Reports), len(first.Suggestions), len(second.Suggestions))
			}
			// Simulate a transaction started before the previous review but committed later.
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO session_reports (id, created_at, agent_id, project_id, outcome, what_went_wrong, prevention, improvement, automatic)
                VALUES ('late',$1,'','','ÉCHEC','','','Fix 100',false)`, time.Unix(0, 0)); err != nil {
					return err
				}
				return reviewReports(ctx, tx, false)
			}); err != nil {
				t.Fatal(err)
			}
			got := page(0)
			if got.Suggestions[0].Id != "late" || len(got.Suggestions[0].ReportIds) != 2 {
				t.Fatal(got.Suggestions[0])
			}
			req := connect.NewRequest(&v1.DismissSessionSuggestionRequest{Id: first.Suggestions[0].Id})
			req.Header().Set(store.RequestKeyHeader, "dismiss-earlier-evidence")
			if _, err := service.DismissSessionSuggestion(ctx, req); err != nil {
				t.Fatal(err)
			}
			got = page(0)
			if got.Suggestions[0].Id != "late" || len(got.Suggestions[0].ReportIds) != 1 {
				t.Fatal("A stale dismissal removed new evidence.")
			}
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				if err := insertReport(ctx, tx, &v1.AddSessionReportRequest{Outcome: "Recurred", Improvement: "Fix 100"}, false, nil); err != nil {
					return err
				}
				for range 5 {
					if err := insertReport(ctx, tx, &v1.AddSessionReportRequest{Outcome: "Turn completed"}, true, []byte("test-session")); err != nil {
						return err
					}
				}
				return reviewReports(ctx, tx, false)
			}); err != nil {
				t.Fatal(err)
			}
			completed, err := service.ListSessionReports(ctx, connect.NewRequest(&v1.ListSessionReportsRequest{Query: "Turn completed"}))
			if err != nil || len(completed.Msg.Reports) != 1 {
				t.Fatal("Repeated successes must contribute only one marker.", err)
			}
			remove := connect.NewRequest(&v1.DeleteSessionReportRequest{Id: completed.Msg.Suggestions[0].Id})
			remove.Header().Set(store.RequestKeyHeader, "remove-newest-source")
			if _, err := service.DeleteSessionReport(ctx, remove); err != nil {
				t.Fatal(err)
			}
			if got := page(0); got.Suggestions[0].Id != "late" {
				t.Fatal("Deleting the newest source hid the remaining suggestion.")
			}

		})
	}
}

func TestSessionUnreadableAccount(t *testing.T) {
	problem, prevention := preventionFor("account_unreadable")
	want, advice := preventionFor("account_changed")
	if problem != want || prevention != advice {
		t.Fatalf("Missing sign-in guidance: %s %s", problem, prevention)
	}
}
