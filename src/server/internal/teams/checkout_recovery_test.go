package teams_test

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestRepairCheckoutAssignments(t *testing.T) {
	t.Parallel()
	f := newToolsFixture(t, "teams_repair_checkout", &fakeWorkers{})
	exec := func(sql string) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
CREATE TABLE projects(id text,repository_id text,folder_id text,lead_agent_id text,archived boolean,deleted boolean,kind text);
CREATE TABLE agents(id text,project_id text,machine_id text,worktree_path text,branch text,role text,state text,started_by_agent_id text,permission_level integer,start_id text,chat_id text,checkout_folder_id text);
CREATE TABLE repository_folders(id text,machine_id text,repository_id text,resolved_path text,root_commits text[]);
INSERT INTO repository_folders VALUES ('folder','machine-1','r','/main',ARRAY[repeat('a',40)]);
INSERT INTO projects VALUES ('project','r','folder','lead',false,false,NULL);
INSERT INTO agents VALUES
 ('lead','project','machine-1','/lead','import','lead','working',NULL,3,'start',NULL,NULL),
 ('team','project','machine-1','/team','team-4','team_lead','working','lead',3,'start',NULL,NULL),
 ('builder','project','machine-1','/builder','builder-2','builder','failed','team',3,'start',NULL,NULL),
 ('sibling','project','machine-1','/other','team-2','team_lead','working','lead',3,'start',NULL,NULL),
 ('remote','project','machine-2','/remote','team-3','team_lead','working','lead',3,'start',NULL,NULL),
 ('shared','project','machine-1',NULL,NULL,'builder','working','team',3,'start',NULL,NULL);`)
	check := func(caller, target, branch string) {
		t.Helper()
		reply, err := f.call(t, &linkv1.CallToolRequest{AgentId: caller, StartId: "start", RunId: testRun, CallId: "same-id",
			Tool: &linkv1.CallToolRequest_RepairCheckout{RepairCheckout: &linkv1.RepairCheckoutRequest{WorkerId: target}}})
		if err != nil {
			t.Fatal(err)
		}
		if branch == "" {
			if reply.GetRefusal() == nil {
				t.Fatal("unauthorized grant", reply)
			}
			return
		}
		g := reply.GetRepairCheckout().GetAssignment()
		if g.GetBranch() != branch || g.GetRepositoryPath() != "/main" || g.GetRepositoryTarget().GetFolderId() != "folder" || len(g.GetRepositoryTarget().GetRootCommits()) != 1 {
			t.Fatal(reply)
		}
	}
	check("lead", "team", "team-4")
	check("team", "", "team-4")
	check("team", "builder", "builder-2")
	check("lead", "builder", "")
	check("team", "sibling", "")
	check("team", "lead", "")
	check("lead", "remote", "")
	check("team", "shared", "")
	exec("UPDATE agents SET permission_level=1 WHERE id='team'")
	check("team", "builder", "")
	exec("UPDATE projects SET archived=true")
	check("lead", "team", "")
}
