package projects_test

import (
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestMigrationDropsTheLeadCap upgrades a database at version 20 with a project that sets a lead's
// cap of points: migration 21 keeps the project and its other settings and drops the column of the
// cap (the owner's decision of 2026-12-06, issue 1635).
func TestMigrationDropsTheLeadCap(t *testing.T) {
	t.Parallel()
	db, observer, _ := authtest.ClockStore(t, time.Now(), projectMigrationsBefore(t, "0021_"))
	storetest.Scalar[string](t, observer, insertIdentifierRepository, "repository", "lake-shore")
	storetest.Scalar[string](t, observer, insertIdentifierProject, "capped", "repository")
	storetest.Exec(t, observer, `UPDATE projects SET lead_cap_points = 7, stuck_points = 20 WHERE id = 'capped'`)
	if err := db.Migrate(t.Context(), projects.Migrations()); err != nil {
		t.Fatal(err)
	}
	if storetest.Scalar[bool](t, observer, `
SELECT EXISTS (SELECT FROM information_schema.columns WHERE table_name = 'projects' AND column_name = 'lead_cap_points')`) {
		t.Fatal("The migration kept the column of a lead's cap of points.")
	}
	if got := storetest.Scalar[int](t, observer, "SELECT stuck_points FROM projects WHERE id = 'capped'"); got != 20 {
		t.Fatalf("The upgraded project holds %d points of the stuck rule, want 20.", got)
	}
}
