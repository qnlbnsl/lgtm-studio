package chats_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// architectureCalls records what the conversations asked of the runtime.
type architectureCalls struct {
	started   []*webv1.CreateChatRequest
	sent      map[string][]string
	stopped   []string
	failStart bool
}

// The fixture plays the Agents part for the dedicated conversations. It writes the agent to the
// real table in the caller's transaction, so a rollback takes the agent with the chat.
func (f *fixture) StartArchitectureChat(ctx context.Context, tx *store.Tx, chatID, _ string, req *webv1.CreateChatRequest) (string, error) {
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	f.architecture.started = append(f.architecture.started, req)
	if _, err = tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, active_turn, last_turn, holds_folder,
    last_item_number, thread_revision, state_thread_revision, sign_in_id, sign_in_revision, role, chat_id, architecture_chat)
VALUES ($1, '', $2, 'Architecture ' || $1, $3, 1, 'working', 1, 1, false, 1, 1, 1, $4, 1, 'global_chat', $5, true)`,
		id, req.RunnerId, req.Harness, req.SignInId, chatID); err != nil {
		return "", err
	}
	if f.architecture.failStart {
		return "", store.NewDomainError("The synthetic start failed.")
	}
	_, err = tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, 1, 1, transaction_timestamp(), 1, 'user', $2)`, id, req.Text)
	return id, err
}

func (f *fixture) SendArchitectureMessage(ctx context.Context, tx *store.Tx, agentID, text string) (bool, error) {
	var state string
	if err := tx.QueryRow(ctx, "SELECT state FROM agents WHERE id = $1 AND architecture_chat", agentID).Scan(&state); err != nil {
		return false, err
	}
	if state == "stopped" || state == "failed" {
		return false, nil
	}
	if f.architecture.sent == nil {
		f.architecture.sent = make(map[string][]string)
	}
	f.architecture.sent[agentID] = append(f.architecture.sent[agentID], text)
	return true, nil
}

func (f *fixture) StopArchitectureChat(ctx context.Context, tx *store.Tx, agentID string) error {
	f.architecture.stopped = append(f.architecture.stopped, agentID)
	_, err := tx.Exec(ctx, "UPDATE agents SET state = 'stopped', active_turn = NULL WHERE id = $1 AND architecture_chat", agentID)
	return err
}

// onBothStores runs a test on SQLite in the process, and on PostgreSQL when the test database is
// configured. The PostgreSQL run is skipped without it.
func onBothStores(t *testing.T, test func(*testing.T, *fixture)) {
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, newSQLiteFixture(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, newFixture(t))
	})
}

func architectureChoice() architecture.AgentChoice {
	return architecture.AgentChoice{RunnerID: runnerID, Harness: "claude", SignInID: signInID, ModelID: "model-a", EffortID: "high"}
}

// startArchitecture starts a conversation in a write that carries no web session, as a job does.
func (f *fixture) startArchitecture(c *chats.ArchitectureConversations, repositoryID, title, opening string) (architecture.Conversation, error) {
	f.t.Helper()
	var started architecture.Conversation
	// The error of the conversations is kept, because the store replaces an error that is not its own.
	var inner error
	err := f.db.Write(context.Background(), func(ctx context.Context, tx *store.Tx) error {
		started, inner = c.Start(ctx, tx, repositoryID, architectureChoice(), title, opening)
		return inner
	})
	if inner != nil {
		return started, inner
	}
	return started, err
}

func (f *fixture) sendArchitecture(c *chats.ArchitectureConversations, chatID, text string) error {
	f.t.Helper()
	var inner error
	err := f.db.Write(context.Background(), func(ctx context.Context, tx *store.Tx) error {
		inner = c.Send(ctx, tx, chatID, text)
		return inner
	})
	if inner != nil {
		return inner
	}
	return err
}

func (f *fixture) listArchitecture(repositoryID string) []*webv1.Chat {
	f.t.Helper()
	return call(f.t, f.service.ListChats, "", &webv1.ListChatsRequest{Scope: global, ArchitectureRepositoryId: repositoryID}).Chats
}

// ended asks whether the agent of an Architecture conversation failed or stopped.
func (f *fixture) ended(c *chats.ArchitectureConversations, chatID string) bool {
	f.t.Helper()
	var ended bool
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		ended, _, err = c.Ended(ctx, tx, chatID)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return ended
}

func (f *fixture) agentState(agentID string) string {
	f.t.Helper()
	var state string
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT state FROM agents WHERE id = $1", agentID).Scan(&state)
	}); err != nil {
		f.t.Fatal(err)
	}
	return state
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(&n)
	}); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// TestArchitectureConversationStartAndLists checks the dedicated conversation of a repository: it
// starts without a web session, it is a global chat that names its repository, and it is listed
// only for the Architecture page of that repository.
func TestArchitectureConversationStartAndLists(t *testing.T) {
	t.Parallel()
	onBothStores(t, testArchitectureConversationStartAndLists)
}

func testArchitectureConversationStartAndLists(t *testing.T, f *fixture) {
	c := chats.NewArchitectureConversations(f)
	started, err := f.startArchitecture(c, repoID, "  Library architecture  ", "Read the scan and choose the boundaries.")
	if err != nil {
		t.Fatalf("The conversation did not start without a web session: %#v", err)
	}
	if started.ChatID == "" || started.AgentID == "" || len(f.architecture.started) != 1 {
		t.Fatalf("Start returned %+v after %d starts.", started, len(f.architecture.started))
	}
	request := f.architecture.started[0]
	if request.Scope != global || request.RepositoryId != "" || request.ProjectId != "" || request.RunnerId != runnerID ||
		request.Harness != "claude" || request.SignInId != signInID || request.ModelId != "model-a" || request.EffortId != "high" ||
		request.Text != "Read the scan and choose the boundaries." || request.SkillsLevel != "" || request.PullReview != "" {
		t.Fatalf("The agent was started with %v.", request)
	}
	if f.firstMessage(started.AgentID) != "Read the scan and choose the boundaries." {
		t.Fatal("The opening message is not the first message of the conversation.")
	}

	ordinary := call(t, f.service.CreateChat, "ordinary", &webv1.CreateChatRequest{
		Scope: global, Text: "How does Studio work?", RunnerId: runnerID, SignInId: signInID, Harness: "codex",
	}).Chat
	// The list of the overall chats leaves the Architecture conversation out.
	f.list(global, "", "", ordinary.Id)
	rows := f.listArchitecture(repoID)
	if len(rows) != 1 || rows[0].Id != started.ChatID || rows[0].AgentId != started.AgentID || rows[0].Scope != global ||
		rows[0].ArchitectureRepositoryId != repoID || rows[0].RepositoryId != "" || rows[0].Title != "Library architecture" ||
		rows[0].RunnerId != runnerID || rows[0].State != webv1.ChatState_CHAT_STATE_OPEN {
		t.Fatalf("The Architecture page lists %v.", rows)
	}
	if rows := f.listArchitecture(otherRepoID); len(rows) != 0 {
		t.Fatalf("Another repository lists %v.", rows)
	}
	// The other scopes never return it, and they cannot ask for it.
	f.list(repository, repoID, "")
	f.list(project, "", projectID)
	for name, request := range map[string]*webv1.ListChatsRequest{
		"a repository scope": {Scope: repository, RepositoryId: repoID, ArchitectureRepositoryId: repoID},
		"a project scope":    {Scope: project, ProjectId: projectID, ArchitectureRepositoryId: repoID},
		"a bad identifier":   {Scope: global, ArchitectureRepositoryId: "library"},
	} {
		if _, err := f.service.ListChats(t.Context(), connect.NewRequest(request)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("A list with %s was answered %v.", name, err)
		}
	}

	// Renaming works as for every chat. A promotion to a project is refused.
	renamed := call(t, f.service.RenameChat, "rename", &webv1.RenameChatRequest{ChatId: started.ChatID, Title: "Map of the library"}).Chat
	if renamed.Title != "Map of the library" || renamed.ArchitectureRepositoryId != repoID {
		t.Fatalf("The renamed chat is %v.", renamed)
	}
	promote := &webv1.ProposePromotionRequest{ChatId: started.ChatID, Goal: "Build it"}
	if _, err := f.service.ProposePromotion(t.Context(), keyed("promote", promote)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A promotion of the Architecture conversation was answered %v.", err)
	}
	err = f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := f.service.ProposeAgentPromotion(ctx, tx, started.ChatID, "Build it")
		return err
	})
	if err == nil || f.count("SELECT count(*) FROM chats WHERE id = $1 AND promotion_id IS NOT NULL", started.ChatID) != 0 {
		t.Fatalf("The agent proposed a promotion of the Architecture conversation: %v", err)
	}
	// An empty title gets the name of the page.
	other, err := f.startArchitecture(c, otherRepoID, " ", "Read the scan.")
	if err != nil {
		t.Fatal(err)
	}
	if rows := f.listArchitecture(otherRepoID); len(rows) != 1 || rows[0].Id != other.ChatID || rows[0].Title != "Architecture" {
		t.Fatalf("The second repository lists %v.", rows)
	}
	if len(f.listArchitecture(repoID)) != 1 || f.agentState(started.AgentID) != "working" {
		t.Fatal("A start for another repository changed the first conversation.")
	}
}

// TestArchitectureConversationRefusals checks the starts that must change nothing.
func TestArchitectureConversationRefusals(t *testing.T) {
	t.Parallel()
	onBothStores(t, testArchitectureConversationRefusals)
}

func testArchitectureConversationRefusals(t *testing.T, f *fixture) {
	c := chats.NewArchitectureConversations(f)
	f.exec("UPDATE repositories SET removed = true WHERE id = $1", otherRepoID)
	bad := func(change func(*architecture.AgentChoice)) architecture.AgentChoice {
		choice := architectureChoice()
		change(&choice)
		return choice
	}
	for name, tc := range map[string]struct {
		repository string
		choice     architecture.AgentChoice
		opening    string
	}{
		"an unknown repository": {"0190a000-0000-7000-8000-0000000000ff", architectureChoice(), "Read the scan."},
		"a removed repository":  {otherRepoID, architectureChoice(), "Read the scan."},
		"a bad repository":      {"library", architectureChoice(), "Read the scan."},
		"no opening":            {repoID, architectureChoice(), "  "},
		"no runner":             {repoID, bad(func(c *architecture.AgentChoice) { c.RunnerID = "" }), "Read the scan."},
		"no account":            {repoID, bad(func(c *architecture.AgentChoice) { c.SignInID = "" }), "Read the scan."},
		"no harness":            {repoID, bad(func(c *architecture.AgentChoice) { c.Harness = "" }), "Read the scan."},
	} {
		err := f.db.Write(context.Background(), func(ctx context.Context, tx *store.Tx) error {
			_, err := c.Start(ctx, tx, tc.repository, tc.choice, "Architecture", tc.opening)
			return err
		})
		if err == nil || errors.Is(err, architecture.ErrNoConversation) {
			t.Errorf("A start with %s was answered %v.", name, err)
		}
	}
	if len(f.architecture.started) != 0 {
		t.Fatalf("A refused start reached the runtime %d times.", len(f.architecture.started))
	}
	// A start that the runtime refuses leaves no chat and no agent.
	f.architecture.failStart = true
	if _, err := f.startArchitecture(c, repoID, "Architecture", "Read the scan."); err == nil {
		t.Fatal("A failed start of the agent was accepted.")
	}
	if f.count("SELECT count(*) FROM chats WHERE architecture_repository_id IS NOT NULL") != 0 ||
		f.count("SELECT count(*) FROM agents WHERE architecture_chat") != 0 {
		t.Fatal("A failed start left a chat or an agent.")
	}
	// Without the Agents part the conversations are unavailable, and nothing panics.
	none := chats.NewArchitectureConversations(nil)
	if _, err := f.startArchitecture(none, repoID, "Architecture", "Read the scan."); err == nil {
		t.Fatal("A start without the Agents part was accepted.")
	}
	if err := f.sendArchitecture(none, repoID, "Hello"); err == nil || errors.Is(err, architecture.ErrNoConversation) {
		t.Fatalf("A message without the Agents part was answered %v.", err)
	}
}

// TestArchitectureConversationReplacesAndSends checks that a repository has one live conversation
// and that a message reaches only a conversation that can take it.
func TestArchitectureConversationReplacesAndSends(t *testing.T) {
	t.Parallel()
	onBothStores(t, testArchitectureConversationReplacesAndSends)
}

func testArchitectureConversationReplacesAndSends(t *testing.T, f *fixture) {
	c := chats.NewArchitectureConversations(f)
	first, err := f.startArchitecture(c, repoID, "Architecture", "Read the scan.")
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := f.startArchitecture(c, otherRepoID, "Architecture", "Read the scan.")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.sendArchitecture(c, first.ChatID, "Where are orders saved?"); err != nil {
		t.Fatalf("A message to a live conversation failed: %v", err)
	}
	if !slices.Equal(f.architecture.sent[first.AgentID], []string{"Where are orders saved?"}) {
		t.Fatalf("The agent received %q.", f.architecture.sent[first.AgentID])
	}

	// An agent that describes a share of the map runs beside the conversation, and no list shows it.
	var describer architecture.Conversation
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) (err error) {
		describer, err = c.StartDescriber(ctx, tx, repoID, architectureChoice(), "Architecture descriptions", "Describe your share.")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.architecture.stopped) != 0 || f.agentState(first.AgentID) != "working" || f.agentState(describer.AgentID) != "working" {
		t.Fatalf("The start of a describing agent stopped %q.", f.architecture.stopped)
	}
	if rows := f.listArchitecture(repoID); len(rows) != 1 || rows[0].Id != first.ChatID {
		t.Fatalf("The Architecture page lists the describing agent: %v", rows)
	}

	// A second start for the repository ends the first conversation. It leaves the describing agent
	// and the other repository's conversation.
	second, err := f.startArchitecture(c, repoID, "Architecture", "Read the new scan.")
	if err != nil {
		t.Fatal(err)
	}
	if f.ended(c, second.ChatID) || !f.ended(c, first.ChatID) || !f.ended(c, "no-such-chat") {
		t.Fatal("Ended does not tell a live conversation from a stopped or missing one.")
	}
	if second.ChatID == first.ChatID || second.AgentID == first.AgentID || !slices.Equal(f.architecture.stopped, []string{first.AgentID}) {
		t.Fatalf("The second start returned %+v and stopped %q.", second, f.architecture.stopped)
	}
	if f.agentState(first.AgentID) != "stopped" || f.agentState(second.AgentID) != "working" || f.agentState(elsewhere.AgentID) != "working" {
		t.Fatal("The earlier conversation was not ended alone.")
	}
	// The steps that reach an agent lock these machines first. An agent that ended counts only when its
	// own conversation is named.
	f.exec("UPDATE agents SET machine_id = 'earlier' WHERE id = $1", first.AgentID)
	for chatID, want := range map[string][]string{"": {runnerID}, second.ChatID: {runnerID}, first.ChatID: {runnerID, "earlier"}} {
		var got []string
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) (err error) {
			got, err = c.Machines(ctx, tx, repoID, chatID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("The conversations of the repository need the machines %q, want %q.", got, want)
		}
	}
	rows := f.listArchitecture(repoID)
	if len(rows) != 2 {
		t.Fatalf("The repository lists %v.", rows)
	}
	states := map[string]webv1.ChatState{}
	for _, row := range rows {
		states[row.Id] = row.State
	}
	if states[first.ChatID] != webv1.ChatState_CHAT_STATE_CLOSED || states[second.ChatID] != webv1.ChatState_CHAT_STATE_OPEN {
		t.Fatalf("The earlier conversation is not closed history: %v", states)
	}
	// A third start stops only the live one, not the conversation that already ended.
	third, err := f.startArchitecture(c, repoID, "Architecture", "Read the newest scan.")
	if err != nil || !slices.Equal(f.architecture.stopped, []string{first.AgentID, second.AgentID}) {
		t.Fatalf("The third start stopped %q (%v).", f.architecture.stopped, err)
	}

	ordinary := call(t, f.service.CreateChat, "ordinary", &webv1.CreateChatRequest{
		Scope: global, Text: "How does Studio work?", RunnerId: runnerID, SignInId: signInID, Harness: "codex",
	}).Chat
	for name, chatID := range map[string]string{
		"a conversation that ended": first.ChatID,
		"an unknown chat":           "0190a000-0000-7000-8000-0000000000ff",
		"a bad identifier":          "chat",
		"an ordinary global chat":   ordinary.Id,
	} {
		if err := f.sendArchitecture(c, chatID, "Hello"); !errors.Is(err, architecture.ErrNoConversation) {
			t.Errorf("A message to %s was answered %v, want ErrNoConversation.", name, err)
		}
	}
	if err := f.sendArchitecture(c, third.ChatID, "   "); err == nil || errors.Is(err, architecture.ErrNoConversation) {
		t.Errorf("An empty message was answered %v.", err)
	}
	if err := f.sendArchitecture(c, third.ChatID, "And the payments?"); err != nil {
		t.Fatal(err)
	}
	if len(f.architecture.sent[first.AgentID]) != 1 || len(f.architecture.sent[ordinary.AgentId]) != 0 ||
		!slices.Equal(f.architecture.sent[third.AgentID], []string{"And the payments?"}) {
		t.Fatalf("The messages went to %v.", f.architecture.sent)
	}

	// Interrupt stops the agent of a conversation, and needs nothing for a chat that is gone.
	err = f.db.Write(context.Background(), func(ctx context.Context, tx *store.Tx) error {
		if err := c.Interrupt(ctx, tx, ordinary.Id); err != nil {
			return err
		}
		if err := c.Interrupt(ctx, tx, "0190a000-0000-7000-8000-0000000000ff"); err != nil {
			return err
		}
		return c.Interrupt(ctx, tx, third.ChatID)
	})
	if err != nil || f.agentState(third.AgentID) != "stopped" || f.agentState(ordinary.AgentId) != "idle" {
		t.Fatalf("Interrupt left the agent %s (%v).", f.agentState(third.AgentID), err)
	}
	if err := f.sendArchitecture(c, third.ChatID, "Hello"); !errors.Is(err, architecture.ErrNoConversation) {
		t.Fatalf("A message after the stop was answered %v.", err)
	}
}

// TestArchitectureConversationLeavesWithRepository checks that removing a repository leaves no
// conversation behind: the chat of a deleted repository is deleted, and the sweep stops the agent
// of a deleted or removed repository.
func TestArchitectureConversationLeavesWithRepository(t *testing.T) {
	t.Parallel()
	onBothStores(t, testArchitectureConversationLeavesWithRepository)
}

func testArchitectureConversationLeavesWithRepository(t *testing.T, f *fixture) {
	c := chats.NewArchitectureConversations(f)
	kept, err := f.startArchitecture(c, repoID, "Architecture", "Read the scan.")
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := f.startArchitecture(c, otherRepoID, "Architecture", "Read the scan.")
	if err != nil {
		t.Fatal(err)
	}
	// Nothing leaves while both repositories exist.
	if err := f.service.Sweep(t.Context(), time.Now()); err != nil || len(f.architecture.stopped) != 0 {
		t.Fatalf("The sweep stopped %q (%v).", f.architecture.stopped, err)
	}
	// The repository without a project is deleted, as the Projects part does.
	f.exec("DELETE FROM repositories WHERE id = $1", otherRepoID)
	if f.count("SELECT count(*) FROM chats WHERE id = $1", deleted.ChatID) != 0 {
		t.Fatal("The chat of a deleted repository stayed.")
	}
	if err := f.sendArchitecture(c, deleted.ChatID, "Hello"); !errors.Is(err, architecture.ErrNoConversation) {
		t.Fatalf("A message to the chat of a deleted repository was answered %v.", err)
	}
	if err := f.service.Sweep(t.Context(), time.Now()); err != nil || !slices.Equal(f.architecture.stopped, []string{deleted.AgentID}) {
		t.Fatalf("The sweep stopped %q (%v), want the agent of the deleted repository.", f.architecture.stopped, err)
	}
	// The repository with projects is hidden, as the Projects part does. Its chat row stays.
	f.exec("UPDATE repositories SET removed = true WHERE id = $1", repoID)
	if err := f.sendArchitecture(c, kept.ChatID, "Hello"); !errors.Is(err, architecture.ErrNoConversation) {
		t.Fatalf("A message to the chat of a removed repository was answered %v.", err)
	}
	if err := f.service.Sweep(t.Context(), time.Now()); err != nil || !slices.Equal(f.architecture.stopped, []string{deleted.AgentID, kept.AgentID}) {
		t.Fatalf("The sweep stopped %q (%v), want both agents.", f.architecture.stopped, err)
	}
	// An agent that ended is not stopped again.
	if err := f.service.Sweep(t.Context(), time.Now()); err != nil || len(f.architecture.stopped) != 2 {
		t.Fatalf("A second sweep stopped %q (%v).", f.architecture.stopped, err)
	}
}

func TestArchitectureUnreadableAccount(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		c := chats.NewArchitectureConversations(f)
		chat, err := f.startArchitecture(c, repoID, "Architecture", "Read the scan.")
		if err != nil {
			t.Fatal(err)
		}
		f.exec("UPDATE agents SET state='failed',active_turn=NULL,failure_reason='account_unreadable' WHERE id=$1", chat.AgentID)
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			ended, reason, err := c.Ended(ctx, tx, chat.ChatID)
			if !ended || reason != "Studio could not verify the selected account on this machine." {
				t.Errorf("Ended %v with reason %q", ended, reason)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})
}
