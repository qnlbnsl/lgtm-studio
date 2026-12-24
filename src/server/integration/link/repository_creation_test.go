package linktest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

type creationGitHub struct {
	mu            sync.Mutex
	repos         map[string]map[string]any
	posts, pushes int
	backend       http.Handler
	lose          string
}

func (g *creationGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.URL.Path, ".git/") {
		_, token, ok := r.BasicAuth()
		if !ok || token != s1RepoGitHubToken {
			w.Header().Set("WWW-Authenticate", "Basic")
			w.WriteHeader(401)
			return
		}
		g.mu.Lock()
		g.pushes++
		g.mu.Unlock()
		g.backend.ServeHTTP(w, r)
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+s1RepoGitHubToken {
		w.WriteHeader(401)
		return
	}
	reply := json.NewEncoder(w)
	switch r.URL.Path {
	case "/user":
		_ = reply.Encode(map[string]any{"login": "Octo", "id": 1})
	case "/user/repos", "/orgs/Team/repos":
		var body struct {
			Name, Description string
			Private           bool
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(400)
			return
		}
		owner := "Octo"
		if r.URL.Path == "/orgs/Team/repos" {
			owner = "Team"
		}
		slug := owner + "/" + body.Name
		g.posts++
		if g.repos[slug] != nil {
			w.WriteHeader(422)
			return
		}
		g.repos[slug] = map[string]any{"full_name": slug, "description": body.Description, "private": body.Private, "id": g.posts + 1, "permissions": map[string]bool{"push": body.Name != "denied"}}
		if g.lose == body.Name {
			w.WriteHeader(503)
			return
		}
		_ = reply.Encode(g.repos[slug])
	default:
		repo := g.repos[strings.TrimPrefix(r.URL.Path, "/repos/")]
		if repo == nil {
			w.WriteHeader(404)
			return
		}
		_ = reply.Encode(repo)
	}
}

func (g *creationGitHub) counts() (int, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.posts, g.pushes
}

func createReviewed(ctx context.Context, f *itemSevenFixture, key, name string, plan *webv1.RepositoryCreation, check, status bool) (*webv1.CreateRepositoryResponse, error) {
	req := connect.NewRequest(&webv1.CreateRepositoryRequest{RunnerId: f.id, Name: name, Setup: plan, CheckOnly: check, StatusOnly: status})
	req.Header().Set("Lgtm-Request-Key", key)
	res, err := f.projects.CreateRepository(ctx, req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestReviewedCreation(t *testing.T) {
	requirePostgres(t)
	root := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(root, "Team", "published.git")
	sprintSevenGit(t, root, "init", "--bare", remote)
	sprintSevenGit(t, remote, "config", "http.receivepack", "true")
	host := &creationGitHub{repos: map[string]map[string]any{"Team/taken": {"full_name": "Team/taken", "id": 1, "private": true}}, lose: "lost",
		backend: &cgi.Handler{Path: git, Args: []string{"http-backend"}, Root: "/", Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}}}
	api := httptest.NewServer(host)
	defer api.Close()
	f := newItemSevenFixture(t, itemSevenOptions{server: func(opts *servertest.Options) { opts.GitHubAPI = api.URL }})
	files := map[string]string{"main.py": "print('hello')\n", ".gitignore": "__pycache__/\n"}
	clean := &webv1.RepositoryCreation{ParentFolder: f.outside}
	starter := &webv1.RepositoryCreation{Files: files}
	create := func(key, name string, setup *webv1.RepositoryCreation) *webv1.CreateRepositoryResponse {
		t.Helper()
		res, err := createReviewed(t.Context(), f, key, name, setup, false, false)
		if err != nil || res.GetRepository().GetId() == "" || res.GetFolder().GetRunnerId() != f.id {
			t.Fatalf("%s failed: %v, folder=%v, push failed=%v", name, err, res.GetFolderCreated(), res.GetPublicationFailed())
		}
		return res
	}
	local := create(newPairedID(), "empty", clean)
	if local.Folder.ResolvedPath != filepath.Join(f.outside, "empty") || checkItemSevenUnbornMain(local.Folder.ResolvedPath) != nil || len(f.agentsSeen.all()) != 0 {
		t.Fatal("clean start used the wrong folder, wrote files or started an agent")
	}
	create(newPairedID(), "default", &webv1.RepositoryCreation{})
	create(newPairedID(), "starter", starter)
	for name, data := range files {
		got, err := os.ReadFile(filepath.Join(f.root, "starter", name))
		if err != nil || string(got) != data {
			t.Fatal("wrong starter", name)
		}
	}
	if _, err := createReviewed(t.Context(), f, newPairedID(), "race", clean, true, false); err != nil {
		t.Fatal(err)
	}
	hold := f.gate.hold(t, itemSevenRootRecheck, nil)
	call := beginItemSeven(t, func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return createReviewed(ctx, f, newPairedID(), "race", clean, false, false)
	})
	hold.wait(t)
	if err := os.Mkdir(filepath.Join(f.outside, "race"), 0700); err != nil {
		t.Fatal(err)
	}
	hold.open()
	if got := finishItemSeven(t, call); connect.CodeOf(got.err) != connect.CodeAlreadyExists {
		t.Fatalf("replacement not refused: %v", got.err)
	}
	if entries, err := os.ReadDir(filepath.Join(f.outside, "race")); err != nil || len(entries) != 0 {
		t.Fatal("overwrote folder")
	}
	simultaneous := func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return createReviewed(ctx, f, newPairedID(), "same", starter, false, false)
	}
	a, b := beginItemSeven(t, simultaneous), beginItemSeven(t, simultaneous)
	first, second := finishItemSeven(t, a), finishItemSeven(t, b)
	if first.err == nil {
		first, second = second, first
	}
	if connect.CodeOf(first.err) != connect.CodeAlreadyExists || second.err != nil {
		t.Fatal("expected one winner", first.err, second.err)
	}
	connections := lgtmv1connect.NewConnectionServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := connections.ConnectGitHub(t.Context(), s1RepoKeyed(&webv1.ConnectGitHubRequest{Token: s1RepoGitHubToken})); err != nil {
		t.Fatal(err)
	}
	hosted := &webv1.RepositoryCreation{Files: files, Host: "github.com", Account: "Octo", Owner: "Team", CreateRemote: true}
	if _, err := createReviewed(t.Context(), f, newPairedID(), "taken", hosted, false, false); connect.CodeOf(err) != connect.CodeAlreadyExists || !strings.Contains(err.Error(), "Team/taken") {
		t.Fatal("unnamed collision", err)
	}
	key := newPairedID()
	if _, err := createReviewed(t.Context(), f, key, "lost", hosted, false, false); err == nil {
		t.Fatal("missing interruption")
	}
	f.server.Restart(t)
	waitForInventory(t, &f.commandFixture, "1.0.0")
	partial, err := createReviewed(t.Context(), f, key, "lost", hosted, false, true)
	if err != nil || partial.RemoteCreated != "Team/lost" || partial.FolderCreated {
		t.Fatal("wrong canceled state", err)
	}
	res := create(key, "lost", hosted)
	if origin := sprintSevenGit(t, res.Folder.ResolvedPath, "remote", "get-url", "origin"); origin != "https://github.com/Team/lost.git" {
		t.Fatal("wrong origin", origin)
	}
	if res.Published || create(key, "lost", hosted).Repository.Id != res.Repository.Id {
		t.Fatal("unexpected publication or duplicate")
	}
	if posts, pushes := host.counts(); posts != 1 || pushes != 0 {
		t.Fatal("hosted retry", posts, pushes)
	}
	hosted.Publish = true
	if _, err := createReviewed(t.Context(), f, key, "lost", hosted, false, false); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatal("changed authority on replay", err)
	}
	refused, err := createReviewed(t.Context(), f, newPairedID(), "denied", hosted, false, false)
	if err != nil || !refused.PublicationFailed || refused.Published || !refused.FolderCreated {
		t.Fatal("missing publication refusal", err)
	}
	if _, pushes := host.counts(); pushes != 0 {
		t.Fatal("push without permission")
	}
	published := create(newPairedID(), "published", hosted)
	if !published.Published || sprintSevenGit(t, remote, "rev-parse", "refs/heads/main") != sprintSevenGit(t, published.Folder.ResolvedPath, "rev-parse", "HEAD") {
		t.Fatal("wrong published head")
	}
}

func TestReviewedCreationRestart(t *testing.T) {
	requirePostgres(t)
	for _, point := range []string{"after-repository-stage", itemSevenRootRecheck, itemSevenCreated} {
		t.Run(point, func(t *testing.T) {
			f := newItemSevenFixture(t, itemSevenOptions{})
			plan := &webv1.RepositoryCreation{Files: map[string]string{"main.js": "console.log(1)", ".gitignore": "node_modules/"}}
			key := newPairedID()
			hold := f.gate.hold(t, point, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			call := beginItemSeven(t, func(context.Context) (*webv1.CreateRepositoryResponse, error) {
				return createReviewed(ctx, f, key, "resume", plan, false, false)
			})
			hold.wait(t)
			cancel()
			f.run.stop(t)
			finishItemSeven(t, call)
			f.server.Restart(t)
			f.run = startRunner(t, f.opts)
			waitForInventory(t, &f.commandFixture, "1.0.0")
			waitFor(t, 30*time.Second, "interrupted creation", func() bool { return readProjectOperation(t, f.db, key).state != "open" })
			res, err := createReviewed(t.Context(), f, key, "resume", plan, false, false)
			if err != nil || res.GetRepository().GetId() == "" {
				t.Fatal("retry failed", err)
			}
			entries, err := os.ReadDir(f.root)
			if err != nil || len(entries) != 1 || entries[0].Name() != "resume" || itemSevenCount(t, f.db, "SELECT count(*) FROM repositories WHERE name='resume'") != 1 {
				t.Fatal("expected one folder and one record")
			}
		})
	}
}
