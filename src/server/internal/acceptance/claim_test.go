package acceptance

import (
	"strings"
	"testing"
)

func TestReadClaim(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]Claim{
		"[test run=r1 result=passed] All 12 tests ran.":  {"test", "r1", "passed", "All 12 tests ran."},
		"[test run=r1, result=failed] All 12 tests ran.": {"test", "r1", "failed", "All 12 tests ran."},
		"[test] The admitted run covers it.":             {"test", "", "", "The admitted run covers it."},
		"[preview] The dialog fits.":                     {"preview", "", "", "The dialog fits."},
		"[picture width=1280] The dialog fits.":          {"picture", "", "", "The dialog fits."},
		"[reading] The value is saved.":                  {"reading", "", "", "The value is saved."},
		"The value is saved.":                            {"reading", "", "", "The value is saved."},
		// A slip in the form costs nothing, and the reviewer's words stay.
		"[test run=r1 result=green machine=m2] It ran.": {"test", "r1", "", "It ran."},
		"[test run=r1]": {"test", "r1", "", ""},
		"[preview]":     {"preview", "", "", ""},
		// Two values of one field state nothing.
		"[test result=failed result=passed] All 12 tests ran.": {"reading", "", "", "[test result=failed result=passed] All 12 tests ran."},
		"[test run=r1 run=r2] All 12 tests ran.":               {"reading", "", "", "[test run=r1 run=r2] All 12 tests ran."},
		"[test run=r1 result=failed, result=passed]":           {"test", "", "", ""},
		// A link, another tag and an unknown method belong to the text.
		"[test](test.go) covers both pages.":      {"reading", "", "", "[test](test.go) covers both pages."},
		"[components:standalone] Checked both.":   {"reading", "", "", "[components:standalone] Checked both."},
		"[testing] Checked both pages.":           {"reading", "", "", "[testing] Checked both pages."},
		"[test run=r1 The bracket never closes.":  {"reading", "", "", "[test run=r1 The bracket never closes."},
		"I read [test run=r1] in the board note.": {"reading", "", "", "I read [test run=r1] in the board note."},
	} {
		if got := ReadClaim(text); got != want {
			t.Errorf("%q gives %+v, want %+v", text, got, want)
		}
	}
	for text, vague := range map[string]bool{
		"[preview]": true, "[picture width=1280]": true, "[reading] Yes.": true, "[test result=passed]": true, "[test run=]": true,
		"[test result=failed result=passed]": true, "[preview] <evidence>": true,
		"[preview] [picture]": true, "[Preview], [Picture]": true, "[test] [suite:go] [preview] Yes.": true, "[picture] [test run=r1]": true,
		"[test run=r1] [test run=r1]": false, "[preview] 01936f1e-0000-7000-8000-00000000000a": false,
		"[test run=r1]": false, "[preview] The dialog fits.": false, "[test](test.go)": false,
	} {
		if Vague(text) != vague {
			t.Errorf("%q counts as evidence: %t", text, vague)
		}
	}
	for text, observed := range map[string]bool{
		"[test run=r1] [test run=r1]": false, "[preview] 01936F1E-0000-7000-8000-00000000000A": false, "[test run=r1] [picture]": false,
		"[test run=r1] The dialog fits.": true, "[components:standalone] Checked both.": true, "[test](test.go)": true,
	} {
		if Observed(text) != observed {
			t.Errorf("%q has an observation: %t", text, !observed)
		}
	}
	if !strings.Contains(Instructions(Checks("s", "- Open settings.", "")), MethodGuide) {
		t.Fatal("The brief does not tell how to name the method.")
	}
}
