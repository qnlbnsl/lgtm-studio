package mockups

import (
	"context"
	"strconv"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestUICarryWrites(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			parts := []store.Migrations{agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()}
			var db *store.Store
			count := "SELECT total_changes()"
			if backend == "SQLite" {
				db = migrated.OpenSQLite(t, parts...)
			} else {
				db = migrated.NewStore(t, "ui_carry", parts...)
				count = "SELECT pg_stat_get_xact_tuples_updated('ui_items'::regclass)"
			}
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				exec := func(sql string, args ...any) {
					t.Helper()
					if _, err := tx.Exec(ctx, sql, args...); err != nil {
						t.Fatal(err)
					}
				}
				read := func(sql string, args ...any) (n int) {
					t.Helper()
					if err := tx.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
						t.Fatal(err)
					}
					return
				}
				exec("INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)")
				var nodes []string
				for n := range 160 {
					key := "page-" + strconv.Itoa(n)
					nodes = append(nodes, key)
					exec(`INSERT INTO ui_items(repository_id,item_key,cell,source_path,route,state,node_id,design_path,checked,checked_digest,valid_digest,prior_digest,prior_checked)
 VALUES ('r',$1,'web','web/routes.ts','/','ready',$1,'shared.fig',$2,$3,$4,$5,$6)`, key, n%4 < 2, []byte("first"), choiceDigest(n%4 != 3), choiceDigest(n%4 == 3), n%4 == 3)
				}
				carry := func(base, next string, unchanged []string) {
					t.Helper()
					if err := carryUIChecks(ctx, tx, "r", &uiJob{Key: "other", Path: "shared.fig"}, []byte(base), []byte(next), unchanged); err != nil {
						t.Fatal(err)
					}
				}
				carry("first", "second", nodes)
				before := read(count)
				carry("second", "third", nodes)
				if writes := read(count) - before; writes > 1 {
					t.Fatalf("Unchanged save rewrote %d rows.", writes)
				} else {
					t.Logf("Unchanged save recorded %d updates.", writes)
				}
				before = read(count)
				carry("third", "fourth", nodes[4:])
				if writes := read(count) - before; writes > 5 {
					t.Fatalf("Four changed pages rewrote %d rows.", writes)
				} else {
					t.Logf("Four changed pages recorded %d updates.", writes)
				}
				// Mixed current, running and prior proofs move together.
				assertProofs := func(digest string, want int) {
					t.Helper()
					got := read("SELECT count(*) FROM ui_item_proofs WHERE checked_digest=$1 AND (current_digest=$2 OR baseline_digest=$2)", []byte("first"), []byte(digest))
					if got != want {
						t.Fatalf("At %s, found %d proofs, want %d.", digest, got, want)
					}
				}
				assertProofs("fourth", 156)
				// An interrupted chain never rejoins, even when the file
				// returns to the earlier bytes.
				carry("fourth", "first", nodes)
				assertProofs("first", 156)
				exec("INSERT INTO ui_drawing_heads(repository_id,design_path,digest) VALUES ('r','copy.fig',$1)", []byte("different"))
				if err := remapUIChecks(ctx, tx, "r", "copy.fig", []byte("first")); err != nil {
					t.Fatal(err)
				}
				assertProofs("first", 156)
				assertProofs("different", 0)
				if err := remapUIChecks(ctx, tx, "r", "shared.fig", []byte("first")); err != nil {
					t.Fatal(err)
				}
				carry("first", "fifth", nodes)
				assertProofs("fifth", 156)
				carry("external", "first", nodes)
				assertProofs("first", 0)
				if n := read("SELECT count(*) FROM ui_items WHERE checked OR valid_digest IS NOT NULL OR prior_digest IS NOT NULL"); n != 0 {
					t.Fatalf("The unproven base retained %d proofs.", n)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func choiceDigest(enabled bool) []byte {
	if enabled {
		return []byte("first")
	}
	return nil
}
