package link

import (
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestProjectChatChangesFilter(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets("fixture-secret")
	event := &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
		ProjectChatChangedPaths: []string{"safe/path", "private/fixture-secret.go"},
	}}}
	screened, err := filter.screenRunnerReport(event)
	if err != nil {
		t.Fatal(err)
	}
	ended := screened.GetTurnEnded()
	if !slices.Equal(ended.ProjectChatChangedPaths, []string{"safe/path"}) || !ended.ProjectChatChangesIncomplete {
		t.Fatal("The link failed to omit the sensitive filename.")
	}
}
