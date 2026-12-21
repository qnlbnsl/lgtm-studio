package projects

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

func TestDirectImportDiscoveryAssignments(t *testing.T) {
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "discovery_assignments"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE projects(id text PRIMARY KEY, import_request_id text,import_deliverables text,import_start_commit text);
CREATE TABLE import_discovery(project_id text,part text,PRIMARY KEY(project_id,part));
INSERT INTO projects(id) VALUES('p')`); err != nil {
			return err
		}
		// Cover every combination the setup form accepts, including a full import.
		choices := []string{"guide", "dependencies", "interface", "tests", "architecture"}
		for mask := 0; mask < 1<<len(choices); mask++ {
			var selected []string
			for i, part := range choices {
				if mask&(1<<i) != 0 {
					selected = append(selected, part)
				}
			}
			if _, err := tx.Exec(ctx, "DELETE FROM import_discovery"); err != nil {
				return err
			}
			h := importHandoff{request: "request", head: "original", parts: selected}
			if err := h.save(ctx, tx, "p"); err != nil {
				return err
			}
			goal := roles.DiscoveryPrompt(h.head, selected)
			if !strings.Contains(goal, "role explorer") || strings.Contains(goal, "role builder") {
				t.Fatal("discovery must require explorer workers")
			}
			for _, part := range []string{"products", "dependencies", "tests", "interface", "architecture"} {
				var recorded bool
				if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_discovery WHERE project_id='p' AND part=$1)", part).Scan(&recorded); err != nil {
					return err
				}
				want := mask == 0 || part == "products" || slices.Contains(selected, part) ||
					part == "dependencies" && (slices.Contains(selected, "tests") || slices.Contains(selected, "interface"))
				needle := "Set discovery_part to " + part + "."
				if part == "architecture" {
					needle = "Studio handles Architecture separately."
				}
				count := strings.Count(goal, needle)
				if recorded != want || (count == 1) != recorded || count > 1 {
					t.Fatalf("scope %v, part %s, persisted %t, expected %t, goal %s", selected, part, recorded, want, goal)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
