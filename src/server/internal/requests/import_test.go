package requests

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestImportQuestion(t *testing.T) {
	t.Parallel()
	req := &linkv1.AskOwnerRequest{Question: "Override the label?", Header: "Override", ImportDeliverables: []string{"Map the fixtures."}}
	if err := validateImportProposal(req); err != nil {
		t.Fatal(err)
	}
	q := importQuestion(req.ImportDeliverables).Questions[0]
	if q.Header != "Import project" || !strings.HasSuffix(q.Text, "Would you like to start the project?") || q.Options[0].Label != "Start import project" || q.Options[1].Label != "Not now" {
		t.Fatal("The agent could change the consent question.")
	}
	for _, invalid := range []*linkv1.AskOwnerRequest{
		{ImportDeliverables: make([]string, 13)},
		{ImportDeliverables: []string{"Record mockups", "Write .lgtm/studio.json"}},
		{ImportDeliverables: []string{"Write portable Studio settings"}},
		{ImportDeliverables: []string{"Verify configured test suites"}},
		{ImportDeliverables: []string{"\tApprove"}},
		{ImportDeliverables: []string{"A\nB"}},
		{ImportDeliverables: []string{"A"}, Recommendation: proto.String("Approve")},
		{ImportDeliverables: []string{"A"}, Options: []*linkv1.QuestionOption{{Label: "Do not start"}}},
	} {
		if err := validateImportProposal(invalid); err == nil {
			t.Errorf("Accepted an invalid proposal: %v", invalid)
		}
	}
}

func TestImportDecisionRequiresExactOption(t *testing.T) {
	t.Parallel()
	for _, answers := range [][]*webv1.QuestionAnswer{
		{{Text: proto.String("Start import project")}},
		{{Options: []uint32{0}, Text: proto.String("No")}},
		{{Options: []uint32{0, 1}}},
		{{Options: []uint32{0}}, {Options: []uint32{1}}},
		{{Options: []uint32{2}}},
	} {
		start, skip := importDecision(&webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{Answers: answers}}})
		if start || skip {
			t.Fatalf("An ambiguous answer was accepted: %v", answers)
		}
	}
}
