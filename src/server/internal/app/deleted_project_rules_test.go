package app

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestDeletedProjectRemovesItsRulesFromWatches(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	machine := f.join(t)
	repository, folder, project := projectTestID(t), projectTestID(t), projectTestID(t)
	rule, withdrawn := projectTestID(t), projectTestID(t)
	storetest.Exec(t, f.obs, `INSERT INTO repositories (id, name, main_branch, remote_omitted)
VALUES ($1, 'Sample repository', 'main', false)`, repository)
	storetest.Exec(t, f.obs, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
VALUES ($1, $2, $3, '/work/sample')`, folder, repository, machine.ID)
	storetest.Exec(t, f.obs, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, merge_target, branch)
VALUES ($1, $2, $3, $4, $5, 'Sample project', 'Check the project.', 'work', 'main', 'sample')`,
		project, repository, folder, machine.ID, projectTestID(t))
	storetest.Exec(t, f.obs, `
INSERT INTO permission_rules (id, project_id, allow, action, match_kind, match_text, created_at, from_request_id, removed_at)
VALUES ($1, $3, true, 3, 'command', 'go test ./example', now(), $4, NULL),
       ($2, $3, true, 3, 'command', 'go test ./example', now(), $4, now())`,
		rule, withdrawn, project, projectTestID(t))
	if _, err := f.web.ArchiveProject(t.Context(), projectRequest(&webv1.ArchiveProjectRequest{ProjectId: project}, "archive-rules-project")); err != nil {
		t.Fatal(err)
	}

	client := lgtmv1connect.NewRequestServiceClient(f.http, f.cfg.PublicURL)
	watch := func() *connect.ServerStreamForClient[webv1.WatchRulesResponse] {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		t.Cleanup(cancel)
		stream, err := client.WatchRules(ctx, connect.NewRequest(&webv1.WatchRulesRequest{ProjectId: project}))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stream.Close() })
		return stream
	}
	live := watch()
	if !live.Receive() {
		t.Fatalf("The archived project's rules watch sent no snapshot: %v.", live.Err())
	}
	if rules := live.Msg().GetAll().GetRules(); len(rules) != 1 || rules[0].GetId() != rule {
		t.Fatalf("The archived project's snapshot has %v, want the active rule %q.", rules, rule)
	}

	if _, err := f.web.DeleteProject(t.Context(), projectRequest(&webv1.DeleteProjectRequest{ProjectId: project}, "delete-rules-project")); err != nil {
		t.Fatal(err)
	}
	fresh := watch()
	if !fresh.Receive() {
		t.Fatalf("The deleted project's rules watch sent no snapshot: %v.", fresh.Err())
	}
	if all := fresh.Msg().GetAll(); all == nil || len(all.GetRules()) != 0 {
		t.Errorf("The deleted project's new snapshot has %v, want an empty list.", all)
	}
	if !live.Receive() {
		t.Errorf("The deleted project's open watch sent no rule removal: %v.", live.Err())
	} else if got := live.Msg().GetRemovedId(); got != rule {
		t.Errorf("The open watch removed %q, want %q.", got, rule)
	}
	if _, err := client.RemoveRule(t.Context(), projectRequest(&webv1.RemoveRuleRequest{ProjectId: project, RuleId: rule}, "remove-deleted-project-rule")); err != nil {
		t.Fatal(err)
	}
	if !storetest.Scalar[bool](t, f.obs, `SELECT removed_at IS NULL FROM permission_rules WHERE id = $1`, rule) {
		t.Error("Removing a rule from a deleted project changed its stored history.")
	}
	if count := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM feed WHERE topic = 'permission_rules' AND scope = $1 AND change = 'removed'`, project); count != 1 {
		t.Errorf("The project's rules watch has %d removals, want one for the active rule.", count)
	}
}
