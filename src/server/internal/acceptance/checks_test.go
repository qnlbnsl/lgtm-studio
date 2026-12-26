package acceptance

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestChecklist(t *testing.T) {
	t.Parallel()
	text := "Capture every state.\n- [screen:settings] Preferences open\n  including long names\n- [screen:search] Search empty state"
	checks := Checks("sprint/1", text, "")
	if len(checks) != 2 || Tag(checks[0], "screen") != "settings" || !strings.Contains(checks[0].ExpectedResult, "including long names") || Tag(checks[1], "screen") != "search" {
		t.Fatal(checks)
	}
	one := checks[0].Id + ": opened the dialog"
	two := checks[1].Id + ": validated zero results"
	stale := "0123456789abcdef-1: opened the dialog"
	for _, bad := range []string{"", one, one + "\n" + one, one + "\n" + two + "\n" + one, one + "\n" + two + "\n" + stale,
		one + "\n" + two + "\n- **" + stale, one + "\n" + checks[1].Id + ": <evidence>", one + "\n" + checks[1].Id + ":\nvalidated zero results"} {
		if Evidence(checks, bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if err := Evidence(checks, two+"\n"+one); err != nil {
		t.Fatal(err)
	}
	if err := Evidence(checks, "Verdict: pass\n\n# Checks\n"+one+"\n  It kept long names.\n1. `"+checks[1].Id+"`: validated zero results\nextra: a note"); err != nil {
		t.Fatal(err)
	}
	if checks[0].Evidence != "opened the dialog" || checks[1].Evidence != "validated zero results" {
		t.Fatal(checks)
	}
	Set(checks, "verified", "reviewer", "a")
	raw, _ := json.Marshal(checks)
	if !Restore(Checks("sprint/1", text, ""), string(raw)) || Restore(Checks("sprint/2", text, ""), string(raw)) || Restore(Checks("sprint/1", text+" changes", ""), string(raw)) {
		t.Fatal("incorrect scope binding")
	}
	if c := Checks("sprint/1", "No screens or design files.", ""); len(c) != 1 || Tag(c[0], "screens") != "" {
		t.Fatal(c)
	}
	var many strings.Builder
	for i := range 100 {
		fmt.Fprintf(&many, "- Screen %d\n", i)
	}
	hundred := Checks("s", many.String(), "")
	if n := len(hundred); n != 100 {
		t.Fatalf("lost checks, got %d", n)
	}
	if err := Evidence(hundred, "Verdict: pass"); err == nil || len(err.Error()) > maxProblemBytes || !strings.Contains(err.Error(), " more") {
		t.Fatalf("The refusal of 100 missing checks is %v", err)
	}
}
