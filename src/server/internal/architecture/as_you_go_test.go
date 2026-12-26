package architecture

import (
	"context"
	"path/filepath"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSQLitePinnedScreenPaths(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "scan.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	service := Service{limits: Limits{MaxScanBytes: 1 << 20}}
	scan := &link.ArchitectureScan{Revision: "base", Version: scanVersion, Screens: []*link.ArchitectureScanScreen{{Path: "apps/web/Inbox.tsx"}}}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE architecture_graphs(repository_id text,job_id text,revision text,seq int,scan bytea);
CREATE TABLE import_discovery(project_id text,part text,screen_paths text);
INSERT INTO import_discovery VALUES('import','architecture','[]');`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO architecture_graphs VALUES('repo','job','base',1,$1),('repo','other','base',2,$2)`, packScan(t, scan), []byte("not the import")); err != nil {
			return err
		}
		if _, err := service.keepScreenPaths(ctx, tx, "import", "repo", "job", "base"); err != nil {
			return err
		}
		var paths string
		if err := tx.QueryRow(ctx, "SELECT screen_paths FROM import_discovery").Scan(&paths); err != nil {
			return err
		}
		if paths != `["apps/web/Inbox.tsx"]` {
			t.Fatal(paths)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
