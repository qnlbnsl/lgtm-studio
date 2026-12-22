package checkouts

import (
	"strings"
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// A generated message keeps the first line that has text, without a trailing full stop, cut to 100
// bytes at a whole character. Stage 2, part 9, sprint B.
func TestGeneratedMessageIsOneLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ text, want string }{
		{"\n\n  Add the export of invoices.\nThe body explains it.", "Add the export of invoices"},
		{"Fix the menu", "Fix the menu"},
		{"   \n \n", ""},
		{strings.Repeat("é", 60), strings.Repeat("é", 50)},
	} {
		if got := oneLine(tc.text); got != tc.want {
			t.Errorf("oneLine(%q) = %q, want %q.", tc.text, got, tc.want)
		}
	}
}

// The model for Git messages must be among the models that the machine's harness describes, with
// its effort when one is chosen.
func TestModelForGitMessagesIsOffered(t *testing.T) {
	t.Parallel()
	description := &lgtmv1.HarnessDescription{Models: []*lgtmv1.HarnessModel{
		{Id: "haiku", Efforts: []*lgtmv1.HarnessOption{{Id: "low"}}},
	}}
	for _, tc := range []struct {
		model *lgtmv1.GitMessagesModel
		want  bool
	}{
		{&lgtmv1.GitMessagesModel{Harness: "claude-code", ModelId: "haiku"}, true},
		{&lgtmv1.GitMessagesModel{Harness: "claude-code", ModelId: "haiku", EffortId: proto.String("low")}, true},
		{&lgtmv1.GitMessagesModel{Harness: "claude-code", ModelId: "haiku", EffortId: proto.String("max")}, false},
		{&lgtmv1.GitMessagesModel{Harness: "claude-code", ModelId: "opus"}, false},
	} {
		if got := offersModel(description, tc.model); got != tc.want {
			t.Errorf("offersModel(%v) = %v, want %v.", tc.model, got, tc.want)
		}
	}
}
