package requests

import (
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestQuestionContextInPublicRecord(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ text, question, background, impact string }{
		{
			"Which release should carry the report?\r\n \r\nBackground: Weekly reports already exist.\r\nThe dashboard lists them.\r\n\r\nImpact: The release sets when readers see the report.",
			"Which release should carry the report?", "Weekly reports already exist.\r\nThe dashboard lists them.",
			"The release sets when readers see the report.",
		},
		{"Which report?\n\nimpact:\n\nImpact: Readers see it sooner.", "Which report?", "", "Readers see it sooner."},
		{"Which Background: column?\n\nRetain this paragraph.", "Which Background: column?\n\nRetain this paragraph.", "", ""},
	} {
		body, err := proto.Marshal(&linkv1.QuestionAsked{Questions: []*linkv1.Question{
			{Text: tt.text, Options: []*linkv1.QuestionOption{{Label: "Next release"}}},
			{Text: "When?\n\nBackground: The date is unset."},
		}})
		if err != nil {
			t.Fatal(err)
		}
		record, err := (stored{kind: questionKind, body: body}).public()
		if err != nil {
			t.Fatal(err)
		}
		questions := record.GetQuestion().GetQuestions()
		if got := questions[0].GetText(); got != tt.question {
			t.Errorf("question text = %q, want %q", got, tt.question)
		}
		for _, want := range []struct {
			index int
			field protoreflect.Name
			text  string
		}{{0, "background", tt.background}, {0, "impact", tt.impact}, {1, "background", "The date is unset."}, {1, "impact", ""}} {
			question := questions[want.index].ProtoReflect()
			field := question.Descriptor().Fields().ByName(want.field)
			if field == nil {
				t.Fatalf("The public question is missing the optional %s field.", want.field)
			}
			if question.Has(field) != (want.text != "") || question.Get(field).String() != want.text {
				t.Errorf("question %d %s = %q, want %q", want.index, want.field, question.Get(field).String(), want.text)
			}
		}
		if got := questions[0].GetOptions()[0].GetLabel(); got != "Next release" {
			t.Errorf("option label = %q, want Next release", got)
		}
	}
}
