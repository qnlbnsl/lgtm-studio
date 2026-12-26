package linktest

import (
	"context"
	"encoding/json"
	"errors"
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
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
	slow, release chan struct{}
}

func (g *creationGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/orgs/Slow/repos" && r.Method == http.MethodPost {
		close(g.slow)
		<-g.release
	}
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
	case "/repos/Team/unavailable":
		w.WriteHeader(503)
	case "/user":
		_ = reply.Encode(map[string]any{"login": "Octo", "id": 1})
	case "/user/repos", "/orgs/Team/repos", "/orgs/Slow/repos":
		var body struct {
			Name, Description string
			Private           bool
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(400)
			return
		}
		owner := "Octo"
		if strings.HasPrefix(r.URL.Path, "/orgs/") {
			owner = strings.Split(r.URL.Path, "/")[2]
		}
		slug := owner + "/" + body.Name
		g.posts++
		if owner == "Team" {
			switch body.Name {
			case "forbidden":
				w.WriteHeader(403)
				return
			case "invalid":
				w.WriteHeader(422)
				return
			case "token":
				w.WriteHeader(401)
				return
			}
		}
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
		if r.Method == "PATCH" {
			var patch map[string]string
			if json.NewDecoder(r.Body).Decode(&patch) != nil || len(patch) != 1 || patch["description"] != "" {
				w.WriteHeader(400)
				return
			}
			repo["description"] = ""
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
	t.Run("sqlite", parallel(func(t *testing.T) { reviewedCreation(t, true) }))
	t.Run("postgres", parallel(func(t *testing.T) {
		requirePostgres(t)
		reviewedCreation(t, false)
	}))
}
func reviewedCreation(t *testing.T, desktop bool) {
	root := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(root, "Team", "published.git")
	sprintSevenGit(t, root, "init", "--bare", remote)
	sprintSevenGit(t, remote, "config", "http.receivepack", "true")
	host := &creationGitHub{repos: map[string]map[string]any{"Team/taken": {"full_name": "Team/taken", "id": 1, "private": true}}, lose: "lost", slow: make(chan struct{}), release: make(chan struct{}),
		backend: &cgi.Handler{Path: git, Args: []string{"http-backend"}, Root: "/", Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}}}
	api := httptest.NewServer(host)
	defer api.Close()
	f := newItemSevenFixture(t, itemSevenOptions{server: func(opts *servertest.Options) { opts.GitHubAPI = api.URL; opts.Local = desktop }})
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
	filesAPI := lgtmv1connect.NewFileServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := filesAPI.RepositorySetup(t.Context(), keyed(&webv1.RepositorySetupRequest{Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: local.Folder.Id}}, Action: "start_import"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal("import without a pinned commit", err)
	}
	if local.Folder.ResolvedPath != filepath.Join(f.outside, "empty") || checkItemSevenUnbornMain(local.Folder.ResolvedPath) != nil || len(f.agentsSeen.all()) != 0 {
		t.Fatal("clean start used the wrong folder, wrote files or started an agent")
	}
	create(newPairedID(), "default", &webv1.RepositoryCreation{})
	create(newPairedID(), "starter", starter)
	create(newPairedID(), "limit", &webv1.RepositoryCreation{Files: map[string]string{".gitignore": "x", "src/example": strings.Repeat("x", 32767)}})
	for name, data := range files {
		got, err := os.ReadFile(filepath.Join(f.root, "starter", name))
		if err != nil || string(got) != data {
			t.Fatal("wrong starter", name)
		}
	}
	if _, err := createReviewed(t.Context(), f, newPairedID(), "race", clean, true, false); err != nil {
		t.Fatal(err)
	}
	raceKey := newPairedID()
	hold := f.gate.hold(t, itemSevenRootRecheck, nil)
	call := beginItemSeven(t, func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return createReviewed(ctx, f, raceKey, "race", clean, false, false)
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
	restart := func() {
		t.Helper()
		// Reconnect attempts during a slow restart can fill the relay's queue
		// of observed streams before the server is listening again.
		f.relay.blockNew.Store(true)
		f.server.Restart(t)
		f.relay.blockNew.Store(false)
		waitForInventory(t, &f.commandFixture, "1.0.0")
	}
	restart()
	if err := os.Remove(filepath.Join(f.outside, "race")); err != nil {
		t.Fatal(err)
	}
	create(raceKey, "race", clean)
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
	unavailable := newPairedID()
	if _, err := createReviewed(t.Context(), f, unavailable, "unavailable", hosted, false, false); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatal("expected an unavailable host", err)
	}
	statusAfterFailure, err := createReviewed(t.Context(), f, unavailable, "unavailable", hosted, false, true)
	if err != nil || statusAfterFailure.Pending || statusAfterFailure.RemoteCreated != "" || statusAfterFailure.FolderCreated {
		t.Error("preflight failure left an ambiguous result", err)
	}
	absent, err := createReviewed(t.Context(), f, newPairedID(), "absent", hosted, false, true)
	if err != nil || absent.Pending || absent.RemoteCreated != "" || absent.FolderCreated {
		t.Error("absent hosted request had an uncertain status", err)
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
	host.mu.Lock()
	description := host.repos["Team/lost"]["description"]
	host.mu.Unlock()
	if description != "" {
		t.Fatal("the recovery marker is still visible")
	}
	// The browser can cancel while GitHub is still processing the POST.
	slow := &webv1.RepositoryCreation{Host: "github.com", Owner: "Slow", Account: "Octo", CreateRemote: true}
	slowKey := newPairedID()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := beginItemSeven(t, func(context.Context) (*webv1.CreateRepositoryResponse, error) {
		return createReviewed(ctx, f, slowKey, "pending", slow, false, false)
	})
	select {
	case <-host.slow:
	case <-time.After(15 * time.Second):
		close(host.release)
		t.Fatal("missing remote request")
	}
	cancel()
	status, statusErr := createReviewed(t.Context(), f, slowKey, "pending", slow, false, true)
	close(host.release)
	finishItemSeven(t, waiting)
	if statusErr != nil || !status.Pending || status.FolderCreated || status.RemoteCreated != "" {
		t.Fatal("an in-flight request gave a definite status", statusErr)
	}
	waitFor(t, 10*time.Second, "the remote after cancellation", func() bool { host.mu.Lock(); defer host.mu.Unlock(); return host.repos["Slow/pending"] != nil })
	create(slowKey, "pending", slow)
	for _, tc := range []struct{ name, word string }{{"forbidden", "permission"}, {"invalid", "organization"}, {"token", "token"}} {
		prior := newPairedID()
		if _, err := createReviewed(t.Context(), f, prior, tc.name, hosted, false, false); err == nil || !strings.Contains(err.Error(), tc.word) {
			t.Fatalf("wrong refusal for %s: %v", tc.name, err)
		}
		if tc.name == "forbidden" {
			restart()
			hosted.Owner = "Octo"
			hosted.PreviousKey = prior
			create(newPairedID(), tc.name, hosted)
			hosted.Owner = "Team"
			hosted.PreviousKey = ""
		}
	}
	// The remote was made, but a stranger won the local destination.
	prior := newPairedID()
	hold = f.gate.hold(t, itemSevenRootRecheck, nil)
	call = beginItemSeven(t, func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return createReviewed(ctx, f, prior, "redirect", hosted, false, false)
	})
	hold.wait(t)
	if err := os.Mkdir(filepath.Join(f.root, "redirect"), 0700); err != nil {
		t.Fatal(err)
	}
	hold.open()
	if got := finishItemSeven(t, call); connect.CodeOf(got.err) != connect.CodeAlreadyExists {
		t.Fatal(got.err)
	} else {
		var refusal *connect.Error
		if !errors.As(got.err, &refusal) || len(refusal.Details()) != 1 {
			t.Fatal("missing remote after refusal")
		}
		detail, err := refusal.Details()[0].Value()
		if err != nil || detail.(*webv1.CreateRepositoryResponse).RemoteCreated != "Team/redirect" {
			t.Fatal("wrong remote after refusal", err)
		}
	}
	restart()
	before, _ := host.counts()
	hosted.ParentFolder = f.outside
	if _, err := createReviewed(t.Context(), f, newPairedID(), "redirect", hosted, false, false); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatal("adopted another operation's remote", err)
	}
	hosted.PreviousKey = prior
	if _, err := createReviewed(t.Context(), f, newPairedID(), "redirect", hosted, true, false); err != nil {
		t.Fatal(err)
	}
	create(newPairedID(), "redirect", hosted)
	if err := os.Remove(filepath.Join(f.root, "redirect")); err != nil {
		t.Fatal(err)
	}
	oldPlan := &webv1.RepositoryCreation{Files: files, Host: "github.com", Account: "Octo", Owner: "Team", CreateRemote: true}
	if _, err := createReviewed(t.Context(), f, prior, "redirect", oldPlan, false, false); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatal("the previous key reclaimed a remote", err)
	}
	if after, _ := host.counts(); after != before {
		t.Fatal("a changed draft made another remote")
	}
	hosted.ParentFolder = ""
	hosted.PreviousKey = ""
	hosted.Publish = true
	if _, err := createReviewed(t.Context(), f, key, "lost", hosted, false, false); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatal("changed authority on replay", err)
	}
	deniedKey := newPairedID()
	refused := create(deniedKey, "denied", hosted)
	restart()
	retry := create(deniedKey, "denied", hosted)
	if retry.Repository.Id != refused.Repository.Id || !retry.PublicationFailed {
		t.Fatal("a failed publication lost the local record")
	}
	if !desktop {
		var records int
		if err := f.db.QueryRow(t.Context(), "SELECT count(*) FROM repository_folders WHERE resolved_path=$1", refused.Destination).Scan(&records); err != nil || records != 1 {
			t.Fatal("wrong local record count", err, records)
		}
	}
	if !refused.PublicationFailed || refused.Published || !refused.FolderCreated {
		t.Fatal("missing publication refusal", err)
	}
	if _, pushes := host.counts(); pushes != 0 {
		t.Fatal("push without permission")
	}
	// Restoring the push right retries only publication of the saved commit.
	deniedRemote := filepath.Join(root, "Team", "denied.git")
	sprintSevenGit(t, root, "init", "--bare", deniedRemote)
	sprintSevenGit(t, deniedRemote, "config", "http.receivepack", "true")
	host.mu.Lock()
	host.repos["Team/denied"]["permissions"] = map[string]bool{"push": true}
	host.mu.Unlock()
	// A failed retry cannot release the remote or erase the durable local result.
	if err := os.Rename(refused.Destination, refused.Destination+".moved"); err != nil {
		t.Fatal(err)
	}
	for _, status := range []bool{false, true} {
		saved, err := createReviewed(t.Context(), f, deniedKey, "denied", hosted, false, status)
		if err != nil || saved.GetRepository().GetId() != refused.Repository.Id || !saved.GetPublicationFailed() {
			t.Errorf("lost saved result (status %v): %v", status, err)
		}
	}
	if _, err := os.Stat(refused.Destination); !os.IsNotExist(err) {
		t.Fatal("retry recreated a missing folder")
	}
	hosted.PreviousKey, hosted.ParentFolder = deniedKey, f.outside
	if _, err := createReviewed(t.Context(), f, newPairedID(), "denied", hosted, false, false); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatal("transferred a saved remote", err)
	}
	hosted.PreviousKey, hosted.ParentFolder = "", ""
	if err := os.Rename(refused.Destination+".moved", refused.Destination); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(refused.Destination, "notes.txt")
	if err := os.WriteFile(notes, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, refused.Destination, "config", "user.name", "Local author")
	restored := create(deniedKey, "denied", hosted)
	if data, err := os.ReadFile(notes); err != nil || string(data) != "mine" {
		t.Fatal("publication changed a local file")
	}
	if !restored.Published || sprintSevenGit(t, refused.Destination, "config", "user.name") != "Local author" {
		t.Error("a new Git setting blocked publication or was overwritten")
	}
	if restored.Published && sprintSevenGit(t, deniedRemote, "ls-tree", "--name-only", "main") != ".gitignore\nmain.py" {
		t.Fatal("published unreviewed files")
	}
	if !restored.Published || restored.Repository.Id != refused.Repository.Id || sprintSevenGit(t, deniedRemote, "rev-parse", "refs/heads/main") != sprintSevenGit(t, refused.Destination, "rev-parse", "HEAD") {
		t.Error("publication did not recover the saved commit")
	}
	published := create(newPairedID(), "published", hosted)
	if !published.Published || sprintSevenGit(t, remote, "rev-parse", "refs/heads/main") != sprintSevenGit(t, published.Folder.ResolvedPath, "rev-parse", "HEAD") {
		t.Fatal("wrong published head")
	}
	// The host succeeds while the selected runner disconnects.
	host.slow, host.release = make(chan struct{}), make(chan struct{})
	offlineKey := newPairedID()
	waiting = beginItemSeven(t, func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return createReviewed(ctx, f, offlineKey, "offline", slow, false, false)
	})
	select {
	case <-host.slow:
	case <-time.After(15 * time.Second):
		close(host.release)
		t.Fatal("no host request")
	}
	f.run.stop(t)
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	close(host.release)
	got := finishItemSeven(t, waiting)
	_, statusErr = createReviewed(t.Context(), f, offlineKey, "offline", slow, false, true)
	for _, failure := range []error{got.err, statusErr} {
		var refused *connect.Error
		if !errors.As(failure, &refused) || refused.Code() != connect.CodeFailedPrecondition || len(refused.Details()) != 1 {
			t.Fatalf("expected a definite folder refusal with the saved remote, got %v", failure)
		}
		detail, err := refused.Details()[0].Value()
		if err != nil || detail.(*webv1.CreateRepositoryResponse).RemoteCreated != "Slow/offline" {
			t.Fatal("wrong saved remote", err)
		}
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

func TestReviewedProjectStarts(t *testing.T) {
	requirePostgres(t)
	for _, name := range []string{"clean", "starter", "uncommitted"} {
		t.Run(name, func(t *testing.T) {
			f := newS1RepoFixture(t, lifecycleOptions{})
			setup := &webv1.RepositoryCreation{ParentFolder: t.TempDir()}
			if name == "starter" {
				setup.Files = map[string]string{".gitignore": "bin/", "src/start.txt": "ready"}
			}
			made, err := f.projects.CreateRepository(t.Context(), s1RepoKeyed(&webv1.CreateRepositoryRequest{RunnerId: f.id, Name: name, Setup: setup}))
			if err != nil {
				t.Fatal(err)
			}
			f.checkout = made.Msg.Folder.ResolvedPath
			f.repositoryID = made.Msg.Repository.Id
			if name == "uncommitted" {
				if err := os.WriteFile(filepath.Join(f.checkout, "mine"), []byte("untouched"), 0644); err != nil {
					t.Fatal(err)
				}
				before := itemSevenCount(t, f.db, "SELECT count(*) FROM agents")
				_, err := f.projects.CreateProject(t.Context(), s1RepoKeyed(&webv1.CreateProjectRequest{RunnerId: f.id, RepositoryId: f.repositoryID, Harness: "claude", Goal: "Do work"}))
				if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Commit the files") || itemSevenCount(t, f.db, "SELECT count(*) FROM agents") != before {
					t.Fatalf("expected refusal before start: %v", err)
				}
				return
			}
			if name == "clean" && checkItemSevenUnbornMain(f.checkout) != nil {
				t.Fatal("premature first commit")
			}
			if name == "starter" && sprintSevenGit(t, f.checkout, "show", "HEAD:src/start.txt") != "ready" {
				t.Fatal("missing local starter commit")
			}
			const goal = "Merge the first project"
			f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
				if again || openingGoal(start) != goal {
					return nil
				}
				return [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge-first", ArgumentsFile: "merge-first-args"}), nineText("Requested the merge")}}
			})
			project, lead := f.create(t, &webv1.CreateProjectRequest{Goal: "Write first work"})
			head := s1RepoWriteCommit(t, f.leadWorktree(t, lead), "first.txt", "first work\n")
			if sprintSevenGit(t, f.checkout, "rev-list", "--count", "HEAD") != "1" {
				t.Fatal("expected one base commit")
			}
			_, _, start := f.repositoryAgent(t, goal)
			f.writeArguments(t, start, "merge-first-args", map[string]any{"project_id": project})
			if s1RepoText(f.fields(t, start, "merge-first"), "outcome") != "waiting_for_owner" {
				t.Fatal("merge not ready")
			}
			if _, err := f.projects.ApproveMerge(t.Context(), s1RepoKeyed(&webv1.ApproveMergeRequest{ProjectId: project})); err != nil {
				t.Fatal(err)
			}
			saved := f.project(t, project, "the first merge", func(p *webv1.Project) bool {
				return p.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED
			})
			s1RepoRequireMergeCommit(t, f.checkout, "main", saved.GetMerge().GetMergeCommit(), head)
		})
	}
}

func TestReviewedStarterProposal(t *testing.T) {
	for _, local := range []bool{true, false} {
		name := "postgres"
		if local {
			name = "sqlite"
		}
		t.Run(name, func(t *testing.T) {
			if !local {
				requirePostgres(t)
			}
			program := isolationBubblewrap(t)
			f := startSignInFixture(t, local)
			f.bubblewrap = program
			m := f.addMachine(t, "Desktop", false)
			m.waitChoice(t, false)
			f.setAccepted(t, signInTokenA)
			m.writeDescription(t)
			id := f.addSignIn(t, "Personal", signInTokenA)
			f.waitState(t, id, m.id, works)
			m.waitChoiceWithSignIn(t, true, id)
			f.server.KeepModelDefaults(t, newPairedID())
			f.mu.Lock()
			f.plan = func(_ *signInMachine, _ string, start *linkv1.StartAgent) [][]sprintSevenAction {
				return [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "propose_starter", Arguments: map[string]any{"files": []map[string]string{{"path": ".gitignore", "text": "bin/"}, {"path": "src/hello.py", "text": "print(1)"}}}}), sevenText("I proposed files for review.")}}
			}
			f.mu.Unlock()
			api := lgtmv1connect.NewChatServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
			const scope = webv1.ChatScope_CHAT_SCOPE_GLOBAL
			res, err := api.CreateChat(t.Context(), keyed(&webv1.CreateChatRequest{Scope: scope, Starter: true, RunnerId: m.id, Harness: "claude", SignInId: id, Text: "Propose a Python starter for demo."}))
			if err != nil {
				t.Fatal(err)
			}
			f.idle(t, res.Msg.Chat.AgentId, "the starter proposal")
			list, err := api.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{Scope: scope}))
			if err != nil || len(list.Msg.Chats) != 1 || list.Msg.Chats[0].StarterFiles["src/hello.py"] != "print(1)" {
				t.Fatalf("missing structured proposal: %v", err)
			}
		})
	}
}

func TestReviewedChatPromotion(t *testing.T) {
	for _, local := range []bool{true, false} {
		for _, kind := range []string{"clean", "starter", "uncommitted"} {
			t.Run(map[bool]string{true: "sqlite", false: "postgres"}[local]+"-"+kind, func(t *testing.T) {
				t.Parallel()
				if !local {
					requirePostgres(t)
				}
				f := startSignInFixture(t, local)
				f.bubblewrap = isolationBubblewrap(t)
				m := f.addMachine(t, "Desktop", false)
				m.waitChoice(t, false)
				f.setAccepted(t, signInTokenA)
				m.writeDescription(t)
				account := f.addSignIn(t, "Personal", signInTokenA)
				f.waitState(t, account, m.id, works)
				m.waitChoiceWithSignIn(t, true, account)
				f.server.KeepModelDefaults(t, newPairedID())
				setup := &webv1.RepositoryCreation{}
				if kind == "starter" {
					setup.Files = map[string]string{".gitignore": "bin/", "a.txt": "a"}
				}
				made, err := f.projects.CreateRepository(t.Context(), keyed(&webv1.CreateRepositoryRequest{RunnerId: m.id, Name: "fresh", Setup: setup}))
				if err != nil {
					t.Fatal("create", err)
				}
				repo := made.Msg.Repository.Id
				parent, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
					RunnerId: m.id, RepositoryId: repo, Goal: "Read this checkout.", Harness: "claude", SignInId: &account, Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
				}))
				if err != nil {
					t.Fatal("repository agent", err)
				}
				f.idle(t, parent.Msg.LeadAgentId, "repository agent")
				api := lgtmv1connect.NewChatServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
				created, err := api.CreateChat(t.Context(), keyed(&webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: repo, Text: "What first?"}))
				if err != nil {
					t.Fatal("chat", err)
				}
				chat := created.Msg.Chat
				f.idle(t, chat.AgentId, "repository chat")
				proposal, err := api.ProposePromotion(t.Context(), keyed(&webv1.ProposePromotionRequest{ChatId: chat.Id, Goal: "Build it."}))
				if err != nil {
					t.Fatal("propose", err)
				}
				path := made.Msg.Folder.ResolvedPath
				if kind == "uncommitted" {
					if err := os.WriteFile(filepath.Join(path, "mine"), []byte("kept"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				res, err := api.AnswerPromotion(t.Context(), keyed(&webv1.AnswerPromotionRequest{ChatId: chat.Id, PromotionId: proposal.Msg.Promotion.Id, Accept: true}))

				if kind == "uncommitted" {
					data, readErr := os.ReadFile(filepath.Join(path, "mine"))
					if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Commit the files") || sprintSevenGit(t, path, "rev-list", "--all", "--count") != "0" || readErr != nil || string(data) != "kept" {
						t.Fatalf("expected safe refusal, got %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				f.idle(t, res.Msg.AgentId, "promoted lead")
				if sprintSevenGit(t, path, "rev-list", "--count", "main") != "1" {
					t.Fatal("expected one base commit")
				}
			})
		}
	}
}

func TestReviewedRepositoryTool(t *testing.T) {
	requirePostgres(t)
	f := newS1RepoFixture(t, lifecycleOptions{})
	made, err := f.projects.CreateRepository(t.Context(), s1RepoKeyed(&webv1.CreateRepositoryRequest{RunnerId: f.id, Name: "tool", Setup: &webv1.RepositoryCreation{ParentFolder: t.TempDir()}}))
	if err != nil {
		t.Fatal(err)
	}
	f.checkout, f.repositoryID = made.Msg.Folder.ResolvedPath, made.Msg.Repository.Id
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again || openingGoal(start) != "Start one" {
			return nil
		}
		return [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "start_project", Result: "start-one", Arguments: map[string]any{"goal": "By tool", "work_area": "backend"}}), nineText("Started")}}
	})
	_, _, startID := f.repositoryAgent(t, "Start one")
	record := f.record(t, startID, "start-one")
	if !record.succeeded() {
		t.Fatal(record.Error)
	}
	waitFor(t, sprintSixWait, "tool lead", func() bool {
		return itemSevenCount(t, f.db, "SELECT count(*) FROM agents a JOIN projects p ON p.lead_agent_id=a.id WHERE p.goal='By tool' AND a.state IN ('idle','failed')") == 1
	})

	if itemSevenCount(t, f.db, "SELECT count(*) FROM agents a JOIN projects p ON p.lead_agent_id=a.id WHERE p.goal='By tool' AND a.state='idle'") != 1 || sprintSevenGit(t, f.checkout, "rev-list", "--count", "main") != "1" {
		t.Fatal("expected a running lead on one base commit")
	}
}

func TestReviewedWorkflowStart(t *testing.T) {
	requirePostgres(t)
	f := newWorkflowsFixture(t)
	made, err := f.projects.CreateRepository(t.Context(), partThreeBKeyed(&webv1.CreateRepositoryRequest{RunnerId: f.id, Name: "workflow", Setup: &webv1.RepositoryCreation{ParentFolder: t.TempDir()}}))
	if err != nil {
		t.Fatal(err)
	}
	f.repositoryID = made.Msg.Repository.Id
	f.saveProfile(t, 0, starterProfile("starter", "Work."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("result", "Done."), sevenText("the end")}})
	project := f.create(t, "one", "The first project", true)
	f.waitRun(t, project.GetProjectId(), "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
	if sprintSevenGit(t, made.Msg.Destination, "rev-list", "--count", "main") != "1" {
		t.Fatal("workflow did not start from a single commit")
	}
}
