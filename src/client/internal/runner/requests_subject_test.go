package runner

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestRequestSubjectCutApartFromDisplay checks review finding 1 of issue 1904: a shortened preview
// marks the report cut for display and leaves its command whole, so that the server tests the
// owner's rules against it, while a shortened command marks the subject as not whole.
func TestRequestSubjectCutApartFromDisplay(t *testing.T) {
	for _, tc := range []struct {
		name, command, description string
		cut, subjectCut            bool
	}{
		{"a_long_description_leaves_the_command_whole", "make release", strings.Repeat("d", requestPreviewLimit+10), true, false},
		{"a_long_command_is_not_whole", "echo " + strings.Repeat("x", requestCommandLimit+10), "Run", true, true},
		{"a_short_command_is_whole", "make release", "Run", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, _ := requestTestSession(t, claudeHarness)
			request := requestTestPermission(t, `{"sessionId":"s","toolCall":{"toolCallId":"t","title":"Run","kind":"execute","rawInput":{"command":"`+
				tc.command+`","description":"`+tc.description+`"}},"options":`+requestTestOptions("allow-once", "allow_once", "reject", "reject_once")+`}`)
			asked, _ := session.describePermission(&request, requestCall{kind: "execute"}, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)
			if asked == nil || asked.GetCut() != tc.cut || asked.GetSubjectCut() != tc.subjectCut {
				t.Fatalf("the request reads as cut %t and subject_cut %t, want %t and %t", asked.GetCut(), asked.GetSubjectCut(), tc.cut, tc.subjectCut)
			}
		})
	}
}
