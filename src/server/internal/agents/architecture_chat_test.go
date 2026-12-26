package agents

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// architectureChatFixture is the Agents part on SQLite in the process, with one approved machine
// that is connected, isolates its agents and offers the harness claude with one account.
type architectureChatFixture struct {
	*leadRecordsFixture
	machine, account string
}

func newArchitectureChatFixture(t *testing.T) *architectureChatFixture {
	t.Helper()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "agents.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx, machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate on SQLite: %v", err)
	}
	f := &leadRecordsFixture{db: db, registry: machines.NewRegistry()}
	machine := f.machine(t)
	commands := resumeCommandFixture{&actionCommandsDouble{
		State:   link.NewState(db, f.registry, link.NewHub()),
		streams: map[string]string{machine: recordsID(t)},
		held:    map[string]bool{machine: true},
	}}
	promoter := projects.NewService(db, nil, f.registry, commands, nil, ctx)
	f.service = NewService(db, nil, f.registry, commands, promoter, nil, ctx)
	promoter.SetAgentLifecycle(f.service)
	choice := f.saveChoice(t, machine)
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyFacts(ctx, tx, machine, &linkv1.Facts{Os: "Linux", AgentLimit: 8}); err != nil {
			return err
		}
		return f.registry.ApplyIsolation(ctx, tx, machine, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		}, time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	return &architectureChatFixture{leadRecordsFixture: f, machine: machine, account: choice.GetSignInId()}
}

// write runs an operation in a write that carries no web session, as a job does. It keeps the
// operation's own error, which the store would otherwise replace.
func (f *architectureChatFixture) write(t *testing.T, op func(context.Context, *store.Tx) error) error {
	t.Helper()
	var inner error
	err := f.db.Write(context.Background(), func(ctx context.Context, tx *store.Tx) error {
		inner = op(ctx, tx)
		return inner
	})
	if inner != nil {
		return inner
	}
	return err
}

func (f *architectureChatFixture) request(text string) *webv1.CreateChatRequest {
	return &webv1.CreateChatRequest{
		Text: text, RunnerId: f.machine, Harness: "claude", SignInId: f.account, ModelId: "first", EffortId: "first-effort",
	}
}

func (f *architectureChatFixture) starts(t *testing.T) []*linkv1.StartAgent {
	t.Helper()
	var starts []*linkv1.StartAgent
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, "SELECT payload FROM link_commands WHERE machine_id = $1 AND action = 'start_agent' ORDER BY seq", f.machine)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var payload []byte
			if err := rows.Scan(&payload); err != nil {
				return err
			}
			command := new(linkv1.Command)
			if err := proto.Unmarshal(payload, command); err != nil {
				return err
			}
			starts = append(starts, command.GetStartAgent())
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return starts
}

func scalar[T any](t *testing.T, f *architectureChatFixture, sql string, args ...any) T {
	t.Helper()
	var value T
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(&value)
	}); err != nil {
		t.Fatalf("The query %q failed: %v", sql, err)
	}
	return value
}

// report tells the server that the start of an agent runs, as the machine does.
func (f *architectureChatFixture) report(t *testing.T, agentID string) reportLead {
	t.Helper()
	lead := reportLead{agent: agentID, machine: f.machine, run: recordsID(t),
		start: scalar[string](t, f, "SELECT start_id FROM agents WHERE id = $1", agentID)}
	if err := f.leadRecordsFixture.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.machine, lead.started(lead.run))
	}); err != nil {
		t.Fatalf("The start report was not applied: %v", err)
	}
	return lead
}

// requireArchitectureStart checks that a start is the dedicated Architecture agent's: a global
// chat with the Architecture tool set and nothing else of a checkout.
func requireArchitectureStart(t *testing.T, f *architectureChatFixture, start *linkv1.StartAgent, agentID, chatID string) {
	t.Helper()
	if start.GetAgentId() != agentID || start.GetChatId() != chatID || !start.GetGlobalChat() ||
		start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE {
		t.Fatalf("The start is not a global chat with the Architecture tool set: %v", start)
	}
	if start.GetPermissionLevel() != 1 || start.GetResolvedPath() != "" || start.GetFolderTarget() != nil ||
		start.SharedClaimAgentId != nil || len(start.GetReadOnlyFolders()) != 0 || start.GetGitIdentity() != nil ||
		len(start.GetFilesSha256()) != 0 || len(start.GetInstructionsSha256()) != 0 || start.WorktreeBranch != nil {
		t.Fatalf("The Architecture agent gained access to a checkout: %v", start)
	}
	if start.GetHarness() != "claude" || start.GetSignInId() != f.account || start.GetModelId() != "first" || start.GetEffortId() != "first-effort" {
		t.Fatalf("The start lost the person's choice: %v", start)
	}
}

// TestSQLiteArchitectureChatStart checks the start of the dedicated Architecture agent without a
// web session, the mark, the rule of the tool route, and that a resume sends the tool set again.
func TestSQLiteArchitectureChatStart(t *testing.T) {
	t.Parallel()
	f := newArchitectureChatFixture(t)
	chatID := recordsID(t)
	const opening = "Read the scan and choose the boundaries."
	var agentID string
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		agentID, err = f.service.StartArchitectureChat(ctx, tx, chatID, "repository", f.request(opening))
		return err
	}); err != nil {
		t.Fatalf("The Architecture agent did not start without a web session: %v", err)
	}
	starts := f.starts(t)
	if len(starts) != 1 {
		t.Fatalf("The start queued %d commands.", len(starts))
	}
	requireArchitectureStart(t, f, starts[0], agentID, chatID)
	if starts[0].GetGoal() != opening || starts[0].GetOpeningTurn() != 1 || starts[0].ResumeSessionId != nil {
		t.Fatalf("The start does not open with the opening message: %v", starts[0])
	}
	if got := scalar[string](t, f, "SELECT name FROM agents WHERE id = $1", agentID); got != "Architecture "+agentID {
		t.Fatalf("The agent is named %q.", got)
	}
	if !scalar[bool](t, f, `
SELECT role = 'global_chat' AND architecture_chat AND project_id = '' AND permission_level = 1 AND chat_id = $2
FROM agents WHERE id = $1`, agentID, chatID) {
		t.Fatal("The agent is not a marked global chat of its conversation.")
	}
	if got := scalar[string](t, f, "SELECT text FROM thread_items WHERE agent_id = $1 AND number = 1 AND kind = 'user'", agentID); got != opening {
		t.Fatalf("The first message of the conversation is %q.", got)
	}

	// An ordinary global chat keeps no tool set and no mark.
	plainChat := recordsID(t)
	var plain string
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		req := f.request("How does Studio work?")
		req.Scope = webv1.ChatScope_CHAT_SCOPE_GLOBAL
		var err error
		plain, err = f.service.StartChat(ctx, tx, plainChat, req, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if start := f.starts(t)[1]; start.GetAgentId() != plain || !start.GetGlobalChat() || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED {
		t.Fatalf("An ordinary global chat was started with %v.", start)
	}
	if scalar[bool](t, f, "SELECT architecture_chat FROM agents WHERE id = $1", plain) {
		t.Fatal("An ordinary global chat carries the mark.")
	}
	// The mark belongs to a global chat only.
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET role = 'lead' WHERE id = $1", agentID)
		return err
	}); err == nil {
		t.Fatal("The mark was kept on an agent that is no global chat.")
	}

	check := func(machine, agent string, architectureTool bool) (bool, error) {
		t.Helper()
		var marked bool
		var refusal error
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			marked, refusal = CheckArchitectureTool(ctx, tx, machine, agent, architectureTool)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return marked, refusal
	}
	// Before the start runs, the agent has no turn, so it calls nothing.
	if marked, err := check(f.machine, agentID, true); !marked || !errors.Is(err, errToolAgentNotWorking) {
		t.Fatalf("A call before the start runs was answered %t, %v.", marked, err)
	}
	f.report(t, agentID)
	f.report(t, plain)
	if marked, err := check(f.machine, agentID, true); !marked || err != nil {
		t.Fatalf("The Architecture agent was refused its tools: %t, %v.", marked, err)
	}
	if marked, err := check(f.machine, agentID, false); !marked || !errors.Is(err, errArchitectureOnly) {
		t.Fatalf("The Architecture agent's other tool was answered %t, %v.", marked, err)
	}
	if marked, err := check(f.machine, plain, true); marked || !errors.Is(err, errArchitectureAgent) {
		t.Fatalf("An ordinary global chat's Architecture tool was answered %t, %v.", marked, err)
	}
	if marked, err := check(f.machine, plain, false); marked || err != nil {
		t.Fatalf("An ordinary global chat's other tool was answered %t, %v by this rule.", marked, err)
	}
	if marked, err := check(recordsID(t), agentID, true); marked || !errors.Is(err, errArchitectureAgent) {
		t.Fatalf("A call from another machine was answered %t, %v.", marked, err)
	}
	if marked, err := check(f.machine, recordsID(t), true); marked || !errors.Is(err, errArchitectureAgent) {
		t.Fatalf("A call of an unknown agent was answered %t, %v.", marked, err)
	}
	var refusal *WorkerRefusal
	if !errors.As(errArchitectureAgent, &refusal) || !errors.As(errArchitectureOnly, &refusal) {
		t.Fatal("The refusals of the rule are not refusals that the agent reads.")
	}
}

// TestSQLiteArchitectureChatSendAndStop checks a message to the dedicated agent, its stop, and the
// answer for an agent that can take no message any more.
func TestSQLiteArchitectureChatSendAndStop(t *testing.T) {
	t.Parallel()
	f := newArchitectureChatFixture(t)
	chatID := recordsID(t)
	var agentID string
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		agentID, err = f.service.StartArchitectureChat(ctx, tx, chatID, "repository", f.request("Read the scan."))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	send := func(agent, text string) (bool, error) {
		t.Helper()
		var delivered bool
		err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			delivered, err = f.service.SendArchitectureMessage(ctx, tx, agent, text)
			return err
		})
		return delivered, err
	}
	stop := func(agent string) error {
		t.Helper()
		return f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.StopArchitectureChat(ctx, tx, agent)
		})
	}
	messages := func() int {
		return scalar[int](t, f, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND kind = 'user'", agentID)
	}
	stops := func() int {
		return scalar[int](t, f, "SELECT count(*) FROM agent_stop_intents WHERE agent_id = $1", agentID)
	}

	lead := f.report(t, agentID)
	// The agent works on its opening turn, so the message waits in its queue, as the person's would.
	if delivered, err := send(agentID, "Where are orders saved?"); err != nil || !delivered {
		t.Fatalf("A message to the working agent was answered %t, %v.", delivered, err)
	}
	if got := scalar[int](t, f, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND text = 'Where are orders saved?' AND origin = 'owner'", agentID); got != 1 {
		t.Fatalf("The conversation holds the message %d times as the person's.", got)
	}
	before := messages()
	for name, text := range map[string]string{"an empty message": "   ", "a message that is too long": string(make([]byte, 32769))} {
		if delivered, err := send(agentID, text); err == nil || delivered {
			t.Errorf("%s was answered %t, %v.", name, delivered, err)
		}
	}
	// An ordinary global chat and an unknown agent are no Architecture conversation.
	plainChat := recordsID(t)
	var plain string
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		req := f.request("How does Studio work?")
		req.Scope = webv1.ChatScope_CHAT_SCOPE_GLOBAL
		var err error
		plain, err = f.service.StartChat(ctx, tx, plainChat, req, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.report(t, plain)
	for name, agent := range map[string]string{"an ordinary global chat": plain, "an unknown agent": recordsID(t)} {
		if delivered, err := send(agent, "Hello"); err != nil || delivered {
			t.Errorf("A message to %s was answered %t, %v.", name, delivered, err)
		}
		if err := stop(agent); err != nil {
			t.Errorf("A stop of %s was answered %v.", name, err)
		}
	}
	if messages() != before || scalar[int](t, f, "SELECT count(*) FROM agent_stop_intents WHERE agent_id = $1", plain) != 0 {
		t.Fatal("A refused message or stop changed a conversation.")
	}

	// The stop asks the machine once. The agent takes no message while it stops or after it ended.
	if err := stop(agentID); err != nil || stops() != 1 {
		t.Fatalf("The stop left %d intents (%v).", stops(), err)
	}
	if delivered, err := send(agentID, "And the payments?"); err != nil || delivered {
		t.Fatalf("A message to the stopping agent was answered %t, %v.", delivered, err)
	}
	if err := f.leadRecordsFixture.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	}); err != nil {
		t.Fatalf("The end report was not applied: %v", err)
	}
	if delivered, err := send(agentID, "And the payments?"); err != nil || delivered {
		t.Fatalf("A message to the ended agent was answered %t, %v.", delivered, err)
	}
	// The end settled the intent, and a stop of an agent that ended asks for nothing more.
	if err := stop(agentID); err != nil || stops() != 0 {
		t.Fatalf("A stop of the ended agent left %d intents (%v).", stops(), err)
	}

	// A resume of the ended conversation sends the Architecture tool set again.
	if err := f.leadRecordsFixture.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		_, err := f.service.resumeAgent(ctx, tx, agentID, "Follow up")
		return err
	}); err != nil {
		t.Fatalf("The conversation could not be resumed: %v", err)
	}
	starts := f.starts(t)
	resumed := starts[len(starts)-1]
	requireArchitectureStart(t, f, resumed, agentID, chatID)
	if resumed.GetGoal() != "Follow up" || resumed.GetResumeSessionId() != "scripted-session" {
		t.Fatalf("The resume lost the session or the message: %v", resumed)
	}
}

// TestSQLiteArchitectureConversations checks the conversations of the Chats part over the real
// Agents part: a start creates the chat and its agent in one write, a second start for the
// repository stops the first agent, a message reaches the agent, and the sweep stops the agent of
// a repository that was removed.
func TestSQLiteArchitectureConversations(t *testing.T) {
	t.Parallel()
	f := newArchitectureChatFixture(t)
	repositoryID := recordsID(t)
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'Catalog', 'main', false)", repositoryID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	conversations := chats.NewArchitectureConversations(f.service)
	choice := architecture.AgentChoice{RunnerID: f.machine, Harness: "claude", SignInID: f.account, ModelID: "first", EffortID: "first-effort"}
	start := func(opening string) architecture.Conversation {
		t.Helper()
		var started architecture.Conversation
		if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			started, err = conversations.Start(ctx, tx, repositoryID, choice, "Catalog architecture", opening)
			return err
		}); err != nil {
			t.Fatalf("The conversation did not start: %v", err)
		}
		return started
	}
	send := func(chatID, text string) error {
		t.Helper()
		return f.write(t, func(ctx context.Context, tx *store.Tx) error { return conversations.Send(ctx, tx, chatID, text) })
	}
	stopIntents := func(agentID string) int {
		return scalar[int](t, f, "SELECT count(*) FROM agent_stop_intents WHERE agent_id = $1", agentID)
	}

	first := start("Read the scan.")
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		busy, err := conversations.Busy(ctx, tx, first.ChatID)
		if err == nil && !busy {
			t.Error("A starting agent must finish before a refresh can take over")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	starts := f.starts(t)
	requireArchitectureStart(t, f, starts[len(starts)-1], first.AgentID, first.ChatID)
	if !scalar[bool](t, f, `
SELECT scope = 'global' AND architecture_repository_id = $2 AND agent_id = $3 AND title = 'Catalog architecture'
FROM chats WHERE id = $1`, first.ChatID, repositoryID, first.AgentID) {
		t.Fatal("The chat does not name its repository and its agent.")
	}
	f.report(t, first.AgentID)
	if err := send(first.ChatID, "Where are orders saved?"); err != nil {
		t.Fatalf("A message to the conversation failed: %v", err)
	}
	if got := scalar[int](t, f, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND text = 'Where are orders saved?'", first.AgentID); got != 1 {
		t.Fatalf("The conversation holds the message %d times.", got)
	}

	// A second start for the repository ends the first conversation.
	second := start("Read the new scan.")
	if second.ChatID == first.ChatID || second.AgentID == first.AgentID || stopIntents(first.AgentID) != 1 || stopIntents(second.AgentID) != 0 {
		t.Fatalf("The second start returned %+v and left %d stops of the first agent.", second, stopIntents(first.AgentID))
	}
	if err := send(first.ChatID, "Hello"); !errors.Is(err, architecture.ErrNoConversation) {
		t.Fatalf("A message to the replaced conversation was answered %v.", err)
	}
	f.report(t, second.AgentID)
	if err := send(second.ChatID, "And the payments?"); err != nil {
		t.Fatalf("A message to the new conversation failed: %v", err)
	}

	// The list of the overall chats leaves both out. The list of the repository returns both.
	service := chats.New(f.db, f.service, nil)
	list := func(repository string) []*webv1.Chat {
		t.Helper()
		res, err := service.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{
			Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, ArchitectureRepositoryId: repository,
		}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Chats
	}
	if rows := list(""); len(rows) != 0 {
		t.Fatalf("The overall chats list %v.", rows)
	}
	rows := list(repositoryID)
	if len(rows) != 2 {
		t.Fatalf("The repository lists %v.", rows)
	}
	for _, row := range rows {
		if row.ArchitectureRepositoryId != repositoryID || row.RunnerId != f.machine {
			t.Fatalf("The listed chat is %v.", row)
		}
	}

	// A repository that is removed takes its conversation along: the sweep stops the agent.
	if err := service.Sweep(t.Context(), time.Now()); err != nil || stopIntents(second.AgentID) != 0 {
		t.Fatalf("The sweep stopped a live conversation (%v).", err)
	}
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE repositories SET removed = true WHERE id = $1", repositoryID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := send(second.ChatID, "Hello"); !errors.Is(err, architecture.ErrNoConversation) {
		t.Fatalf("A message to the conversation of a removed repository was answered %v.", err)
	}
	for range 2 {
		if err := service.Sweep(t.Context(), time.Now()); err != nil {
			t.Fatalf("The sweep failed: %v", err)
		}
	}
	if stopIntents(second.AgentID) != 1 {
		t.Fatalf("The sweep left %d stops of the agent of a removed repository, want one.", stopIntents(second.AgentID))
	}
}

// TestSQLiteArchitectureChatThroughLink sends the start to the real command queue of Link. Link
// checks every StartAgent first, and only then asks whether the start gate of the machine is open.
// The gate of this fixture is closed, so a start that Link's check admits is refused by the gate,
// and a start that the check refuses never reaches the gate.
func TestSQLiteArchitectureChatThroughLink(t *testing.T) {
	t.Parallel()
	f := newArchitectureChatFixture(t)
	// The fixture stores a start without Link's check. This test puts the real queue back.
	f.service.commands = f.service.commands.(resumeCommandFixture).actionCommandsDouble
	err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		req := f.request("How does Studio work?")
		req.Scope = webv1.ChatScope_CHAT_SCOPE_GLOBAL
		_, err := f.service.StartChat(ctx, tx, recordsID(t), req, "")
		return err
	})
	if !errors.Is(err, errResumeNotReady) {
		t.Fatalf("An ordinary global chat did not reach the start gate, so the fixture is wrong: %v", err)
	}
	err = f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := f.service.StartArchitectureChat(ctx, tx, recordsID(t), "repository", f.request("Read the scan."))
		return err
	})
	if errors.Is(err, link.ErrInvalidMessage) {
		t.Fatal("The check of a start in the Link part refuses a global chat with the Architecture tool set.")
	}
	if !errors.Is(err, errResumeNotReady) {
		t.Fatalf("The start of the Architecture agent did not reach the start gate: %v", err)
	}
}

// TestSQLiteArchitectureChatNamesARefusedAccount lets the Architecture part tell an account that is
// signed out or out of usage from a refusal that passes, and keeps the sentence for the person.
func TestSQLiteArchitectureChatNamesARefusedAccount(t *testing.T) {
	t.Parallel()
	f := newArchitectureChatFixture(t)
	hooks := f.service.signIns
	hooks.StartStanding = func(context.Context, machines.Querier, string, string, string) (StartStanding, error) {
		return StartStanding{Refused: "The account is signed out."}, nil
	}
	f.service.SetSignIns(hooks)
	err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := f.service.StartArchitectureChat(ctx, tx, recordsID(t), "repository", f.request("Read the scan."))
		if !errors.Is(err, machines.ErrAccountRefused) {
			t.Errorf("The refusal does not name the account: %v", err)
		}
		var public *connect.Error
		if !errors.As(err, &public) || public.Message() != "The account is signed out." {
			t.Errorf("The sentence for the person is lost: %v", err)
		}
		return err
	})
	if err == nil {
		t.Fatal("The start was not refused.")
	}
}

// TestSQLiteArchitectureChatWakesIdleAgent checks that a message to an agent that waits begins a
// turn, as the person's message does.
func TestSQLiteArchitectureChatWakesIdleAgent(t *testing.T) {
	t.Parallel()
	f := newArchitectureChatFixture(t)
	var agentID string
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		agentID, err = f.service.StartArchitectureChat(ctx, tx, recordsID(t), "repository", f.request("Read the scan."))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	lead := f.report(t, agentID)
	if err := f.leadRecordsFixture.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.machine, &linkv1.TurnEnded{
			AgentId: lead.agent, StartId: lead.start, RunId: lead.run, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED,
		})
	}); err != nil {
		t.Fatalf("The end of the opening turn was not applied: %v", err)
	}
	if got := scalar[string](t, f, "SELECT state FROM agents WHERE id = $1", agentID); got != "idle" {
		t.Fatalf("The agent is %s after its opening turn.", got)
	}
	var delivered bool
	if err := f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		delivered, err = f.service.SendArchitectureMessage(ctx, tx, agentID, "Where are orders saved?")
		return err
	}); err != nil || !delivered {
		t.Fatalf("A message to the waiting agent was answered %t, %v.", delivered, err)
	}
	if !scalar[bool](t, f, "SELECT state = 'working' AND active_turn = 2 FROM agents WHERE id = $1", agentID) {
		t.Fatal("The message did not begin a turn.")
	}
	if got := scalar[int](t, f, "SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = 'prompt'", f.machine); got != 1 {
		t.Fatalf("The machine was sent %d prompts.", got)
	}
	// The tool route admits the agent again in its new turn.
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		marked, err := CheckArchitectureTool(ctx, tx, f.machine, agentID, true)
		if !marked || err != nil {
			t.Errorf("The agent was refused its tools in the new turn: %t, %v.", marked, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
