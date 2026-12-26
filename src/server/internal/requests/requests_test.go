package requests

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	levelReadOnly = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	levelAsk      = webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	actionExecute = linkv1.RequestAction_REQUEST_ACTION_EXECUTE
	checkout      = "/checkout/project"
)

// TestRequestGateAndRules covers the applying of RequestAsked: the card in the thread, the level
// gate of a worker under its lead, the denial of a request outside the active turn, the rule made
// from an answer that also answers the project's waiting requests and later ones, the refusal of
// a command with a shell operator, the switch of standing rules, and a denying rule that wins.
func TestRequestGateAndRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	worker := f.agent(t, lead.id, levelReadOnly)

	// The lead's command waits for the owner, with its card in the thread and its rule choices.
	first := f.ask(t, lead, 1, command("go test ./src/x"))
	record := f.request(t, first)
	if record.GetState() != webv1.RequestState_REQUEST_STATE_OPEN || record.GetPermission().GetCommand() != "go test ./src/x" ||
		record.GetProjectId() != f.project || record.GetRunnerId() != f.machine || record.GetTurn() != 1 {
		t.Fatalf("The lead's command shows as %v.", record)
	}
	item := storetest.Scalar[int64](t, f.observer, `SELECT number FROM thread_items WHERE agent_id = $1 AND request_id = $2`, lead.id, first)
	if uint64(item) != record.GetThreadItem() {
		t.Errorf("The card is thread item %d, and the request names %d.", item, record.GetThreadItem())
	}
	if options := record.GetRuleOptions(); len(options) != 2 || options[1].GetMatch().GetCommandPrefix() != "go test" {
		t.Errorf("The command offers the rule choices %v.", options)
	}

	// A worker at Read only is refused by the level without asking the owner.
	refused := f.ask(t, worker, 1, command("go test ./src/x"))
	f.requireClosed(t, refused, webv1.RequestOutcome_REQUEST_OUTCOME_REFUSED_BY_LEVEL)
	f.requireReply(t, refused, worker, decisionReply(false))

	// A request outside the active turn is denied at once.
	late := f.ask(t, lead, 2, command("go test ./src/late"))
	f.requireClosed(t, late, webv1.RequestOutcome_REQUEST_OUTCOME_NO_ACTIVE_TURN)
	f.requireReply(t, late, lead, decisionReply(false))

	// "Always" with the first two words answers the request, the matching one that waits, and a
	// later one. A command with a shell operator still waits.
	waiting := f.ask(t, lead, 1, command("go test ./src/z"))
	chained := f.ask(t, lead, 1, command("go test ./src/y; rm -rf z"))
	// The answered request closes as allowed by the rule that the owner made, not as allowed once
	// (issue 1887).
	answered := f.answer(t, "always", first, allow(2))
	if answered.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE || answered.GetRule().GetMatch().GetCommandPrefix() != "go test" ||
		!answered.GetRule().GetAllow() || answered.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER {
		t.Fatalf("The answer with a rule shows as %v.", answered)
	}
	f.requireReply(t, first, lead, decisionReply(true))
	f.requireClosed(t, waiting, webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE)
	f.requireReply(t, waiting, lead, decisionReply(true))
	f.requireOpen(t, chained)
	f.requireClosed(t, f.ask(t, lead, 1, command("go test ./src/q")), webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE)
	// The same answer again returns the stored reply.
	if again := f.answer(t, "always", first, allow(2)); again.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE {
		t.Errorf("A repeated request key returned %v.", again)
	}

	// With the switch off, a matching request waits, and a rule made then answers nothing else.
	f.settings(t, "off", false)
	danger := f.ask(t, lead, 1, command("go test ./src/danger"))
	f.requireOpen(t, danger)
	twin := f.ask(t, lead, 1, command("go test ./src/danger"))
	if denied := f.answer(t, "deny", danger, deny(1)); denied.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_DENIED_BY_RULE ||
		denied.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER || denied.GetRule().GetAllow() {
		t.Errorf("The denial with a rule shows as %v.", denied)
	}
	f.requireOpen(t, twin)
	// With the switch on, the denying rule wins over the allowing one.
	f.settings(t, "on", true)
	f.requireClosed(t, f.ask(t, lead, 1, command("go test ./src/danger")), webv1.RequestOutcome_REQUEST_OUTCOME_DENIED_BY_RULE)
	f.requireClosed(t, f.ask(t, lead, 1, command("go test ./src/other")), webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE)
	// A moment ahead of every close counts only the open requests.
	ahead := time.Now().Add(time.Hour)
	if f.waiting(t, worker.id, ahead) || !f.waiting(t, lead.id, ahead) {
		t.Error("Waiting does not follow the open requests.")
	}
}

// TestWaitingAfterAnswer checks that a request that closed after the moment from which the stall
// sweep counts a worker's silence is a wait as well, and one that closed before it is not. The
// sweep then counts a worker's silence from the owner's answer.
func TestWaitingAfterAnswer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	id := f.ask(t, lead, 1, command("make release"))
	before := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	f.answer(t, "allow", id, allow(0))
	f.requireClosed(t, id, webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED)
	closed := storetest.Scalar[time.Time](t, f.observer, `SELECT closed_at FROM requests WHERE id = $1`, id)
	if !f.waiting(t, lead.id, before) {
		t.Error("A request answered within the stall does not count as a wait.")
	}
	if f.waiting(t, lead.id, closed) {
		t.Error("A request answered before the stall began counts as a wait.")
	}
}

// TestAnswerRequest covers the answers that a request offers: the choices of a Mode request
// within the level, a question's answers, the refusals of AnswerRequest, and the settlement of
// the command.
func TestAnswerRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)

	mode := f.ask(t, lead, 1, &linkv1.RequestAsked_Permission{Permission: &linkv1.PermissionAsked{
		Action: linkv1.RequestAction_REQUEST_ACTION_MODE, Title: "Ready to code?",
		Choices: []*linkv1.RequestChoice{
			{Id: 1, Label: "Ask", Allows: true, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE},
			{Id: 2, Label: "Auto", Allows: true, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW},
			{Id: 3, Label: "Keep planning"},
		},
	}})
	if options := f.request(t, mode).GetRuleOptions(); len(options) != 0 {
		t.Errorf("A Mode request offers %d rule choices.", len(options))
	}
	f.requireRefused(t, mode, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Choice{Choice: 2}}, errNotOffered)
	f.requireRefused(t, mode, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Choice{Choice: 9}}, errNotOffered)
	f.requireRefused(t, mode, allow(0), errNotOffered)
	f.requireRefused(t, mode, deny(1), errNotOffered)
	if chosen := f.answer(t, "mode", mode, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Choice{Choice: 1}}); chosen.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_CHOSEN {
		t.Errorf("The chosen mode shows as %v.", chosen)
	}
	f.requireReply(t, mode, lead, &linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Choice{Choice: 1}})
	f.requireRefused(t, mode, deny(0), errNotWaiting)

	sandbox := f.ask(t, lead, 1, &linkv1.RequestAsked_Permission{Permission: &linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX}})
	f.requireRefused(t, sandbox, allow(1), errNotOffered)

	question := f.ask(t, lead, 1, &linkv1.RequestAsked_Question{Question: &linkv1.QuestionAsked{Questions: []*linkv1.Question{
		{Text: "Which parts?", Multiple: true, Options: []*linkv1.QuestionOption{{Label: "Server"}, {Label: "Runner"}}},
		{Text: "Which name?", OwnText: true, Options: []*linkv1.QuestionOption{{Label: "Short"}}},
	}}})
	own := "A name of my own"
	answers := &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: []uint32{0, 1}}, {Text: &own}}}
	f.requireRefused(t, question, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{
		Answers: &webv1.QuestionAnswers{Answers: answers.GetAnswers()[:1]},
	}}, errNotOffered)
	f.requireRefused(t, question, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{
		Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: []uint32{2}}, {Text: &own}}},
	}}, errNotOffered)
	f.requireRefused(t, question, allow(0), errNotOffered)
	f.answer(t, "question", question, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{Answers: answers}})
	f.requireClosed(t, question, webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED)
	f.requireReply(t, question, lead, &linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{
		Answers: []*linkv1.QuestionAnswer{{Options: []uint32{0, 1}}, {Text: &own}},
	}}})

	// An offline machine refuses the answer, and the request keeps waiting.
	waiting := f.ask(t, lead, 1, command("make build"))
	f.commands.setHeld(f.machine, false)
	f.requireRefused(t, waiting, allow(0), errOffline)
	f.commands.setHeld(f.machine, true)
	f.requireOpen(t, waiting)

	// A command that was not delivered closes the request as "not delivered". A done one does not.
	f.answer(t, "deliver", waiting, allow(0))
	f.settle(t, waiting, link.OutcomeDone)
	f.requireClosed(t, waiting, webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED)
	f.settle(t, waiting, link.OutcomeExpired)
	f.requireClosed(t, waiting, webv1.RequestOutcome_REQUEST_OUTCOME_NOT_DELIVERED)
	late := f.ask(t, lead, 2, command("make late"))
	f.settle(t, late, link.OutcomeFailed)
	f.requireClosed(t, late, webv1.RequestOutcome_REQUEST_OUTCOME_NO_ACTIVE_TURN)

	// The settings take a level for a lead and a worker, and the worker level reaches the Agents part.
	if _, err := f.service.setSettings(t.Context(), "bad-settings", &webv1.PermissionSettings{}); !errors.Is(err, errInvalidLevels) {
		t.Errorf("Settings without levels returned %v.", err)
	}
	saved, err := f.service.setSettings(t.Context(), "settings", &webv1.PermissionSettings{
		LeadLevel: levelAsk, WorkerLevel: levelReadOnly, RulesAnswer: true,
	})
	if err != nil || saved.GetWorkerLevel() != levelReadOnly || saved.GetLeadLevel() != levelAsk {
		t.Fatalf("The settings were saved as %v: %v.", saved, err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		level, err := f.service.WorkerLevel(ctx, tx)
		if err == nil && level != levelReadOnly {
			t.Errorf("The worker level is %v.", level)
		}
		return err
	})
}

// TestClosingRequests covers the requests that stop waiting: a withdrawal, the end of a turn, the
// end of a start after a restart of the runner, a kept start, and the removal of a machine. The
// watch's snapshot holds the open requests and the closed ones.
func TestClosingRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	withdrawn := f.ask(t, lead, 1, command("a 1"))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyRequestClosed(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_RequestClosed{RequestClosed: &linkv1.RequestClosed{
			AgentId: lead.id, StartId: lead.start, RunId: lead.run, Request: f.number(t, withdrawn),
		}}})
	})
	f.requireClosed(t, withdrawn, webv1.RequestOutcome_REQUEST_OUTCOME_WITHDRAWN)

	turn := f.ask(t, lead, 1, command("a 2"))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.TurnEnded(ctx, tx, lead.id, lead.start, 1)
	})
	f.requireClosed(t, turn, webv1.RequestOutcome_REQUEST_OUTCOME_TURN_ENDED)

	kept := f.ask(t, lead, 1, command("a 3"))
	dropped := f.ask(t, lead, 1, command("a 4"))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.StartAdopted(ctx, tx, lead.id, lead.start, []uint64{f.number(t, kept)})
	})
	f.requireOpen(t, kept)
	f.requireClosed(t, dropped, webv1.RequestOutcome_REQUEST_OUTCOME_RUNNER_RESTARTED)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.StartEnded(ctx, tx, lead.id, lead.start, "runner_restarted")
	})
	f.requireClosed(t, kept, webv1.RequestOutcome_REQUEST_OUTCOME_RUNNER_RESTARTED)

	removed := f.ask(t, lead, 1, command("a 5"))
	f.write(t, func(ctx context.Context, tx *store.Tx) error { return f.service.RemoveMachine(ctx, tx, f.machine) })
	f.requireClosed(t, removed, webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED)
	f.requireRefused(t, removed, allow(0), errNotWaiting)

	open := f.ask(t, lead, 1, command("a 6"))
	var snapshot []*webv1.Request
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		snapshot, err = readPublic(ctx, tx)
		return err
	})
	if err != nil || len(snapshot) != 6 || snapshot[0].GetId() != open || snapshot[0].GetState() != webv1.RequestState_REQUEST_STATE_OPEN {
		t.Fatalf("The watch's snapshot holds %d requests, the first %v: %v.", len(snapshot), snapshot[0].GetId(), err)
	}
	if got := storetest.Scalar[int64](t, f.observer, `SELECT count(*) FROM feed WHERE topic = $1`, requestsTopic); got == 0 {
		t.Error("No change of a request reached the feed.")
	}
}

func TestRequestWithdrawalRejectsLateCardAnswer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	id := f.ask(t, lead, 1, command("make check"))
	number := f.number(t, id)
	withdraw := func(run string) {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyRequestClosed(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_RequestClosed{
				RequestClosed: &linkv1.RequestClosed{AgentId: lead.id, StartId: lead.start, RunId: run, Request: number},
			}})
		})
	}
	withdraw(newID(t))
	f.requireOpen(t, id)
	withdraw(lead.run)
	f.requireClosed(t, id, webv1.RequestOutcome_REQUEST_OUTCOME_WITHDRAWN)
	f.requireRefused(t, id, allow(0), errNotWaiting)
}

// TestTerminalAnswerClosesTheRequestAsTheOwnersAnswer checks contradiction 3 of the findings of
// issue 1913: the owner's allow in the terminal of an interactive agent's program closes the
// request as allowed by the owner, with no command for the runner, and a card's answer after it is
// refused as an answer to a request that no longer waits. A report of another run changes nothing.
func TestTerminalAnswerClosesTheRequestAsTheOwnersAnswer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	for _, tc := range []struct {
		decision linkv1.RequestDecision
		outcome  webv1.RequestOutcome
		answer   webv1.RequestDecision
	}{
		{linkv1.RequestDecision_REQUEST_DECISION_ALLOW, webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED, webv1.RequestDecision_REQUEST_DECISION_ALLOW},
		{linkv1.RequestDecision_REQUEST_DECISION_DENY, webv1.RequestOutcome_REQUEST_OUTCOME_DENIED, webv1.RequestDecision_REQUEST_DECISION_DENY},
	} {
		id := f.ask(t, lead, 1, command("make "+tc.decision.String()))
		number := f.number(t, id)
		closed := func(run string) {
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyRequestClosed(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_RequestClosed{
					RequestClosed: &linkv1.RequestClosed{AgentId: lead.id, StartId: lead.start, RunId: run, Request: number,
						TerminalDecision: tc.decision.Enum()},
				}})
			})
		}
		before := f.commands.count()
		closed(newID(t))
		f.requireOpen(t, id)
		closed(lead.run)
		f.requireClosed(t, id, tc.outcome)
		record := f.request(t, id)
		if got := record.GetAnswer(); got.GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER || got.GetDecision() != tc.answer {
			t.Errorf("The terminal's answer %v is recorded as %v.", tc.decision, got)
		}
		if f.commands.count() != before {
			t.Error("The terminal's answer queued a command for the runner.")
		}
		f.requireRefused(t, id, deny(0), errNotWaiting)
	}
}

type fixture struct {
	db       *store.Store
	observer *pgx.Conn
	registry *machines.Registry
	commands *commandsDouble
	service  *Service
	machine  string
	project  string
	folder   string
	numbers  map[string]uint64
}

type testAgent struct {
	id, start, run string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	config := storetest.NewDatabase(t, "requests")
	db, err := store.Open(t.Context(), config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The Requests fixture store could not open.")
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		workflow.Migrations(), agents.Migrations(), Migrations()); err != nil {
		t.Fatalf("The Requests fixture could not migrate: %v", err)
	}
	observer, err := pgx.ConnectConfig(t.Context(), config.ConnConfig.Copy())
	if err != nil {
		t.Fatal("The Requests fixture observer could not connect.")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = observer.Close(ctx)
	})
	return fixtureOnStore(t, db, observer)
}

func fixtureOnStore(t *testing.T, db *store.Store, observer *pgx.Conn) *fixture {
	t.Helper()
	f := &fixture{
		db: db, observer: observer, registry: machines.NewRegistry(),
		commands: &commandsDouble{held: map[string]bool{}}, numbers: map[string]uint64{},
	}
	f.service = NewService(db, nil, f.registry, f.commands, nil, t.Context())
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		machine, err := f.registry.CreateWaiting(ctx, tx, machines.NewMachine{
			PublicKey: make([]byte, 32), HostName: "Scripted machine", TokenID: newID(t),
		})
		if err != nil {
			return err
		}
		f.machine = machine.ID
		return f.registry.SetApproved(ctx, tx, machine.ID, machine.ID)
	})
	if err != nil {
		t.Fatalf("The fixture could not save an approved machine: %v", err)
	}
	f.commands.setHeld(f.machine, true)
	f.project = newID(t)
	return f
}

// agent seeds a working agent in turn 1: the project's lead without a lead, or a worker in its
// lead's checkout. The first lead also creates the project and its checkout.
func (f *fixture) agent(t *testing.T, leadID string, level webv1.PermissionLevel) testAgent {
	t.Helper()
	agent := testAgent{id: newID(t), start: newID(t), run: newID(t)}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		role, task := "lead", (*string)(nil)
		var lead *string
		if leadID != "" {
			role, lead = "builder", &leadID
			text := "Build the part."
			task = &text
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, created_at,
    last_turn, holds_folder, start_id, last_item_number, thread_revision, state_thread_revision,
    role, started_by_agent_id, task)
VALUES ($1, $2, $3, $4, 'claude', $5, 'starting', transaction_timestamp(), 1, false, $6, 1, 1, 1, $7, $8, $9)`,
			agent.id, f.project, f.machine, "Agent "+agent.id, int32(level), agent.start, role, lead, task); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, 1, 1, transaction_timestamp(), 1, 'user', 'The goal.')`, agent.id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE agents SET state = 'working', run_id = $2, session_id = 'scripted-session', started_at = transaction_timestamp(),
    active_turn = 1, failure_before_start = false
WHERE id = $1`, agent.id, agent.run); err != nil {
			return err
		}
		if leadID != "" {
			return nil
		}
		repository, folder := newID(t), newID(t)
		f.folder = checkout
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'Scripted repository', 'main', false)", repository); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ($1, $2, $3, $4)`,
			folder, repository, f.machine, checkout); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, $3, $4, $5, 'Scripted project', 'The goal.')`, f.project, repository, folder, f.machine, agent.id)
		return err
	})
	return agent
}

func command(text string) *linkv1.RequestAsked_Permission {
	return &linkv1.RequestAsked_Permission{Permission: &linkv1.PermissionAsked{
		Action: actionExecute, Title: "Run a command", SubjectWhole: true, Subject: &linkv1.PermissionAsked_Command{Command: text}, Folder: proto.String(checkout),
	}}
}

func allow(option uint32) *webv1.AnswerRequestRequest {
	return decision(webv1.RequestDecision_REQUEST_DECISION_ALLOW, option)
}

func deny(option uint32) *webv1.AnswerRequestRequest {
	return decision(webv1.RequestDecision_REQUEST_DECISION_DENY, option)
}

func decision(d webv1.RequestDecision, option uint32) *webv1.AnswerRequestRequest {
	msg := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Decision{Decision: d}}
	if option != 0 {
		msg.RuleOption = &option
	}
	return msg
}

// ask applies a RequestAsked of the agent in the turn, numbered after the agent's earlier ones,
// and returns the stored request's identifier.
func (f *fixture) ask(t *testing.T, agent testAgent, turn uint64, body any) string {
	t.Helper()
	f.numbers[agent.id]++
	asked := &linkv1.RequestAsked{AgentId: agent.id, StartId: agent.start, RunId: agent.run, Turn: turn, Request: f.numbers[agent.id]}
	switch b := body.(type) {
	case *linkv1.RequestAsked_Permission:
		asked.Body = b
	case *linkv1.RequestAsked_Question:
		asked.Body = b
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyRequestAsked(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_RequestAsked{RequestAsked: asked}})
	})
	return storetest.Scalar[string](t, f.observer, `SELECT id FROM requests WHERE agent_id = $1 AND number = $2 ORDER BY asked_at DESC LIMIT 1`,
		agent.id, int64(asked.Request))
}

func (f *fixture) number(t *testing.T, id string) uint64 {
	t.Helper()
	return uint64(storetest.Scalar[int64](t, f.observer, `SELECT number FROM requests WHERE id = $1`, id))
}

func (f *fixture) write(t *testing.T, op func(context.Context, *store.Tx) error) {
	t.Helper()
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil && !errors.Is(err, machines.ErrNoMachine) {
			return err
		}
		return op(ctx, tx)
	})
	if err != nil {
		t.Fatalf("The fixture's write did not commit: %v", err)
	}
}

func (f *fixture) request(t *testing.T, id string) *webv1.Request {
	t.Helper()
	var record *webv1.Request
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		record, _, err = readOne(ctx, tx, id)
		return err
	})
	if err != nil || record == nil {
		t.Fatalf("The request %s could not be read: %v", id, err)
	}
	return record
}

func (f *fixture) requireOpen(t *testing.T, id string) {
	t.Helper()
	if record := f.request(t, id); record.GetState() != webv1.RequestState_REQUEST_STATE_OPEN {
		t.Errorf("The request %q is closed as %v, want it open.", record.GetPermission().GetCommand(), record.GetOutcome())
	}
}

func (f *fixture) requireClosed(t *testing.T, id string, outcome webv1.RequestOutcome) {
	t.Helper()
	record := f.request(t, id)
	if record.GetState() != webv1.RequestState_REQUEST_STATE_CLOSED || record.GetOutcome() != outcome || record.ClosedAt == nil {
		t.Errorf("The request %q is %v with the outcome %v, want closed as %v.",
			record.GetPermission().GetCommand(), record.GetState(), record.GetOutcome(), outcome)
	}
}

// requireReply checks that the request's command AnswerRequest names the agent's start and the
// request and carries the reply.
func (f *fixture) requireReply(t *testing.T, id string, agent testAgent, reply *linkv1.AnswerRequest) {
	t.Helper()
	commandID := storetest.Scalar[string](t, f.observer, `SELECT coalesce(command_id, '') FROM requests WHERE id = $1`, id)
	command := f.commands.find(commandID).GetAnswerRequest()
	want := proto.Clone(reply).(*linkv1.AnswerRequest)
	want.AgentId, want.StartId, want.Request = agent.id, agent.start, f.number(t, id)
	if !proto.Equal(command, want) {
		t.Errorf("The request's command is %v, want %v.", command, want)
	}
}

func (f *fixture) answer(t *testing.T, key, id string, msg *webv1.AnswerRequestRequest) *webv1.Request {
	t.Helper()
	msg = proto.Clone(msg).(*webv1.AnswerRequestRequest)
	msg.RequestId = id
	response, err := f.service.answer(t.Context(), key, msg)
	if err != nil {
		t.Fatalf("The answer was refused: %v", err)
	}
	return response.GetRequest()
}

func (f *fixture) requireRefused(t *testing.T, id string, msg *webv1.AnswerRequestRequest, want error) {
	t.Helper()
	msg = proto.Clone(msg).(*webv1.AnswerRequestRequest)
	msg.RequestId = id
	before := f.commands.count()
	if _, err := f.service.answer(t.Context(), "refused-"+newID(t), msg); !errors.Is(err, want) {
		t.Errorf("The answer %v returned %v, want %v.", msg.GetAnswer(), err, want)
	}
	if f.commands.count() != before {
		t.Error("A refused answer queued a command.")
	}
}

func (f *fixture) settings(t *testing.T, key string, rulesAnswer bool) {
	t.Helper()
	if _, err := f.service.setSettings(t.Context(), key, &webv1.PermissionSettings{
		LeadLevel: levelAsk, WorkerLevel: levelAsk, RulesAnswer: rulesAnswer,
	}); err != nil {
		t.Fatalf("The settings were refused: %v", err)
	}
}

func (f *fixture) settle(t *testing.T, id string, outcome link.SettlementOutcome) {
	t.Helper()
	commandID := storetest.Scalar[string](t, f.observer, `SELECT command_id FROM requests WHERE id = $1`, id)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleAnswer(ctx, tx, link.Settlement{MachineID: f.machine, Command: f.commands.find(commandID), Outcome: outcome})
	})
}

func (f *fixture) waiting(t *testing.T, agentID string, since time.Time) bool {
	t.Helper()
	var waiting bool
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		waiting, err = f.service.Waiting(ctx, tx, agentID, since)
		return err
	})
	return waiting
}

func newID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal("The fixture could not allocate an identifier.")
	}
	return id
}

// commandsDouble keeps the commands that the part enqueues, and answers whether a machine's stream
// is held.
type commandsDouble struct {
	mu       sync.Mutex
	held     map[string]bool
	commands []*linkv1.Command
}

func (c *commandsDouble) EnqueueCommand(_ context.Context, _ *store.Tx, _ string, command *linkv1.Command, _ time.Duration) (string, error) {
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	command = proto.Clone(command).(*linkv1.Command)
	command.Id = id
	c.mu.Lock()
	defer c.mu.Unlock()
	c.commands = append(c.commands, command)
	return id, nil
}

func (c *commandsDouble) Presence(_ context.Context, _ machines.Querier, ids []string) (map[string]machines.Presence, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]machines.Presence{}
	for _, id := range ids {
		out[id] = machines.Presence{Held: c.held[id]}
	}
	return out, nil
}

func (c *commandsDouble) setHeld(machineID string, held bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held[machineID] = held
}

func (c *commandsDouble) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.commands)
}

func (c *commandsDouble) find(id string) *linkv1.Command {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.commands, func(command *linkv1.Command) bool { return command.GetId() == id })
	if i < 0 {
		return nil
	}
	return c.commands[i]
}
