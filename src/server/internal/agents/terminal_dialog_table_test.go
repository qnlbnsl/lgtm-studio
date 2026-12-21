package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestDialogTextFollowsTheSharedTable checks review round 2, finding 1, of issue 1931 on the
// server: its normalizing follows the shared table that the client's screen.NormalizeDialogText
// follows, so it rebuilds nothing that the client did not screen, and the keeper's outgoing texts
// of the made-up credential's dialogs are stored, put on the record and quoted to the lead without
// the credential.
func TestDialogTextFollowsTheSharedTable(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "testdata", "dialog-text.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Credential string `json:"credential"`
		Normalize  []struct{ Name, Text, Want string }
		Screened   []struct{ Name, Dialog, Outgoing string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, c := range table.Normalize {
		if got := normalizeDialogText(c.Text); got != c.Want {
			t.Errorf("%s: normalized to %q, want %q.", c.Name, got, c.Want)
		}
	}
	// The server's rules would rebuild the credential that a mark divides: the client must screen
	// after them.
	if !strings.Contains(normalizeDialogText(table.Screened[0].Dialog), table.Credential) {
		t.Fatal("The shared table's divided credential is not rebuilt by the server's rules.")
	}

	f, _, native, start := newChangedInteractiveAgent(t)
	f.caughtUp(t, native, true)
	for _, c := range table.Screened {
		reportDialog(t, f, native, start, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING, "")
		reportDialog(t, f, native, start, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING, c.Outgoing)
		storetest.Exec(t, f.observer, "UPDATE agents SET terminal_waiting_since = terminal_waiting_since - interval '1 minute' WHERE id = $1", native.agent)
		if _, err := f.service.confirmDialogs(t.Context(), "", nil); err != nil {
			t.Fatal(err)
		}
		stored := f.storedDialog(t, native.agent)
		record := f.dialogRecord(t, native.agent).GetTerminalDialog()
		if stored.text == nil || !stored.shown || record == "" {
			t.Fatalf("%s: the dialog %+v was not stored and shown.", c.Name, stored)
		}
		preview := dialogWaitText(*stored.text)
		for _, text := range []string{*stored.text, record, preview} {
			if strings.Contains(text, table.Credential) || strings.Contains(strings.ReplaceAll(text, " · ", ""), table.Credential) {
				t.Errorf("%s: the server shows %q with the credential.", c.Name, text)
			}
		}
	}
}
