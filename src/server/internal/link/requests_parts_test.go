package link

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The tests of item s1-perm-S1: the Link part checks and routes RequestAsked and RequestClosed,
// and stores and sends AnswerRequest and SetLevel.

const (
	requestAgent = "019abcde-0011-7000-8000-000000000011"
	requestStart = "019abcde-0012-7000-8000-000000000012"
	requestRun   = "019abcde-0013-7000-8000-000000000013"
	requestItem  = "019abcde-0014-7000-8000-000000000014"
)

func askedEvent(body any) *linkv1.Event {
	asked := &linkv1.RequestAsked{
		AgentId: requestAgent, StartId: requestStart, RunId: requestRun, Turn: 2, Request: 1, ItemId: proto.String(requestItem),
	}
	switch body := body.(type) {
	case *linkv1.PermissionAsked:
		asked.Body = &linkv1.RequestAsked_Permission{Permission: body}
	case *linkv1.QuestionAsked:
		asked.Body = &linkv1.RequestAsked_Question{Question: body}
	}
	return &linkv1.Event{Report: &linkv1.Event_RequestAsked{RequestAsked: asked}}
}

func executeAsked() *linkv1.PermissionAsked {
	return &linkv1.PermissionAsked{
		Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Title: "Run go test",
		Subject: &linkv1.PermissionAsked_Command{Command: "go test ./src/x"}, Folder: proto.String("/work/checkout"),
		Preview: "go test ./src/x",
	}
}

func modeAsked() *linkv1.PermissionAsked {
	return &linkv1.PermissionAsked{
		Action: linkv1.RequestAction_REQUEST_ACTION_MODE, Title: "Leave plan mode", Preview: "The plan.",
		Choices: []*linkv1.RequestChoice{
			{Id: 1, Label: "Ask before edits", Allows: true, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE},
			{Id: 2, Label: "Keep planning"},
		},
	}
}

func questionAsked() *linkv1.QuestionAsked {
	return &linkv1.QuestionAsked{Message: "Two questions.", Questions: []*linkv1.Question{
		{Header: "Store", Text: "Which store?", Multiple: true, Options: []*linkv1.QuestionOption{
			{Label: "PostgreSQL", Description: "The server's database."}, {Label: "Files"},
		}},
		{Header: "Name", Text: "What name?", OwnText: true},
	}}
}

func TestRequestReportShapes(t *testing.T) {
	t.Parallel()
	valid := map[string]*linkv1.Event{
		"a command": askedEvent(executeAsked()),
		"files": askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Title: "Edit",
			Subject: &linkv1.PermissionAsked_Files{Files: &linkv1.RequestFiles{Paths: []string{"/work/a.go", "/work/b/c.go"}, Unresolved: true}}}),
		"a host": askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_FETCH, Title: "Fetch",
			Subject: &linkv1.PermissionAsked_Host{Host: "proxy.golang.org"}}),
		"a tool": askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_TOOL, Title: "Call",
			Subject: &linkv1.PermissionAsked_Tool{Tool: &linkv1.RequestTool{Server: "docs", Name: "search"}}}),
		"a harness tool": askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_TOOL, Title: "Call",
			Subject: &linkv1.PermissionAsked_Tool{Tool: &linkv1.RequestTool{Name: "WebSearch"}}}),
		"a subject left out": askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Title: "Run", Cut: true}),
		"a sandbox":          askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX, Title: "More"}),
		"a mode":             askedEvent(modeAsked()),
		"a question":         askedEvent(questionAsked()),
	}
	for name, event := range valid {
		if got := ordinaryReportKind(event); got != ReportRequestAsked {
			t.Errorf("A request with %s was routed to %q.", name, got)
		}
		if got := permittedReportKind(machines.ApprovalApproved, event); got != ReportRequestAsked {
			t.Errorf("A request with %s from an approved machine was routed to %q.", name, got)
		}
	}
	noItem := askedEvent(executeAsked())
	noItem.GetRequestAsked().ItemId = nil
	if ordinaryReportKind(noItem) != ReportRequestAsked {
		t.Error("A request that names no tool call was refused.")
	}

	broken := map[string]func() *linkv1.Event{
		"no body":      func() *linkv1.Event { return askedEvent(nil) },
		"request zero": func() *linkv1.Event { e := askedEvent(executeAsked()); e.GetRequestAsked().Request = 0; return e },
		"turn zero":    func() *linkv1.Event { e := askedEvent(executeAsked()); e.GetRequestAsked().Turn = 0; return e },
		"a bad run":    func() *linkv1.Event { e := askedEvent(executeAsked()); e.GetRequestAsked().RunId = "run"; return e },
		"a bad item": func() *linkv1.Event {
			e := askedEvent(executeAsked())
			e.GetRequestAsked().ItemId = proto.String("x")
			return e
		},
		"no action":      func() *linkv1.Event { p := executeAsked(); p.Action = 0; return askedEvent(p) },
		"an action of 8": func() *linkv1.Event { p := executeAsked(); p.Action = 8; return askedEvent(p) },
		"a long title":   func() *linkv1.Event { p := executeAsked(); p.Title = strings.Repeat("t", 513); return askedEvent(p) },
		"a long preview": func() *linkv1.Event {
			p := executeAsked()
			p.Preview = strings.Repeat("p", 4097)
			return askedEvent(p)
		},
		"a long command": func() *linkv1.Event {
			p := executeAsked()
			p.Subject = &linkv1.PermissionAsked_Command{Command: strings.Repeat("c", 8193)}
			return askedEvent(p)
		},
		"an empty command": func() *linkv1.Event {
			p := executeAsked()
			p.Subject = &linkv1.PermissionAsked_Command{}
			return askedEvent(p)
		},
		"a command on Edit": func() *linkv1.Event {
			p := executeAsked()
			p.Action, p.Folder = linkv1.RequestAction_REQUEST_ACTION_EDIT, nil
			return askedEvent(p)
		},
		"a folder on Fetch": func() *linkv1.Event {
			return askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_FETCH,
				Subject: &linkv1.PermissionAsked_Host{Host: "example.org"}, Folder: proto.String("/work")})
		},
		"a long folder": func() *linkv1.Event {
			p := executeAsked()
			p.Folder = proto.String(strings.Repeat("f", 8193))
			return askedEvent(p)
		},
		"a relative path": func() *linkv1.Event {
			return askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_READ,
				Subject: &linkv1.PermissionAsked_Files{Files: &linkv1.RequestFiles{Paths: []string{"a.go"}}}})
		},
		"an unclean path": func() *linkv1.Event {
			return askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_READ,
				Subject: &linkv1.PermissionAsked_Files{Files: &linkv1.RequestFiles{Paths: []string{"/work/../etc/passwd"}}}})
		},
		"33 paths": func() *linkv1.Event {
			paths := make([]string, 33)
			for i := range paths {
				paths[i] = "/work/file"
			}
			return askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_READ,
				Subject: &linkv1.PermissionAsked_Files{Files: &linkv1.RequestFiles{Paths: paths}}})
		},
		"a host with a path": func() *linkv1.Event {
			return askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_FETCH,
				Subject: &linkv1.PermissionAsked_Host{Host: "example.org/x"}})
		},
		"a tool without a name": func() *linkv1.Event {
			return askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_TOOL,
				Subject: &linkv1.PermissionAsked_Tool{Tool: &linkv1.RequestTool{Server: "docs"}}})
		},
		"a subject on Sandbox": func() *linkv1.Event {
			return askedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX,
				Subject: &linkv1.PermissionAsked_Command{Command: "ls"}})
		},
		"choices on Execute": func() *linkv1.Event {
			p := executeAsked()
			p.Choices = modeAsked().Choices
			return askedEvent(p)
		},
		"a mode without choices": func() *linkv1.Event { p := modeAsked(); p.Choices = nil; return askedEvent(p) },
		"nine choices": func() *linkv1.Event {
			p := modeAsked()
			for i := range 7 {
				p.Choices = append(p.Choices, &linkv1.RequestChoice{Id: uint32(10 + i), Label: "No"})
			}
			return askedEvent(p)
		},
		"a repeated choice": func() *linkv1.Event { p := modeAsked(); p.Choices[1].Id = 1; return askedEvent(p) },
		"an allowing choice without a level": func() *linkv1.Event {
			p := modeAsked()
			p.Choices[0].Level = 0
			return askedEvent(p)
		},
		"a refusing choice with a level": func() *linkv1.Event {
			p := modeAsked()
			p.Choices[1].Level = linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
			return askedEvent(p)
		},
		"no questions": func() *linkv1.Event { q := questionAsked(); q.Questions = nil; return askedEvent(q) },
		"five questions": func() *linkv1.Event {
			q := questionAsked()
			q.Questions = append(q.Questions, q.Questions[1], q.Questions[1], q.Questions[1])
			return askedEvent(q)
		},
		"a question without text": func() *linkv1.Event { q := questionAsked(); q.Questions[1].Text = ""; return askedEvent(q) },
		"nine options": func() *linkv1.Event {
			q := questionAsked()
			for range 7 {
				q.Questions[0].Options = append(q.Questions[0].Options, &linkv1.QuestionOption{Label: "More"})
			}
			return askedEvent(q)
		},
		"an option without a label": func() *linkv1.Event {
			q := questionAsked()
			q.Questions[0].Options[1].Label = ""
			return askedEvent(q)
		},
		"a long message": func() *linkv1.Event {
			q := questionAsked()
			q.Message = strings.Repeat("m", 4097)
			return askedEvent(q)
		},
	}
	for name, event := range broken {
		if got := ordinaryReportKind(event()); got != "" {
			t.Errorf("A request with %s was routed to %q.", name, got)
		}
	}
	if permittedReportKind(machines.ApprovalWaiting, askedEvent(executeAsked())) != "" {
		t.Error("A request from a machine that is not approved found a route.")
	}
	huge := questionAsked()
	for len(huge.Questions) < 4 {
		huge.Questions = append(huge.Questions, &linkv1.Question{Text: strings.Repeat("q", 2048)})
	}
	for _, question := range huge.Questions {
		question.Text = strings.Repeat("q", 2048)
		question.Options = nil
		for range 8 {
			question.Options = append(question.Options, &linkv1.QuestionOption{
				Label: strings.Repeat("l", 256), Description: strings.Repeat("d", 1024),
			})
		}
	}
	if permittedReportKind(machines.ApprovalApproved, askedEvent(huge)) != "" {
		t.Error("A request above the 49,152 bytes of an event found a route.")
	}

	closed := &linkv1.RequestClosed{AgentId: requestAgent, StartId: requestStart, RunId: requestRun, Request: 3}
	event := &linkv1.Event{Report: &linkv1.Event_RequestClosed{RequestClosed: closed}}
	if got := ordinaryReportKind(event); got != ReportRequestClosed {
		t.Errorf("A withdrawal was routed to %q.", got)
	}
	closed.Request = 0
	if ordinaryReportKind(event) != "" {
		t.Error("A withdrawal of request 0 found a route.")
	}
	closed.Request, closed.RunId = 3, ""
	if ordinaryReportKind(event) != "" {
		t.Error("A withdrawal without its run found a route.")
	}
}

func TestModeSetBackNote(t *testing.T) {
	t.Parallel()
	note := &linkv1.OutputNote{Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_MODE_SET_BACK, Subject: proto.String("bypassPermissions")}
	event := &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
		AgentId: requestAgent, StartId: requestStart, RunId: requestRun, ItemId: requestItem, Turn: 2,
		Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE, Part: &linkv1.ThreadOutput_Note{Note: note},
	}}}
	if got := ordinaryReportKind(event); got != ReportThreadOutput {
		t.Errorf("The note of a mode set back was routed to %q.", got)
	}
	// Kinds 3 and 4 are the notes of a compaction (stage 2, part 8), so 5 is the first unknown kind.
	note.Kind = 5
	if ordinaryReportKind(event) != "" {
		t.Error("A note of an unknown kind found a route.")
	}
}

func answerCommand(answer *linkv1.AnswerRequest) *linkv1.Command {
	return &linkv1.Command{Action: &linkv1.Command_AnswerRequest{AnswerRequest: answer}}
}

func requestAnswer() *linkv1.AnswerRequest {
	return &linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Request: 4}
}

func TestRequestCommandShapes(t *testing.T) {
	t.Parallel()
	allow := requestAnswer()
	allow.Answer = &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW}
	choice := requestAnswer()
	choice.Answer = &linkv1.AnswerRequest_Choice{Choice: 0}
	answers := requestAnswer()
	answers.Answer = &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{Answers: []*linkv1.QuestionAnswer{
		{Options: []uint32{0, 7}}, {Text: proto.String(strings.Repeat("a", 4096))}, {Options: []uint32{1}, Text: proto.String("Also this.")},
	}}}
	level := &linkv1.Command{Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{
		AgentId: requestAgent, StartId: requestStart, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
	}}}
	for _, command := range []*linkv1.Command{answerCommand(allow), answerCommand(choice), answerCommand(answers)} {
		requireSprintFiveActionShape(t, string(CommandAnswerRequest), command)
	}
	requireSprintFiveActionShape(t, string(CommandSetLevel), level)
	if !commandWithinBudget(answerCommand(answers), requestAgent, time.Now()) {
		t.Error("A long answer was above the command budget.")
	}

	broken := map[string]*linkv1.Command{
		"no arm":       {Action: (*linkv1.Command_AnswerRequest)(nil)},
		"no answer":    answerCommand(nil),
		"no body":      answerCommand(requestAnswer()),
		"no decision":  answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Request: 4, Answer: &linkv1.AnswerRequest_Decision{}}),
		"decision 3":   answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Request: 4, Answer: &linkv1.AnswerRequest_Decision{Decision: 3}}),
		"request zero": answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Answer: allow.Answer}),
		"a bad start":  answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: "start", Request: 4, Answer: allow.Answer}),
		"empty answers": answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Request: 4,
			Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{}}}),
		"five answers": answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Request: 4,
			Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{Answers: make([]*linkv1.QuestionAnswer, 5)}}}),
		"option 8": answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Request: 4,
			Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{Answers: []*linkv1.QuestionAnswer{{Options: []uint32{8}}}}}}),
		"a repeated option": answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Request: 4,
			Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{Answers: []*linkv1.QuestionAnswer{{Options: []uint32{2, 2}}}}}}),
		"a long text": answerCommand(&linkv1.AnswerRequest{AgentId: requestAgent, StartId: requestStart, Request: 4,
			Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{Answers: []*linkv1.QuestionAnswer{{Text: proto.String(strings.Repeat("a", 4097))}}}}}),
		"no level arm": {Action: &linkv1.Command_SetLevel{}},
		"no level":     {Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{AgentId: requestAgent, StartId: requestStart}}},
		"level 6":      {Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{AgentId: requestAgent, StartId: requestStart, Level: 6}}},
		"a level without a start": {Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{
			AgentId: requestAgent, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS}}},
	}
	for name, command := range broken {
		if _, _, err := commandAction(command); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("The outbox accepted a command with %s.", name)
		}
	}
}

func TestRequestRoutesNeedOwners(t *testing.T) {
	t.Parallel()
	state := NewState(nil, nil, nil)
	for _, kind := range []ReportKind{ReportRequestAsked, ReportRequestClosed} {
		if err := state.dispatchReport(t.Context(), nil, kind, "machine", &linkv1.Event{}); !errors.Is(err, errMissingPartOwner) {
			t.Errorf("The report %s without an owner returned %v.", kind, err)
		}
	}
	for _, kind := range []CommandKind{CommandAnswerRequest, CommandSetLevel} {
		if !requiredSettlement(kind) {
			t.Errorf("The settlement of %s needs no owner.", kind)
		}
	}
	routed := map[ReportKind]int{}
	hook := func(kind ReportKind) func(context.Context, *store.Tx, string, *linkv1.Event) error {
		return func(context.Context, *store.Tx, string, *linkv1.Event) error {
			routed[kind]++
			return nil
		}
	}
	requests := PartHooks{ReportApplied: map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
		ReportRequestAsked: hook(ReportRequestAsked), ReportRequestClosed: hook(ReportRequestClosed),
	}}
	if err := state.RegisterPart(requests); err != nil {
		t.Fatal(err)
	}
	if err := state.RegisterPart(requests); !errors.Is(err, errDuplicatePartRoute) {
		t.Errorf("A second owner of the request routes registered with %v.", err)
	}
	for _, kind := range []ReportKind{ReportRequestAsked, ReportRequestClosed} {
		if err := state.dispatchReport(t.Context(), nil, kind, "machine", &linkv1.Event{}); err != nil || routed[kind] != 1 {
			t.Errorf("The report %s reached its owner %d times with %v.", kind, routed[kind], err)
		}
	}
}

// TestRequestLinkRoutes sends both reports and both commands through a real stream: the reports
// reach their owner in the write that applies them, a malformed request is consumed without a
// route, and each command is stored with its lifetime, sent, and settled to its owner.
func TestRequestLinkRoutes(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	f.svc.streaming.options.Commands = f.state
	outboxFixtureExec(t, f.obs, `CREATE TABLE sprint_five_settlement_audit (
		machine_id text NOT NULL, command_id text NOT NULL, owner text NOT NULL, route text NOT NULL,
		command bytea NOT NULL, outcome text NOT NULL, watermark bigint)`)
	outboxFixtureExec(t, f.obs, `CREATE TABLE request_route_audit (number bigint NOT NULL, route text NOT NULL, request bigint NOT NULL)`)
	reportAudit := func(ctx context.Context, tx *store.Tx, _ string, event *linkv1.Event) error {
		route, request := string(ReportRequestAsked), event.GetRequestAsked().GetRequest()
		if closed := event.GetRequestClosed(); closed != nil {
			route, request = string(ReportRequestClosed), closed.Request
		}
		_, err := tx.Exec(ctx, `INSERT INTO request_route_audit VALUES ($1, $2, $3)`, int64(event.GetNumber()), route, int64(request))
		return err
	}
	registerFolderPart(t, f, PartHooks{
		CommandSettled: map[CommandKind]func(context.Context, *store.Tx, Settlement) error{
			CommandSetLevel: sprintFiveSettlementAudit("agents", string(CommandSetLevel)),
		},
		AllowAgentStart:    sprintFiveCleanupClear,
		InventoryRole:      InventoryAgents,
		AgentStartsApplied: sprintFiveAgentsInventory,
	})
	registerFolderPart(t, f, PartHooks{InventoryRole: InventoryProjects, AgentStartsApplied: sprintFiveProjectsInventory})
	registerFolderPart(t, f, PartHooks{
		CommandSettled: map[CommandKind]func(context.Context, *store.Tx, Settlement) error{
			CommandAnswerRequest: sprintFiveSettlementAudit("requests", string(CommandAnswerRequest)),
		},
		ReportApplied: map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			ReportRequestAsked: reportAudit, ReportRequestClosed: reportAudit,
		},
	})
	machine, peer := openSprintFiveActionPeer(t, f)

	at := timestamppb.New(time.Unix(1789366801, 0))
	asked := askedEvent(executeAsked())
	asked.Number, asked.HappenedAt = 2, at
	malformed := askedEvent(modeAsked())
	malformed.Number, malformed.HappenedAt = 3, at
	malformed.GetRequestAsked().GetPermission().Choices = nil
	closed := &linkv1.Event{Number: 4, HappenedAt: at, Report: &linkv1.Event_RequestClosed{RequestClosed: &linkv1.RequestClosed{
		AgentId: requestAgent, StartId: requestStart, RunId: requestRun, Request: 1,
	}}}
	for _, event := range []*linkv1.Event{asked, malformed, closed} {
		sendHandshake(t, peer, eventFrame(event))
		requireEventAck(t, peer, event.Number)
	}
	var routes []string
	rows, err := f.obs.Query(t.Context(), `SELECT number || ':' || route || ':' || request FROM request_route_audit ORDER BY number`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var route string
		if err := rows.Scan(&route); err != nil {
			t.Fatal(err)
		}
		routes = append(routes, route)
	}
	rows.Close()
	if got := strings.Join(routes, ","); got != "2:request_asked:1,4:request_closed:1" {
		t.Errorf("The request reports reached the owner as %q.", got)
	}

	answer := requestAnswer()
	answer.Answer = &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_DENY}
	cases := []sprintFiveActionCase{
		{label: string(CommandAnswerRequest), kind: CommandAnswerRequest, owner: "requests", ttl: 2 * time.Minute,
			action: answerCommand(answer), result: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, outcome: OutcomeDone},
		{label: string(CommandSetLevel), kind: CommandSetLevel, owner: "agents", ttl: 2 * time.Minute,
			action: &linkv1.Command{Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{
				AgentId: requestAgent, StartId: requestStart, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING,
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED, outcome: OutcomeFailed},
	}
	frames := make([]*linkv1.Command, len(cases))
	for i, tc := range cases {
		var id string
		err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.r.Lock(ctx, tx, machine.ID); err != nil {
				return err
			}
			var err error
			id, err = f.state.EnqueueCommand(ctx, tx, machine.ID, tc.action, tc.ttl)
			return err
		})
		if err != nil {
			t.Fatalf("The outbox refused %s: %v.", tc.label, err)
		}
		frames[i] = readSprintFiveActionRow(t, f, machine.ID, id, tc).envelope(tc.action)
		frame, err := peer.Receive()
		if err != nil || !proto.Equal(frame.GetCommand(), frames[i]) {
			t.Fatalf("The %s frame did not match the stored command.", tc.label)
		}
	}
	for i, tc := range cases {
		result := commandResult(frames[i].Id, frames[i].Attempt, tc.result)
		result.LastEventNumber = 4
		sendJoinedResult(t, peer, result)
	}
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
	watermark := int64(4)
	for i, tc := range cases {
		requireSettlementTerminal(t, f.presenceFixture, frames[i].Id, string(tc.outcome))
		requireSprintFiveSettlement(t, f, machine.ID, tc, frames[i], &watermark)
	}
	if n := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM sprint_five_settlement_audit"); n != 2 {
		t.Errorf("The owners received %d settlements, want 2.", n)
	}
}
