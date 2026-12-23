package folders

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Tests of a clone into a parent folder that the person chose, and of a clone with a token, as the
// owner decided on 2026-12-07.

const demoLink = "https://git.example.invalid/team/demo.git"

func TestCloneIntoAParentFolder(t *testing.T) {
	// Serial. This case changes the process environment.
	f, repositories, state, source := cloneFixture(t)
	opts := CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state}
	parent := filepath.Join(f.home, "work")
	makeCheckoutDir(t, parent)

	for i, typed := range []string{parent, "~/work"} {
		name := []string{"absolute-parent", "parent-at-home"}[i]
		command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: demoLink, Name: name,
			ExpectedRoot: repositories, ParentFolder: &typed}
		facts, refusal, err := CloneRepository(t.Context(), repositories, command, opts)
		if err != nil || refusal != linkv1.CloneRefusal_CLONE_REFUSAL_UNSPECIFIED || facts == nil {
			t.Fatalf("%s: clone = %v, %s, %v; want facts", typed, facts, refusal, err)
		}
		path := filepath.Join(parent, name)
		if facts.GetResolvedPath() != path || facts.GetName() != name || facts.GetRemote() != demoLink {
			t.Fatalf("%s: facts = %v", typed, facts)
		}
		if f.gitCommand(t, path, "rev-parse", "HEAD") != f.gitCommand(t, source, "rev-parse", "HEAD") {
			t.Fatalf("%s: the clone does not hold the remote's commit", typed)
		}
	}
	if names := cloneEntries(t, repositories); len(names) != 0 {
		t.Fatalf("The repositories folder holds %q after clones into another parent.", names)
	}
	if names := cloneEntries(t, parent); !slices.Equal(names, []string{"absolute-parent", "parent-at-home"}) {
		t.Fatalf("The parent holds %q.", names)
	}
}

func TestCloneIntoAParentFolderRefusals(t *testing.T) {
	// Serial. This case changes the process environment.
	f, repositories, state, _ := cloneFixture(t)
	opts := CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state}
	parent := filepath.Join(f.base, "parent")
	makeCheckoutDir(t, parent)
	makeCheckoutDir(t, filepath.Join(parent, "taken"))
	file := filepath.Join(f.base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	readOnly := filepath.Join(f.base, "read-only")
	makeCheckoutDir(t, readOnly)
	if err := os.Chmod(readOnly, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })

	cases := []struct {
		label, parent, name string
		want                linkv1.CloneRefusal
	}{
		{"a parent that does not exist", filepath.Join(f.base, "absent"), "demo", linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_MISSING},
		{"a parent that is a file", file, "demo", linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_MISSING},
		{"a name that the parent holds", parent, "taken", linkv1.CloneRefusal_CLONE_REFUSAL_NAME_EXISTS},
		{"a relative parent", "parent", "demo", linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE},
		{"a name with a slash", parent, "a/b", linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE},
		{"an empty name", parent, "", linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE},
	}
	if os.Geteuid() != 0 {
		// The superuser can write to any folder.
		cases = append(cases, struct {
			label, parent, name string
			want                linkv1.CloneRefusal
		}{"a parent the user cannot write to", readOnly, "demo", linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE})
	}
	for _, tc := range cases {
		command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: demoLink, Name: tc.name,
			ExpectedRoot: repositories, ParentFolder: &tc.parent}
		facts, refusal, err := CloneRepository(t.Context(), repositories, command, opts)
		if err != nil || facts != nil || refusal != tc.want {
			t.Errorf("%s: clone = %v, %s, %v; want %s", tc.label, facts, refusal, err, tc.want)
		}
	}
	if names := cloneEntries(t, parent); !slices.Equal(names, []string{"taken"}) {
		t.Fatalf("The refusals left %q in the parent.", names)
	}
	if names := cloneEntries(t, readOnly); len(names) != 0 {
		t.Fatalf("The refusal left %q in the read-only parent.", names)
	}
}

// tokenGitServer serves root over Git's HTTP protocol, asks for a credential with 401 as GitHub does,
// and accepts only the Basic credential of token.
type tokenGitServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string
}

func newTokenGitServer(t *testing.T, f checkoutFixture, root, token string) *tokenGitServer {
	t.Helper()
	backend := &cgi.Handler{Path: f.git, Args: []string{"http-backend"}, Root: "/",
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(gitenv.TokenUser+":"+token))
	server := &tokenGitServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		server.mu.Lock()
		server.seen = append(server.seen, got)
		server.mu.Unlock()
		if got != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="fake"`)
			http.Error(w, "credential needed", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCloneOfAGitHubLinkUsesTheToken(t *testing.T) {
	// Serial. This case changes the process environment.
	const token = "ghu_cloneTokenOfThePersonsSignIn42"
	const link = "https://github.com/Owner/Repo.git"
	f, repositories, state, source := cloneFixture(t)
	// An existing home workspace may be readable and traversable by other users.
	if err := os.Chmod(repositories, 0o755); err != nil {
		t.Fatal(err)
	}
	served := filepath.Join(f.base, "served")
	if err := os.MkdirAll(filepath.Join(served, "Owner"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, f.base, "clone", "--quiet", "--bare", source, filepath.Join(served, "Owner", "Repo.git"))
	server := newTokenGitServer(t, f, served, token)

	asked := 0
	reply := &linkv1.GetPushTokenResponse{Token: token, ExpiresAt: timestamppb.New(time.Now().Add(time.Hour)),
		Repository: "owner/repo", ApiBase: server.URL, PushPath: linkv1.PushPath_PUSH_PATH_GIT}
	opts := CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state,
		Credentials: func(context.Context) (*linkv1.GetPushTokenResponse, error) { asked++; return reply, nil }}
	command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: link, Name: "repo", ExpectedRoot: repositories}
	facts, refusal, err := CloneRepository(t.Context(), repositories, command, opts)
	if err != nil || refusal != linkv1.CloneRefusal_CLONE_REFUSAL_UNSPECIFIED || facts == nil || asked != 1 {
		t.Fatalf("clone = %v, %s, %v after %d calls; want facts after one call", facts, refusal, err, asked)
	}
	path := filepath.Join(repositories, "repo")
	if facts.GetRemote() != link || f.gitCommand(t, path, "remote", "get-url", "origin") != link {
		t.Fatalf("The origin is %q, want the link %s.", facts.GetRemote(), link)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(gitenv.TokenUser+":"+token))
	server.mu.Lock()
	seen := slices.Contains(server.seen, want)
	server.mu.Unlock()
	if !seen {
		t.Fatal("The stand-in never received the token.")
	}
	// The token is nowhere in the clone's folder: not in its settings, its remote or its logs.
	err = filepath.WalkDir(path, func(file string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(file)
		if err == nil && strings.Contains(string(data), token) {
			t.Errorf("The file %s holds the token.", file)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCloneOfAGitHubLinkWithMachineCredentials(t *testing.T) {
	// Serial. This case changes the process environment.
	const link = "https://github.com/owner/demo.git"
	f, repositories, state, source := cloneFixture(t)
	// The machine's own settings lead the link to the local copy, as its own keys would reach GitHub.
	remote := filepath.Join(f.base, "remote.git")
	config := "[url \"" + remote + "\"]\n\tinsteadOf = " + link + "\n"
	useCheckoutHome(t, f)
	if err := os.WriteFile(filepath.Join(f.home, ".gitconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	for label, answer := range map[string]func(context.Context) (*linkv1.GetPushTokenResponse, error){
		"machine credentials": func(context.Context) (*linkv1.GetPushTokenResponse, error) {
			return &linkv1.GetPushTokenResponse{MachineCredentials: true}, nil
		},
		"a refused call": func(context.Context) (*linkv1.GetPushTokenResponse, error) { return nil, errors.New("refused") },
	} {
		name := strings.ReplaceAll(label, " ", "-")
		opts := CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state, Credentials: answer}
		command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: link, Name: name, ExpectedRoot: repositories}
		facts, refusal, err := CloneRepository(t.Context(), repositories, command, opts)
		if err != nil || facts == nil || refusal != linkv1.CloneRefusal_CLONE_REFUSAL_UNSPECIFIED {
			t.Fatalf("%s: clone = %v, %s, %v; want facts", label, facts, refusal, err)
		}
		if f.gitCommand(t, filepath.Join(repositories, name), "rev-parse", "HEAD") != f.gitCommand(t, source, "rev-parse", "HEAD") {
			t.Fatalf("%s: the clone does not hold the remote's commit", label)
		}
	}

	// A token for another repository is never used, and the clone is refused.
	opts := CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state,
		Credentials: func(context.Context) (*linkv1.GetPushTokenResponse, error) {
			return &linkv1.GetPushTokenResponse{Token: "t", ExpiresAt: timestamppb.New(time.Now().Add(time.Hour)), Repository: "other/repo"}, nil
		}}
	command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: link, Name: "mismatch", ExpectedRoot: repositories}
	if _, refusal, err := CloneRepository(t.Context(), repositories, command, opts); err != nil ||
		refusal != linkv1.CloneRefusal_CLONE_REFUSAL_CLONE_FAILED {
		t.Fatalf("a token for another repository: %s, %v; want CLONE_FAILED", refusal, err)
	}
}

func TestGitHubRepositoryOfALink(t *testing.T) {
	t.Parallel()
	for link, want := range map[string]string{
		"https://github.com/o/r.git":     "o/r",
		"https://GitHub.com/o/r":         "o/r",
		"git@github.com:o/r.git":         "o/r",
		"ssh://git@github.com/o/r.git":   "o/r",
		"https://gitlab.com/o/r.git":     "",
		"https://github.com/o":           "",
		"https://github.com/o/r/x.git":   "",
		"ssh://me@github.com/o/r.git":    "",
		"https://github.com.evil/o/r":    "",
		"https://github.com/../r.git":    "",
		"https://github.com:8443/o/r.go": "",
	} {
		got, ok := gitHubRepository(link)
		if got != want || ok != (want != "") {
			t.Errorf("gitHubRepository(%q) = %q, %t; want %q", link, got, ok, want)
		}
	}
}
