package agents

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

// Exercise the persisted outbox, the deferred notice queue and the check
// immediately before transport. No model or connected runner is needed.
func TestBoardDeliveryBoundary(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude", InLeadCheckout: true})
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})
	if err := f.db.Migrate(t.Context(), append(workersParts(), board.Migrations())...); err != nil {
		t.Fatal(err)
	}
	b := board.New(f.db, f.registry, nil)
	b.SetWake(f.service.WakeAgent)
	f.service.WorkerBoard = b
	post := func(author string, req *linkv1.PostRequest) string {
		t.Helper()
		var id string
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			r, err := b.Post(ctx, tx, author, req)
			if err != nil {
				t.Errorf("post %v: %v", req.Kind, err)
				return err
			}
			id = r.PostId
			return nil
		})
		return id
	}
	counts := func(steers, prompts, waiting int) {
		t.Helper()
		for _, check := range []struct {
			query string
			want  int
		}{
			{"SELECT count(*) FROM link_commands WHERE action='steer'", steers},
			{"SELECT count(*) FROM link_commands WHERE action='prompt'", prompts},
			{"SELECT count(*) FROM agent_waiting_notices", waiting},
			{"SELECT count(*) FROM thread_items WHERE post_id IS NOT NULL", steers + prompts},
		} {
			if got := storetest.Scalar[int](t, f.observer, check.query); got != check.want {
				t.Fatalf("%s got %d want %d", check.query, got, check.want)
			}
		}
	}
	for range 277 {
		post(worker.agent, &linkv1.PostRequest{ToTeam: true, Kind: linkv1.PostKind_POST_KIND_NOTE, Text: "Work is proceeding."})
	}
	counts(0, 0, 0)
	ask := &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, NeedsReply: true, Text: "Which branch?"}
	q := post(worker.agent, ask)
	counts(1, 0, 0)
	f.turnEnd(t, worker, worker.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	post(lead.agent, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_NOTE, ReplyToPostId: &q, Text: "Checking."})
	counts(1, 0, 0)
	answer := &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_ANSWER, ReplyToPostId: &q, Text: "Use dev."}
	first := post(lead.agent, answer)
	post(lead.agent, answer)
	counts(1, 1, 0)
	if !storetest.Scalar[bool](t, f.observer, "SELECT EXISTS(SELECT 1 FROM thread_items WHERE agent_id=$1 AND post_id=$2)", worker.agent, first) {
		t.Fatal("The first Answer did not reach the original author.")
	}
	for _, data := range storetest.Rows[[]byte](t, f.observer, "SELECT payload FROM link_commands WHERE action IN ('prompt','steer')") {
		c := new(linkv1.Command)
		if err := proto.Unmarshal(data, c); err != nil {
			t.Fatal(err)
		}
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			ok, err := f.service.CheckCommandModel(ctx, tx, f.connected, c)
			if ok != (c.GetPrompt() != nil) {
				t.Error("Only the Answer should still be dispatchable.")
			}
			return err
		})
	}
	f.commands.disconnect(f.connected)
	q = post(worker.agent, ask)
	counts(1, 1, 1)
	post(lead.agent, answer)
	counts(1, 1, 2)
	f.commands.connect(f.connected)
	for range 2 {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.sendWaitingNotices(ctx, tx, f.connected, "")
		})
	}
	counts(2, 1, 0)
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS(SELECT 1 FROM thread_items WHERE post_id=$1)", q) {
		t.Fatal("Reconnect delivered an already answered request.")
	}

	// Drive the same persisted transitions used by MoveSprint and the
	// failure observer. Replaying the observer cannot duplicate a command.
	storetest.Exec(t, f.observer, "UPDATE agents SET role='team_lead' WHERE id=$1", worker.agent)
	storetest.Exec(t, f.observer, `INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256)
    VALUES($1,'repo','import',$2)`, lead.project, make([]byte, 32))
	storetest.Exec(t, f.observer, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
    VALUES('slice',$1,'repo',1,'Slice','Import',1,'verify',1,1,'{}','',$2)`, lead.project, make([]byte, 32))
	event := func(key string, kind linkv1.PostKind) {
		t.Helper()
		for range 2 {
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				return b.WorkerEvent(ctx, tx, worker.agent, lead.agent, "", key, "Review the recorded evidence.", kind)
			})
		}
	}
	event("import/slice/verify/0", linkv1.PostKind_POST_KIND_HANDOFF)
	counts(3, 1, 0)
	f.commands.disconnect(f.connected)
	event("recovery/"+worker.agent+"/1", linkv1.PostKind_POST_KIND_BLOCKED)
	counts(3, 1, 1)
	f.commands.connect(f.connected)
	for range 2 {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.sendWaitingNotices(ctx, tx, f.connected, "")
		})
	}
	counts(4, 1, 0)
	if n := storetest.Scalar[int](t, f.observer, `SELECT count(*) FROM posts p JOIN thread_items i ON i.post_id=p.id
        WHERE p.event_key IS NOT NULL AND i.agent_id=$1 AND i.origin_agent_id=$2`, lead.agent, worker.agent); n != 2 {
		t.Fatalf("Got %d linked verification and recovery messages", n)
	}
}

// A receiver busy on a different machine must not deadlock the caller.
// Its own sweep delivers the committed post once after releasing the lock.
func TestConcurrentMachineBoardDelivery(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	if err := f.db.Migrate(t.Context(), append(workersParts(), board.Migrations())...); err != nil {
		t.Fatal(err)
	}
	b := board.New(f.db, f.registry, nil)
	b.SetWake(f.service.WakeAgent)
	f.service.WorkerBoard = b
	other := f.machine(t)
	worker := f.lead(t, other, "working", true)
	storetest.Exec(t, f.observer, "UPDATE agents SET project_id=$2,role='builder',task='Build',started_by_agent_id=$3 WHERE id=$1", worker.agent, lead.project, lead.agent)
	held, err := f.observer.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback(t.Context())
	if _, err := held.Exec(t.Context(), "SELECT id FROM machines WHERE id=$1 FOR NO KEY UPDATE", lead.machine); err != nil {
		t.Fatal(err)
	}
	var post string
	f.apply(t, other, func(ctx context.Context, tx *store.Tx) error {
		r, err := b.Post(ctx, tx, worker.agent, &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_BLOCKED, ActionRequired: true, Text: "Release the checkout."})
		if err != nil {
			t.Error(err)
			return err
		}
		if len(r.WokenAgentIds) != 0 {
			t.Error("Busy target was dispatched.")
		}
		post = r.PostId
		return nil
	})
	if err := held.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE machine_id=$1 AND lead_id=$2 AND post_id=$3", lead.machine, lead.agent, post); n != 1 {
		t.Fatalf("Deferred rows: %d", n)
	}
	for range 2 {
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.sendWaitingNotices(ctx, tx, lead.machine, "")
		})
	}
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM thread_items WHERE agent_id=$1 AND origin_agent_id=$2 AND post_id=$3", lead.agent, worker.agent, post); n != 1 {
		t.Fatalf("Delivered rows: %d", n)
	}
}

// Personal uses the same queue, including the nonblocking machine lock,
// thread links and the last check before transport.
func TestPersonalBoardDispatch(t *testing.T) {
	t.Parallel()
	f := newArchitectureChatFixture(t)
	if err := f.db.Migrate(t.Context(), append(workersParts(), chats.Migrations(), board.Migrations())...); err != nil {
		t.Fatal(err)
	}
	lead := f.seedCountLead(t, f.machine, "working", true)
	worker := f.seedCountLead(t, f.machine, "idle", true)
	repo, folder := recordsID(t), recordsID(t)
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ($1,'Catalog','main',false)", repo); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO repository_folders (id,repository_id,machine_id,resolved_path,held_by_agent_id) VALUES ($1,$2,$3,'/work/catalog',$4)", folder, repo, f.machine, lead); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO projects (id,repository_id,folder_id,machine_id,lead_agent_id,name,goal) SELECT project_id,$2,$3,machine_id,id,'Catalog','Update catalog' FROM agents WHERE id=$1", lead, repo, folder); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE agents SET project_id=(SELECT project_id FROM agents WHERE id=$1),name='Builder',role='builder',task='Build',started_by_agent_id=$1 WHERE id=$2", lead, worker)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	b := board.New(f.db, f.registry, nil)
	f.service.WorkerBoard = b
	b.SetWake(f.service.WakeAgent)
	post := func(actor string, req *linkv1.PostRequest) string {
		t.Helper()
		var id string
		if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			r, err := b.Post(ctx, tx, actor, req)
			if err == nil {
				id = r.PostId
			}
			return err
		}); err != nil {
			t.Fatalf("Post %v: %v", req.Kind, err)
		}
		return id
	}
	q := post(lead, &linkv1.PostRequest{ToAgentIds: []string{worker}, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "Ready?", NeedsReply: true})
	post(worker, &linkv1.PostRequest{ReplyToPostId: &q, Kind: linkv1.PostKind_POST_KIND_NOTE, Text: "Checking."})
	for range 2 {
		post(worker, &linkv1.PostRequest{ReplyToPostId: &q, Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "Ready."})
	}
	for _, kind := range []string{"prompt", "steer"} {
		if n := scalar[int](t, f, "SELECT count(*) FROM link_commands WHERE action=$1", kind); n != 1 {
			t.Fatalf("%s commands = %d", kind, n)
		}
	}
	if scalar[int](t, f, "SELECT count(*) FROM thread_items WHERE post_id IS NOT NULL") != 2 || scalar[int](t, f, "SELECT count(*) FROM agent_waiting_notices") != 0 {
		t.Fatal("Unexpected pending or duplicate wakes.")
	}
}

func TestSQLiteImportProjectActions(t *testing.T) {
	t.Parallel()
	f := newArchitectureChatFixture(t)
	if err := f.db.Migrate(t.Context(), append(workersParts(), chats.Migrations(), board.Migrations(), workflow.Migrations())...); err != nil {
		t.Fatal(err)
	}
	lead := f.seedCountLead(t, f.machine, "stopped", false)
	// Use the real outbox. The usual resume fixture marshals the start unchanged.
	hub := link.NewHub()
	outbox := link.NewState(f.db, f.registry, hub)
	if err := outbox.RegisterPart(link.PartHooks{AllowAgentStart: func(context.Context, *store.Tx, string) (bool, error) { return true, nil }}); err != nil {
		t.Fatal(err)
	}
	stream := recordsID(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	handle := hub.Track(f.machine, stream, ctx, cancel)
	defer hub.Unregister(handle)
	if err := hub.Admit(handle, func() (int64, bool, error) { return 1, false, nil }); err != nil {
		t.Fatal(err)
	}
	if err := hub.BeginWelcome(handle); err != nil {
		t.Fatal(err)
	}
	hub.FinishWelcome(handle)
	repo, folder := recordsID(t), recordsID(t)
	service := projects.NewService(f.db, nil, f.registry, nil, nil, t.Context())
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		// Deletion also removes the project's requests from the watch.
		if _, err := tx.Exec(ctx, "CREATE TABLE requests(id text, project_id text)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES($1,'Catalog','main',false)", repo); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES($1,$2,$3,'/work/catalog')", folder, repo, f.machine); err != nil {
			return err
		}
		var project string
		if err := tx.QueryRow(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,archived,import_request_id)
 SELECT project_id,$2,$3,machine_id,id,'Catalog','The guide describes the repository','import','lgtm-studio-import','main',true,$4 FROM agents WHERE id=$1 RETURNING id`, lead, repo, folder, recordsID(t)).Scan(&project); err != nil {
			return err
		}
		checkList := func(repository string, includeArchived bool, count int) {
			t.Helper()
			list, err := projects.AgentProjects(ctx, tx, repository, includeArchived)
			if err != nil || len(list) != count || count == 1 && (list[0].ID != project || list[0].Name != "Catalog" || !list[0].Archived) {
				t.Fatalf("Archived project lookup: %v %v", list, err)
			}
		}
		checkList(repo, false, 0)
		checkList(repo, true, 1)
		checkList(recordsID(t), true, 0)
		if err := service.RestoreAgentProject(ctx, tx, recordsID(t), project); err != projects.ErrAgentProjectUnknown {
			t.Fatalf("Foreign restore: %v", err)
		}
		if err := service.RestoreAgentProject(ctx, tx, repo, project); err != nil {
			return err
		}
		data, err := proto.Marshal(&linkv1.ImportSession{Remaining: &linkv1.ImportRemainder{Revision: strings.Repeat("b", 40)}})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_start_commit='selected',import_session=$2 WHERE id=$1", project, data); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET branch='lgtm-studio-import' WHERE id=$1", lead); err != nil {
			return err
		}
		start := &linkv1.StartAgent{}
		if _, err := f.service.resumeFolder(ctx, tx, lead, f.machine, start); err != nil || !start.RecoverImportBranch || start.GetWorktreeStartPoint() != "selected" || start.GetWorktreeBranch() != "lgtm-studio-import" {
			t.Fatalf("Stopped import did not recover the recorded branch: %v %v", start, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO link_connections(machine_id,stream_id,generation,connected_at,last_heard_at,agent_starts_received)
        VALUES($1,$2,1,clock_timestamp(),clock_timestamp(),true)`, f.machine, stream); err != nil {
			return err
		}
		start.AgentId, start.Harness, start.Goal = lead, "codex", "Resume the import."
		start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
		start.PermissionLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
		cmd := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
		if err := outbox.Enqueue(ctx, tx, f.machine, cmd, time.Minute); err != nil {
			t.Fatal("enqueue resume", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET state='failed',failure_reason='other',failure_before_start=true,started_at=NULL,session_id=NULL WHERE id=$1", lead); err != nil {
			return err
		}
		retry := &linkv1.StartAgent{}
		if _, err := f.service.resumeFolder(ctx, tx, lead, f.machine, retry); err != nil || !retry.RecoverImportBranch || retry.ImportRefreshCommit != strings.Repeat("b", 40) || retry.GetWorktreeStartPoint() != "selected" {
			t.Fatalf("A refused resume lost its retained branch: %v %v", retry, err)
		}
		var state string
		if err := tx.QueryRow(ctx, "SELECT state FROM repository_imports WHERE repository_id=$1 AND folder_id=$2", repo, folder).Scan(&state); err != nil || state != "importing" {
			t.Fatalf("Missing claim: %s %v", state, err)
		}
		if err := service.DeleteAgentProject(ctx, tx, repo, project); err == nil {
			t.Fatal("Deleted an active import")
		}
		if err := service.ArchiveAgentProject(ctx, tx, repo, project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM repository_folders WHERE id=$1", folder); err != nil {
			return err
		}
		checkList(repo, true, 1)
		restoreErr := service.RestoreAgentProject(ctx, tx, repo, project)
		if _, reason, ok := projects.AgentProjectRefusal(restoreErr); !ok || reason != "The unfinished import cannot be restored because its original checkout is no longer attached." {
			t.Fatalf("Missing attachment was not explained: %v", restoreErr)
		}
		checkList(repo, true, 1)
		if _, err := tx.Exec(ctx, "INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES($1,$2,$3,'/work/catalog')", folder, repo, f.machine); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO repository_imports(repository_id,folder_id,state,commit_id) VALUES($1,$2,'ready','saved')", repo, folder); err != nil {
			return err
		}
		if err := service.RestoreAgentProject(ctx, tx, repo, project); err != nil {
			return err
		}
		if err := service.ArchiveAgentProject(ctx, tx, repo, project); err != nil {
			return err
		}
		if err := service.DeleteAgentProject(ctx, tx, recordsID(t), project); err != projects.ErrAgentProjectUnknown {
			t.Fatalf("Foreign delete: %v", err)
		}
		if err := service.DeleteAgentProject(ctx, tx, repo, project); err != nil {
			return err
		}
		if err := service.RestoreAgentProject(ctx, tx, repo, project); err != projects.ErrAgentProjectUnknown {
			t.Fatalf("Deleted import restored: %v", err)
		}
		checkList(repo, true, 0)
		return tx.QueryRow(ctx, "SELECT state FROM repository_imports WHERE repository_id=$1 AND state='ready' AND commit_id='saved'", repo).Scan(&state)
	}); err != nil {
		t.Fatal(err)
	}
	starts := f.starts(t)
	if len(starts) != 1 || !starts[0].RecoverImportBranch || starts[0].ImportRefreshCommit != strings.Repeat("b", 40) || starts[0].GetWorktreeStartPoint() != "selected" || starts[0].GetWorktreeBranch() != "lgtm-studio-import" {
		t.Fatal("outbox lost import recovery", starts)
	}
}
