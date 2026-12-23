package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
)

// dialogTable is the shared table of src/contracts/testdata/dialog-text.json, which the server's
// tests read as well.
type dialogTable struct {
	Credential string `json:"credential"`
	Normalize  []struct {
		Name, Text, Want string
	} `json:"normalize"`
	Screened []struct {
		Name, Dialog, Outgoing string
	} `json:"screened"`
}

func readDialogTable(t *testing.T) dialogTable {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "testdata", "dialog-text.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table dialogTable
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	return table
}

// TestDialogTextFollowsTheServersRules checks review round 2, finding 1, of issue 1931: the keeper
// normalizes a dialog's text by the server's rules, from the shared table, and screens the
// normalized text and its rebuilt rows. A made-up credential divided by a formatting mark is
// masked, and one wrapped with a continuation marker withholds the dialog.
func TestDialogTextFollowsTheServersRules(t *testing.T) {
	t.Parallel()
	table := readDialogTable(t)
	for _, c := range table.Normalize {
		if got := screen.NormalizeDialogText(c.Text); got != c.Want {
			t.Errorf("%s: normalized to %q, want %q.", c.Name, got, c.Want)
		}
	}
	filter := &keeperFilter{}
	filter.add([][]byte{[]byte(table.Credential)})
	display := filter.outputFilter().Display
	for _, c := range table.Screened {
		got := screenDialog(display, c.Dialog)
		if got != c.Outgoing {
			t.Errorf("%s: the keeper sends %q, want %q.", c.Name, got, c.Outgoing)
		}
		if rebuilt := joinDialogRows(screen.NormalizeDialogText(got), true, true); strings.Contains(rebuilt, table.Credential) {
			t.Errorf("%s: the keeper's text %q holds the credential.", c.Name, got)
		}
	}
}
