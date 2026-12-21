package linktest

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A real client and server launch the scripted Codex twice, so this check needs the fixture build
// and can take longer than 20 seconds.
func TestCodexResumeRestoresManagedHome(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	session := codexTokensFor("studio")
	f.setAccepted(t, session.Access)
	machine := f.addCodexMachine(t, "Studio")
	owner := filepath.Join(machine.home, ".codex")
	original := folderDigest(t, owner)
	work := f.addCodexSignIn(t, "Work")
	f.signInWithDevice(t, work, machine, session)

	lead := machine.createCodexLead(t, "codex private home on resume")
	first, _ := machine.latestStart(t, lead, 0)
	f.idle(t, lead, "the first Codex start to finish")
	f.stop(t, lead)

	home := machine.agentHome(lead)
	for _, name := range []string{"AGENTS.md", "AGENTS.override.md"} {
		if err := os.Symlink(filepath.Join(owner, "AGENTS.md"), filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"config.toml", "skills"} {
		path := filepath.Join(home, name)
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(owner, name), path); err != nil {
			t.Fatal(err)
		}
	}

	f.resume(t, lead)
	next, _ := machine.latestStart(t, lead, 1)
	if next == first {
		t.Fatal("Resume did not launch a new start.")
	}
	seen := machine.seen(t, next)
	if seen.CodexHome != home || !seen.Accepted {
		t.Fatal("The resumed start did not use its existing managed home and selected sign-in.")
	}
	if seen.Instructions || seen.Skills || !slices.Equal(seen.Servers, []string{"lgtm"}) {
		t.Fatal("The resumed start loaded instructions, skills, or tool servers from the owner's home.")
	}
	if _, err := os.Lstat(filepath.Join(home, "AGENTS.override.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("The resumed start kept AGENTS.override.md: %v", err)
	}
	if folderDigest(t, owner) != original {
		t.Fatal("The owner's Codex folder changed.")
	}
}
