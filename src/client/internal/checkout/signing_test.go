package checkout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestConfiguredSignerFailsClearlyAndBotCommitStaysUnsigned(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	broken := filepath.Join(f.outside, "locked-signer")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	run(t, f.worktree, "config", "commit.gpgSign", "true")
	run(t, f.worktree, "config", "gpg.program", broken)

	c := f.open(t, f.worktree)
	write(t, filepath.Join(f.worktree, "README.md"), "a changed file\n")
	run(t, f.worktree, "add", "README.md")
	_, err := c.Commit(t.Context(), &linkv1.GitCommit{Message: "owner's change"})
	if err == nil || !strings.HasPrefix(err.Error(), "Signing needs the key unlocked on ") {
		t.Fatalf("The locked signer returned %v.", err)
	}
	bot := &linkv1.GitIdentity{Name: "example[bot]", Email: "13+example[bot]@users.noreply.github.com"}
	result, err := c.Commit(t.Context(), &linkv1.GitCommit{Message: "bot's change", Identity: bot})
	if err != nil {
		t.Fatal(err)
	}
	commit := run(t, f.worktree, "cat-file", "commit", result.GetCommit())
	if strings.Contains(commit, "\ngpgsig ") || !strings.Contains(commit, "author example[bot] <"+bot.Email+">") {
		t.Fatal("The bot commit did not use its unsigned identity.")
	}
}
