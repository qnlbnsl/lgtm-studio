package settings_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func reportRequest[T any](key string, message *T) *connect.Request[T] {
	req := connect.NewRequest(message)
	req.Header().Set(store.RequestKeyHeader, key)
	return req
}

func TestSessionReports(t *testing.T) {
	t.Parallel()
	for _, local := range []bool{true, false} {
		name := "PostgreSQL"
		if local {
			name = "SQLite"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			server := servertest.Start(t, servertest.Options{Local: local, Password: "session report fixture"})
			c := lgtmv1connect.NewSettingsServiceClient(server.HTTPClient, server.URL)
			if _, err := c.ListSessionReports(ctx, connect.NewRequest(&v1.ListSessionReportsRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Fatalf("anonymous read: %v", err)
			}
			server.Clients(t)
			list := func(query, id string) *v1.ListSessionReportsResponse {
				t.Helper()
				response, err := c.ListSessionReports(ctx, connect.NewRequest(&v1.ListSessionReportsRequest{Query: query, ReportId: id}))
				if err != nil {
					t.Fatal(err)
				}
				return response.Msg
			}
			add := func(key, outcome string) error {
				_, err := c.AddSessionReport(ctx, reportRequest(key, &v1.AddSessionReportRequest{
					Outcome: outcome, WhatWentWrong: "The cache was stale.", Prevention: "Clean before running.", Improvement: "Add a clean build to the workflow.",
				}))
				return err
			}
			review := func(key string) {
				t.Helper()
				if _, err := c.ReviewSessionReports(ctx, reportRequest(key, &v1.ReviewSessionReportsRequest{})); err != nil {
					t.Fatal(err)
				}
			}
			if got := list("", ""); got.Enabled || got.AutomaticReview || got.LastReviewAt != nil || len(got.Reports) != 0 {
				t.Fatal(got)
			}
			if err := add("off", "Private"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("recording off: %v", err)
			}
			config := &v1.ConfigureSessionReportsRequest{Enabled: true, AutomaticReview: true}
			if _, err := c.ConfigureSessionReports(ctx, connect.NewRequest(config)); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("missing request key: %v", err)
			}
			if _, err := c.ConfigureSessionReports(ctx, reportRequest("on", config)); err != nil {
				t.Fatal(err)
			}
			if err := add("large", strings.Repeat("a", 2001)); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("oversized report: %v", err)
			}
			for range 2 {
				if err := add("first", "Build failed at 20%"); err != nil {
					t.Fatal(err)
				}
			}
			if err := add("second", "Build succeeded after retry"); err != nil {
				t.Fatal(err)
			}
			if got := list("CACHE", ""); !got.Enabled || !got.AutomaticReview || len(got.Reports) != 2 || len(got.Suggestions) != 0 {
				t.Fatal(got)
			}
			match := list("%", "")
			if len(match.Reports) != 1 || match.Reports[0].Automatic {
				t.Fatal(match)
			}
			id := match.Reports[0].Id
			review("review")
			server.Restart(t)
			got := list("unrelated", id)
			if got.LastReviewAt == nil || len(got.Reports) != 1 || got.Reports[0].Id != id || len(got.Suggestions) != 1 || len(got.Suggestions[0].ReportIds) != 2 {
				t.Fatal(got)
			}
			if _, err := c.DeleteSessionReport(ctx, reportRequest("remove", &v1.DeleteSessionReportRequest{Id: id})); err != nil {
				t.Fatal(err)
			}
			if err := add("first", "Build failed at 20%"); err != nil {
				t.Fatal(err)
			}
			got = list("", "")
			if len(got.Reports) != 1 || len(got.Suggestions) != 1 || len(got.Suggestions[0].ReportIds) != 1 || got.Suggestions[0].ReportIds[0] != got.Reports[0].Id {
				t.Fatal(got)
			}
			if _, err := c.DismissSessionSuggestion(ctx, reportRequest("dismiss", &v1.DismissSessionSuggestionRequest{Id: got.Suggestions[0].Id})); err != nil {
				t.Fatal(err)
			}
			review("again")
			if got := list("", ""); len(got.Suggestions) != 0 || len(got.Reports) != 1 {
				t.Fatal(got)
			}
			if _, err := c.ConfigureSessionReports(ctx, reportRequest("disable", &v1.ConfigureSessionReportsRequest{})); err != nil {
				t.Fatal(err)
			}
			if got := list("", ""); got.Enabled || got.AutomaticReview || len(got.Reports) != 1 {
				t.Fatal(got)
			}
			if _, err := c.DeleteSessionReport(ctx, reportRequest("clear", &v1.DeleteSessionReportRequest{Id: got.Reports[0].Id})); err != nil {
				t.Fatal(err)
			}
			if got := list("", ""); len(got.Reports) != 0 || len(got.Suggestions) != 0 {
				t.Fatal(got)
			}
		})
	}
}
