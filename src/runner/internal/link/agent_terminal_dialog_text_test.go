package link

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
)

// TestDialogReportScreensTheNormalizedText checks review round 2, finding 1, of issue 1931 at the
// link: a dialog whose made-up credential a formatting mark divides leaves the runner masked, as
// the server's rules would rebuild it, and the keeper's outgoing texts of the shared table pass.
func TestDialogReportScreensTheNormalizedText(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "testdata", "dialog-text.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Credential string `json:"credential"`
		Screened   []struct{ Name, Dialog, Outgoing string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	filter := NewOutgoingFilter()
	filter.AddSecrets(table.Credential)
	send := func(dialog string) string {
		t.Helper()
		event := &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_AgentTerminal{AgentTerminal: &linkv1.AgentTerminalReport{
			AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: sprint5ID(22), TerminalId: sprint5ID(20),
			WriterFence: 1, State: linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING, DialogText: dialog,
		}}}
		screened, err := filter.filterReport(event)
		if err != nil {
			t.Fatalf("The report of %q was refused: %v.", dialog, err)
		}
		return screened.GetAgentTerminal().GetDialogText()
	}
	marked := table.Screened[0]
	if got := send(marked.Dialog); strings.Contains(screen.NormalizeDialogText(got), table.Credential) || got != marked.Outgoing {
		t.Fatalf("%s: the link sends %q, want %q.", marked.Name, got, marked.Outgoing)
	}
	for _, c := range table.Screened {
		if got := send(c.Outgoing); got != c.Outgoing {
			t.Errorf("%s: the keeper's text %q left the link as %q.", c.Name, c.Outgoing, got)
		}
	}
}
