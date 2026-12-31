package store

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
)

// Upgrade an existing drawing and a successful observation from before
// incremental imports. Neither should acquire evidence retroactively.
func TestIncrementalImportUpgrade(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { checkImportUpgrade(t, openLocalDB(t, filepath.Join(t.TempDir(), "import.db"))) })
	t.Run("PostgreSQL", func(t *testing.T) {
		db, _, _ := poolOpen(t, "import_upgrade")
		checkImportUpgrade(t, db)
	})
}

func checkImportUpgrade(t *testing.T, db *Store) {
	ctx := t.Context()
	old := sqliteParts(t)
	for i, part := range old {
		first := map[string]string{"board": "0032", "projects_mockups": "0010"}[part.Part]
		if first == "" {
			continue
		}
		entries, err := fs.ReadDir(part.Files, ".")
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]string{}
		for _, e := range entries {
			if e.Name() >= first {
				continue
			}
			data, err := fs.ReadFile(part.Files, e.Name())
			if err != nil {
				t.Fatal(err)
			}
			files[e.Name()] = string(data)
		}
		old[i].Files = migrateFiles(files)
	}
	if err := db.Migrate(ctx, old...); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES('r','Sample','main',false);
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind)
 VALUES ('p','r','f','m','lead','Sample','Goal','repository');`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO ui_items(repository_id,item_key,cell,source_path,route,state,capture,checked)
 VALUES('r','home','web','home.tsx','/','default',$1,true);`, []byte("old"))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES('s','p','r',1,'Home','Verify Home.',1,'verify',1,1,$1,'',$2)`, []string{}, make([]byte, 32)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ('s',1,'collect','Ready',false);`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO import_preview_observations VALUES ('s',1,$1,1,'screen:home','','desktop','reviewer',$2,$3,'viewed');`, []byte("scope"), []byte("result"), []byte("action"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, sqliteParts(t)...); err != nil {
		t.Fatal(err)
	}
	var capture []byte
	if err := db.Read(ctx, func(ctx context.Context, tx *ReadTx) error {
		return tx.QueryRow(ctx, `SELECT capture FROM ui_items WHERE checked AND capture=$1 AND verified_through='' AND NOT prior_checked AND prior_capture IS NULL AND prior_digest IS NULL AND prior_source_commit=''
 AND EXISTS (SELECT 1 FROM import_preview_observations WHERE input_files IS NULL AND styled=0 AND outcome='viewed')
 AND NOT EXISTS (SELECT 1 FROM import_preview_passes)`, []byte("old")).Scan(&capture)
	}); err != nil {
		t.Fatal(err)
	}
}
