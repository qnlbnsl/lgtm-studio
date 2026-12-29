package board

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestReplacementTakesInterface(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testReplacementTakesInterface(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testReplacementTakesInterface(t, newFixture(t)) })
}

// The declared states follow their sprint to a replacement team, with every check, capture and link.
func testReplacementTakesInterface(t *testing.T, f *fixture) {
	first := f.plan(lead, "Import the shop.").GetSprintId()
	second := f.plan(lead, "Import the office.").GetSprintId()
	f.write("replace the team of a sprint", func(ctx context.Context, tx *store.Tx) error {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(err)
			}
		}
		exec(`UPDATE projects SET import_request_id='import',import_start_commit='start',import_extras='{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1}]}' WHERE id='p1';
 INSERT INTO import_options(project_id,setup_policy) VALUES('p1','manual');
 INSERT INTO agents(id,project_id,machine_id,name,role,started_by_agent_id,harness,model_id,effort_id,state)
 VALUES('third','p1','m1','Third','builder','lead-1','claude','sonnet','medium','working'),('fourth','p1','m1','Fourth','builder','lead-1','claude','sonnet','medium','working');` + progressItems)
		start := func(agent, sprint string) {
			t.Helper()
			exec("UPDATE agents SET role='team_lead' WHERE id=$1", agent)
			if err := f.board.StartTeam(ctx, tx, lead, agent, sprint, ""); err != nil {
				t.Fatal(err)
			}
		}
		// saved holds everything of a state except its team.
		saved := func(team string) string {
			t.Helper()
			rows, err := tx.Query(ctx, "SELECT item_key,node_id,snapshot,capture,checked,valid_digest,checked_digest,link_checks FROM ui_items WHERE inventory_team=$1 ORDER BY item_key", team)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var out strings.Builder
			for rows.Next() {
				var key, node, snapshot string
				var capture, valid, digest, links []byte
				var checked bool
				if err := rows.Scan(&key, &node, &snapshot, &capture, &checked, &valid, &digest, &links); err != nil {
					t.Fatal(err)
				}
				fmt.Fprintln(&out, key, node, snapshot, string(capture), checked, string(valid), string(digest), string(links))
			}
			return out.String()
		}
		inventory := func(sprint string) string {
			t.Helper()
			text, err := reviewUIInventory(ctx, tx, "p1", sprint)
			if err != nil {
				t.Fatal(err)
			}
			return text
		}
		start(builder1, first)
		for i, team := range []string{builder1, builder1, ""} {
			exec(`INSERT INTO ui_items(repository_id,cell,item_key,source_path,component_name,route,state,inventory_team,node_id,snapshot,capture,checked,valid_digest,checked_digest,link_checks,placement_ok,interaction_ok,visual_ok)
 VALUES('r1','web',$1,'web/button.ts','Button','',$1,$2,'1:2','saved',$3,true,$3,$3,$3,true,true,true)`, fmt.Sprintf("state-%d", i), team, []byte("[]"))
		}
		before, shared, reviewed := saved(builder1), saved(""), inventory(first)
		if strings.Count(before, "\n") != 2 || !strings.Contains(reviewed, "state-0") {
			t.Fatal("the first team holds no states", before, reviewed)
		}
		start(builder2, first)
		if saved(builder1) != "" || saved(builder2) != before || saved("") != shared {
			t.Fatalf("the replacement did not take the states over:\n%s", saved(builder2))
		}
		// An accepted review of the sprint stays current.
		if got := inventory(first); got != reviewed {
			t.Fatal("the replacement changed the reviewed declaration", got)
		}
		// A deleted team keeps its states for its sprint until another team takes the sprint.
		exec("UPDATE teams SET deleted=true WHERE id=$1", builder2)
		if got := inventory(first); got != reviewed {
			t.Fatal("the deletion of the team changed the reviewed declaration", got)
		}
		start("third", first)
		if saved("third") != before {
			t.Fatal("the states stayed with the deleted team")
		}
		// The states do not name a sprint, so a team that still holds one keeps them.
		exec("UPDATE teams SET sprint_ids=$1 WHERE id='third'", []string{first, second})
		start("fourth", second)
		if saved("third") != before || saved("fourth") != "" || inventory(first) != reviewed {
			t.Fatal("the states left a team that still holds a sprint")
		}
		// The review of the other sprint does not take the missing declaration for an empty interface.
		exec("DELETE FROM ui_items WHERE inventory_team=''")
		other, err := readReviewedInterface(ctx, tx, "p1", second)
		if err != nil || other.declaration != missingDeclaration || strings.Contains(other.summary, "0 states") {
			t.Fatalf("the review hides the declared states: %+v %v", other, err)
		}
		exec("UPDATE ui_items SET inventory_team=''")
		other, err = readReviewedInterface(ctx, tx, "p1", second)
		if err != nil || strings.Contains(other.declaration, missingDeclaration) || !strings.Contains(other.summary, "with 2 states") {
			t.Fatalf("the states of the Import lead belong to every review: %+v %v", other, err)
		}
		return nil
	})
}
