package serve

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

// startActions serves one stream with the logs of the action runs, a screen that masks the word
// SECRET, and a worktree of an agent with one commit past its main checkout.
func startActions(t *testing.T) (*fakeStream, string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(base, "workspace")
	main := filepath.Join(workspace, "repo")
	worktree := filepath.Join(workspace, "worktrees", "agent")
	logs := filepath.Join(base, "logs")
	git := func(dir string, args ...string) {
		cmd := exec.Command("git", append([]string{"-c", "user.name=O", "-c", "user.email=o@example.com"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(testgit.Env(), "HOME="+base)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	git(main, "init", "-q", "-b", "main")
	git(main, "commit", "-q", "--allow-empty", "-m", "first")
	git(main, "worktree", "add", "-q", "-b", "lead", worktree)
	folder := filepath.Join(worktree, ".github", "workflows")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "name: Check\non: push\njobs:\n  check:\n    steps:\n      - run: echo SECRET\n"
	if err := os.WriteFile(filepath.Join(folder, "check.yml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	git(worktree, "add", "-A")
	git(worktree, "commit", "-q", "-m", "check")
	screen := func(text []byte) ([]byte, error) { return bytes.ReplaceAll(text, []byte("SECRET"), []byte("***")), nil }
	server := New(Options{Locator: checkout.Locator{Workspace: workspace}, Idle: 5 * time.Second, Screen: screen, ActionLogs: logs})
	stream := newFakeStream()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(ctx, stream)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	if stream.next(t).GetOpen() == nil {
		t.Fatal("the first frame is not ServeOpen")
	}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
	return stream, worktree, logs
}

// F1 and F2, the client's half on the stream: ListActions returns the screened action files of a
// checkout, ReadActionLog returns a part of a step's log after its facts, and GitDiffStat counts a
// branch against its base.
func TestActionCallsOnTheStream(t *testing.T) {
	t.Parallel()
	stream, worktree, logs := startActions(t)
	stream.call(&linkv1.MachineCall{CallId: callID(1), CheckoutPath: worktree, Kind: &linkv1.MachineCall_ListActions{ListActions: &linkv1.ListActions{}}})
	listed := stream.next(t).GetReply().GetListActions()
	if len(listed.GetActions()) != 1 {
		t.Fatalf("actions %v", listed)
	}
	step := listed.GetActions()[0].GetJobs()[0].GetSteps()[0]
	if step.GetRun() != "echo ***" || step.GetName() != "Run echo ***" {
		t.Errorf("step %v, want the screened command", step)
	}

	const run = "0b1c2d3e-4f50-4617-8899-aabbccddeeff"
	if err := os.MkdirAll(filepath.Join(logs, run), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, run, "0-1.log"), []byte("line one\nSECRET two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stream.call(&linkv1.MachineCall{CallId: callID(2), Kind: &linkv1.MachineCall_ReadActionLog{ReadActionLog: &linkv1.ReadActionLog{RunId: run, Job: 0, Step: 1, Offset: 9, Length: 100}}})
	info := stream.next(t).GetReply().GetReadActionLog()
	if info.GetSize() != 20 || info.GetKind() != linkv1.FileKind_FILE_KIND_TEXT {
		t.Fatalf("facts %v", info)
	}
	chunk := stream.next(t).GetBytes()
	if chunk.GetOffset() != 9 || string(chunk.GetData()) != "*** two\n" {
		t.Errorf("bytes %q at %d", chunk.GetData(), chunk.GetOffset())
	}
	if end := stream.next(t).GetEnd(); end == nil || end.GetError() != nil {
		t.Fatalf("end %v", end)
	}
	stream.call(&linkv1.MachineCall{CallId: callID(3), Kind: &linkv1.MachineCall_ReadActionLog{ReadActionLog: &linkv1.ReadActionLog{RunId: strings.Replace(run, "0b", "1b", 1)}}})
	if refusal := stream.next(t).GetReply().GetError(); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Errorf("a gone log: %v", refusal)
	}

	stream.call(&linkv1.MachineCall{CallId: callID(4), CheckoutPath: worktree, Kind: &linkv1.MachineCall_GitDiffStat{GitDiffStat: &linkv1.GitDiffStat{BaseRef: "main", HeadRef: "lead"}}})
	if stat := stream.next(t).GetReply().GetGitDiffStat(); stat.GetFiles() != 1 || stat.GetAdded() != 6 || stat.GetDeleted() != 0 {
		t.Errorf("stat %v", stat)
	}
}
