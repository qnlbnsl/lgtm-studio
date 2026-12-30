package publish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestMain(m *testing.M) {
	os.Exit(testgit.WithEmptyHome(m.Run))
}

func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = testgit.Env()
	if date, ok := os.LookupEnv("GIT_AUTHOR_DATE"); ok {
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+date)
	}
	if date, ok := os.LookupEnv("GIT_COMMITTER_DATE"); ok {
		cmd.Env = append(cmd.Env, "GIT_COMMITTER_DATE="+date)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func pushFixture(t *testing.T) (string, string) {
	t.Helper()
	checkout := t.TempDir()
	remote := t.TempDir()
	fixtureGit(t, remote, "init", "--bare")
	fixtureGit(t, checkout, "init", "-b", "main")
	fixtureGit(t, checkout, "config", "user.name", "A Committer")
	fixtureGit(t, checkout, "config", "user.email", "committer@example.test")
	fixtureGit(t, checkout, "remote", "add", "origin", remote)
	fixtureGit(t, checkout, "commit", "--allow-empty", "-m", "initial")
	return checkout, remote
}

func TestMachinePushAndNonFastForward(t *testing.T) {
	t.Parallel()
	checkout, remote := pushFixture(t)
	request := &linkv1.PushBranch{Branch: "main", RemoteBranch: "topic"}
	credentials := &linkv1.GetPushTokenResponse{MachineCredentials: true}
	head := fixtureGit(t, checkout, "rev-parse", "HEAD")
	result, err := Push(t.Context(), checkout, request, credentials, "test machine", "")
	if err != nil || result.GetRemoteCommit() != head || result.GetPublished() != 0 {
		t.Fatalf("The machine push returned %v, %v.", result, err)
	}
	if got := fixtureGit(t, remote, "rev-parse", "refs/heads/topic"); got != head {
		t.Fatalf("The remote tip is %s, want %s.", got, head)
	}
	fixtureGit(t, checkout, "checkout", "--orphan", "other")
	fixtureGit(t, checkout, "commit", "--allow-empty", "-m", "other root")
	request.Branch = "other"
	_, err = Push(t.Context(), checkout, request, credentials, "test machine", "")
	if err == nil || err.Error() != "The remote branch moved." {
		t.Fatalf("A non-fast-forward push returned %v.", err)
	}
	if got := fixtureGit(t, remote, "rev-parse", "refs/heads/topic"); got != head {
		t.Fatalf("The rejected push moved the remote to %s.", got)
	}
}

func TestConfiguredSSHSigningAndPublishedMapping(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Setenv("GIT_AUTHOR_DATE", "2002-03-04T05:06:07-06:00")
	t.Setenv("GIT_COMMITTER_DATE", "2003-04-05T06:07:08+02:00")
	checkout, remote := pushFixture(t)
	key := filepath.Join(t.TempDir(), "signing-key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("Create the signing key: %v\n%s", err, out)
	}
	fixtureGit(t, checkout, "config", "gpg.format", "ssh")
	fixtureGit(t, checkout, "config", "user.signingKey", key)
	fixtureGit(t, checkout, "config", "commit.gpgSign", "true")
	request := &linkv1.PushBranch{Branch: "main", RemoteBranch: "main"}
	credentials := &linkv1.GetPushTokenResponse{MachineCredentials: true}
	local := fixtureGit(t, checkout, "rev-parse", "HEAD")
	first, err := Push(t.Context(), checkout, request, credentials, "test machine", "")
	if err != nil || first.GetPublished() != 1 || first.GetRemoteCommit() == local {
		t.Fatalf("The signed push returned %v, %v.", first, err)
	}
	copied := first.GetRemoteCommit()
	signed := fixtureGit(t, remote, "cat-file", "commit", copied)
	if !strings.Contains(signed, "gpgsig -----BEGIN SSH SIGNATURE-----") {
		t.Fatal("The remote commit has no SSH signature.")
	}
	format := "--format=%T%n%an%n%ae%n%aI%n%cn%n%ce%n%cI%n%B"
	if fixtureGit(t, checkout, "show", "-s", format, local) != fixtureGit(t, remote, "show", "-s", format, copied) {
		t.Fatal("Signing changed the commit's tree, identity, dates, or message.")
	}
	if got := fixtureGit(t, checkout, "rev-parse", "refs/lgtm/published/"+local); got != copied {
		t.Fatalf("The published reference points at %s, want %s.", got, copied)
	}
	second, err := Push(t.Context(), checkout, request, credentials, "test machine", "")
	if err != nil || second.GetPublished() != 0 || second.GetRemoteCommit() != copied {
		t.Fatalf("The repeated push returned %v, %v.", second, err)
	}
}

func TestGitHubRateLimitWaitEndsThePush(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-push-token" {
			t.Error("The request did not use the installation token.")
		}
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	api, err := newGitHub(&linkv1.GetPushTokenResponse{
		ApiBase: server.URL, Repository: "owner/repo", Token: "test-push-token",
		ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)),
	})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	err = api.call(context.Background(), http.MethodPost, "/git/blobs", nil, nil)
	if err == nil || err.Error() != "GitHub's rate limit stopped the push." || time.Since(started) < time.Second {
		t.Fatalf("The rate-limited request ended after %s with %v.", time.Since(started), err)
	}
}

func TestGitHubRawChangesKeepModesAndDeletion(t *testing.T) {
	t.Parallel()
	checkout, _ := pushFixture(t)
	if err := os.WriteFile(filepath.Join(checkout, "remove"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, checkout, "add", "remove")
	fixtureGit(t, checkout, "commit", "-m", "before")
	before := fixtureGit(t, checkout, "rev-parse", "HEAD")
	fixtureGit(t, checkout, "rm", "remove")
	if err := os.Symlink("target", filepath.Join(checkout, "symlink")); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, checkout, "add", "symlink")
	fixtureGit(t, checkout, "commit", "-m", "after")
	after := fixtureGit(t, checkout, "rev-parse", "HEAD")
	repo := repository{dir: checkout, git: fixtureGitPath(t), env: testgit.Env()}
	entries, err := repo.changes(t.Context(), after, before)
	if err != nil || len(entries) != 2 || entries[0].Path != "remove" || entries[0].SHA != nil ||
		entries[1].Path != "symlink" || entries[1].Mode != "120000" || entries[1].Type != "blob" || entries[1].SHA == nil {
		t.Fatalf("The raw changes returned %#v, %v.", entries, err)
	}
}

func fixtureGitPath(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	return git
}

func TestGitHubGitPushUsesTheStandInAndBasicAuthorization(t *testing.T) {
	// Serial. This case changes the process environment.
	checkout, _ := pushFixture(t)
	fixtureGit(t, checkout, "remote", "set-url", "origin", "https://github.com/owner/repo.git")
	var delivered = make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/owner/repo.git/info/refs" {
			t.Errorf("Unexpected Git transport request to %q.", r.URL.Path)
		}
		if r.Header.Get("Authorization") == "" {
			// GitHub asks for a credential in this way, and Git then asks its credential helper.
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			http.Error(w, "credential needed", http.StatusUnauthorized)
			return
		}
		select {
		case delivered <- r.Header.Get("Authorization"):
		default:
		}
		http.Error(w, "stand-in refused the push", http.StatusForbidden)
	}))
	defer server.Close()
	t.Setenv("HTTPS_PROXY", server.URL)
	t.Setenv("https_proxy", server.URL)
	t.Setenv("NO_PROXY", "localhost,127.0.0.1,::1")
	t.Setenv("no_proxy", "localhost,127.0.0.1,::1")
	token := "test-push-token"
	request := &linkv1.PushBranch{Branch: "main", RemoteBranch: "topic"}
	credentials := &linkv1.GetPushTokenResponse{
		PushPath: linkv1.PushPath_PUSH_PATH_GIT, ApiBase: server.URL, Repository: "owner/repo", Token: token,
		ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)),
	}
	_, err := Push(t.Context(), checkout, request, credentials, "test machine", "")
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("The refused push returned %v.", err)
	}
	select {
	case got := <-delivered:
		if got != "Basic "+BasicSecret(token) {
			t.Fatal("The Git transport did not send the expected Basic authorization.")
		}
	default:
		t.Fatal("The push missed the stand-in.")
	}
}

func TestGitHubPublishesTheTreeAndMappedParents(t *testing.T) {
	t.Parallel()
	checkout, _ := pushFixture(t)
	parent := fixtureGit(t, checkout, "rev-parse", "HEAD")
	tree := fixtureGit(t, checkout, "rev-parse", "HEAD^{tree}")
	if err := os.Symlink("target", filepath.Join(checkout, "link")); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, checkout, "add", "link")
	fixtureGit(t, checkout, "commit", "-m", "add link")
	tip := fixtureGit(t, checkout, "rev-parse", "HEAD")
	tipTree := fixtureGit(t, checkout, "rev-parse", "HEAD^{tree}")
	blob := fixtureGit(t, checkout, "rev-parse", "HEAD:link")
	publishedParent, publishedTip := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, test := range []struct {
		name, tree, failure string
		verified            bool
	}{
		{"verified", tipTree, "", true},
		{"different tree", tree, "GitHub's tree differs from the local tree.", false},
		{"unverified", tipTree, "GitHub did not sign the commit: unsigned.", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Serial. The cases share the parent fixture (blob, checkout).
			requests := make(chan string, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-push-token" {
					t.Error("A publishing request used the wrong method or authorization.")
				}
				endpoint := strings.TrimPrefix(r.URL.Path, "/repos/owner/repo/git/")
				requests <- endpoint
				switch endpoint {
				case "blobs":
					if string(body["encoding"]) != `"base64"` || string(body["content"]) != `"dGFyZ2V0"` {
						t.Error("The symbolic link target was not sent as a base64 blob.")
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"sha": blob})
				case "trees":
					var entries []treeEntry
					if string(body["base_tree"]) != `"`+tree+`"` ||
						json.Unmarshal(body["tree"], &entries) != nil || len(entries) != 1 ||
						entries[0].Mode != "120000" || entries[0].SHA == nil || *entries[0].SHA != blob {
						t.Error("The tree did not contain the expected base and symbolic link.")
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"sha": test.tree})
				case "commits":
					if len(body) != 3 || string(body["message"]) != `"add link\n"` ||
						string(body["tree"]) != `"`+tipTree+`"` || string(body["parents"]) != `["`+publishedParent+`"]` {
						t.Error("The commit did not use only the tree, message, and published parent.")
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"sha": publishedTip, "verification": map[string]any{"verified": test.verified, "reason": "unsigned"},
					})
				default:
					t.Errorf("Unexpected publishing endpoint %q.", endpoint)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			api, err := newGitHub(&linkv1.GetPushTokenResponse{
				ApiBase: server.URL, Repository: "owner/repo", Token: "test-push-token",
				ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)),
			})
			if err != nil {
				t.Fatal(err)
			}
			repo := repository{dir: checkout, git: fixtureGitPath(t), env: testgit.Env()}
			got, err := repo.publishCommit(t.Context(), api, copies{known: map[string]string{parent: publishedParent}}, tip)
			if test.failure == "" {
				if err != nil || got != publishedTip {
					t.Fatalf("Publishing returned %q, %v.", got, err)
				}
			} else if err == nil || err.Error() != test.failure {
				t.Fatalf("Publishing returned %v, want %q.", err, test.failure)
			}
			want := 3
			if test.tree != tipTree {
				want = 2
			}
			if len(requests) != want {
				t.Fatalf("Publishing made %d requests, want %d.", len(requests), want)
			}
		})
	}
}

// TestScopedCredentialStaysOutOfTheEnvironment checks the decision of 2026-12-07: a token reaches
// only the Git command that reaches the remote, through a pipe, and never an argument, the
// environment or the remote's address.
func TestScopedCredentialStaysOutOfTheEnvironment(t *testing.T) {
	t.Parallel()
	checkout, _ := pushFixture(t)
	fixtureGit(t, checkout, "remote", "set-url", "origin", "https://github.com/owner/repo.git")
	const token = "ghu_scopedTokenForOnePush"
	credentials := &linkv1.GetPushTokenResponse{
		PushPath: linkv1.PushPath_PUSH_PATH_GIT, Repository: "owner/repo", Token: token,
		ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)),
	}
	repo := repository{dir: checkout, git: fixtureGitPath(t), env: environment()}
	admitted, err := repo.remote(t.Context(), credentials)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(admitted.destination, token) {
		t.Fatal("The remote's address holds the token.")
	}
	local := admitted.repo.gitCommand(t.Context(), "status")
	network, release, err := admitted.repo.networkCommand(t.Context(), "ls-remote", "--", admitted.destination)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, cmd := range []*exec.Cmd{local, network} {
		for _, value := range append(append([]string(nil), cmd.Args...), cmd.Env...) {
			if strings.Contains(value, token) || strings.Contains(value, BasicSecret(token)) {
				t.Fatalf("A Git command carries the token in %q.", value)
			}
		}
	}
	if len(local.ExtraFiles) != 0 || len(network.ExtraFiles) != 1 {
		t.Fatalf("The local command has %d lent descriptors and the network command %d.", len(local.ExtraFiles), len(network.ExtraFiles))
	}
}
