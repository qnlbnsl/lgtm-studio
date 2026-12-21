package requests

import (
	"context"
	"errors"
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// A lead answers a permission request of its own worker, issue 1904.

// leadRequest is a stored permission request of a worker in the checkout, for the pure rule.
func leadRequest(t *testing.T, permission *linkv1.PermissionAsked) stored {
	t.Helper()
	return stored{kind: permissionKind, body: mustMarshal(t, permission), action: int16(permission.GetAction()), agentFolder: checkout}
}

func filesRequest(action linkv1.RequestAction, paths ...string) *linkv1.PermissionAsked {
	return &linkv1.PermissionAsked{Action: action, Title: "Files", SubjectWhole: true,
		Subject: &linkv1.PermissionAsked_Files{Files: &linkv1.RequestFiles{Paths: paths}}}
}

// TestLeadLevelRule checks each level of a lead against each action: Read at every level and Edit
// from Edit without asking, both inside the worker's folder; Execute, Fetch and Tool only at Full
// access, which also reaches files outside the folder; never Mode, Sandbox, a personal file or a
// question; and never an allow that a denying rule matches.
func TestLeadLevelRule(t *testing.T) {
	t.Parallel()
	inside := checkout + "/src/main.go"
	outside := "/elsewhere/notes.md"
	requests := map[string]*linkv1.PermissionAsked{
		"read":          filesRequest(linkv1.RequestAction_REQUEST_ACTION_READ, inside),
		"read outside":  filesRequest(linkv1.RequestAction_REQUEST_ACTION_READ, outside),
		"edit":          filesRequest(linkv1.RequestAction_REQUEST_ACTION_EDIT, inside),
		"edit outside":  filesRequest(linkv1.RequestAction_REQUEST_ACTION_EDIT, inside, outside),
		"execute":       command("make release").Permission,
		"fetch":         {Action: linkv1.RequestAction_REQUEST_ACTION_FETCH, SubjectWhole: true, Subject: &linkv1.PermissionAsked_Host{Host: "example.com"}},
		"tool":          {Action: linkv1.RequestAction_REQUEST_ACTION_TOOL, SubjectWhole: true, Subject: &linkv1.PermissionAsked_Tool{Tool: &linkv1.RequestTool{Server: "s", Name: "n"}}},
		"mode":          {Action: linkv1.RequestAction_REQUEST_ACTION_MODE},
		"sandbox":       {Action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX},
		"personal file": {Action: linkv1.RequestAction_REQUEST_ACTION_PERSONAL_FILE},
	}
	levels := []webv1.PermissionLevel{
		webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE,
		webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING, webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS,
	}
	// allowed names, for each request, the lowest level from which the lead may allow it, or none.
	allowed := map[string]int{
		"read": 0, "read outside": 4, "edit": 2, "edit outside": 4, "execute": 4, "fetch": 4, "tool": 4,
		"mode": -1, "sandbox": -1, "personal file": -1,
	}
	for name, permission := range requests {
		for i, level := range levels {
			got, err := judgeLead(leadRequest(t, permission), level, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := allowed[name] >= 0 && i >= allowed[name]
			if got.ok() != want {
				t.Errorf("A lead at %v may allow %s: %v (%d), want %v.", level, name, got.ok(), got, want)
			}
			if !want && allowed[name] < 0 && got != leadOwnerOnly {
				t.Errorf("A request of %s at %v is judged %d, want it to stay with the owner.", name, level, got)
			}
		}
	}

	question := stored{kind: questionKind, body: mustMarshal(t, &linkv1.QuestionAsked{Message: "m"})}
	if got, _ := judgeLead(question, webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, nil); got != leadOwnerOnly {
		t.Errorf("A question is judged %d for a lead at Full access, want it to stay with the owner.", got)
	}
	byTool := leadRequest(t, command("make").Permission)
	byTool.byTool = true
	if got, _ := judgeLead(byTool, webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, nil); got != leadOwnerOnly {
		t.Errorf("A request of a tool of LGTM Studio is judged %d, want it to stay with the owner.", got)
	}
	denying := []rule{{allow: true, action: actionExecute, kind: matchCommandPrefix, text: "make release"},
		{allow: false, action: actionExecute, kind: matchCommand, text: "make release"}}
	if got, _ := judgeLead(leadRequest(t, command("make release").Permission), webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, denying); got != leadRuleDenies {
		t.Errorf("A request that a denying rule matches is judged %d, want the rule to win.", got)
	}
}

// answerWorker calls answer_worker of the lead in a write that holds the machine's lock, as Link's
// write of a tool call does.
func (f *fixture) answerWorker(t *testing.T, lead testAgent, id string, decision linkv1.RequestDecision) (*linkv1.AnswerWorkerResult, error) {
	t.Helper()
	var result *linkv1.AnswerWorkerResult
	var refusal error
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		result, err = f.service.AnswerWorker(ctx, tx, f.machine, lead.id, &linkv1.AnswerWorkerRequest{RequestId: id, Decision: decision})
		var refused *agents.WorkerRefusal
		if errors.As(err, &refused) {
			refusal = err
			return nil
		}
		return err
	})
	return result, refusal
}

func refusedAs(t *testing.T, err error, kind linkv1.ToolRefusalKind) {
	t.Helper()
	var refusal *agents.WorkerRefusal
	if !errors.As(err, &refusal) || refusal.Kind != kind {
		t.Fatalf("answer_worker returned %v, want the refusal %v.", err, kind)
	}
}

func (f *fixture) setLevel(t *testing.T, agent testAgent, level webv1.PermissionLevel) {
	t.Helper()
	storetest.Exec(t, f.observer, "UPDATE agents SET permission_level = $2 WHERE id = $1", agent.id, int32(level))
}

// TestLeadAnswersItsWorker checks the tool's answers: the waits name the lead for what its level
// allows, an allow within the level closes the request as allowed by the lead with the command
// that allows it and no rule, an allow above the level stays with the owner while a deny is taken,
// a question stays with the owner, a denying rule refuses the lead's allow, and a request of
// another agent or one that closed is refused.
func TestLeadAnswersItsWorker(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	edit := webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
	lead := f.agent(t, "", edit)
	worker := f.agent(t, lead.id, edit)
	f.setLevel(t, lead, edit)

	change := f.ask(t, worker, 1, &linkv1.RequestAsked_Permission{Permission: filesRequest(linkv1.RequestAction_REQUEST_ACTION_EDIT, checkout+"/src/main.go")})
	run := f.ask(t, worker, 1, command("make release"))
	question := f.ask(t, worker, 1, &linkv1.RequestAsked_Question{Question: &linkv1.QuestionAsked{Message: "Which branch?"}})
	var waits map[string][]agents.RequestWait
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		waits, err = f.service.Waits(ctx, tx, []string{worker.id})
		return err
	})
	answerers := map[string]linkv1.WorkerWaitAnswerer{}
	for _, wait := range waits[worker.id] {
		answerers[wait.ID] = wait.Answerer
	}
	if answerers[change] != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD ||
		answerers[run] != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER ||
		answerers[question] != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER {
		t.Fatalf("The waits name the answerers %v, want the lead for the edit and the owner for the rest.", answerers)
	}

	rules := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM permission_rules")
	result, err := f.answerWorker(t, lead, change, linkv1.RequestDecision_REQUEST_DECISION_ALLOW)
	if err != nil || result.GetWorkerId() != worker.id || result.GetRequestId() != change {
		t.Fatalf("The lead's allow returned %v, %v.", result, err)
	}
	f.requireClosed(t, change, webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED)
	f.requireReply(t, change, worker, decisionReply(true))
	if by := f.request(t, change).GetAnswer().GetBy(); by != webv1.RequestAnswerer_REQUEST_ANSWERER_LEAD {
		t.Errorf("The record names %v as the answerer, want the lead.", by)
	}
	if after := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM permission_rules"); after != rules {
		t.Error("The lead's answer made a standing rule.")
	}

	before := f.commands.count()
	_, err = f.answerWorker(t, lead, run, linkv1.RequestDecision_REQUEST_DECISION_ALLOW)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER)
	f.requireOpen(t, run)
	_, err = f.answerWorker(t, lead, question, linkv1.RequestDecision_REQUEST_DECISION_DENY)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER)
	if f.commands.count() != before {
		t.Error("A refused answer of the lead queued a command.")
	}
	if _, err := f.answerWorker(t, lead, run, linkv1.RequestDecision_REQUEST_DECISION_DENY); err != nil {
		t.Fatalf("The lead's deny above its level was refused: %v", err)
	}
	f.requireClosed(t, run, webv1.RequestOutcome_REQUEST_OUTCOME_DENIED)
	f.requireReply(t, run, worker, decisionReply(false))
	_, err = f.answerWorker(t, lead, run, linkv1.RequestDecision_REQUEST_DECISION_DENY)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_CLOSED)

	// A denying rule of the owner refuses the lead's allow, even with the rules' switch off.
	f.settings(t, "rules-off", false)
	denied := f.ask(t, worker, 1, &linkv1.RequestAsked_Permission{Permission: filesRequest(linkv1.RequestAction_REQUEST_ACTION_EDIT, checkout+"/secret/key.pem")})
	storetest.Exec(t, f.observer, `
INSERT INTO permission_rules (id, project_id, allow, action, match_kind, match_text, tool_server, created_at, from_request_id)
VALUES ($1, $2, false, $3, 'folder', 'secret', '', now(), $4)`, newID(t), f.project, int16(linkv1.RequestAction_REQUEST_ACTION_EDIT), change)
	_, err = f.answerWorker(t, lead, denied, linkv1.RequestDecision_REQUEST_DECISION_ALLOW)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER)
	f.requireOpen(t, denied)

	// The lead's own request and a malformed decision are refused.
	own := f.ask(t, lead, 1, command("make lint"))
	_, err = f.answerWorker(t, lead, own, linkv1.RequestDecision_REQUEST_DECISION_DENY)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_REQUEST)
	_, err = f.answerWorker(t, lead, denied, linkv1.RequestDecision_REQUEST_DECISION_UNSPECIFIED)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	_, err = f.answerWorker(t, lead, "not-a-request", linkv1.RequestDecision_REQUEST_DECISION_DENY)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
}

// TestFirstAnswerWins races the owner's answer and the lead's answer of the same requests. Each
// request closes once, by whichever answer came first, with one command; the other answer is
// refused as no longer waiting.
func TestFirstAnswerWins(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	full := webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
	lead := f.agent(t, "", full)
	worker := f.agent(t, lead.id, full)
	f.setLevel(t, lead, full)
	const count = 4
	ids := make([]string, count)
	for i := range ids {
		ids[i] = f.ask(t, worker, 1, command("make step"+string(rune('a'+i))))
	}
	before := f.commands.count()

	type outcome struct{ owner, lead error }
	outcomes := make([]outcome, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			msg := proto.Clone(deny(0)).(*webv1.AnswerRequestRequest)
			msg.RequestId = id
			_, outcomes[i].owner = f.service.answer(context.Background(), "race-"+id, msg)
		}()
		go func() {
			defer wg.Done()
			<-start
			// Link's write of a tool call turns a refusal into the call's reply, so the write commits.
			err := f.db.Write(context.Background(), func(ctx context.Context, tx *store.Tx) error {
				if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
					return err
				}
				_, err := f.service.AnswerWorker(ctx, tx, f.machine, lead.id,
					&linkv1.AnswerWorkerRequest{RequestId: id, Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW})
				var refusal *agents.WorkerRefusal
				if errors.As(err, &refusal) {
					outcomes[i].lead = err
					return nil
				}
				return err
			})
			if err != nil {
				outcomes[i].lead = err
			}
		}()
	}
	close(start)
	wg.Wait()

	for i, id := range ids {
		o := outcomes[i]
		record := f.request(t, id)
		var refusal *agents.WorkerRefusal
		switch {
		case o.owner == nil && errors.As(o.lead, &refusal) && refusal.Kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_CLOSED:
			if record.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_DENIED || record.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER {
				t.Errorf("The owner answered %s first, and the record is %v by %v.", id, record.GetOutcome(), record.GetAnswer().GetBy())
			}
		case o.lead == nil && errors.Is(o.owner, errNotWaiting):
			if record.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED || record.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_LEAD {
				t.Errorf("The lead answered %s first, and the record is %v by %v.", id, record.GetOutcome(), record.GetAnswer().GetBy())
			}
		default:
			t.Errorf("The answers of %s returned %v for the owner and %v for the lead, want exactly one to count.", id, o.owner, o.lead)
		}
	}
	if got := f.commands.count() - before; got != count {
		t.Errorf("The race queued %d commands for %d requests, want one each.", got, count)
	}
}

// TestLeadAllowNeedsTheWholeSubject checks review finding 1 of issue 1904: a lead's allow is tested
// against the owner's denying rules on the whole subject. A whole command whose preview alone was
// shortened is still tested, and a subject that the server cannot test in full leaves the allow
// with the owner.
func TestLeadAllowNeedsTheWholeSubject(t *testing.T) {
	t.Parallel()
	full := webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
	deny := []rule{{allow: false, action: actionExecute, kind: matchCommand, text: "make release"}}
	longPreview := command("make release").Permission
	longPreview.Preview, longPreview.Cut = "a shortened preview", true
	if got, _ := judgeLead(leadRequest(t, longPreview), full, deny); got != leadRuleDenies {
		t.Errorf("A whole command with a shortened preview is judged %d, want the denying rule to win.", got)
	}
	incomplete := map[string]*linkv1.PermissionAsked{
		"unresolved files": {Action: linkv1.RequestAction_REQUEST_ACTION_READ, SubjectWhole: true, Subject: &linkv1.PermissionAsked_Files{
			Files: &linkv1.RequestFiles{Paths: []string{checkout + "/a.go"}, Unresolved: true}}},
		"no files": {Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, SubjectWhole: true},
		"a shortened command": {Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Cut: true,
			Subject: &linkv1.PermissionAsked_Command{Command: "make release"}},
		"no command":   {Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, SubjectWhole: true},
		"no host":      {Action: linkv1.RequestAction_REQUEST_ACTION_FETCH, SubjectWhole: true},
		"no tool name": {Action: linkv1.RequestAction_REQUEST_ACTION_TOOL, SubjectWhole: true, Subject: &linkv1.PermissionAsked_Tool{Tool: &linkv1.RequestTool{Server: "s"}}},
		// A report that does not mark its subject whole, for each kind of subject. Round 2.
		"files not marked whole": {Action: linkv1.RequestAction_REQUEST_ACTION_READ, Subject: &linkv1.PermissionAsked_Files{
			Files: &linkv1.RequestFiles{Paths: []string{checkout + "/a.go"}}}},
		"a command not marked whole": {Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Subject: &linkv1.PermissionAsked_Command{Command: "make release"}},
		"a host not marked whole":    {Action: linkv1.RequestAction_REQUEST_ACTION_FETCH, Subject: &linkv1.PermissionAsked_Host{Host: "example.com"}},
		"a tool not marked whole": {Action: linkv1.RequestAction_REQUEST_ACTION_TOOL, Subject: &linkv1.PermissionAsked_Tool{
			Tool: &linkv1.RequestTool{Server: "s", Name: "n"}}},
	}
	for name, permission := range incomplete {
		if got, _ := judgeLead(leadRequest(t, permission), full, nil); got != leadSubjectIncomplete {
			t.Errorf("A request with %s is judged %d for a lead at Full access, want the allow to stay with the owner.", name, got)
		}
	}
}

// TestLeadAnswersItsWorkerOnAnotherMachine checks review finding 2 of issue 1904: a lead answers
// its own worker whose project placed it on a second machine. The lead's call holds the lead's
// machine, and the answer locks the worker's machine without waiting. A worker's machine that is not
// connected refuses the answer, and the request stays open for the owner.
func TestLeadAnswersItsWorkerOnAnotherMachine(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	full := webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
	lead := f.agent(t, "", full)
	worker := f.agent(t, lead.id, full)
	f.setLevel(t, lead, full)
	var second string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		machine, err := f.registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: make([]byte, 32), HostName: "Second machine", TokenID: newID(t)})
		if err != nil {
			return err
		}
		second = machine.ID
		return f.registry.SetApproved(ctx, tx, machine.ID, machine.ID)
	})
	f.commands.setHeld(second, true)
	storetest.Exec(t, f.observer, "UPDATE agents SET machine_id = $2 WHERE id = $1", worker.id, second)

	askOn := func(command string) string {
		f.numbers[worker.id]++
		asked := &linkv1.RequestAsked{AgentId: worker.id, StartId: worker.start, RunId: worker.run, Turn: 1, Request: f.numbers[worker.id],
			Body: &linkv1.RequestAsked_Permission{Permission: &linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE,
				Title: command, SubjectWhole: true, Subject: &linkv1.PermissionAsked_Command{Command: command}}}}
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.registry.Lock(ctx, tx, second); err != nil {
				return err
			}
			return f.service.ApplyRequestAsked(ctx, tx, second, &linkv1.Event{Report: &linkv1.Event_RequestAsked{RequestAsked: asked}})
		}); err != nil {
			t.Fatal(err)
		}
		return storetest.Scalar[string](t, f.observer, `SELECT id FROM requests WHERE agent_id = $1 AND number = $2`, worker.id, int64(asked.Request))
	}

	run := askOn("make release")
	if _, err := f.answerWorker(t, lead, run, linkv1.RequestDecision_REQUEST_DECISION_ALLOW); err != nil {
		t.Fatalf("The lead's allow of its worker on another machine returned %v.", err)
	}
	if got := f.request(t, run); got.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED ||
		got.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_LEAD {
		t.Fatalf("The request closed as %v by %v, want allowed by the lead.", got.GetOutcome(), got.GetAnswer().GetBy())
	}

	f.commands.setHeld(second, false)
	test := askOn("make test")
	_, err := f.answerWorker(t, lead, test, linkv1.RequestDecision_REQUEST_DECISION_DENY)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER)
	if got := f.request(t, test); got.GetState() != webv1.RequestState_REQUEST_STATE_OPEN {
		t.Fatal("A request of a worker whose machine is not connected closed on the lead's answer.")
	}
}

// TestWaitFollowsTheWorkersLevel checks review finding 5 of issue 1904: the waits name the lead as
// the answerer only when the answer tool would take the lead's allow, so a worker that the owner
// lowered to Read only waits for the owner for its edit, and the lead's allow is refused.
func TestWaitFollowsTheWorkersLevel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	edit := webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
	lead := f.agent(t, "", edit)
	worker := f.agent(t, lead.id, edit)
	f.setLevel(t, lead, edit)
	change := f.ask(t, worker, 1, &linkv1.RequestAsked_Permission{Permission: filesRequest(linkv1.RequestAction_REQUEST_ACTION_EDIT, checkout+"/src/main.go")})
	answerer := func() linkv1.WorkerWaitAnswerer {
		var waits map[string][]agents.RequestWait
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			waits, err = f.service.Waits(ctx, tx, []string{worker.id})
			return err
		})
		if len(waits[worker.id]) != 1 {
			t.Fatalf("The worker waits for %v, want the edit.", waits[worker.id])
		}
		return waits[worker.id][0].Answerer
	}
	if got := answerer(); got != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD {
		t.Fatalf("The edit waits for %v, want the lead.", got)
	}
	f.setLevel(t, worker, webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)
	if got := answerer(); got != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER {
		t.Fatalf("The edit of a worker at Read only waits for %v, want the owner.", got)
	}
	_, err := f.answerWorker(t, lead, change, linkv1.RequestDecision_REQUEST_DECISION_ALLOW)
	refusedAs(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER)
	f.requireOpen(t, change)
}
