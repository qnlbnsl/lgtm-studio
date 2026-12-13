package settings

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSessionReportsDailyReview(t *testing.T) {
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
			if err := insertReport(ctx, tx, &v1.AddSessionReportRequest{Outcome: "Failed", Prevention: "Check the toolchain."}, false); err != nil {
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
		if err := insertReport(ctx, tx, &v1.AddSessionReportRequest{Outcome: "Failed", WhatWentWrong: "The release was missing a file."}, false); err != nil {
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
