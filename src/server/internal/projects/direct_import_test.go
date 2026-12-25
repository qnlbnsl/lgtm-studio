package projects

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestDirectImportDiscoveryAssignments(t *testing.T) {
	t.Parallel()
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

func TestDirectImportRejectsReadOnlyLead(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "import.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := Service{stages: struct{ ProjectStages }{}}
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE projects(repository_id text,kind text,archived boolean,deleted boolean,import_status integer,lead_agent_id text);
        CREATE TABLE agents(id text,state text);
        INSERT INTO projects VALUES('repo','import',false,false,2,'lead');
        CREATE TABLE permission_settings(id int,lead_level int);
        INSERT INTO permission_settings VALUES(1,$1)`, int32(web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)); err != nil {
			return err
		}
		for _, choice := range []*web.ImportLeadChoice{nil, {Harness: "codex"}} {
			id, err := service.StartImport(ctx, tx, "repo", "folder", "machine", "request", "main", strings.Repeat("a", 40), choice, nil, false)
			if id != "" || connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "read-only") {
				t.Fatalf("read-only lead reached launch: %q, %v", id, err)
			}
		}
		if _, err := tx.Exec(ctx, "INSERT INTO agents VALUES('lead','starting')"); err != nil {
			return err
		}
		if _, err := service.StartImport(ctx, tx, "repo", "folder", "machine", "request", "main", strings.Repeat("a", 40), nil, nil, false); err == nil || !strings.Contains(err.Error(), errImportProjectLive.Error()) {
			t.Fatal("lost the pending start", err)
		}
		var level int32
		if err := tx.QueryRow(ctx, "SELECT lead_level FROM permission_settings WHERE id=1").Scan(&level); err != nil {
			return err
		}
		if level != int32(web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY) {
			t.Fatal("changed the owner's permissions")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestImportWatchKeepsRepeatedProjectMergesSQLite(t *testing.T) {
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx, Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,branch,merge_target)
 VALUES ('p','repo','folder','machine','lead','Project','Goal','topic','main')`); err != nil {
			return err
		}
		for _, commit := range []string{"one", "two", "two"} {
			if err := recordMergeCommit(ctx, tx, "p", commit); err != nil {
				return err
			}
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM studio_history WHERE repository_id='repo' AND delivery_base=''").Scan(&count); err != nil {
			return err
		}
		if count != 2 {
			t.Fatal(count)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestArchivePartialSQLite(t *testing.T) {
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx, machines.Migrations(), Migrations(), workflow.Migrations()); err != nil {
		t.Fatal(err)
	}
	service := Service{registry: machines.NewRegistry()}
	err = db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE agents(project_id text,state text);
 INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
 INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ('folder','repo','machine','/main');
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_status)
 VALUES ('import','repo','folder','machine','lead','Import','Goal','import','topic','main',3);
 INSERT INTO repository_imports(repository_id,folder_id,state) VALUES('repo','folder','ready')`); err != nil {
			return err
		}
		if _, err := service.archiveProject(ctx, tx, "import"); err != nil {
			return err
		}
		var blocked bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM repository_imports)").Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			t.Error("An archived Partial still blocks the first setup.")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
