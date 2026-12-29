package mockups

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestDrawingProgress(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			var db *store.Store
			if backend == "SQLite" {
				db = migrated.OpenSQLite(t)
			} else {
				db = migrated.NewStore(t, "drawing_progress")
			}
			ctx := t.Context()
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `CREATE TABLE ui_lists(id text,project_id text,agent_id text,team_id text,tool text,status text,request bytea,progress bytea,last_turn integer,ready_at timestamptz DEFAULT CURRENT_TIMESTAMP,staged integer DEFAULT 0)`)
				if err != nil {
					return err
				}
				for i, status := range []string{"finished", "finished", "queued", "stopped"} {
					_, err = tx.Exec(ctx, `INSERT INTO ui_lists(id,project_id,agent_id,team_id,tool,status,request,progress,last_turn)
VALUES($1,'project','worker','team','check_ui_item',$2,$3,$4,$5)`, status+string(rune('a'+i)), status, []byte(`{"states":[{"key":"one"},{"key":"two"}]}`), []byte(`{"passed":["one"],"failed":[]}`), i)
					if err != nil {
						return err
					}
				}
				_, err = tx.Exec(ctx, `UPDATE ui_lists SET progress=$1 WHERE status='finished'`, []byte(`{"passed":["one"],"failed":[{"key":"two"}]}`))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			s := new(Service)
			check := func(state string) {
				t.Helper()
				if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					rows, err := s.DrawingProgress(ctx, tx, "project")
					if err != nil {
						return err
					}
					if len(rows) != 2 || rows[0].TeamId != "team" || rows[0].AgentId != "worker" || rows[0].Key != "two" || rows[0].Done != 1 || rows[0].Total != 2 || rows[0].State != state || rows[1].State != "finished" || rows[1].Done != 2 {
						t.Fatal(rows)
					}
					other, err := s.DrawingProgress(ctx, tx, "other")
					if len(other) > 0 {
						t.Fatal(other)
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			check("queued")
			call := &drawingCall{project: "project", list: "queuedc", running: true}
			s.beginDrawing(call)
			check("running")
			s.endDrawing(call, false)
			check("queued")
		})
	}
}
