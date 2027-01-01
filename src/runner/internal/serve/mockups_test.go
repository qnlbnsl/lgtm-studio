package serve

import (
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

func TestResolveObjectsAtRecordedCommit(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = worktree
		cmd.Env = append(testgit.Env(), "HOME="+worktree)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	page := filepath.Join(worktree, "screen.html")
	if err := os.WriteFile(page, []byte("<h1>Recorded</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "--", "screen.html")
	git("-c", "user.name=Owner", "-c", "user.email=owner@example.com", "commit", "-qm", "Record a screen")
	commit := git("rev-parse", "HEAD")
	object := git("hash-object", "screen.html")
	if err := os.WriteFile(page, []byte("<h1>Edited</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := 0
	resolve := func(commit string, paths ...string) *linkv1.CallReply {
		t.Helper()
		id++
		stream.call(&linkv1.MachineCall{CallId: callID(id), CheckoutPath: worktree,
			Kind: &linkv1.MachineCall_ResolveObjects{ResolveObjects: &linkv1.ResolveObjects{Commit: commit, Paths: paths}}})
		return stream.next(t).GetReply()
	}
	id++
	stream.call(&linkv1.MachineCall{CallId: callID(id), CheckoutPath: worktree,
		Kind: &linkv1.MachineCall_ResolveObjects{ResolveObjects: &linkv1.ResolveObjects{
			Commit: commit, Paths: []string{"screen.html", "screen.html", "missing.html"},
			Declarations: []*linkv1.UiItem{{SourcePath: "screen.html", Name: "Recorded"}, {SourcePath: "screen.html", Name: "Edited"}, {SourcePath: "missing.html", Name: "Recorded"}},
		}}})
	if reply := stream.next(t).GetReply(); !slices.Equal(reply.GetResolveObjects().GetMatches(), []bool{true, false, false}) {
		t.Fatalf("source evidence must use the pinned checkout: %v", reply)
	}
	reply := resolve(commit, "absent\npage.html", "screen.html", "absent.html", "screen.html")
	if got, want := reply.GetResolveObjects().GetObjects(), []string{"", object, "", object}; !slices.Equal(got, want) {
		t.Fatalf("resolved %q, want %q; reply %v", got, want, reply)
	}
	if got := resolve(commit, ".git/config").GetError().GetKind(); got != linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE {
		t.Fatalf("the Git metadata path returned %s", got)
	}
	if got := resolve("HEAD", "screen.html").GetError().GetKind(); got != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Fatalf("a moving reference returned %s", got)
	}
	paths := make([]string, 601)
	for i := range paths {
		paths[i] = "screen.html"
	}
	if got := resolve(commit, paths...).GetError().GetKind(); got != linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE {
		t.Fatalf("601 paths returned %s", got)
	}
}

func TestStatFileReportsFactsOfMainCheckout(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	main := filepath.Join(filepath.Dir(filepath.Dir(worktree)), "repo")
	file := filepath.Join(main, "design.pen")
	content := []byte("{\"design\":true}")
	if err := os.WriteFile(file, content, 0o644); err != nil {
		t.Fatal(err)
	}
	modified := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(file, modified, modified); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(main, "metadata")
	if err := os.Symlink(".git/config", alias); err != nil {
		t.Fatal(err)
	}
	id := 0
	stat := func(path string) *linkv1.CallReply {
		t.Helper()
		id++
		stream.call(&linkv1.MachineCall{CallId: callID(id), CheckoutPath: main,
			Kind: &linkv1.MachineCall_StatFile{StatFile: &linkv1.StatFile{Path: path}}})
		return stream.next(t).GetReply()
	}
	reply := stat("design.pen")
	info := reply.GetStatFile()
	digest := sha256.Sum256(content)
	if info.GetSize() != uint64(len(content)) || !slices.Equal(info.GetSha256(), digest[:]) ||
		!info.GetModifiedAt().AsTime().Equal(modified) || !info.GetReadOnly() || info.GetKind() != linkv1.FileKind_FILE_KIND_TEXT {
		t.Fatalf("file facts %v; reply %v", info, reply)
	}
	if got := stat("missing.pen").GetError().GetKind(); got != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Fatalf("a missing file returned %s", got)
	}
	if got := stat("metadata").GetError().GetKind(); got != linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE {
		t.Fatalf("a link to Git metadata returned %s", got)
	}
}
