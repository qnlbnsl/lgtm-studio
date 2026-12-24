package projectfolder

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func TestNameNamesOnlyAProject(t *testing.T) {
	const id = "0f8b8f0e-4c8e-4d5e-9a55-0123456789ab"
	if got, ok := Project(Name(id)); !ok || got != id {
		t.Fatalf("the name leads to %q, %t", got, ok)
	}
	for _, value := range []string{"", id, "/srv/code", prefix, prefix + "../x", prefix + id + "/x"} {
		if _, ok := Project(value); ok {
			t.Errorf("%q names a project", value)
		}
	}
}

// TestFirstCommitIsTheOneThatGitNames compares the name with the one that Git gives the same body.
func TestFirstCommitIsTheOneThatGitNames(t *testing.T) {
	body, name := FirstCommit()
	cmd := exec.Command("git", "hash-object", "-t", "commit", "--stdin")
	cmd.Stdin = bytes.NewReader(body)
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != name {
		t.Fatalf("Git names the commit %q, and the server %q: %v", out, name, err)
	}
}
