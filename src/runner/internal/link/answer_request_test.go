package link

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	testAgentID   = "0190a4b2-7c1d-7e2f-8a3b-4c5d6e7f8091"
	testStartID   = "0190a4b2-7c1d-7e2f-9a3b-4c5d6e7f8092"
	testCommandID = "0190a4b2-7c1d-7e2f-aa3b-4c5d6e7f8093"
)

// TestAnswerRequestShape checks the link's admission of AnswerRequest (s1-perm-C1): a target, the
// runner's number of the request, and exactly one answer within its limits.
func TestAnswerRequestShape(t *testing.T) {
	t.Parallel()
	decision := func(d linkv1.RequestDecision) *linkv1.AnswerRequest {
		return &linkv1.AnswerRequest{AgentId: testAgentID, StartId: testStartID, Request: 3, Answer: &linkv1.AnswerRequest_Decision{Decision: d}}
	}
	answers := func(list ...*linkv1.QuestionAnswer) *linkv1.AnswerRequest {
		return &linkv1.AnswerRequest{AgentId: testAgentID, StartId: testStartID, Request: 3,
			Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{Answers: list}}}
	}
	text := func(value string) *string { return &value }
	for _, tc := range []struct {
		name   string
		answer *linkv1.AnswerRequest
		valid  bool
	}{
		{"allow", decision(linkv1.RequestDecision_REQUEST_DECISION_ALLOW), true},
		{"deny", decision(linkv1.RequestDecision_REQUEST_DECISION_DENY), true},
		{"a_decision_without_a_value", decision(linkv1.RequestDecision_REQUEST_DECISION_UNSPECIFIED), false},
		{"a_choice", &linkv1.AnswerRequest{AgentId: testAgentID, StartId: testStartID, Request: 3, Answer: &linkv1.AnswerRequest_Choice{Choice: 2}}, true},
		{"a_choice_out_of_range", &linkv1.AnswerRequest{AgentId: testAgentID, StartId: testStartID, Request: 3, Answer: &linkv1.AnswerRequest_Choice{Choice: 99}}, false},
		{"no_answer", &linkv1.AnswerRequest{AgentId: testAgentID, StartId: testStartID, Request: 3}, false},
		{"request_zero", &linkv1.AnswerRequest{AgentId: testAgentID, StartId: testStartID, Answer: &linkv1.AnswerRequest_Choice{Choice: 0}}, false},
		{"no_start", &linkv1.AnswerRequest{AgentId: testAgentID, Request: 3, Answer: &linkv1.AnswerRequest_Choice{Choice: 0}}, false},
		{"answers_to_questions", answers(&linkv1.QuestionAnswer{Options: []uint32{0, 1}}, &linkv1.QuestionAnswer{Text: text("Yes")}), true},
		{"no_answers", answers(), false},
		{"five_answers", answers(&linkv1.QuestionAnswer{}, &linkv1.QuestionAnswer{}, &linkv1.QuestionAnswer{}, &linkv1.QuestionAnswer{}, &linkv1.QuestionAnswer{}), false},
		{"an_option_out_of_range", answers(&linkv1.QuestionAnswer{Options: []uint32{8}}), false},
		{"an_option_twice", answers(&linkv1.QuestionAnswer{Options: []uint32{1, 1}}), false},
		{"a_text_too_long", answers(&linkv1.QuestionAnswer{Text: text(strings.Repeat("a", 4097))}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kind, err := runnerCommandKind(&linkv1.Command{Id: testCommandID, Action: &linkv1.Command_AnswerRequest{AnswerRequest: tc.answer}})
			if tc.valid && (err != nil || kind != runnerAnswer) {
				t.Fatalf("a valid answer was refused: kind %d, %v", kind, err)
			}
			if !tc.valid && err == nil {
				t.Fatal("an invalid answer was admitted")
			}
		})
	}
}
