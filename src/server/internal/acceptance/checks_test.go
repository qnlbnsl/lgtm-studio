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
	for _, bad := range []string{"", one, one + "\n" + one, one + "\n" + two + "\nextra: wrong", one + "\n" + checks[1].Id + ": <evidence>"} {
		if Evidence(checks, bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if err := Evidence(checks, two+"\n"+one); err != nil {
		t.Fatal(err)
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
	if n := len(Checks("s", many.String(), "")); n != 100 {
		t.Fatalf("lost checks, got %d", n)
	}
}
