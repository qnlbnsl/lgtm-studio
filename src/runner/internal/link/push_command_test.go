package link

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/statetest"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type machinePushCredential struct {
	requested chan string
	reply     *linkv1.GetPushTokenResponse
}

func (p machinePushCredential) GetPushToken(_ context.Context, id string) (*linkv1.GetPushTokenResponse, error) {
	p.requested <- id
	return p.reply, nil
}

func TestPushCommandReplaysTheRecordedResult(t *testing.T) {
	// Serial. This case changes the process environment.
	testPushCommand(t, 0, false, outcomeDone, linkv1.PushFailureReason_PUSH_FAILURE_REASON_UNSPECIFIED, "")
}

func TestPushCommandReplaysTypedFailures(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Run("AppUnauthorized", func(t *testing.T) {
		// Serial. This case changes the process environment.
		testPushCommand(t, http.StatusUnauthorized, false, outcomeFailed,
			linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED, "GitHub refused the App of Octo.")
	})
	t.Run("AppNotFound", func(t *testing.T) {
		// Serial. This case changes the process environment.
		testPushCommand(t, http.StatusNotFound, false, outcomeFailed,
			linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED, "GitHub refused the App of Octo.")
	})
	t.Run("Signing", func(t *testing.T) {
		// Serial. This case changes the process environment.
		testPushCommand(t, 0, true, outcomeFailed, linkv1.PushFailureReason_PUSH_FAILURE_REASON_SIGNING_NEEDS_UNLOCK,
			"Signing needs the key unlocked on Test machine.")
	})
}

func testPushCommand(t *testing.T, status int, signing bool, outcome linkv1.CommandOutcome, reason linkv1.PushFailureReason, failure string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	checkout, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	remote := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = testgit.Env()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(remote, "init", "--bare")
	git(checkout, "init", "-b", "main")
	git(checkout, "remote", "add", "origin", remote)
	git(checkout, "-c", "user.name=Owner", "-c", "user.email=owner@example.test", "commit", "--allow-empty", "-m", "first")
	first := git(checkout, "rev-parse", "HEAD")
	credential := &linkv1.GetPushTokenResponse{MachineCredentials: true, PushPath: linkv1.PushPath_PUSH_PATH_GIT}
	if status != 0 {
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/Octo/shop" && r.Header.Get("Authorization") == "Bearer installation-credential" {
				w.WriteHeader(status)
				return
			}
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(provider.Close)
		git(checkout, "remote", "set-url", "origin", "https://github.com/Octo/shop.git")
		credential = &linkv1.GetPushTokenResponse{ApiBase: provider.URL, Repository: "Octo/shop",
			Token: "installation-credential", PushPath: linkv1.PushPath_PUSH_PATH_GITHUB_API,
			ExpiresAt: timestamppb.New(time.Now().Add(time.Hour))}
	}
	if signing {
		git(checkout, "config", "commit.gpgSign", "true")
		git(checkout, "config", "gpg.program", "false")
	}

	// The store's parent-ownership gate is tested separately. This fixture exercises the command
	// and its durable receipt against an isolated database even in a user namespace.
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
	f.handler.state.Name = "Test machine"
	credentials := machinePushCredential{requested: make(chan string, 2), reply: credential}
	f.handler.pushTokens = credentials
	folderID := sprint5ID(25)
	command := scanCommand(1, 1, tNow.Add(time.Minute))
	command.Action = &linkv1.Command_PushBranch{PushBranch: &linkv1.PushBranch{
		FolderId: folderID, Branch: "main", RemoteBranch: "topic", ResolvedPath: checkout, FirstCommit: &first,
		FolderTarget: attachedForTest(&first),
	}}

	requireContinues(t, f, command)
	select {
	case completion := <-f.handler.runnerCompletions():
		if err := f.handler.finishRunner(t.Context(), completion); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("The push command did not complete.")
	}
	select {
	case requested := <-credentials.requested:
		if requested != folderID {
			t.Fatalf("The credentials were requested for %q, want %q.", requested, folderID)
		}
	default:
		t.Fatal("The push did not ask for credentials.")
	}
	want := &linkv1.PushBranchResult{Failure: failure, FailureReason: reason}
	if outcome == outcomeDone {
		// A plain Git push publishes the local head unchanged, so the remote and the local commit are the same.
		want.RemoteCommit, want.LocalCommit = first, first
	}
	select {
	case reply := <-f.replies:
		if reply.result.GetOutcome() != outcome || !proto.Equal(reply.result.GetPushBranch(), want) {
			t.Fatalf("The first attempt returned %v, want %v.", reply.result, want)
		}
	default:
		t.Fatal("The push did not reply.")
	}

	f.connect()
	requireContinues(t, f, attemptCommand(command, 2))
	select {
	case reply := <-f.replies:
		if reply.result.GetAttempt() != 2 || reply.result.GetOutcome() != outcome ||
			!proto.Equal(reply.result.GetPushBranch(), want) {
			t.Fatalf("The later attempt returned %v.", reply.result)
		}
	default:
		t.Fatal("The later attempt did not replay the recorded result.")
	}
	if len(credentials.requested) != 0 || len(f.handler.work) != 0 {
		t.Fatal("The later attempt started another push.")
	}
}
