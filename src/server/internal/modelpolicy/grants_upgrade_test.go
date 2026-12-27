package modelpolicy

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The upgrade ends every open grant of the former mechanism, which no accepted request backs, and
// keeps a used one as history. Neither identifier starts a reviewer.
func TestUpgradeEndsOpenGrants(t *testing.T) {
	t.Parallel()
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "PostgreSQL", true: "SQLite"}[local], func(t *testing.T) {
			t.Parallel()
			var db *store.Store
			var err error
			if local {
				db, err = store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "grants.db"))
			} else {
				db, err = store.Open(t.Context(), storetest.NewDatabase(t, "grants_upgrade"), store.ConnectionPolicy{})
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			if err := db.Migrate(t.Context(), projects.Migrations(), settings.Migrations(), migrationsBefore(t, "0009")); err != nil {
				t.Fatal(err)
			}
			write := func(run func(context.Context, *store.Tx) error) error { return db.Write(t.Context(), run) }
			// The former call issued a grant without a request, for any review of the project.
			record, err := proto.Marshal(&v1.ModelOverrideGrant{
				UserId: "owner", AllowSameVendorReview: true, ExpiresAt: timestamppb.New(time.Now().Add(time.Hour)),
				Scope: &v1.ModelGrantScope{PolicyScope: projectScope(), TaskId: "review", ReviewedSubjectId: "subject"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := write(func(ctx context.Context, tx *store.Tx) error {
				for _, statement := range []string{
					`INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Repo', 'main', true)`,
					`INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES ('project', 'repo', 'folder', 'machine', 'lead', 'Project', 'Goal')`,
				} {
					if _, err := tx.Exec(ctx, statement); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, `INSERT INTO model_policy_resolutions (id, launch_id, attempt_id, request, resolution)
VALUES ('resolution', 'old', 'old', $1, $1)`, record); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO model_policy_grants (id, grant_record, consumed_resolution_id, thread_agent_id, user_message_item, classification_revision)
VALUES ('open', $1, NULL, 'lead', 1, 1), ('used', $1, 'resolution', 'lead', 2, 1)`, record)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := db.Migrate(t.Context(), projects.Migrations(), settings.Migrations(), Migrations()); err != nil {
					t.Fatal(err)
				}
			}
			var left string
			if err := write(func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, "SELECT id FROM model_policy_grants WHERE permission IS NULL").Scan(&left)
			}); err != nil || left != "used" {
				t.Fatalf("The upgrade kept the grant %q (%v), want the used one alone.", left, err)
			}
			s := New(Options{Store: db})
			for _, id := range []string{"open", "used"} {
				if err := write(func(ctx context.Context, tx *store.Tx) error {
					r := ResolveRequest{TaskID: "review", LaunchID: "new", AssignmentID: "new"}
					r.Request.ProjectID, r.Request.ReviewedSubjectID = "project", "subject"
					_, err := s.ResolveGranted(ctx, tx, r, id, "work")
					return err
				}); !errors.Is(err, denied) {
					t.Errorf("The %s grant of the former mechanism returned %v, want a refusal.", id, err)
				}
			}
			// The resolver refuses such a record too, wherever it comes from.
			if err := write(func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "INSERT INTO model_policy_grants (id, grant_record) VALUES ('copied', $1)", record); err != nil {
					return err
				}
				r := ResolveRequest{TaskID: "review", LaunchID: "new", AssignmentID: "new"}
				r.Request.ProjectID, r.Request.ReviewedSubjectID = "project", "subject"
				_, err := s.ResolveGranted(ctx, tx, r, "copied", "work")
				return err
			}); !errors.Is(err, denied) {
				t.Errorf("A record without an accepted request returned %v, want a refusal.", err)
			}
		})
	}
}

// migrationsBefore returns the migrations of the model policy that come before one of them.
func migrationsBefore(t *testing.T, name string) store.Migrations {
	t.Helper()
	part := Migrations()
	entries, err := fs.ReadDir(part.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for _, entry := range entries {
		if entry.Name() >= name {
			continue
		}
		data, err := fs.ReadFile(part.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = &fstest.MapFile{Data: data}
	}
	part.Files = files
	return part
}
