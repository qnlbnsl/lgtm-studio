package publish

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestCheckoutPushReconcilesLostReceivePackResponse(t *testing.T) {
	t.Parallel()
	t.Run("Git", func(t *testing.T) {
		t.Parallel()
		testCheckoutPushReconciliation(t, false)
	})
	t.Run("Signed", func(t *testing.T) {
		t.Parallel()
		testCheckoutPushReconciliation(t, true)
	})
}

func testCheckoutPushReconciliation(t *testing.T, signed bool) {
	t.Helper()
	main, seed := pushFixture(t)
	base := filepath.Dir(main)
	workspace := filepath.Join(base, "workspace")
	worktree := filepath.Join(workspace, "worktrees", "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b")
	remoteRoot := t.TempDir()
	remote := filepath.Join(remoteRoot, "owner", "repo.git")
	if err := os.MkdirAll(filepath.Dir(remote), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(seed, remote); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, remote, "config", "http.receivepack", "true")
	fixtureGit(t, main, "remote", "add", "upstream", remote)
	fixtureGit(t, main, "push", "upstream", "HEAD:refs/heads/topic")
	fixtureGit(t, main, "worktree", "add", "-b", "lead", worktree)
	fixtureGit(t, worktree, "branch", "--set-upstream-to=upstream/topic")
	fixtureGit(t, worktree, "commit", "--allow-empty", "-m", "advance")
	head := fixtureGit(t, worktree, "rev-parse", "HEAD")
	if signed {
		key := filepath.Join(t.TempDir(), "key")
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
			t.Fatalf("Create the signing key: %v\n%s", err, out)
		}
		fixtureGit(t, worktree, "config", "gpg.format", "ssh")
		fixtureGit(t, worktree, "config", "user.signingKey", key)
		fixtureGit(t, worktree, "config", "commit.gpgSign", "true")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Root: "/",
		Env: []string{"GIT_PROJECT_ROOT=" + remoteRoot, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=owner",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}}
	var writes atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic "+BasicSecret("test-token") {
			// GitHub asks for a credential in this way, and Git then asks its credential helper.
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			http.Error(w, "missing credential", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
			writes.Add(1)
			response := httptest.NewRecorder()
			backend.ServeHTTP(response, r)
			if response.Code != 200 {
				t.Errorf("The local Git backend returned %d.", response.Code)
			}
			http.Error(w, "response lost", http.StatusBadGateway)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer sink.Close()
	fixtureGit(t, worktree, "remote", "set-url", "upstream", "https://github.com/owner/repo.git")
	locator := checkout.Locator{Workspace: workspace, StateDir: t.TempDir()}
	req := &linkv1.PushCheckout{ResolvedPath: worktree, OperationId: "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5c",
		Spec: &linkv1.GitRemoteSpec{ExpectedBranch: "lead", ExpectedHead: head,
			Upstream: &linkv1.GitUpstream{Remote: "upstream", Ref: "refs/heads/topic"}}}
	credentials := &linkv1.GetPushTokenResponse{
		Token: "test-token", Repository: "other/repo", ApiBase: sink.URL,
		ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)), PushPath: linkv1.PushPath_PUSH_PATH_GIT,
	}
	get := func(context.Context) (*linkv1.GetPushTokenResponse, error) { return credentials, nil }
	if got := PushCheckout(t.Context(), locator, req, "test machine", get); got.GetGitRemote().GetState() != checkout.RemoteChanged || writes.Load() != 0 {
		t.Fatalf("The configured remote must match the credential. Got %v and %d writes.", got, writes.Load())
	}
	credentials.Repository = "owner/repo"
	if got := PushCheckout(t.Context(), locator, req, "test machine", get); got.GetGitRemote().GetState() != checkout.RemoteUnknown ||
		writes.Load() != 1 {
		t.Fatalf("The lost response must preserve an uncertain result for the accepted write. Got %v and %d writes.", got, writes.Load())
	}
	tip := fixtureGit(t, remote, "rev-parse", "refs/heads/topic")
	if signed == (tip == head) {
		t.Fatalf("The remote tip %s did not reflect the signing setting for local head %s.", tip, head)
	}
	got := ReconcileCheckoutPush(t.Context(), locator, req, get)
	if got.GetState() != checkout.RemoteSucceeded || got.GetHead() != tip || writes.Load() != 1 {
		t.Fatalf("Reconciliation must observe the published tip without another push. Got %v and %d writes.", got, writes.Load())
	}
	if signed && fixtureGit(t, worktree, "rev-parse", "refs/lgtm/published/"+head) != tip {
		t.Fatal("Reconciliation did not restore the signed commit mapping.")
	}
	if replay := PushCheckout(t.Context(), locator, req, "test machine", get); replay.GetGitRemote().GetState() != checkout.RemoteSucceeded || writes.Load() != 1 {
		t.Fatalf("Replaying a saved publication must leave the remote untouched. Got %v and %d writes.", replay, writes.Load())
	}

	req.OperationId = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5d"
	fixtureGit(t, remote, "update-ref", "-d", "refs/heads/topic")
	if got := PushCheckout(t.Context(), locator, req, "test machine", get); got.GetGitRemote().GetState() != checkout.RemoteNoUpstream || writes.Load() != 1 {
		t.Fatalf("The worktree publisher must refuse to create the missing upstream. Got %v and %d writes.", got, writes.Load())
	}
}

func TestPortableSetupOnlyPush(t *testing.T) {
	t.Parallel()
	for _, extra := range []bool{false, true} {
		main, seed := pushFixture(t)
		workspace := t.TempDir()
		repo := filepath.Join(workspace, "repo")
		if err := os.Rename(main, repo); err != nil {
			t.Fatal(err)
		}
		fixtureGit(t, repo, "push", "-u", "origin", "main")
		if extra {
			fixtureGit(t, repo, "commit", "--allow-empty", "-m", "unpublished")
		}
		locator := checkout.Locator{Workspace: workspace, StateDir: t.TempDir()}
		c, err := locator.Open(t.Context(), repo)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := c.CommitSetup(t.Context(), &linkv1.CommitSetup{Head: fixtureGit(t, repo, "rev-parse", "HEAD"), Summary: "Portable"})
		c.Close()
		if err != nil {
			t.Fatal(err)
		}
		req := &linkv1.PushCheckout{ResolvedPath: repo, OperationId: "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5e",
			Spec: &linkv1.GitRemoteSpec{ExpectedBranch: "main", ExpectedHead: reply.Commit, StudioSetup: true,
				Upstream: &linkv1.GitUpstream{Remote: "origin", Ref: "refs/heads/main"}}}
		get := func(context.Context) (*linkv1.GetPushTokenResponse, error) {
			return &linkv1.GetPushTokenResponse{MachineCredentials: true}, nil
		}
		got := PushCheckout(t.Context(), locator, req, "test machine", get)
		if extra && got.GetGitRemote().GetState() != checkout.RemoteProtected || !extra && got.GetGitRemote().GetState() != checkout.RemoteSucceeded {
			t.Fatalf("extra=%t: %v", extra, got)
		}
		if (fixtureGit(t, seed, "rev-parse", "refs/heads/main") == reply.Commit) == extra {
			t.Fatal("wrong remote head")
		}
	}
}
