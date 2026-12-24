package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// The tests of item s1-perm-C2: questions of a harness. The forms below follow the shapes that the
// pinned adapters send to an AIR runner that announces a form elicitation: Claude Code 0.113.0
// for its tool AskUserQuestion (src/elicitation.ts, askUserQuestionsToCreateRequest), and Codex
// 2.12.1 for its request for user input (buildUserInputRequest).

// The custom answer field of Claude Code's form, with both of its AIR marks.
func elicitationClaudeCustom(question string) acpFields {
	mark := acpFields{"questionId": question, "isCustomAnswer": true}
	return acpFields{"type": "string", "title": "Other",
		"description": "Type your own answer, or add a note to the option you chose above (optional).",
		"_meta": acpFields{"_askUserQuestionCustomAnswer": mark,
			"jetbrains": acpFields{"air": acpFields{"version": 1, "customAnswer": mark}}}}
}

func elicitationChoice(value, description string) acpFields {
	option := acpFields{"const": value, "title": value}
	if description != "" {
		option["description"] = description
	}
	return option
}

// elicitationParams is a form elicitation of the fixture session.
func elicitationParams(toolCall, message string, properties acpFields) acpFields {
	params := acpFields{"mode": "form", "sessionId": acpFixtureSession, "message": message,
		"requestedSchema": acpFields{"type": "object", "properties": properties}}
	if toolCall != "" {
		params["toolCallId"] = toolCall
	}
	return params
}

func elicitationClaudeSingle(toolCall string) acpFields {
	return elicitationParams(toolCall, "Which database?", acpFields{
		"question_0": acpFields{"type": "string", "title": "Database",
			"oneOf": []acpFields{elicitationChoice("Postgres", "Relational"), elicitationChoice("Redis", "")}},
		"question_0_custom": elicitationClaudeCustom("question_0"),
	})
}

func elicitationClaudeTwo(toolCall string) acpFields {
	return elicitationParams(toolCall, "Please answer the following questions.", acpFields{
		"question_0": acpFields{"type": "array", "title": "Checks", "description": "Which checks run?",
			"items": acpFields{"anyOf": []acpFields{elicitationChoice("Vet", ""), elicitationChoice("Race", "With -race"), elicitationChoice("Lint", "")}}},
		"question_0_custom": elicitationClaudeCustom("question_0"),
		"question_1": acpFields{"type": "string", "title": "Ship", "description": "Ship it now?",
			"oneOf": []acpFields{elicitationChoice("Yes", ""), elicitationChoice("No", "Wait for review")}},
		"question_1_custom": elicitationClaudeCustom("question_1"),
	})
}

func elicitationCodexInput() acpFields {
	params := elicitationParams("item_7", "Codex needs your input to continue.", acpFields{
		"target": acpFields{"type": "string", "title": "Where should it deploy?", "description": "Deploy",
			"oneOf": []acpFields{elicitationChoice("staging", "The test stage"), elicitationChoice("prod", "")},
			"_meta": acpFields{"codex": acpFields{"isOther": true, "isSecret": false}}},
		"target_note": acpFields{"type": "string", "title": "Additional answer or note",
			"_meta": acpFields{"codex": acpFields{"questionId": "target", "role": "user_note", "isSecret": false},
				"_askUserQuestionCustomAnswer": true, "jetbrains": acpFields{"air": acpFields{"version": 1, "customAnswer": true}}}},
		"reason": acpFields{"type": "string", "title": "Why now?",
			"_meta": acpFields{"codex": acpFields{"isOther": false, "isSecret": false}}},
	})
	params["requestedSchema"].(acpFields)["required"] = []string{"target", "reason"}
	params["_meta"] = acpFields{"codex": acpFields{"autoResolutionMs": nil}}
	return params
}

// elicitationFrame encodes a request elicitation/create. The encoder sorts the keys of a map, so
// the order of a form's fields is the order of their keys.
func elicitationFrame(t *testing.T, id any, params acpFields) string {
	t.Helper()
	frame, err := json.Marshal(acpFields{"jsonrpc": "2.0", "id": id, "method": acpElicitationMethod, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	return string(frame) + "\n"
}

// elicitationTestQuestion reads one form as the session's reader does and describes it.
func elicitationTestQuestion(t *testing.T, harness string, params acpFields) (*linkv1.QuestionAsked, *heldQuestion) {
	t.Helper()
	session, _ := requestTestSession(t, harness)
	reader := bufio.NewReaderSize(strings.NewReader(elicitationFrame(t, 9, params)), acpReaderSize)
	request, err := readACPElicitation(t.Context(), reader, &session.controlCredit)
	if err != nil {
		t.Fatalf("the form could not be read: %v", err)
	}
	if string(request.id) != "9" {
		t.Fatalf("the form's identifier was read as %q", request.id)
	}
	return session.describeQuestion(&request)
}

func TestElicitationFormsOfPinnedAdapters(t *testing.T) {
	t.Parallel()
	option := func(label, description string) *linkv1.QuestionOption {
		return &linkv1.QuestionOption{Label: label, Description: description}
	}
	tooMany := acpFields{}
	for _, key := range []string{"a", "b", "c", "d", "e"} {
		tooMany[key] = acpFields{"type": "string", "title": "Question " + key}
	}
	var nine []acpFields
	for _, value := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"} {
		nine = append(nine, elicitationChoice(value, ""))
	}
	for _, tc := range []struct {
		name    string
		harness string
		params  acpFields
		want    *linkv1.QuestionAsked
	}{
		{"claude_one_question_with_text_of_the_owner", claudeHarness, elicitationClaudeSingle("toolu_ask"),
			&linkv1.QuestionAsked{Message: "Which database?", Questions: []*linkv1.Question{{
				Header: "Database", Text: "Which database?", OwnText: true,
				Options: []*linkv1.QuestionOption{option("Postgres", "Relational"), option("Redis", "")}}}}},
		{"claude_two_questions_one_with_several_choices", claudeHarness, elicitationClaudeTwo("toolu_ask"),
			&linkv1.QuestionAsked{Message: "Please answer the following questions.", Questions: []*linkv1.Question{
				{Header: "Checks", Text: "Which checks run?", Multiple: true, OwnText: true,
					Options: []*linkv1.QuestionOption{option("Vet", ""), option("Race", "With -race"), option("Lint", "")}},
				{Header: "Ship", Text: "Ship it now?", OwnText: true,
					Options: []*linkv1.QuestionOption{option("Yes", ""), option("No", "Wait for review")}}}}},
		{"codex_input_with_a_note_and_free_text", codexHarness, elicitationCodexInput(),
			&linkv1.QuestionAsked{Message: "Codex needs your input to continue.", Questions: []*linkv1.Question{
				{Text: "Why now?", OwnText: true},
				{Header: "Deploy", Text: "Where should it deploy?", OwnText: true,
					Options: []*linkv1.QuestionOption{option("staging", "The test stage"), option("prod", "")}}}}},
		{"form_of_a_tool_server_names_no_tool_call", claudeHarness,
			elicitationParams("", "Your name?", acpFields{"name": acpFields{"type": "string", "title": "Name"}}), nil},
		{"claude_question_about_a_fallback_model", claudeHarness,
			elicitationParams("", "The model declined this request. Retry with another?", acpFields{"choice": acpFields{"type": "string",
				"oneOf": []acpFields{elicitationChoice("retry_fallback", ""), elicitationChoice("cancelled", "")}}}), nil},
		{"url_elicitation", claudeHarness, acpFields{"mode": "url", "sessionId": acpFixtureSession, "toolCallId": "toolu_ask",
			"elicitationId": "e1", "url": "https://example.com/sign-in", "message": "Sign in"}, nil},
		{"five_questions", claudeHarness, elicitationParams("toolu_ask", "Many", tooMany), nil},
		{"nine_options", claudeHarness, elicitationParams("toolu_ask", "Pick", acpFields{
			"question_0": acpFields{"type": "string", "title": "Number", "oneOf": nine}}), nil},
		{"option_without_a_text_value", claudeHarness, elicitationParams("toolu_ask", "Pick", acpFields{
			"question_0": acpFields{"type": "string", "title": "Number", "oneOf": []acpFields{{"const": 3, "title": "Three"}}}}), nil},
		{"own_text_of_no_question", claudeHarness, elicitationParams("toolu_ask", "Pick", acpFields{
			"question_0":        acpFields{"type": "string", "title": "A", "oneOf": []acpFields{elicitationChoice("x", "")}},
			"question_1_custom": elicitationClaudeCustom("question_1")}), nil},
		{"plain_enum_without_titles", claudeHarness, elicitationParams("toolu_ask", "Pick", acpFields{
			"question_0": acpFields{"type": "string", "title": "A", "enum": []string{"x", "y"}}}), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			asked, held := elicitationTestQuestion(t, tc.harness, tc.params)
			if tc.want == nil {
				if asked != nil || held != nil {
					t.Fatalf("the runner accepted a form that it must decline: %v", asked)
				}
				return
			}
			if !proto.Equal(asked, tc.want) {
				t.Fatalf("the form was reported as\n%v\nwant\n%v", asked, tc.want)
			}
			if held == nil || len(held.fields) != len(tc.want.Questions) {
				t.Fatal("the runner did not keep what it needs to answer the form")
			}
		})
	}
}

func TestQuestionAnswerContent(t *testing.T) {
	t.Parallel()
	_, claude := elicitationTestQuestion(t, claudeHarness, elicitationClaudeTwo("toolu_ask"))
	_, codex := elicitationTestQuestion(t, codexHarness, elicitationCodexInput())
	_, single := elicitationTestQuestion(t, claudeHarness, elicitationParams("toolu_ask", "Pick one", acpFields{
		"question_0": acpFields{"type": "string", "title": "A", "oneOf": []acpFields{elicitationChoice("x", ""), elicitationChoice("y", "")}}}))
	if claude == nil || codex == nil || single == nil {
		t.Fatal("the runner declined a form of a pinned adapter")
	}
	text := func(value string) *string { return &value }
	answers := func(list ...*linkv1.QuestionAnswer) *linkv1.QuestionAnswers {
		return &linkv1.QuestionAnswers{Answers: list}
	}
	for _, tc := range []struct {
		name    string
		held    *heldQuestion
		answers *linkv1.QuestionAnswers
		want    string // the content as JSON, or empty when the form does not offer the answers
	}{
		{"claude_choices_and_own_text", claude, answers(
			&linkv1.QuestionAnswer{Options: []uint32{2, 0}, Text: text("Race as well")},
			&linkv1.QuestionAnswer{Options: []uint32{1}}),
			`{"question_0":["Lint","Vet"],"question_0_custom":"Race as well","question_1":"No"}`},
		{"claude_own_text_instead_of_a_choice", claude, answers(
			&linkv1.QuestionAnswer{}, &linkv1.QuestionAnswer{Text: text("After the review")}),
			`{"question_1_custom":"After the review"}`},
		{"codex_choice_note_and_free_text", codex, answers(
			&linkv1.QuestionAnswer{Text: text("It is Friday")},
			&linkv1.QuestionAnswer{Options: []uint32{1}, Text: text("Only the web part")}),
			`{"reason":"It is Friday","target":"prod","target_note":"Only the web part"}`},
		{"one_answer_for_two_questions", claude, answers(&linkv1.QuestionAnswer{}), ""},
		{"option_that_does_not_exist", claude, answers(
			&linkv1.QuestionAnswer{Options: []uint32{3}}, &linkv1.QuestionAnswer{}), ""},
		{"repeated_option", claude, answers(
			&linkv1.QuestionAnswer{Options: []uint32{1, 1}}, &linkv1.QuestionAnswer{}), ""},
		{"two_options_of_a_single_choice", claude, answers(
			&linkv1.QuestionAnswer{}, &linkv1.QuestionAnswer{Options: []uint32{0, 1}}), ""},
		{"options_for_free_text", codex, answers(
			&linkv1.QuestionAnswer{Options: []uint32{0}}, &linkv1.QuestionAnswer{}), ""},
		{"text_without_own_text", single, answers(&linkv1.QuestionAnswer{Text: text("z")}), ""},
		{"text_above_its_limit", claude, answers(
			&linkv1.QuestionAnswer{Text: text(strings.Repeat("a", questionAnswerLimit+1))}, &linkv1.QuestionAnswer{}), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			content, offered := tc.held.content(tc.answers)
			if tc.want == "" {
				if offered {
					t.Fatalf("the runner took answers that the form does not offer: %v", content)
				}
				return
			}
			encoded, err := json.Marshal(content)
			if !offered || err != nil || string(encoded) != tc.want {
				t.Fatalf("the answers became %s, want %s", encoded, tc.want)
			}
		})
	}
}

// TestQuestionHeldUntilAnswered runs the scripted adapter through a turn: a form of the harness
// waits for the owner and receives the owner's answers, a form of a tool server is declined, a
// withdrawn form closes, and a form that waits when the turn is cancelled is cancelled.
func TestQuestionHeldUntilAnswered(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	request := func(id int, params acpFields) acpFields {
		return acpFields{"id": id, "method": acpElicitationMethod, "params": params}
	}
	reply := func(s acpScript, result acpFields) acpScript {
		return append(s, acpStep{Response: result})
	}
	script := acpAutoScript().turn(acpFixtureGoal).
		frame(acpFields{"method": "session/update", "params": acpFields{"sessionId": acpFixtureSession, "update": acpFields{
			"sessionUpdate": "tool_call", "toolCallId": "toolu_ask", "title": "AskUserQuestion", "kind": "other", "status": "pending",
		}}}).
		frame(request(51, elicitationClaudeTwo("toolu_ask")))
	script = reply(script, acpFields{"action": "accept", "content": acpFields{
		"question_0": []string{"Vet", "Race"}, "question_0_custom": "Lint later", "question_1": "Yes",
	}}).mark("answered").
		frame(request(52, elicitationParams("", "Your name?", acpFields{"name": acpFields{"type": "string", "title": "Name"}})))
	script = reply(script, acpFields{"action": "decline"}).mark("declined").
		frame(request(53, elicitationClaudeSingle("toolu_ask"))).
		frame(acpFields{"method": acpCancelRequestMethod, "params": acpFields{"requestId": 53}})
	script = reply(script, acpFields{"action": "cancel"}).mark("withdrawn").
		frame(request(54, elicitationClaudeSingle("toolu_ask"))).
		expect("session/cancel", acpFields{"sessionId": acpFixtureSession})
	script = reply(script, acpFields{"action": "cancel"}).mark("cancelled").
		reply(acpFields{"stopReason": "cancelled"})

	f := build.start(t, script)
	session := f.autoSession(t)
	reports := make(chan *linkv1.Event, 16)
	session.requests.beginTurn(requestTurn{agent: "fixture-agent", start: "fixture-start", run: "fixture-run", number: 1,
		emit: func(_ context.Context, event *linkv1.Event) error {
			reports <- event
			return nil
		}})
	recorded := new(outputEventRecorder)
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(recorded))

	next := func() *linkv1.Event {
		t.Helper()
		select {
		case event := <-reports:
			return event
		case <-time.After(5 * time.Second):
			t.Fatal("the runner reported no request")
			return nil
		}
	}
	answer := func(number uint64, answer *linkv1.AnswerRequest) bool {
		t.Helper()
		answer.AgentId, answer.StartId, answer.Request = "fixture-agent", "fixture-start", number
		answered, err := session.answerRequest(f.ctx, answer)
		if err != nil {
			t.Fatalf("the answer could not be written: %v", err)
		}
		return answered
	}
	owner := &linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{Answers: []*linkv1.QuestionAnswer{
		{Options: []uint32{0, 1}, Text: proto.String("Lint later")}, {Options: []uint32{0}},
	}}}}

	first := next().GetRequestAsked()
	question := first.GetQuestion()
	if first.GetRequest() != 1 || first.GetTurn() != 1 || first.GetItemId() == "" || len(question.GetQuestions()) != 2 ||
		!question.GetQuestions()[0].GetMultiple() || question.GetQuestions()[1].GetText() != "Ship it now?" {
		t.Fatalf("the form was reported as %v", first)
	}
	if !answer(1, owner) {
		t.Fatal("the runner did not take the owner's answers")
	}
	f.requireMarker(t, "answered")
	if answer(1, owner) {
		t.Fatal("the runner took a second answer to a form that no longer waits")
	}
	f.requireMarker(t, "declined")

	if second := next().GetRequestAsked(); second.GetRequest() != 2 || second.GetQuestion() == nil {
		t.Fatalf("the second form was reported as %v; the form of a tool server must not be reported", second)
	}
	if closed := next().GetRequestClosed(); closed.GetRequest() != 2 {
		t.Fatalf("the withdrawn form closed as %v", closed)
	}
	f.requireMarker(t, "withdrawn")

	if third := next().GetRequestAsked(); third.GetRequest() != 3 {
		t.Fatalf("the third form was reported as %v", third)
	}
	if err := session.cancel(f.ctx); err != nil {
		t.Fatal("the session did not write the cancellation")
	}
	if err := session.cancelRequests(f.ctx, 1); err != nil {
		t.Fatalf("the waiting form could not be answered at the turn's end: %v", err)
	}
	f.requireMarker(t, "cancelled")
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
	if answer(3, owner) {
		t.Fatal("the runner took an answer after the turn ended")
	}
	if events := recorded.snapshot(); len(events) != 1 || events[0].GetThreadOutput().GetTool() == nil {
		t.Fatalf("the turn's output holds %d events, want only the tool call and no refusal note", len(events))
	}
}
