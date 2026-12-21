package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

// TestPermissionDialogKeepsARegisteredSecret checks the screen rules of the pinned program together
// with the keeper's screening of a dialog's text (issues 1913 and 1931). The recorded permission
// dialog of the program is drawn with a made-up registered secret in the folder of its second
// option. The rules read the screen as waiting with the dialog's text, and the text that the keeper
// would report holds the secret neither when the program wrapped it over two rows nor when a
// zero-width formatting mark divides it.
func TestPermissionDialogKeepsARegisteredSecret(t *testing.T) {
	t.Parallel()
	const secret = "fixture-credential-7Q3xK9mZ2p"
	const option = "   2. Yes, and always allow access to /checkout from this project"
	data, err := os.ReadFile(filepath.Join("..", "screen", "testdata", "permission-proceed.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recorded string
	if err := json.Unmarshal(data, &recorded); err != nil {
		t.Fatal(err)
	}
	if strings.Count(recorded, option) != 1 {
		t.Fatal("The recording of the permission dialog has no second option to change.")
	}
	filter := &keeperFilter{}
	filter.add([][]byte{[]byte(secret)})
	display := filter.outputFilter().Display
	half := len(secret) / 2
	folder := "/checkout/" + strings.Repeat("d", 120-len("   2. Yes, and always allow access to /checkout/")-half)

	for _, tc := range []struct {
		name, option string
		withheld     bool
	}{
		{name: "split over two rows by the program", withheld: true,
			option: "   2. Yes, and always allow access to " + folder + secret[:half] + "\r\n      " + secret[half:] + " from this project"},
		{name: "split over two rows by the terminal", withheld: true,
			option: "   2. Yes, and always allow access to " + folder + secret + " from this project"},
		{name: "split by a zero-width mark",
			option: "   2. Yes, and always allow access to /checkout/" + secret[:half] + "​" + secret[half:] + " from this project"},
		{name: "split by a left-to-right mark",
			option: "   2. Yes, and always allow access to /checkout/" + secret[:half] + "‎" + secret[half:] + " from this project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := screen.New(120, 40)
			s.Feed([]byte(strings.Replace(recorded, option, tc.option, 1)))
			seen := screen.ForHarness("claude").Read(s)
			if seen.State != screen.Waiting || !strings.Contains(seen.Dialog, "Do you want to proceed?") {
				t.Fatalf("The rules read %+v, want the permission dialog as waiting.", seen)
			}
			if !strings.Contains(seen.Dialog, secret[:half]) || !strings.Contains(seen.Dialog, secret[half:]) || strings.Contains(seen.Dialog, secret) {
				t.Fatalf("The drawn dialog %q does not hold the secret in two parts.", seen.Dialog)
			}
			// The two steps of reportScreen for a dialog's text.
			got := screenDialog(display, screen.NormalizeDialogText(seen.Dialog))
			if tc.withheld && got != keeperRedacted {
				t.Fatalf("The keeper reports %q, want the dialog withheld.", got)
			}
			if !tc.withheld && (!strings.Contains(got, "Do you want to proceed?") || !strings.Contains(got, "/checkout/[redacted] from this project")) {
				t.Fatalf("The keeper reports %q, want the secret masked in its place.", got)
			}
			for _, drop := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
				if rebuilt := joinDialogRows(screen.NormalizeDialogText(got), drop[0], drop[1]); strings.Contains(rebuilt, secret) {
					t.Fatalf("The keeper's text %q holds the secret.", got)
				}
			}
			if strings.Contains(got, secret[:half]) || strings.Contains(got, secret[half:]) {
				t.Fatalf("The keeper's text %q holds a part of the secret.", got)
			}
		})
	}
}
