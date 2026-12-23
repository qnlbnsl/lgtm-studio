package link

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/statetest"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"
)

func TestCheckoutPushCommandReplaysBusyReceipt(t *testing.T) {
	// Serial. This case changes the process environment.
	workspace := t.TempDir()
	t.Setenv("HOME", workspace)
	t.Setenv("XDG_CONFIG_HOME", workspace)
	main := filepath.Join(workspace, "repo")
	path := filepath.Join(workspace, "worktrees", "agent")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = testgit.Env()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(workspace, "init", "-q", "-b", "main", main)
	git(main, "-c", "user.name=Owner", "-c", "user.email=owner@example.invalid", "-c", "commit.gpgSign=false",
		"commit", "-qm", "First commit.", "--allow-empty")
	git(main, "worktree", "add", "-qb", "lead", path)
	head := git(path, "rev-parse", "HEAD")
	git(main, "remote", "add", "upstream", main)
	git(main, "update-ref", "refs/remotes/upstream/main", head)
	git(path, "branch", "--set-upstream-to=upstream/main")
	db, err := statetest.Bolt(t, filepath.Join(t.TempDir(), "runner.db"), bolt.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Update(initializeStore); err != nil {
		t.Fatal(err)
	}
	options, err := withStoreDefaults(StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{db: db, opts: options, events: eventSnapshot{next: 1}, running: make(map[string]time.Time)}
	f := newCommandFixture(t, store, nil, nil, nil)
	f.handler.remoteLocator = &checkout.Locator{Workspace: workspace, StateDir: t.TempDir(),
		Busy: func(string) bool { return true }}
	f.handler.remoteTokens = func(context.Context, string, string) (*linkv1.GetPushTokenResponse, error) {
		t.Error("A busy checkout must be refused before requesting credentials.")
		return nil, nil
	}
	command := scanCommand(1, 1, tNow.Add(time.Minute))
	command.Action = &linkv1.Command_PushCheckout{PushCheckout: &linkv1.PushCheckout{
		FolderId: sprint5ID(25), OperationId: sprint5ID(26), ResolvedPath: path,
		Spec: &linkv1.GitRemoteSpec{ExpectedBranch: "lead", ExpectedHead: head,
			Upstream: &linkv1.GitUpstream{Remote: "upstream", Ref: "refs/heads/main"}},
	}}
	requireContinues(t, f, command)
	select {
	case completion := <-f.handler.runnerCompletions():
		if err := f.handler.finishRunner(t.Context(), completion); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("The worktree push command did not complete.")
	}
	want := &linkv1.PushBranchResult{GitRemote: &linkv1.GitRemoteResult{State: checkout.RemoteBusy, Head: &head}}
	check := func(attempt uint32) {
		t.Helper()
		select {
		case reply := <-f.replies:
			if reply.result.GetAttempt() != attempt || reply.result.GetOutcome() != outcomeFailed ||
				!proto.Equal(reply.result.GetPushBranch(), want) {
				t.Fatalf("Attempt %d returned %v.", attempt, reply.result)
			}
		default:
			t.Fatal("The push did not return a durable receipt.")
		}
	}
	check(1)
	f.connect()
	requireContinues(t, f, attemptCommand(command, 2))
	check(2)
}
