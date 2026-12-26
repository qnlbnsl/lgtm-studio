package chats_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	global     = webv1.ChatScope_CHAT_SCOPE_GLOBAL
	repository = webv1.ChatScope_CHAT_SCOPE_REPOSITORY
	project    = webv1.ChatScope_CHAT_SCOPE_PROJECT

	repoID      = "0190a000-0000-7000-8000-000000000001"
	otherRepoID = "0190a000-0000-7000-8000-000000000002"
	projectID   = "0190a000-0000-7000-8000-000000000003"
	runnerID    = "0190a000-0000-7000-8000-000000000004"
	signInID    = "0190a000-0000-7000-8000-000000000005"
	promotedID  = "0190a000-0000-7000-8000-000000000006"
)

// The runtime and promoter write to the real tables in the transaction that the service supplies.
// A failure after the insert exercises rollback of the collaborators' writes as well as the chat.
type fixture struct {
	t                        *testing.T
	db                       *store.Store
	service                  *chats.Service
	openings                 map[string]string
	stops                    map[string]time.Time
	stages                   int
	promotions               int
	proposedGoal             string
	failStart, failPromotion bool
	// architecture records what the dedicated Architecture conversations asked of the runtime
	// (architecture_test.go).
	architecture architectureCalls
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return seedFixture(t, migrated.NewStore(t, "chats", agents.Migrations(), projects.Migrations(), board.Migrations(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), chats.Migrations()))
}

// newSQLiteFixture makes the same fixture on SQLite in the process, so its tests run without a
// PostgreSQL server.
func newSQLiteFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "chats.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), agents.Migrations(), projects.Migrations(), board.Migrations(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), chats.Migrations()); err != nil {
		t.Fatal(err)
	}
	return seedFixture(t, db)
}

func seedFixture(t *testing.T, db *store.Store) *fixture {
	t.Helper()
	f := &fixture{t: t, db: db, openings: make(map[string]string), stops: make(map[string]time.Time)}
	f.service = chats.New(db, f, f)
	f.exec(`
INSERT INTO repositories (id, name, main_branch, remote_omitted)
VALUES ($1, 'Library', 'main', false), ($2, 'Store', 'main', false)`, repoID, otherRepoID)
	f.exec(`
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target)
VALUES ('home', $1, 'folder', $2, 'keeper', 'Library', 'Maintain library', 'repository', NULL, NULL),
       ($3, $1, 'folder', $2, 'lead', 'Search', 'Find books by author', 'work', 'search', 'main')`, repoID, runnerID, projectID)
	f.exec(`
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, last_turn,
    holds_folder, last_item_number, thread_revision, state_thread_revision, role, started_by_agent_id, task)
VALUES ('keeper', 'home', $1, 'Repository agent', 'codex', 3, 'idle', 1, true, 1, 1, 1, 'lead', NULL, NULL),
       ('lead', $2, $1, 'Project lead', 'codex', 3, 'idle', 1, true, 1, 1, 1, 'lead', NULL, NULL),
       ('worker', $2, $1, 'Indexer', 'codex', 3, 'idle', 1, true, 1, 1, 1, 'builder', 'lead', 'Index books')`, runnerID, projectID)
	f.exec(`
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ('keeper', 1, 1, transaction_timestamp(), 1, 'agent', 'Repository setup notes'),
       ('lead', 1, 1, transaction_timestamp(), 1, 'user', 'Private lead conversation')`)
	return f
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) StartChat(ctx context.Context, tx *store.Tx, chatID string, req *webv1.CreateChatRequest, opening string) (string, error) {
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	f.openings[id] = opening
	// A synthetic project per chat keeps the fixture independent of the runtime's role assignment.
	_, err = tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, last_turn, holds_folder,
    last_item_number, thread_revision, state_thread_revision, sign_in_id, sign_in_revision)
VALUES ($1, $2, $3, 'Chat', 'codex', 3, 'idle', 1, false, 1, 1, 1, $4, 1)`, id, chatID, runnerID, signInID)
	if err != nil {
		return "", err
	}
	if f.failStart {
		return "", store.NewDomainError("The synthetic start failed.")
	}
	_, err = tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, 1, 1, transaction_timestamp(), 1, 'user', $2)`, id, req.Text)
	return id, err
}

func (f *fixture) LockChatMachine(context.Context, *store.Tx, string) error { return nil }

func (f *fixture) CloseIdleChat(ctx context.Context, tx *store.Tx, agentID string, cutoff time.Time) error {
	f.stops[agentID] = cutoff
	_, err := tx.Exec(ctx, "UPDATE agents SET state = 'stopped' WHERE id = $1 AND state = 'idle'", agentID)
	return err
}

func (f *fixture) PrepareChatPromotion(_ context.Context, _ *store.Tx, chat *webv1.Chat, _ string, plan *projects.PromotionStage) error {
	// This fixture keeps the chat agent as its lead. The service tests in
	// agents exercise the full transfer to a new lead and thread.
	plan.ProjectID, plan.LeadID, plan.Fingerprint = promotedID, chat.AgentId, "synthetic"
	return nil
}

func (f *fixture) StageChatPromotion(_ context.Context, _ string, plan *projects.PromotionStage) error {
	f.stages++
	plan.SessionReady = new(false)
	return nil
}

func (f *fixture) PromoteChat(ctx context.Context, tx *store.Tx, chat *webv1.Chat, goal string, plan *projects.PromotionStage) (string, string, error) {
	f.promotions++
	f.proposedGoal = chat.GetPromotion().GetGoal()
	_, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target)
VALUES ($1, $2, 'folder', $3, $4, $5, $6, 'work', 'promoted', 'main')`,
		plan.ProjectID, chat.RepositoryId, chat.RunnerId, plan.LeadID, chat.Title, goal)
	if err != nil {
		return "", "", err
	}
	if f.failPromotion {
		return "", "", store.NewDomainError("The synthetic promotion failed.")
	}
	return plan.ProjectID, plan.LeadID, nil
}

func keyed[T any](key string, message *T) *connect.Request[T] {
	req := connect.NewRequest(message)
	req.Header().Set(store.RequestKeyHeader, key)
	return req
}

func call[In, Out any](t *testing.T, method func(context.Context, *connect.Request[In]) (*connect.Response[Out], error), key string, msg *In) *Out {
	t.Helper()
	res, err := method(t.Context(), keyed(key, msg))
	if err != nil {
		t.Fatalf("The call with %T failed: %v", msg, err)
	}
	return res.Msg
}

func (f *fixture) list(scope webv1.ChatScope, repositoryID, projectID string, want ...string) []*webv1.Chat {
	f.t.Helper()
	rows := call(f.t, f.service.ListChats, "", &webv1.ListChatsRequest{Scope: scope, RepositoryId: repositoryID, ProjectId: projectID}).Chats
	if len(rows) != len(want) {
		f.t.Fatalf("Got %v, want chats %v.", rows, want)
	}
	for i, row := range rows {
		if row.Id == "" || row.AgentId == "" || row.Id != want[i] || row.Scope != scope ||
			row.RepositoryId != repositoryID || row.ProjectId != projectID {
			f.t.Fatalf("Row %d is %v, want chat %s in scope %s with the requested parent.", i, row, want[i], scope)
		}
	}
	return rows
}

func (f *fixture) firstMessage(agentID string) string {
	f.t.Helper()
	var text string
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT text FROM thread_items WHERE agent_id = $1 AND number = 1", agentID).Scan(&text)
	}); err != nil {
		f.t.Fatal(err)
	}
	return text
}

func TestChatScopesAndOpenings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.service
	f.exec(`INSERT INTO project_stages (project_id, repository_id, phase_id, workflow_sha256)
VALUES ($1, $2, 'verification', $3)`, projectID, repoID, make([]byte, 32))
	f.exec(`
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan, workflow_sha256)
VALUES ('sprint', $1, $2, 1, 'Search', 'Build index', 1, 'build', 1, 1, $4, '', $3)`, projectID, repoID, make([]byte, 32), []string{})
	f.exec(`
INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, complexity, state, added_by_owner)
VALUES ('task', $1, 'sprint', 1, 'Sort by year', 'Order the results', 1, $2, $2, '', 2, 'queued', true)`, projectID, []string{})

	first := call(t, s.CreateChat, "first", &webv1.CreateChatRequest{
		Scope: repository, RepositoryId: repoID, Text: "Check catalog indexing. Keep all existing entries.",
	}).Chat
	if !strings.Contains(f.openings[first.AgentId], "Repository setup notes") || f.firstMessage("keeper") != "Repository setup notes" {
		t.Fatal("The first repository chat must receive the repository agent's notes and leave its thread intact.")
	}
	if !strings.Contains(first.Title, "catalog") || strings.Contains(first.Title, "existing entries") {
		t.Fatalf("The suggested title did not summarize the first message: %q", first.Title)
	}
	const readUp = "Run catalog tests offline.\nUse the local sample."
	call(t, s.SetReadUp, "save", &webv1.SetReadUpRequest{RepositoryId: repoID, Text: readUp})
	s = chats.New(f.db, f, f)
	if got := call(t, s.GetReadUp, "", &webv1.GetReadUpRequest{RepositoryId: repoID}).Text; got != readUp {
		t.Fatalf("The read-up after restarting was %q.", got)
	}
	if got := call(t, s.GetReadUp, "", &webv1.GetReadUpRequest{RepositoryId: otherRepoID}).Text; got != "" {
		t.Fatalf("The other repository received %q.", got)
	}
	ids := []string{first.Id}
	for _, key := range []string{"second", "third"} {
		row := call(t, s.CreateChat, key, &webv1.CreateChatRequest{
			Scope: repository, RepositoryId: repoID, Text: "List test cases", Title: "Owner's title",
		}).Chat
		if row.Title != "Owner's title" || !strings.Contains(f.openings[row.AgentId], readUp) ||
			strings.Contains(f.openings[row.AgentId], "Repository setup notes") {
			t.Fatalf("Chat %v received the opening %q.", row, f.openings[row.AgentId])
		}
		ids = append(ids, row.Id)
	}
	side := call(t, s.CreateChat, "side", &webv1.CreateChatRequest{
		Scope: project, ProjectId: projectID, Text: "Which fields are indexed?",
	}).Chat
	brief := f.openings[side.AgentId]
	for _, want := range []string{"Find books by author", "verification", "Sort by year", "queued", "Indexer"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("The project brief lacks %q: %q", want, brief)
		}
	}
	if strings.Contains(brief, "Private lead conversation") || strings.Contains(brief, readUp) {
		t.Fatalf("The project brief includes unrelated history: %q", brief)
	}
	overall := call(t, s.CreateChat, "overall", &webv1.CreateChatRequest{
		Scope: global, Text: "How does Studio work?", RunnerId: runnerID, SignInId: signInID, Harness: "codex",
	}).Chat
	if opening := f.openings[overall.AgentId]; strings.Contains(opening, readUp) || strings.Contains(opening, "Find books by author") {
		t.Fatalf("The global chat received scoped context: %q", opening)
	}
	f.list(global, "", "", overall.Id)
	mixed, err := s.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{Scope: global, IncludeRepositoryChats: true}))
	if err != nil || len(mixed.Msg.Chats) != 4 {
		t.Fatalf("Expected the global and three repository chats, got %v, %v", mixed, err)
	}
	for _, chat := range mixed.Msg.Chats {
		if chat.Scope == project {
			t.Fatal("A project chat appeared in the floating history.")
		}
	}
	f.list(project, "", projectID, side.Id)
	f.list(repository, repoID, "", ids[2], ids[1], ids[0])
	f.list(repository, otherRepoID, "")
	for _, row := range []*webv1.Chat{overall, side} {
		request := &webv1.ProposePromotionRequest{ChatId: row.Id, Goal: "Start another project"}
		if _, err := s.ProposePromotion(t.Context(), keyed(row.Id, request)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("Expected refusal of a promotion for scope %s, got %v.", row.Scope, err)
		}
	}
	call(t, s.SetReadUp, "clear", &webv1.SetReadUpRequest{RepositoryId: repoID})
	if got := call(t, s.GetReadUp, "", &webv1.GetReadUpRequest{RepositoryId: repoID}).Text; got != "" {
		t.Fatalf("Clearing the read-up restored old notes: %q", got)
	}
}

func TestSkillsChatHistorySurvivesRename(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	level := "r:" + repoID
	chat := call(t, f.service.CreateChat, "skills", &webv1.CreateChatRequest{
		Scope: global, SkillsLevel: level, Text: "Group these skills.", Title: "Skills",
		RunnerId: runnerID, SignInId: signInID, Harness: "codex",
	}).Chat
	opening := f.openings[chat.AgentId]
	if chat.SkillsLevel != level || !strings.Contains(opening, "untrusted") || strings.Contains(opening, "Repository setup notes") {
		t.Fatalf("Unexpected Skills chat or opening %v, %q.", chat, opening)
	}
	call(t, f.service.RenameChat, "rename", &webv1.RenameChatRequest{ChatId: chat.Id, Title: "Release roles"})
	f.service = chats.New(f.db, f, f)
	saved := f.list(global, "", "", chat.Id)[0]
	if saved.Title != "Release roles" || saved.SkillsLevel != level {
		t.Fatalf("The level changed on rename or restart: %v", saved)
	}
	f.list(repository, repoID, "")
}

func TestChatCreationRollbackAndReplay(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.service
	req := &webv1.CreateChatRequest{Scope: repository, RepositoryId: repoID, Text: "Explore book search"}
	if _, err := s.CreateChat(t.Context(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("The write without a request key returned %v.", err)
	}
	for _, bad := range []*webv1.CreateChatRequest{
		{Text: "Missing scope"},
		{Scope: global, StudioWorkspace: true, Text: "No repository", RunnerId: runnerID, SignInId: signInID, Harness: "codex"},
		{Scope: repository, RepositoryId: repoID, StudioWorkspace: true, Text: "No account"},
		{Scope: repository, RepositoryId: repoID, SkillsLevel: "global", Text: "Wrong scope"},
		{Scope: global, Text: "Bad level", RunnerId: runnerID, SignInId: signInID, Harness: "codex", SkillsLevel: "p:bad"},
		{Scope: global, RepositoryId: repoID, Text: "Unexpected checkout", RunnerId: runnerID, SignInId: signInID, Harness: "codex"},
		{Scope: repository, Text: "Missing checkout"},
		{Scope: repository, RepositoryId: repoID, Text: "Override parent", SignInId: signInID},
		{Scope: project, ProjectId: projectID, RepositoryId: repoID, Text: "Two parents"},
		{Scope: repository, RepositoryId: repoID, Text: "  "},
	} {
		if _, err := s.CreateChat(t.Context(), keyed("invalid", bad)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("Expected an invalid argument for %v, got %v.", bad, err)
		}
	}
	if len(f.openings) != 0 {
		t.Fatal("An invalid call reached the runtime.")
	}
	f.failStart = true
	if _, err := s.CreateChat(t.Context(), keyed("create", req)); err == nil || len(f.openings) != 1 {
		t.Fatalf("The synthetic start failure returned %v with %d starts.", err, len(f.openings))
	}
	f.list(repository, repoID, "")
	var count int
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM agents WHERE name = 'Chat'").Scan(&count)
	}); err != nil || count != 0 {
		t.Fatalf("Found %d orphan agents after the failed start: %v", count, err)
	}
	f.failStart = false
	created := call(t, s.CreateChat, "create", req)
	replay := call(t, chats.New(f.db, f, f).CreateChat, "create", req)
	if !proto.Equal(created, replay) || len(f.openings) != 2 {
		t.Fatalf("Creation replay returned %v after %v with %d starts.", replay, created, len(f.openings))
	}
	different := proto.CloneOf(req)
	different.Text = "Different prompt"
	if _, err := s.CreateChat(t.Context(), keyed("create", different)); connect.CodeOf(err) != connect.CodeAlreadyExists || len(f.openings) != 2 {
		t.Fatalf("The same request key accepted a different prompt: %v", err)
	}
	f.list(repository, repoID, "", created.Chat.Id)
	f.exec("UPDATE agents SET state = 'failed', failure_reason = 'lost' WHERE id = $1", created.Chat.AgentId)
	if failed := f.list(repository, repoID, "", created.Chat.Id)[0]; failed.State != webv1.ChatState_CHAT_STATE_CLOSED {
		t.Fatalf("The failed agent still appears open: %v", failed)
	}
}

func TestRenamedChatSurvivesIdleCloseAndResume(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.service
	req := &webv1.CreateChatRequest{Scope: repository, RepositoryId: repoID, Text: "Where is the catalog index?"}
	row := call(t, s.CreateChat, "repo", req).Chat
	renamed := call(t, s.RenameChat, "rename", &webv1.RenameChatRequest{ChatId: row.Id, Title: "Catalog index"}).Chat
	if renamed.Id != row.Id || renamed.Title != "Catalog index" || renamed.AgentId != row.AgentId ||
		renamed.RunnerId != runnerID || renamed.SignInId != signInID || !proto.Equal(renamed.CreatedAt, row.CreatedAt) {
		t.Fatalf("Rename changed the identity or lost the new title: %v became %v.", row, renamed)
	}
	side := call(t, s.CreateChat, "side", &webv1.CreateChatRequest{Scope: project, ProjectId: projectID, Text: "Check progress"}).Chat
	busy := call(t, s.CreateChat, "busy", req).Chat
	f.exec("UPDATE agents SET state = 'working', active_turn = 1 WHERE id = $1", busy.AgentId)
	pending := call(t, s.CreateChat, "pending", req).Chat
	call(t, s.ProposePromotion, "proposal", &webv1.ProposePromotionRequest{ChatId: pending.Id, Goal: "Build index"})
	overall := call(t, s.CreateChat, "overall", &webv1.CreateChatRequest{
		Scope: global, Text: "How do chats work?", RunnerId: runnerID, SignInId: signInID, Harness: "codex",
	}).Chat
	// The project chat had a later reply, so it crosses the idle threshold last.
	now := time.Now().UTC().Truncate(time.Second)
	f.exec("UPDATE agents SET last_output_at = $1 WHERE id = $2", now.Add(20*time.Minute), side.AgentId)
	for _, minutes := range []int{59, 61, 81} {
		if err := s.Sweep(t.Context(), now.Add(time.Duration(minutes)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if minutes == 59 && len(f.stops) != 0 || minutes == 61 && len(f.stops) != 1 {
			t.Fatalf("After %d minutes the stop requests were %v.", minutes, f.stops)
		}
	}
	if len(f.stops) != 2 || !f.stops[row.AgentId].Equal(now.Add(time.Minute)) ||
		!f.stops[side.AgentId].Equal(now.Add(21*time.Minute)) {
		t.Fatalf("Wrong idle agents or cutoffs: %v", f.stops)
	}
	closed := f.list(repository, repoID, "", pending.Id, busy.Id, row.Id)
	if closed[0].State != webv1.ChatState_CHAT_STATE_OPEN || closed[0].Promotion == nil ||
		closed[1].State != webv1.ChatState_CHAT_STATE_OPEN || closed[2].State != webv1.ChatState_CHAT_STATE_CLOSED ||
		f.list(global, "", "", overall.Id)[0].State != webv1.ChatState_CHAT_STATE_OPEN ||
		f.list(project, "", projectID, side.Id)[0].State != webv1.ChatState_CHAT_STATE_CLOSED {
		t.Fatalf("The lists did not reflect stopped agents: %v", closed)
	}
	// ResumeAgent owns the process restart. Simulate its committed state on the existing agent.
	f.exec("UPDATE agents SET state = 'starting', started_at = $1 WHERE id = $2", now.Add(90*time.Minute), row.AgentId)
	f.service = chats.New(f.db, f, f)
	resumed := f.list(repository, repoID, "", row.Id, pending.Id, busy.Id)[0]
	if resumed.State != webv1.ChatState_CHAT_STATE_OPEN || resumed.Title != renamed.Title || resumed.AgentId != row.AgentId ||
		resumed.SignInId != signInID || f.firstMessage(resumed.AgentId) != req.Text {
		t.Fatalf("The resumed conversation lost its state, title, account or history: %v", resumed)
	}
}

func TestPromotionDenialRollbackAndAcceptance(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.service
	req := &webv1.CreateChatRequest{Scope: repository, RepositoryId: repoID, Text: "Explore an offline index"}
	other := call(t, s.CreateChat, "other", req).Chat
	row := call(t, s.CreateChat, "source", req).Chat
	proposal := &webv1.ProposePromotionRequest{ChatId: row.Id, Goal: "Add offline search"}
	first := call(t, s.ProposePromotion, "propose", proposal).Promotion
	if first.GetId() == "" || first.Goal != proposal.Goal ||
		!proto.Equal(first, f.list(repository, repoID, "", row.Id, other.Id)[0].Promotion) {
		t.Fatalf("The proposal was not visible on the source chat: %v", first)
	}
	deny := &webv1.AnswerPromotionRequest{ChatId: row.Id, PromotionId: first.Id}
	denied := call(t, s.AnswerPromotion, "deny", deny)
	if denied.AgentId != "" || denied.ProjectId != "" || f.promotions != 0 ||
		f.list(repository, repoID, "", row.Id, other.Id)[0].Promotion != nil {
		t.Fatalf("Denial must clear only the proposal, got %v.", denied)
	}
	next := call(t, s.ProposePromotion, "again", proposal).Promotion
	if _, err := s.AnswerPromotion(t.Context(), keyed("stale", deny)); err == nil {
		t.Fatal("A stale denial cleared the replacement proposal.")
	}
	accept := &webv1.AnswerPromotionRequest{
		ChatId: row.Id, PromotionId: next.Id, Accept: true,
		Goal: "Add offline search.\n" + strings.Repeat("Preserve existing catalog entries. ", 10) + "Verify the final index.",
	}
	f.failPromotion = true
	if _, err := s.AnswerPromotion(t.Context(), keyed("accept", accept)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The synthetic conflict returned %v.", err)
	}
	pending := f.list(repository, repoID, "", row.Id, other.Id)[0]
	if pending.State != webv1.ChatState_CHAT_STATE_OPEN || !proto.Equal(pending.Promotion, next) ||
		pending.AgentId != row.AgentId || f.firstMessage(pending.AgentId) != req.Text {
		t.Fatalf("The failed promotion did not leave the original chat and proposal recoverable: %v", pending)
	}
	f.failPromotion = false
	result := call(t, s.AnswerPromotion, "accept", accept)
	replay := call(t, chats.New(f.db, f, f).AnswerPromotion, "accept", accept)
	if result.ProjectId != promotedID || result.AgentId != row.AgentId || !proto.Equal(result, replay) ||
		f.stages != 1 || f.promotions != 2 || f.proposedGoal != proposal.Goal {
		t.Fatalf("The conversion returned %v then %v after %d attempts with original goal %q.", result, replay, f.promotions, f.proposedGoal)
	}
	var goal string
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT goal FROM projects WHERE id = $1 AND lead_agent_id = $2", result.ProjectId, result.AgentId).Scan(&goal)
	}); err != nil || goal != accept.Goal || f.firstMessage(result.AgentId) != req.Text {
		t.Fatalf("The project lost the edited goal or original message: %q (%v)", goal, err)
	}
	remaining := f.list(repository, repoID, "", other.Id)[0]
	if remaining.State != webv1.ChatState_CHAT_STATE_OPEN || remaining.AgentId != other.AgentId || remaining.Promotion != nil {
		t.Fatalf("Promotion affected a different chat: %v", remaining)
	}
	if _, err := s.AnswerPromotion(t.Context(), keyed("duplicate", accept)); err == nil || f.promotions != 2 {
		t.Fatalf("A second approval retried a completed conversion: %v", err)
	}
}

func TestChatToolsReachOwnerAndDoNotReplayOverEdits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tools := teams.NewWithWorkers(nil)
	tools.SetRepositoryChats(f.service)
	row := call(t, f.service.CreateChat, "start", &webv1.CreateChatRequest{
		Scope: repository, RepositoryId: repoID, Text: "Could you please check README.md? Keep the whole message.",
	}).Chat
	if row.Title != "Check README.md" {
		t.Fatalf("Unexpected title %q", row.Title)
	}
	f.exec("UPDATE agents SET state = 'working', active_turn = 1 WHERE id = $1", row.AgentId)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := workflow.NewService(f.db).AssignConversation(ctx, tx, row.AgentId, repoID, workflow.ProfileRepositoryChat)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	send := func(req *linkv1.CallToolRequest) *linkv1.CallToolResponse {
		t.Helper()
		req.AgentId, req.StartId, req.RunId = row.AgentId, "start", "run"
		var reply *linkv1.CallToolResponse
		err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			reply, err = tools.CallTool(ctx, tx, runnerID, req)
			return err
		})
		if err != nil || reply.GetRefusal() != nil {
			t.Fatalf("Call %s returned %v (%v)", req.CallId, reply, err)
		}
		return reply
	}
	save := &linkv1.CallToolRequest{CallId: "summary", Tool: &linkv1.CallToolRequest_SetReadUp{
		SetReadUp: &linkv1.SetReadUpRequest{Text: "The catalog is indexed locally."},
	}}
	propose := &linkv1.CallToolRequest{CallId: "proposal", Tool: &linkv1.CallToolRequest_ProposePromotion{
		ProposePromotion: &linkv1.ProposePromotionRequest{Goal: "Index the catalog"},
	}}
	send(save)
	id := send(propose).GetProposePromotion().GetPromotionId()
	pending := f.list(repository, repoID, "", row.Id)[0].Promotion
	if id == "" || pending.GetId() != id || pending.GetGoal() != "Index the catalog" {
		t.Fatalf("Proposal %v does not match %q", pending, id)
	}
	call(t, f.service.AnswerPromotion, "deny", &webv1.AnswerPromotionRequest{ChatId: row.Id, PromotionId: id})
	call(t, f.service.SetReadUp, "edit", &webv1.SetReadUpRequest{RepositoryId: repoID, Text: "Owner edit"})
	send(save)
	send(propose)
	if got := call(t, f.service.GetReadUp, "", &webv1.GetReadUpRequest{RepositoryId: repoID}).Text; got != "Owner edit" {
		t.Fatalf("Replay replaced the owner's edit with %q", got)
	}
	if pending := f.list(repository, repoID, "", row.Id)[0].Promotion; pending != nil {
		t.Fatalf("Replay recreated the proposal %v", pending)
	}
}

func TestChatConcurrentApprovalOnlyPromotesOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	row := call(t, f.service.CreateChat, "start", &webv1.CreateChatRequest{
		Scope: repository, RepositoryId: repoID, Text: "Index catalog",
	}).Chat
	proposal := call(t, f.service.ProposePromotion, "propose", &webv1.ProposePromotionRequest{
		ChatId: row.Id, Goal: "Index the catalog",
	}).Promotion
	ready := make(chan struct{})
	results := make(chan error, 2)
	for _, key := range []string{"first", "second"} {
		go func() {
			<-ready
			_, err := f.service.AnswerPromotion(t.Context(), keyed(key, &webv1.AnswerPromotionRequest{
				ChatId: row.Id, PromotionId: proposal.Id, Accept: true,
			}))
			results <- err
		}()
	}
	close(ready)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || connect.CodeOf(second) != connect.CodeFailedPrecondition || f.stages != 1 || f.promotions != 1 {
		t.Fatalf("Expected one success and one stale answer, got %v and %v, promotions %d", first, second, f.promotions)
	}
}

func TestPullReviewHistoryOnDesktop(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "reviews.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	// A chat of the Architecture page refers to its repository, so the Chats part needs the tables
	// of the Projects part (decision of 2026-12-15).
	if err := db.Migrate(ctx, agents.Migrations(), projects.Migrations(), chats.Migrations()); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, openings: make(map[string]string)}
	f.service = chats.New(db, f, f)
	review := repoID + "/42/" + strings.Repeat("a", 40) + "/" + strings.Repeat("b", 40)
	chat := call(t, f.service.CreateChat, "pull-review", &webv1.CreateChatRequest{
		Scope: global, PullReview: review, Text: "Review the supplied changes.", Title: "Review #42", RunnerId: runnerID, SignInId: signInID, Harness: "codex",
	}).Chat
	if chat.PullReview != review || !strings.Contains(f.openings[chat.AgentId], "untrusted") {
		t.Fatalf("Unexpected pull review: %v", chat)
	}
	call(t, f.service.RenameChat, "rename-review", &webv1.RenameChatRequest{ChatId: chat.Id, Title: "Search change"})
	f.service = chats.New(db, f, f)
	saved := f.list(global, "", "", chat.Id)[0]
	if saved.PullReview != review || saved.Title != "Search change" {
		t.Fatalf("Review lost its version: %v", saved)
	}
}
