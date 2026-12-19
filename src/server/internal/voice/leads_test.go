package voice

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func changeLeads(t *testing.T, db *store.Store, statements ...string) {
	t.Helper()
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		for _, sql := range statements {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func leadStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "leads.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	changeLeads(t, db,
		"CREATE TABLE machines (id text PRIMARY KEY, approval text)",
		"CREATE TABLE link_connections (machine_id text PRIMARY KEY)",
		"CREATE TABLE repositories (id text PRIMARY KEY, name text, removed boolean DEFAULT false)",
		"CREATE TABLE projects (id text PRIMARY KEY, repository_id text, kind text, lead_agent_id text, name text, machine_id text DEFAULT 'm', deleted boolean DEFAULT false, archived boolean DEFAULT false)",
		"CREATE TABLE agents (id text PRIMARY KEY, role text, project_id text, chat_id text, state text DEFAULT 'idle', start_id text DEFAULT 'run', machine_id text DEFAULT 'm', chat_retired boolean DEFAULT false, architecture_chat boolean DEFAULT false)",
		"CREATE TABLE chats (id text PRIMARY KEY, agent_id text, title text, scope text, repository_id text, project_id text, skills_level text DEFAULT '', pull_review text DEFAULT '', architecture_repository_id text, promoted_project_id text, promotion_id text)",
		"CREATE TABLE agent_stop_intents (machine_id text, agent_id text, start_id text)",
		"CREATE TABLE thread_items (agent_id text, number integer, turn integer, kind text, text text, terminal_turn_id text, origin text, delivery text, request_id text)",
		"INSERT INTO machines VALUES ('m','approved')",
		"INSERT INTO link_connections VALUES ('m')",
		"INSERT INTO repositories(id,name) VALUES ('one','First'), ('two','Second')",
		"INSERT INTO projects(id,repository_id,kind,lead_agent_id,name) VALUES ('home','one','repository','repo','Home'),('task','one','work','project','Task'),('other','two',NULL,'sibling','Other')",
		"INSERT INTO agents(id,role,project_id,chat_id) VALUES ('global','global_chat','','c1'),('repo','lead','home',NULL),('project','lead','task',NULL),('sibling','lead','other',NULL),('chat','repository_chat','home','c2'),('peer','project_chat','task','c3'),('worker','builder','task',NULL),('fake','lead','task',NULL)",
		"INSERT INTO chats(id,agent_id,title,scope,repository_id,project_id) VALUES ('c1','global','Studio','global',NULL,NULL),('c2','chat','Review','repository','one',NULL),('c3','peer','Plan','project',NULL,'task')",
	)
	return db
}

func TestVoiceLeadScope(t *testing.T) {
	db := leadStore(t)
	ctx := t.Context()
	for _, tc := range []struct {
		agent, level, identity string
		want                   []string
	}{
		{"global", "studio", "studio", []string{"project", "repo", "sibling"}},
		{"repo", "repository", "one", []string{"project"}},
		{"chat", "repository", "one", []string{"project"}},
		{"project", "project", "task", nil},
		{"peer", "project", "task", nil},
	} {
		got, err := lookupLead(ctx, db, tc.agent)
		if err != nil || got.level != tc.level || got.identity != tc.identity {
			t.Fatalf("%s: %+v %v", tc.agent, got, err)
		}
		related, err := relatedLeads(ctx, db, got)
		var ids []string
		for _, l := range related {
			ids = append(ids, l.agent)
		}
		slices.Sort(ids)
		if err != nil || !slices.Equal(ids, tc.want) {
			t.Fatalf("%s: got %v, want %v (%v)", tc.agent, ids, tc.want, err)
		}
	}
	global, _ := lookupLead(ctx, db, "global")
	project, _ := lookupLead(ctx, db, "project")
	changeLeads(t, db, "UPDATE agents SET state='stopped' WHERE id='repo'",
		"UPDATE projects SET archived=true WHERE id='task'",
		"UPDATE repositories SET removed=true WHERE id='two'")
	remaining, err := relatedLeads(ctx, db, global)
	if err != nil || len(remaining) != 1 || remaining[0].agent != "chat" || remaining[0].title != "Review" {
		t.Fatalf("fallback: %v %v", remaining, err)
	}
	changeLeads(t, db, "INSERT INTO agents(id,role,project_id,chat_id) VALUES ('chat2','repository_chat','home','c4')", "INSERT INTO chats(id,agent_id,title,scope,repository_id) VALUES ('c4','chat2','Another','repository','one')")
	remaining, err = relatedLeads(ctx, db, global)
	if err != nil || len(remaining) != 2 || remaining[0].agent != "chat" || remaining[1].agent != "chat2" {
		t.Fatalf("ambiguous targets: %v %v", remaining, err)
	}
	if _, err = messages(ctx, db, project, 1); err == nil {
		t.Fatal("stale project access")
	}
	for _, id := range []string{"worker", "fake", "repo", "sibling", "project", "peer", "unknown"} {
		if _, err = lookupLead(ctx, db, id); err == nil {
			t.Fatalf("allowed %s", id)
		}
	}
	changeLeads(t, db, "UPDATE agents SET state='idle'", "UPDATE projects SET archived=false,deleted=true WHERE id='task'")
	for _, id := range []string{"worker", "fake", "project", "peer"} {
		if _, err = lookupLead(ctx, db, id); err == nil {
			t.Fatalf("allowed %s", id)
		}
	}
}

func TestVoiceLeadRefusals(t *testing.T) {
	db := leadStore(t)
	ctx := t.Context()
	for _, id := range []string{"worker", "fake"} {
		if _, err := lookupLead(ctx, db, id); err == nil {
			t.Fatalf("allowed %s", id)
		}
	}
	for _, column := range []string{"skills_level", "pull_review", "architecture_repository_id", "promoted_project_id", "promotion_id"} {
		changeLeads(t, db, "UPDATE chats SET "+column+"='x' WHERE id='c1'")
		if _, err := lookupLead(ctx, db, "global"); err == nil {
			t.Fatalf("allowed %s", column)
		}
		reset := "NULL"
		if column == "skills_level" || column == "pull_review" {
			reset = "''"
		}
		changeLeads(t, db, "UPDATE chats SET "+column+"="+reset+" WHERE id='c1'")
	}
	repo, err := lookupLead(ctx, db, "repo")
	if err != nil {
		t.Fatal(err)
	}
	repo.level = "studio"
	if _, err = relatedLeads(ctx, db, repo); err == nil {
		t.Fatal("forged authority")
	}
	changeLeads(t, db, "INSERT INTO agent_stop_intents VALUES ('m','repo','run')", "UPDATE chats SET repository_id='two' WHERE id='c2'", "UPDATE agents SET chat_retired=true WHERE id='peer'")
	for _, id := range []string{"repo", "chat", "peer"} {
		if _, err = lookupLead(ctx, db, id); err == nil {
			t.Fatalf("allowed %s", id)
		}
	}
	changeLeads(t, db, "DELETE FROM link_connections")
	if _, err = lookupLead(ctx, db, "global"); err == nil {
		t.Fatal("offline")
	}
}

func TestVoiceMessageExcerpts(t *testing.T) {
	db := leadStore(t)
	ctx := t.Context()
	source, err := lookupLead(ctx, db, "repo")
	if err != nil {
		t.Fatal(err)
	}
	changeLeads(t, db, "INSERT INTO thread_items(agent_id,number,kind,text) VALUES ('repo',1,'user','Old'),('repo',2,'user','Question'),('repo',3,'agent','"+strings.Repeat("é", 3000)+"'),('repo',4,'tool','secret'),('peer',1,'agent','unrelated')",
		"INSERT INTO thread_items(agent_id,number,kind,text,terminal_turn_id,origin,delivery,request_id) VALUES ('repo',5,'user','terminal','turn',NULL,NULL,NULL),('repo',6,'user','notice',NULL,'notice',NULL,NULL),('repo',7,'user','unsent',NULL,NULL,'not_delivered',NULL)")
	items, err := messages(ctx, db, source, 2)
	if err != nil || len(items) != 2 || items[0] != (excerpt{"2", "user", "Question"}) || items[1].number != "3" || items[1].role != "agent" || !strings.HasSuffix(items[1].text, "…") {
		t.Fatalf("unexpected excerpts: %v %v", items, err)
	}
}

func TestVoiceMigratedLead(t *testing.T) {
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "studio.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = db.Migrate(ctx, machines.Migrations(), link.Migrations(), projects.Migrations(), agents.Migrations(), chats.Migrations()); err != nil {
		t.Fatal(err)
	}
	changeLeads(t, db,
		"INSERT INTO machines (id,public_key,host_name,name,approval,state_revision,token_id) VALUES ('00000000-0000-7000-8000-000000000001',zeroblob(32),'desk','desk','approved',1,'token')",
		"INSERT INTO link_connections (machine_id,stream_id,generation,connected_at,last_heard_at) SELECT id,'s',1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM machines",
		"INSERT INTO agents (id,project_id,machine_id,name,harness,permission_level,state,start_id,last_turn,holds_folder,last_item_number,thread_revision,state_thread_revision,role,chat_id) SELECT 'owner','','00000000-0000-7000-8000-000000000001','Chat','claude',1,'idle','started',1,false,1,1,1,'global_chat','chat'",
		"INSERT INTO chats (id,scope,agent_id,title) VALUES ('chat','global','owner','Conversation')",
		"INSERT INTO thread_items (agent_id,number,turn,began_at,revision,kind,text) VALUES ('owner',1,1,CURRENT_TIMESTAMP,1,'user','Hello')")
	source, err := lookupLead(ctx, db, "owner")
	if err != nil || source.level != "studio" {
		t.Fatalf("studio lookup: %v %v", source, err)
	}
	if got, err := relatedLeads(ctx, db, source); err != nil || len(got) != 0 {
		t.Fatalf("directory: %v %v", got, err)
	}
	if got, err := messages(ctx, db, source, 1); err != nil || len(got) != 1 || got[0].text != "Hello" {
		t.Fatalf("messages: %v %v", got, err)
	}
}
