package link

import (
	"strings"
	"testing"
)

func TestProjectChatChangesValidation(t *testing.T) {
	t.Parallel()
	large := strings.Repeat("p", 4096)
	if !validProjectChatChanges(nil) || !validProjectChatChanges([]string{large, large}) {
		t.Fatal("The path validator refused a report within the byte limit.")
	}
	for _, paths := range [][]string{{"../private"}, {"/etc"}, {"nested/.git/HEAD"}, {""}, {large, large, "a"}, strings.Fields(strings.Repeat("a ", 257))} {
		if validProjectChatChanges(paths) {
			t.Fatal("The link accepted an invalid or oversized project change list.")
		}
	}
}
