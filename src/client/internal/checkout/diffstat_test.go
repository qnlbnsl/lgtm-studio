package checkout

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestDiffStatCountsAgainstTheMergeBase checks GitDiffStat (stage 2, part 9, sprint F): the files,
// added and deleted lines of the head against its merge base with the base, so that a change of the
// base after the fork does not count, and an unknown ref is NOT_FOUND.
func TestDiffStatCountsAgainstTheMergeBase(t *testing.T) {
	isolateGlobalGitConfig(t)
	dir := t.TempDir()
	run := func(args ...string) string {
		out, err := gitOutput(context.Background(), findGit(), dir, nil,
			append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	write("a.txt", "one\ntwo\nthree\n")
	write("b.bin", "\x00\x01")
	run("add", "-A")
	run("commit", "-qm", "base")
	run("checkout", "-qb", "feature")
	write("a.txt", "one\nTWO\nthree\nfour\n")
	write("b.bin", "\x00\x02")
	write("c.txt", "new\n")
	run("add", "-A")
	run("commit", "-qm", "feature")
	run("checkout", "-q", "main")
	write("d.txt", "only on main\n")
	run("add", "-A")
	run("commit", "-qm", "main moves on")
	opened := &Checkout{Path: dir, git: findGit()}
	stat, err := opened.DiffStat(context.Background(), &linkv1.GitDiffStat{BaseRef: "main", HeadRef: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	if stat.GetFiles() != 3 || stat.GetAdded() != 3 || stat.GetDeleted() != 1 {
		t.Errorf("stat = %v, want 3 files, 3 added, 1 deleted", stat)
	}
	_, err = opened.DiffStat(context.Background(), &linkv1.GitDiffStat{BaseRef: "main", HeadRef: "--output=x"})
	if refusal := AsCallError(err); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Errorf("an option as a ref = %v, want NOT_FOUND", err)
	}
}
