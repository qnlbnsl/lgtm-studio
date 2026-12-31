package checkout

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestInterruptedSetupReplacement(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"unstaged", "staged"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			run(t, f.worktree, "switch", "-c", importBranch)
			c := f.open(t, f.worktree)
			ctx := t.Context()
			source := run(t, f.worktree, "rev-parse", "HEAD")
			first, err := c.CommitSetup(ctx, &link.CommitSetup{Head: source, Summary: "Original", ImportBranch: importBranch})
			if err != nil {
				t.Fatal(err)
			}
			req := &link.CommitSetup{Head: first.Commit, Summary: "Replacement", ImportBranch: importBranch, PreviousSetupSource: source}
			interrupted, cancel := context.WithCancel(ctx)
			defer cancel()
			c.between = func(step string) {
				if step == "exchange" {
					cancel()
				}
			}
			if _, err := c.CommitSetup(interrupted, req); err == nil || interrupted.Err() == nil || run(t, f.worktree, "rev-parse", "HEAD") != first.Commit {
				t.Fatal("did not interrupt before the commit")
			}
			c = f.open(t, f.worktree)
			file := filepath.Join(f.worktree, setupPath)
			read := func() []byte {
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			pending := read()
			if !bytes.Contains(pending, []byte("Replacement")) {
				t.Fatal("replacement is missing")
			}
			refused := func() {
				t.Helper()
				before := read()
				if _, err := c.CommitSetup(ctx, req); err == nil || !bytes.Equal(before, read()) || run(t, f.worktree, "rev-parse", "HEAD") != first.Commit {
					t.Fatal("changed an unrelated edit")
				}
			}
			write(t, file, "my edit")
			refused()
			run(t, f.worktree, "add", setupPath)
			write(t, file, string(pending))
			refused()
			if run(t, f.worktree, "show", ":"+setupPath) != "my edit" {
				t.Fatal("lost staged edit")
			}
			run(t, f.worktree, "restore", "--staged", "--", setupPath)
			if state == "staged" {
				run(t, f.worktree, "add", setupPath)
			}
			write(t, filepath.Join(f.worktree, "extra"), "my edit")
			refused()
			if err := os.Remove(filepath.Join(f.worktree, "extra")); err != nil {
				t.Fatal(err)
			}
			saved, err := c.CommitSetup(ctx, req)
			if err != nil {
				t.Fatal("retry after interruption", err)
			}
			if !bytes.Equal(pending, read()) || run(t, f.worktree, "status", "--porcelain") != "" || run(t, f.worktree, "rev-parse", saved.Commit+"^") != first.Commit {
				t.Fatal("retry did not commit the exact pending file")
			}
		})
	}
}

func TestInterruptedSetupCreation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	source := run(t, f.worktree, "rev-parse", "HEAD")
	req := &link.CommitSetup{Head: source, Summary: "Site", ImportBranch: "lead"}
	data, err := json.MarshalIndent(setupDocument{Version: 1, Source: source, Summary: req.Summary}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.worktree, setupPath), string(data)+"\n")
	saved, err := c.CommitSetup(t.Context(), req)
	if err != nil || !c.SetupCommit(t.Context(), saved.Commit, source) {
		t.Fatal("retry of untracked setup", err)
	}
}
