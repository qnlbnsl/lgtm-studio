package linktest

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestBotIdentityStandInAcceptsBothHTTPProtocols(t *testing.T) {
	t.Parallel()
	g := newBotGitHub(t)
	address := g.serve(t)
	for _, major := range []int{1, 2} {
		var protocols http.Protocols
		protocols.SetHTTP1(major == 1)
		protocols.SetUnencryptedHTTP2(major == 2)
		transport := &http.Transport{Protocols: &protocols}
		t.Cleanup(transport.CloseIdleConnections)
		client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address+"/user", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+s1RepoGitHubToken)
		reply, err := client.Do(request)
		if err != nil {
			t.Fatalf("The stand-in did not accept HTTP/%d: %v.", major, err)
		}
		reply.Body.Close()
		if reply.ProtoMajor != major || reply.StatusCode != http.StatusOK {
			t.Fatalf("The stand-in answered %s %s.", reply.Proto, reply.Status)
		}
	}
}

// Git asks the paired runner's credential helper only after a Basic challenge.
// An immediate 403 ends discovery before the runner can read the remote branch.
func (g *botGitHub) servePairedRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/Octo/") &&
		strings.HasSuffix(r.URL.Path, ".git/info/refs") && r.Header.Get("Authorization") == "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
		botError(w, http.StatusUnauthorized, "Git needs a credential.")
		return
	}
	g.ServeHTTP(w, r)
}

func TestBotIdentityGitCredentialChallenge(t *testing.T) {
	t.Parallel()
	g := new(botGitHub)
	for _, service := range []string{"git-upload-pack", "git-receive-pack"} {
		r := httptest.NewRequest(http.MethodGet, "/Octo/shop.git/info/refs?service="+service, nil)
		w := httptest.NewRecorder()
		g.servePairedRequest(w, r)
		if w.Code != http.StatusUnauthorized || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Basic ") {
			t.Errorf("The anonymous %s request got %d without a usable Basic challenge.", service, w.Code)
		}

		r.SetBasicAuth("x-access-token", "invalid-token")
		w = httptest.NewRecorder()
		g.servePairedRequest(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("The invalid %s credential got %d, want 403.", service, w.Code)
		}
	}
}

func TestBotIdentityStandInChecksScopeAndVerification(t *testing.T) {
	t.Parallel()
	g := newBotGitHub(t)
	checkout, _, _ := gitCheckout(t)
	g.seed(t, checkout)
	seed := sprintSevenGit(t, g.repository("shop"), "rev-parse", "main")
	tree := sprintSevenGit(t, g.repository("shop"), "rev-parse", "main^{tree}")
	token := g.addInstallationToken("shop")
	call := func(method, path, token string, fields any) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequestWithContext(context.Background(), method, path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	fields := map[string]any{"message": "A new commit", "tree": tree, "parents": []string{seed}}
	for _, auth := range []string{token, s1RepoGitHubToken} {
		for _, custom := range []string{"", "author", "committer", "signature"} {
			if custom != "" {
				fields[custom] = nil
			}
			w := call("POST", "/repos/Octo/shop/git/commits", auth, fields)
			delete(fields, custom)
			var result struct {
				SHA          string
				Verification struct{ Verified bool }
			}
			if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &result) != nil ||
				result.Verification.Verified != (auth == token && custom == "") {
				t.Fatalf("The stand-in answered %d and %s for a commit with custom field %q.", w.Code, w.Body, custom)
			}
			if parent := sprintSevenGit(t, g.repository("shop"), "rev-parse", result.SHA+"^"); parent != seed {
				t.Fatalf("The stand-in wrote a commit with parent %s, want %s.", parent, seed)
			}
		}
	}
	if w := call("POST", "/repos/Octo/outside/git/commits", token, fields); w.Code != http.StatusForbidden {
		t.Fatalf("The repository-scoped token received status %d on another repository.", w.Code)
	}
}

// GetPushToken carries the push's side call across the same relay as CallTool.
func (r *relay) GetPushToken(ctx context.Context, in *connect.Request[linkv1.GetPushTokenRequest]) (*connect.Response[linkv1.GetPushTokenResponse], error) {
	out := connect.NewRequest(in.Msg)
	out.Header().Set(sprintSevenTokenHeader, in.Header().Get(sprintSevenTokenHeader))
	reply, err := r.upstream.GetPushToken(ctx, out)
	if err == nil && reply.Msg.GetToken() != "" && !botLoopback(reply.Msg.GetApiBase()) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The paired provider must be on loopback."))
	}
	return reply, err
}

type botPaired struct {
	*s1RepoFixture
	github      *botGitHub
	connections lgtmv1connect.ConnectionServiceClient
	web         *http.Client
	settings    lgtmv1connect.SettingsServiceClient
	provider    string
}

func newBotPaired(t *testing.T) *botPaired {
	t.Helper()
	github := newBotGitHub(t)
	server := httptest.NewUnstartedServer(http.HandlerFunc(github.servePairedRequest))
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetHTTP1(true)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	t.Cleanup(server.Close)
	provider := server.URL
	f := newS1RepoFixture(t, lifecycleOptions{server: func(opts *servertest.Options) {
		opts.GitHubAPI, opts.GitHubWeb, opts.GitHubNow = provider, provider, github.now
	}})
	web := copyProjectHTTPClient(f.server.HTTPClient)
	fx := &botPaired{
		s1RepoFixture: f, github: github, provider: provider, web: web,
		connections: lgtmv1connect.NewConnectionServiceClient(web, f.server.URL),
		settings:    restBSettings(f.server),
	}
	fx.setRemote(t, "https://github.com/Octo/shop.git")
	// These fixtures use unsigned commits unless the signing check configures a key.
	sprintSevenGit(t, f.checkout, "config", "commit.gpgSign", "false")
	// The checkout's GitHub remote identifies the account to the server. Git
	// may only contact the stand-in's HTTP address when the push runs.
	sprintSevenGit(t, f.checkout, "config", "protocol.https.allow", "never")
	github.seed(t, f.checkout)
	base := sprintSevenGit(t, f.checkout, "rev-parse", "main")
	sprintSevenGit(t, f.checkout, "update-ref", "refs/remotes/origin/main", base)
	return fx
}

func (f *botPaired) setRemote(t *testing.T, remote string) {
	t.Helper()
	sprintSevenGit(t, f.checkout, "config", "remote.origin.url", remote)
	if _, err := f.db.Exec(t.Context(), `UPDATE repositories SET remote = $2, remote_omitted = false WHERE id = $1`, f.repositoryID, remote); err != nil {
		t.Fatal("Could not save the fixture repository remote.")
	}
}

func botStartManifest(t *testing.T, con lgtmv1connect.ConnectionServiceClient) *webv1.StartGitHubAppResponse {
	t.Helper()
	reply, err := con.StartGitHubApp(t.Context(), s1RepoKeyed(&webv1.StartGitHubAppRequest{}))
	if err != nil {
		t.Fatalf("The server could not start the manifest flow: %v.", err)
	}
	return reply.Msg
}

func (f *botPaired) connectApp(t *testing.T) {
	t.Helper()
	start := botStartManifest(t, f.connections)
	if !strings.HasPrefix(start.GetPostAddress(), f.provider+"/") {
		t.Fatal("The manifest did not point to the loopback provider.")
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, start.GetPostAddress(),
		strings.NewReader(url.Values{"manifest": {start.GetManifest()}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := *f.web
	// Cookie jars scope cookies to the host, which these two HTTP origins share
	// on different ports. Only callback requests get Studio's session.
	studio, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	cookies := f.web.Jar.Cookies(studio)
	client.Jar = nil
	client.CheckRedirect = func(r *http.Request, hops []*http.Request) error {
		if !botLoopback(r.URL.String()) || len(hops) > 6 {
			return errors.New("The fixture redirect left loopback or did not finish.")
		}
		if r.URL.Path == "/" {
			return http.ErrUseLastResponse
		}
		if r.URL.Host == studio.Host {
			for _, cookie := range cookies {
				r.AddCookie(cookie)
			}
		}
		return nil
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if location := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || location != "/#/settings?section=connections" {
		t.Fatalf("The manifest flow ended with HTTP %d at %q.", res.StatusCode, location)
	}
	accounts := botAccounts(t, f.connections)
	if rows := accounts.GetAccounts(); len(rows) != 1 || rows[0].GetLogin() != "Octo" ||
		rows[0].GetConnectedBy() != webv1.GithubMode_GITHUB_MODE_APP || rows[0].GetBotName() != botName ||
		!rows[0].GetOwnerAuthorized() || rows[0].GetRepositoryCount() != 1 || rows[0].GetAllRepositories() {
		t.Fatalf("The installation and authorization produced an unexpected account row: %v.", accounts)
	}
}

func botAccounts(t *testing.T, con lgtmv1connect.ConnectionServiceClient) *webv1.ListGitHubAccountsResponse {
	t.Helper()
	list, err := con.ListGitHubAccounts(t.Context(), connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return list.Msg
}

func (f *botPaired) connectPersonal(t *testing.T) {
	t.Helper()
	if _, err := f.connections.ConnectGitHub(t.Context(), s1RepoKeyed(&webv1.ConnectGitHubRequest{Token: s1RepoGitHubToken})); err != nil {
		t.Fatalf("The server refused the stand-in personal token: %v.", err)
	}
}

func (f *botPaired) setMode(t *testing.T, mode webv1.GithubMode) error {
	t.Helper()
	next := restBReadSettings(t, f.settings)
	next.GithubMode = mode
	_, err := f.settings.SetServiceSettings(t.Context(), s1RepoKeyed(&webv1.SetServiceSettingsRequest{
		BaseRevision: next.GetRevision(), Settings: next,
	}))
	return err
}

// The merge review has no push entry point yet. Seed the normal outbox with the
// wire command, which still goes through authenticated dispatch and settlement.
func (f *botPaired) push(t *testing.T, branch, remote string, limit time.Duration) (*linkv1.PushBranchResult, string, time.Duration) {
	t.Helper()
	ctx, cancel := fixtureContext(t, limit)
	defer cancel()
	var push linkv1.PushBranch
	var roots []string
	if err := f.db.QueryRow(ctx, `SELECT id, resolved_path, first_commit, root_commits FROM repository_folders
WHERE machine_id = $1 AND repository_id = $2`, f.id, f.repositoryID).Scan(&push.FolderId, &push.ResolvedPath, &push.FirstCommit, &roots); err != nil {
		t.Fatal(err)
	}
	push.Branch, push.RemoteBranch = branch, remote
	// The fixture writes the command as the server's queue would: it names the attached folder by
	// its stored root commits, which the runner checks before it pushes (issues 1718 and 2033).
	push.FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED,
		FolderId: push.FolderId, RootCommits: roots}
	body, err := proto.Marshal(&linkv1.Command{Action: &linkv1.Command_PushBranch{PushBranch: &push}})
	if err != nil {
		t.Fatal(err)
	}
	id := newPairedID()
	began := time.Now()
	if _, err := f.db.Exec(ctx, `INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, $2, 'push_branch', $3, clock_timestamp(), clock_timestamp() + interval '1 minute')`, id, f.id, body); err != nil {
		t.Fatal(err)
	}
	// The fixture insertion omits the store's wake. This ordinary command wakes
	// the same machine outbox and leaves the push in its original order.
	if _, err := f.page.ScanRunnerHarnesses(ctx, s1RepoKeyed(&webv1.ScanRunnerHarnessesRequest{Id: f.id})); err != nil {
		t.Fatalf("The runner outbox could not be woken: %v.", err)
	}
	var payload []byte
	var outcome string
	waitFor(t, limit, "the runner push to settle", func() bool {
		err := f.db.QueryRow(ctx, `SELECT coalesce(outcome, ''), push_result FROM link_commands WHERE id = $1`, id).Scan(&outcome, &payload)
		if err != nil {
			t.Fatalf("Could not read the push result: %v.", err)
		}
		return outcome != ""
	})
	result := new(linkv1.PushBranchResult)
	if len(payload) == 0 || proto.Unmarshal(payload, result) != nil {
		t.Fatalf("The runner command settled as %s without a readable push result.", outcome)
	}
	return result, outcome, time.Since(began)
}

func (f *botPaired) pushOK(t *testing.T, branch, target string, published uint32) *linkv1.PushBranchResult {
	t.Helper()
	result, outcome, _ := f.push(t, branch, target, 15*time.Second)
	if outcome != "done" || result.GetFailure() != "" || result.GetPublished() != published || result.GetRemoteCommit() == "" {
		t.Fatalf("The push settled as %s with %v. Want %d published commits.", outcome, result, published)
	}
	return result
}

func (f *botPaired) pushError(t *testing.T, branch, target, sentence string) {
	t.Helper()
	result, outcome, _ := f.push(t, branch, target, 15*time.Second)
	if outcome != "failed" || result.GetFailure() != sentence || result.GetRemoteCommit() != "" {
		t.Fatalf("The push settled as %s with %v. Want %q.", outcome, result, sentence)
	}
}

func (f *botPaired) setProjectActor(t *testing.T, project string, as webv1.GithubAs) {
	t.Helper()
	if _, err := f.projects.SetProjectSettings(t.Context(), s1RepoKeyed(&webv1.SetProjectSettingsRequest{
		ProjectId: project, Settings: &webv1.ProjectSettings{GithubAs: &as},
	})); err != nil {
		t.Fatal(err)
	}
}

func botCommit(t *testing.T, dir, file, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(message+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return sprintNineCommit(t, dir, message)
}

func botLocalCommit(t *testing.T, dir, branch string) string {
	t.Helper()
	sprintSevenGit(t, dir, "switch", "-c", branch, "main")
	return botCommit(t, dir, branch+".txt", "Change for "+branch)
}

func (f *botPaired) requireGitPush(t *testing.T, token, branch, want string) {
	t.Helper()
	f.github.mu.Lock()
	asked := f.github.gitPushes[token]
	f.github.mu.Unlock()
	got := sprintSevenGit(t, f.github.repository("shop"), "rev-parse", "refs/heads/"+branch)
	if asked == 0 || got != want {
		t.Fatalf("The expected smart Git push wrote %s to %s, want %s.", got, branch, want)
	}
}

func (f *botPaired) credentials(t *testing.T, folder string) *linkv1.GetPushTokenResponse {
	t.Helper()
	var token string
	for _, call := range f.relay.sideCalls() {
		if call.method == "CallTool" && !call.failed {
			token = call.token
		}
	}
	if token == "" {
		t.Fatal("No authenticated tool call was made on the runner stream.")
	}
	req := connect.NewRequest(&linkv1.GetPushTokenRequest{FolderId: folder})
	req.Header().Set(sprintSevenTokenHeader, token)
	res, err := f.server.Link().GetPushToken(t.Context(), req)
	if err != nil {
		t.Fatalf("The server refused the registered machine folder: %v.", err)
	}
	return res.Msg
}

// G1. The agent start and three published commits can take over 20 seconds on a loaded host.
func TestBotIdentityG1VerifiedPush(t *testing.T) {
	t.Parallel()
	f := newBotPaired(t)
	f.connectApp(t)
	const goal = "Publish the bot worker's changes"
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again || openingGoal(start) != goal {
			return nil
		}
		return [][]sprintNineAction{{restBStartWorker("bot-worker")}}
	})
	f.scriptWorkerCommit(t, false)
	project, lead := f.create(t, &webv1.CreateProjectRequest{Goal: goal})
	start, _ := f.startAgentOf(t, lead)
	worker := restBWorkerID(t, f.sprintNineFixture, start, "bot-worker")
	_, first := f.workerCommit(t, worker, false)
	if got := sprintSevenGit(t, f.checkout, "show", "-s", "--format=%an <%ae> / %cn <%ce>", first); got != botName+" <"+botEmail+"> / "+botName+" <"+botEmail+">" {
		t.Fatalf("The worker committed as %q, want the numbered bot identity for both names.", got)
	}
	base := sprintSevenGit(t, f.checkout, "rev-parse", "main")
	second := botLocalCommit(t, f.checkout, "paired-verified")
	sprintSevenGit(t, f.checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"-c", "commit.gpgsign=false", "merge", "--no-ff", "-m", "Merge the bot worker", first)
	merge := sprintSevenGit(t, f.checkout, "rev-parse", "HEAD")
	result := f.pushOK(t, "paired-verified", "verified", 3)
	repo := f.github.repository("shop")
	if remote := sprintSevenGit(t, repo, "rev-parse", "refs/heads/verified"); remote != result.GetRemoteCommit() {
		t.Fatalf("The real bare repository has tip %s, want %s.", remote, result.GetRemoteCommit())
	}
	copies := map[string]string{base: base}
	for _, local := range []string{first, second, merge} {
		published := sprintSevenGit(t, f.checkout, "rev-parse", "refs/lgtm/published/"+local)
		f.github.mu.Lock()
		verified := f.github.verified[published]
		f.github.mu.Unlock()
		if !verified || local == published ||
			sprintSevenGit(t, repo, "rev-parse", published+"^{tree}") != sprintSevenGit(t, f.checkout, "rev-parse", local+"^{tree}") {
			t.Fatalf("The copy of %s did not retain its tree and a verified answer.", local)
		}
		parents := strings.Fields(sprintSevenGit(t, f.checkout, "show", "-s", "--format=%P", local))
		for i, parent := range parents {
			parents[i] = copies[parent]
		}
		if got := strings.Fields(sprintSevenGit(t, repo, "show", "-s", "--format=%P", published)); !slices.Equal(got, parents) {
			t.Fatalf("Published commit %s has parents %v, want %v.", published, got, parents)
		}
		copies[local] = published
	}
	if result.GetRemoteCommit() != copies[merge] {
		t.Fatal("The published branch does not end at the verified copy of the merge.")
	}
	folder := f.project(t, project, "the project folder", func(p *webv1.Project) bool { return p.GetFolderId() != "" }).GetFolderId()
	credential := f.credentials(t, folder)
	scope, active := f.github.installationScope(credential.GetToken())
	if !active || scope != "shop" || credential.GetRepository() != "Octo/shop" ||
		credential.GetPushPath() != linkv1.PushPath_PUSH_PATH_GITHUB_API {
		t.Fatal("The push credential was not scoped to the requested GitHub repository.")
	}
}

func TestBotIdentityG2OwnerRefresh(t *testing.T) {
	t.Parallel()
	f := newBotPaired(t)
	// Start behind the runner and shorten the provider lifetime. This keeps every
	// delivered expiry within the runner's one-hour window while crossing the
	// server's ten-minute threshold twice.
	f.github.advance(-4 * time.Minute)
	f.github.ownerLifetime.Store(11 * 60)
	f.connectApp(t)
	project, _ := f.create(t, &webv1.CreateProjectRequest{Goal: "Push as the owner"})
	f.setProjectActor(t, project, webv1.GithubAs_GITHUB_AS_OWNER)
	branch := f.project(t, project, "the project branch", func(p *webv1.Project) bool { return p.GetBranch() != "" }).GetBranch()
	// The server names the branch before the runner has created it in the checkout.
	var original string
	for deadline := time.Now().Add(fixtureWait(t, 15*time.Second)); original == "" && time.Now().Before(deadline); {
		if original = sprintNineBranchCommit(t, f.checkout, branch); original == "" {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if original == "" {
		t.Fatalf("The checkout has no branch %s.", branch)
	}
	f.pushOK(t, branch, "owner-before-refresh", 0)
	f.requireGitPush(t, botOwnerAccess(0), "owner-before-refresh", original)
	f.github.advance(90 * time.Second)
	f.pushOK(t, branch, "owner-after-refresh", 0)
	f.requireGitPush(t, botOwnerAccess(1), "owner-after-refresh", original)
	f.github.advance(90 * time.Second)
	f.pushOK(t, branch, "owner-after-second-refresh", 0)
	f.requireGitPush(t, botOwnerAccess(2), "owner-after-second-refresh", original)

	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {botInitialRefresh},
		"client_id": {botClientID}, "client_secret": {botClientSecret}}
	response, err := f.web.PostForm(f.provider+"/login/oauth/access_token", form)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var refusal struct{ Error string }
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&refusal) != nil || refusal.Error != "bad_refresh_token" {
		t.Fatal("The stand-in did not refuse reuse of the initial refresh token.")
	}
}

// G3. The three pushes and mode saves can take over 20 seconds on a loaded host.
func TestBotIdentityG3ModeSwitch(t *testing.T) {
	t.Parallel()
	f := newBotPaired(t)
	f.connectApp(t)
	err := f.setMode(t, webv1.GithubMode_GITHUB_MODE_TOKEN)
	restBCheckError(t, err, connect.CodeInvalidArgument, "That GitHub mode has no connected account.")
	f.connectPersonal(t)
	accounts := botAccounts(t, f.connections)
	if accounts.GetModeInUse() != webv1.GithubMode_GITHUB_MODE_APP || len(accounts.GetAccounts()) != 2 ||
		accounts.GetAccounts()[0].GetLogin() != "Octo" || accounts.GetAccounts()[1].GetLogin() != "Octo" {
		t.Fatalf("The same login should have both connection kinds and keep App mode: %v.", accounts)
	}
	service := restBReadSettings(t, f.settings)
	service.GithubAs = webv1.GithubAs_GITHUB_AS_OWNER
	restBSave(t, f.settings, service)
	project, lead := f.create(t, &webv1.CreateProjectRequest{Goal: "Keep this project's bot choice"})
	f.setProjectActor(t, project, webv1.GithubAs_GITHUB_AS_BOT)
	branch := f.project(t, project, "the project branch", func(p *webv1.Project) bool { return p.GetBranch() != "" }).GetBranch()
	worktree := f.leadWorktree(t, lead)
	local := botCommit(t, worktree, "mode.txt", "Prove the current mode on the next push")
	f.pushOK(t, branch, "app-first", 1)
	if err := f.setMode(t, webv1.GithubMode_GITHUB_MODE_TOKEN); err != nil {
		t.Fatal(err)
	}
	f.pushOK(t, branch, "personal-next", 0)
	f.requireGitPush(t, s1RepoGitHubToken, "personal-next", local)
	if err := f.setMode(t, webv1.GithubMode_GITHUB_MODE_APP); err != nil {
		t.Fatal(err)
	}
	if actor := restBReadSettings(t, f.settings).GetGithubAs(); actor != webv1.GithubAs_GITHUB_AS_OWNER {
		t.Fatalf("The saved service identity became %v after switching modes.", actor)
	}
	latest := botCommit(t, worktree, "next.txt", "Publish after returning to App mode")
	result := f.pushOK(t, branch, "app-again", 1)
	f.github.mu.Lock()
	verified := f.github.verified[result.GetRemoteCommit()]
	f.github.mu.Unlock()
	if !verified || result.GetRemoteCommit() == latest {
		t.Fatal("App mode did not restore the saved project choice and its verified bot copy.")
	}
	if current := f.project(t, project, "the saved project actor", func(p *webv1.Project) bool {
		return p.GetSettings() != nil && p.GetSettings().GithubAs != nil
	}).GetSettings().GetGithubAs(); current != webv1.GithubAs_GITHUB_AS_BOT {
		t.Fatalf("The saved project identity became %v after switching modes.", current)
	}
	if _, err := f.connections.DisconnectGitHub(t.Context(), s1RepoKeyed(&webv1.DisconnectGitHubRequest{
		Login: "Octo", ConnectedBy: webv1.GithubMode_GITHUB_MODE_APP,
	})); err != nil {
		t.Fatal(err)
	}
	if mode := botAccounts(t, f.connections).GetModeInUse(); mode != webv1.GithubMode_GITHUB_MODE_TOKEN {
		t.Fatalf("Removing the last App left mode %v, want Token mode.", mode)
	}
}

// G4. The sandbox probe, signing key generation and merge can take over 20 seconds.
func TestBotIdentityG4OwnerSigning(t *testing.T) {
	t.Parallel()
	program := isolationBubblewrap(t)
	ssh := botSigningProgram(t, "ssh-keygen")
	gpg := botSigningProgram(t, "gpg")
	gpgconf := botSigningProgram(t, "gpgconf")
	f := newBotPaired(t)
	f.connectPersonal(t)
	home := f.opts.Getenv("HOME")
	key := filepath.Join(home, "signing-key")
	botRun(t, ssh, "-q", "-t", "ed25519", "-N", "", "-f", key)
	sshArgs := filepath.Join(home, "ssh-arguments")
	sshWrapper := filepath.Join(home, "ssh-sign")
	botWriteExecutable(t, sshWrapper, "printf '%s\\n' \"$@\" >> "+botShellQuote(sshArgs)+"\nexec "+botShellQuote(ssh)+" \"$@\"")
	config := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(config, []byte("[user]\n\tname = Fixture owner\n\temail = fixture@example.invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, setting := range [][2]string{
		{"commit.gpgSign", "true"}, {"gpg.format", "ssh"}, {"user.signingKey", key}, {"gpg.ssh.program", sshWrapper},
	} {
		sprintSevenGit(t, f.checkout, "config", "--file", config, setting[0], setting[1])
	}
	// The in-process fixture has a private logical home. The checkout includes the
	// same file so owner Git commands resolve the fixture's configuration.
	sprintSevenGit(t, f.checkout, "config", "include.path", config)
	sprintSevenGit(t, f.checkout, "config", "commit.gpgSign", "true")
	f.useAgentSandbox(t, program)

	const goal = "Make an unsigned worker commit before the signed merge"
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again {
			return nil
		}
		switch openingGoal(start) {
		case goal:
			return [][]sprintNineAction{{restBStartWorker("unsigned-worker")}}
		case "Merge the signed work":
			return [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge", ArgumentsFile: "merge-arguments"})}}
		}
		return nil
	})
	f.scriptWorkerCommit(t, true)
	target := "signed-integration"
	sprintSevenGit(t, f.checkout, "branch", target, "main")
	project, lead := f.create(t, &webv1.CreateProjectRequest{Goal: goal, MergeTarget: &target})
	start, _ := f.startAgentOf(t, lead)
	workerID := restBWorkerID(t, f.sprintNineFixture, start, "unsigned-worker")
	worker, original := f.workerCommit(t, workerID, true)
	if body := sprintSevenGit(t, f.checkout, "cat-file", "commit", original); strings.Contains(body, "\ngpgsig ") {
		t.Fatal("The worker's actual commit was signed inside the agent sandbox.")
	}

	result := f.pushOK(t, worker.GetBranch(), "signed-worker", 1)
	f.requireGitPush(t, s1RepoGitHubToken, "signed-worker", result.GetRemoteCommit())
	repo := f.github.repository("shop")
	if body := sprintSevenGit(t, repo, "cat-file", "commit", result.GetRemoteCommit()); !strings.Contains(body, "\ngpgsig -----BEGIN SSH SIGNATURE-----") {
		t.Fatal("The worker's remote copy lacks the owner's SSH signature.")
	}
	const shape = "%T%n%an%n%ae%n%aI%n%cn%n%ce%n%cI%n%B"
	if got, want := sprintSevenGit(t, repo, "show", "-s", "--format="+shape, result.GetRemoteCommit()),
		sprintSevenGit(t, f.checkout, "show", "-s", "--format="+shape, original); got != want {
		t.Fatal("Signing again changed the worker commit's tree, identities, dates or message.")
	}

	f.log.wait(t, sprintSixWait, "the lead to finish its turn", lead, sprintFiveIdle)
	projectWorktree := f.leadWorktree(t, lead)
	head := botCommit(t, projectWorktree, "merge.txt", "A change for the signed merge")
	_, _, mergeStart := f.repositoryAgent(t, "Merge the signed work")
	f.waitMarker(t, mergeStart, "journal")
	f.writeArguments(t, mergeStart, "merge-arguments", map[string]any{"project_id": project, "message": "Merge with owner signing"})
	if outcome := s1RepoText(f.fields(t, mergeStart, "merge"), "outcome"); outcome != "sent" {
		t.Fatalf("The merge tool answered %q, want sent.", outcome)
	}
	merged := f.project(t, project, "the signed merge report", func(p *webv1.Project) bool {
		return p.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED
	}).GetMerge().GetMergeCommit()
	s1RepoRequireMergeCommit(t, f.checkout, target, merged, head)
	if body := sprintSevenGit(t, f.checkout, "cat-file", "commit", merged); !strings.Contains(body, "\ngpgsig -----BEGIN SSH SIGNATURE-----") {
		t.Fatal("The runner's working-branch merge has no SSH signature.")
	}
	args, err := os.ReadFile(sshArgs)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(args), "\n"), "\n")
	want := []string{"-Y", "sign", "-n", "git", "-f", key}
	if len(lines) != 14 || !slices.Equal(lines[:6], want) || !slices.Equal(lines[7:13], want) ||
		filepath.Base(lines[6]) == lines[6] || filepath.Base(lines[13]) == lines[13] {
		t.Fatalf("The two SSH signer calls did not receive Git's normal arguments: %q.", lines)
	}

	t.Run("LockedGPG", func(t *testing.T) {
		// Serial. The cases share the parent fixture (config, f).
		machines := partThreeASnapshot(t, "the signing machine", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchRunnersResponse], error) {
			return f.page.WatchRunners(ctx, connect.NewRequest(&webv1.WatchRunnersRequest{}))
		}).GetAll().GetRunners()
		var machineName string
		for _, machine := range machines {
			if machine.GetId() == f.id {
				machineName = machine.GetName()
				break
			}
		}
		if machineName == "" {
			t.Fatal("The enrolled signing machine was missing from the machines watch.")
		}
		gnupg := t.TempDir()
		t.Cleanup(func() { _ = exec.Command(gpgconf, "--homedir", gnupg, "--kill", "gpg-agent").Run() })
		botRun(t, gpg, "--homedir", gnupg, "--batch", "--pinentry-mode", "loopback", "--passphrase", "paired-key-passphrase",
			"--quick-generate-key", "Locked Signer <locked@example.invalid>", "ed25519", "sign", "1d")
		botRun(t, gpgconf, "--homedir", gnupg, "--kill", "gpg-agent")
		pidFile := filepath.Join(home, "locked-signer-pid")
		gpgWrapper := filepath.Join(home, "gpg-sign")
		// This owner configuration refuses pin entry. The key remains protected
		// and the probe runs without a desktop prompt.
		botWriteExecutable(t, gpgWrapper, "printf '%s\\n' \"$$\" > "+botShellQuote(pidFile)+"\nexec "+
			botShellQuote(gpg)+" --homedir "+botShellQuote(gnupg)+" --pinentry-mode error \"$@\"")
		for _, setting := range [][2]string{
			{"gpg.format", "openpgp"}, {"gpg.openpgp.program", gpgWrapper}, {"user.signingKey", "locked@example.invalid"},
		} {
			sprintSevenGit(t, f.checkout, "config", "--file", config, setting[0], setting[1])
		}
		botLocalCommit(t, f.checkout, "locked-work")
		result, outcome, elapsed := f.push(t, "locked-work", "locked-work", 35*time.Second)
		sentence := "Signing needs the key unlocked on " + machineName + "."
		if outcome != "failed" || result.GetFailure() != sentence ||
			result.GetFailureReason() != linkv1.PushFailureReason_PUSH_FAILURE_REASON_SIGNING_NEEDS_UNLOCK || elapsed >= 35*time.Second ||
			sprintNineBranchCommit(t, repo, "locked-work") != "" {
			t.Fatalf("The locked signing command settled as %s with %v in %s.", outcome, result, elapsed)
		}
		f.requireBell(t, sentence)
		pidData, err := os.ReadFile(pidFile)
		pid, parseErr := strconv.Atoi(strings.TrimSpace(string(pidData)))
		if err != nil || parseErr != nil || pid <= 0 || !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			t.Fatal("The locked signing attempt did not leave an observed, fully exited signing process.")
		}
	})
}

func botSigningProgram(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("The signing check needs %s: %v.", name, err)
	}
	return path
}

func botRun(t *testing.T, program string, args ...string) {
	t.Helper()
	ctx, cancel := fixtureContext(t, 12*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v. %s", filepath.Base(program), err, out)
	}
}

func botShellQuote(path string) string { return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'" }

func botWriteExecutable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func (f *botPaired) useAgentSandbox(t *testing.T, program string) {
	t.Helper()
	f.run.stop(t)
	// The runner mounts a start's script when its folder lies beside the adapter, and each agent
	// has a private home, which its sandbox shows at the owner's home path.
	scripts := filepath.Join(filepath.Dir(f.tools.AdapterPath), "scripts")
	if err := os.Rename(f.scripts, scripts); err != nil {
		t.Fatalf("Could not move the scripts beside the stand-in: %v", err)
	}
	f.scripts, f.tools.ScriptDirectory, f.opts.Runner.ScriptDirectory = scripts, scripts, scripts
	f.agentHomes = filepath.Join(f.opts.StateDir, "sandbox", "homes")
	getenv := f.opts.Getenv
	home := getenv("HOME")
	f.mu.Lock()
	scenario := f.lifecycleFixture.scenario
	f.lifecycleFixture.scenario = func(id string, start *linkv1.StartAgent) []byte {
		var cfg map[string]json.RawMessage
		if err := json.Unmarshal(scenario(id, start), &cfg); err != nil {
			panic(err)
		}
		for name, path := range map[string]string{"marks": id + "-", "journal": id + "-journal"} {
			value, err := json.Marshal(filepath.Join(home, path))
			if err != nil {
				panic(err)
			}
			cfg[name] = value
		}
		body, err := json.Marshal(cfg)
		if err != nil {
			panic(err)
		}
		return body
	}
	f.mu.Unlock()
	f.opts.Getenv = func(name string) string {
		if name == "PATH" {
			return getenv(name) + ":/usr/bin:/bin"
		}
		return getenv(name)
	}
	f.opts.Runner.Bubblewrap = program
	f.run = startRunner(t, f.opts)
	f.leg = f.nextWelcomed(t, "the stream of the confined agent fixture")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	f.describeLeadChoice(t)
}

// scriptWorkerCommit makes the stand-in perform a Git commit in its real agent worktree.
func (f *botPaired) scriptWorkerCommit(t *testing.T, confined bool) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	scenario := f.lifecycleFixture.scenario
	f.lifecycleFixture.scenario = func(id string, start *linkv1.StartAgent) []byte {
		body := scenario(id, start)
		if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
			return body
		}
		var cfg map[string]json.RawMessage
		if err := json.Unmarshal(body, &cfg); err != nil {
			panic(err)
		}
		checks := []isolationCheck{
			isoWrite("worker.txt", "The worker's change.\n"), isoRun("git", "add", "worker.txt"),
			isoRun("git", "commit", "-m", "The worker's change"),
		}
		if confined {
			checks = append(checks, isoRead("~/.gitconfig"))
		}
		turns, err := json.Marshal([][]isolationAction{{isoChecks("worker-commit", checks...)}})
		if err != nil {
			panic(err)
		}
		cfg["turns"] = turns
		body, err = json.Marshal(cfg)
		if err != nil {
			panic(err)
		}
		return body
	}
}

func (f *botPaired) workerCommit(t *testing.T, workerID string, confined bool) (*webv1.Agent, string) {
	t.Helper()
	worker := f.worktreeOf(t, workerID)
	start, _ := f.startAgentOf(t, workerID)
	f.waitMarker(t, start, "worker-commit")
	outcomes := readSprintSevenFile[[]isolationOutcome](t, f.marker(start, "worker-commit"))
	want := 3
	if confined {
		want++
	}
	if len(outcomes) != want {
		t.Fatalf("The worker reported %d command outcomes, want %d.", len(outcomes), want)
	}
	for _, attempt := range outcomes {
		if !attempt.OK {
			t.Fatalf("A Git worker check failed with %s. %s", attempt.Error, attempt.Text)
		}
	}
	if confined {
		for _, section := range []string{"commit", "tag", "push"} {
			if !strings.Contains(outcomes[3].Text, "["+section+"]\n\tgpgSign = false") {
				t.Fatalf("The agent's Git configuration did not disable %s signing.", section)
			}
		}
	}
	return worker, sprintSevenGit(t, worker.GetWorktreePath(), "rev-parse", "HEAD")
}

func TestBotIdentityG5MachineCredentials(t *testing.T) {
	t.Parallel()
	f := newBotPaired(t)
	f.connectPersonal(t)
	remote := filepath.Join(t.TempDir(), "other-forge.git")
	sprintSevenGit(t, f.checkout, "init", "--bare", remote)
	f.setRemote(t, remote)
	f.setTurns(func(_ *linkv1.StartAgent, _ bool) [][]sprintNineAction {
		return [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "list_projects", Result: "projects"})}}
	})
	_, project, start := f.repositoryAgent(t, "Check the credentials for the other forge")
	f.fields(t, start, "projects")
	folder := f.project(t, project, "the project folder", func(p *webv1.Project) bool { return p.GetFolderId() != "" }).GetFolderId()
	credential := f.credentials(t, folder)
	if !credential.GetMachineCredentials() || credential.GetToken() != "" || credential.GetApiBase() != "" ||
		credential.GetPushPath() != linkv1.PushPath_PUSH_PATH_GIT {
		t.Fatal("The other forge did not get the machine's credential path.")
	}
	local := botLocalCommit(t, f.checkout, "other-forge")
	reply := f.pushOK(t, "other-forge", "other-forge", 0)
	if got := sprintSevenGit(t, remote, "rev-parse", "refs/heads/other-forge"); got != local || got != reply.GetRemoteCommit() {
		t.Fatal("The runner did not push the original commit to the repository's local remote.")
	}
}

// G6. Creation callbacks and five push refusals can take over 20 seconds on a loaded host.
func TestBotIdentityG6Failures(t *testing.T) {
	t.Parallel()
	f := newBotPaired(t)
	state := func() string {
		start := botStartManifest(t, f.connections)
		address, err := url.Parse(start.GetPostAddress())
		if err != nil {
			t.Fatal(err)
		}
		return address.Query().Get("state")
	}
	f.checkCallbackError(t, state()+"-wrong", "paired-manifest-code", "GitHub's answer did not match this server.")
	f.checkCallbackError(t, state(), "expired-manifest-code", "GitHub's answer expired.")
	f.github.advance(-2 * time.Hour)
	expired := state()
	f.github.advance(time.Hour + time.Second)
	f.checkCallbackError(t, expired, "paired-manifest-code", "GitHub's answer expired.")

	// The clock remains behind the runner during pushes.
	f.github.setTime(time.Now().Add(-8 * time.Minute))
	f.github.ownerLifetime.Store(11 * 60)
	f.github.installationLifetime.Store(15 * 60)
	f.connectApp(t)
	local := botLocalCommit(t, f.checkout, "refusal-work")
	f.setRemote(t, "https://github.com/Octo/outside.git")
	f.pushError(t, "refusal-work", "outside", "The App of Octo cannot reach outside.")
	f.setRemote(t, "https://github.com/Octo/shop.git")

	f.github.rateLimited.Store(true)
	rate, outcome, elapsed := f.push(t, "refusal-work", "rate-limited", 15*time.Second)
	f.github.rateLimited.Store(false)
	if outcome != "failed" || rate.GetFailure() != "GitHub's rate limit stopped the push." || elapsed < time.Second {
		t.Fatalf("The rate-limited push settled as %s with %v after %s.", outcome, rate, elapsed)
	}
	repo := f.github.repository("shop")
	if sprintNineBranchCommit(t, repo, "rate-limited") != "" || sprintNineBranchCommit(t, f.github.repository("outside"), "outside") != "" {
		t.Fatal("A refused push advanced a branch.")
	}

	sprintSevenGit(t, f.checkout, "switch", "-c", "concurrent", "main")
	concurrent := botCommit(t, f.checkout, "concurrent.txt", "Someone else moved the remote branch")
	sprintSevenGit(t, f.checkout, "push", repo, concurrent+":refs/heads/moved")
	f.pushError(t, "refusal-work", "moved", "The branch moved on GitHub.")
	if got := sprintSevenGit(t, f.checkout, "rev-parse", "refs/remotes/origin/moved"); got != concurrent {
		t.Fatalf("The runner fetched %s for the moved branch, want %s.", got, concurrent)
	}
	if got := sprintSevenGit(t, repo, "rev-parse", "refs/heads/moved"); got != concurrent || got == local {
		t.Fatal("The runner displaced the other writer's commit.")
	}

	next := restBReadSettings(t, f.settings)
	next.GithubAs = webv1.GithubAs_GITHUB_AS_OWNER
	restBSave(t, f.settings, next)
	f.github.advance(6 * time.Minute)
	f.github.refreshDenied.Store(true)
	const ended = "The owner's authorization of Octo ended."
	f.pushError(t, "refusal-work", "ended", ended)
	f.requireBell(t, ended)
	if row := botAccounts(t, f.connections).GetAccounts()[0]; row.GetOwnerAuthorized() {
		t.Fatal("The App row was still authorized after the refresh token was refused.")
	}

	next = restBReadSettings(t, f.settings)
	next.GithubAs = webv1.GithubAs_GITHUB_AS_BOT
	restBSave(t, f.settings, next)
	// The provider still issues a valid token and allows Git reads. It refuses
	// the token when the runner first uses it to publish.
	f.github.refusePublication.Store(true)
	const revoked = "GitHub refused the App of Octo."
	refusal, outcome, _ := f.push(t, "refusal-work", "revoked", 15*time.Second)
	if outcome != "failed" || refusal.GetFailure() != revoked ||
		refusal.GetFailureReason() != linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED ||
		sprintNineBranchCommit(t, repo, "revoked") != "" {
		t.Fatalf("The refused publication settled as %s with %v.", outcome, refusal)
	}
	f.requireBell(t, revoked)
	if row := botAccounts(t, f.connections).GetAccounts()[0]; !row.GetRefused() {
		t.Fatal("Connections did not mark the revoked App as refused.")
	}

	// Refreshing the installation clears its refusal and drops its cached token.
	// This time the provider refuses to issue a fresh token.
	f.github.refusePublication.Store(false)
	f.checkCallback(t, "/github/app/installed", url.Values{
		"setup_action": {"update"}, "installation_id": {botInstallID},
	}, "")
	if row := botAccounts(t, f.connections).GetAccounts()[0]; row.GetRefused() {
		t.Fatal("Connections did not clear the refusal after GitHub updated the installation.")
	}
	f.github.revoked.Store(true)
	f.pushError(t, "refusal-work", "revoked-before-token", revoked)
	if row := botAccounts(t, f.connections).GetAccounts()[0]; !row.GetRefused() {
		t.Fatal("Connections did not mark the App refused after the credential request failed.")
	}
	f.requireBellCount(t, revoked, 2)
}

func (f *botPaired) checkCallbackError(t *testing.T, state, code, sentence string) {
	t.Helper()
	f.checkCallback(t, "/github/app/created", url.Values{"state": {state}, "code": {code}}, sentence)
}

func (f *botPaired) checkCallback(t *testing.T, path string, query url.Values, sentence string) {
	t.Helper()
	client := *f.web
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+path+"?"+query.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	redirect, err := r.Location()
	if err != nil || r.StatusCode != http.StatusSeeOther {
		t.Fatalf("The callback returned HTTP %d with redirect %v and error %v.", r.StatusCode, redirect, err)
	}
	// The interface reads its route and its query from the fragment.
	screen, err := url.Parse(redirect.Fragment)
	if err != nil || screen.Path != "/settings" || screen.Query().Get("github_app_error") != sentence {
		t.Fatalf("The callback returned to %v, want %q.", redirect, sentence)
	}
}

func (f *botPaired) requireBell(t *testing.T, sentence string) {
	t.Helper()
	f.requireBellCount(t, sentence, 1)
}

func (f *botPaired) requireBellCount(t *testing.T, sentence string, want int) {
	t.Helper()
	notifications := lgtmv1connect.NewNotificationServiceClient(f.web, f.server.URL)
	first := partThreeASnapshot(t, "the failure bell", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchNotificationsResponse], error) {
		return notifications.WatchNotifications(ctx, connect.NewRequest(&webv1.WatchNotificationsRequest{}))
	})
	count := 0
	for _, entry := range first.GetAll().GetNotifications() {
		if entry.GetTitle() == sentence {
			count++
		}
	}
	if count != want {
		t.Fatalf("The bell showed %q %d times, want %d.", sentence, count, want)
	}
}

// The website, the callback flow, and browser startup can take over 20 seconds.
func TestBotIdentityBrowserConnections(t *testing.T) {
	t.Parallel()
	f := newBotPaired(t)
	f.github.installOnly.Store(true)
	project, _ := f.create(t, &webv1.CreateProjectRequest{Goal: "Show this GitHub project's identity setting"})
	f.setProjectActor(t, project, webv1.GithubAs_GITHUB_AS_OWNER)
	repositories := partThreeASnapshot(t, "the browser project's GitHub repository", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchRepositoriesResponse], error) {
		return f.projects.WatchRepositories(ctx, connect.NewRequest(&webv1.WatchRepositoriesRequest{}))
	}).GetAll().GetRepositories()
	if !slices.ContainsFunc(repositories, func(repo *webv1.Repository) bool {
		return repo.GetId() == f.repositoryID && repo.GetRemote() == "https://github.com/Octo/shop.git"
	}) {
		t.Fatal("The browser project's repository did not have the GitHub remote on the repositories watch.")
	}
	// The browser is in a network namespace. Bridge the stand-in through a
	// Unix socket on its own origin, just as runPairedBrowser does for Studio.
	dir, err := os.MkdirTemp("", "bg")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "provider")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	provider := &http.Server{Handler: f.github, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = provider.Serve(listener) }()
	defer provider.Close()
	u, err := url.Parse(f.provider)
	if err != nil {
		t.Fatal(err)
	}
	runPairedBrowser(t, f.server.URL, "connect and authorize the GitHub App", botBrowserScript,
		"LGTM_BOT_PROVIDER_SOCKET="+socket, "LGTM_BOT_PROVIDER_PORT="+u.Port(),
		"LGTM_BOT_PROVIDER="+f.provider, "LGTM_BOT_PROJECT="+project, "LGTM_BOT_PERSONAL_TOKEN="+s1RepoGitHubToken)
	f.github.mu.Lock()
	posted := f.github.manifest.posted
	f.github.mu.Unlock()
	if posted != 1 {
		t.Fatalf("The loopback GitHub provider accepted %d manifest forms, want one.", posted)
	}
}

const botBrowserScript = `
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { signIn } from './src/client/ui/e2e/real-server/support.ts';

const closeStudio = await bridge();
process.env.LGTM_REAL_SERVER_SOCKET = process.env.LGTM_BOT_PROVIDER_SOCKET;
process.env.LGTM_REAL_SERVER_PORT = process.env.LGTM_BOT_PROVIDER_PORT;
const closeProvider = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const base = process.env.LGTM_POOL_URL;
  const page = await browser.newPage({ baseURL: base });
  page.setDefaultTimeout(12_000);
  const check = expect.configure({ timeout: 12_000 });
  const settings = '/#/settings?section=connections';
  await signIn(page, '/settings?section=connections');
  await page.goto(settings);
  await page.getByRole('button', { name: 'Connect GitHub', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Connect GitHub' });
  await check(dialog.getByText('Use a personal token')).toBeVisible();
  await check(dialog.getByRole('radio', { name: 'My account' })).toBeChecked();
  await check(dialog.getByRole('radio', { name: 'Organization' })).toBeVisible();

  const provider = process.env.LGTM_BOT_PROVIDER;
  const form = page.waitForRequest(request => request.url().startsWith(provider + '/settings/apps/new?'));
  await dialog.getByRole('button', { name: 'Create a GitHub App' }).click();
  const request = await form;
  expect(request.method()).toBe('POST');
  expect([...new URLSearchParams(request.postData()).keys()]).toEqual(['manifest']);

  const app = page.getByRole('row').filter({ hasText: 'lgtm-studio-octo[bot]' });
  await check(page).toHaveURL(base + settings);
  await check(app.getByText('Not authorized', { exact: true })).toBeVisible();
  await check(app.getByRole('link', { name: 'App on GitHub' })).toBeVisible();
  await check(app.getByRole('link', { name: 'Installation on GitHub' })).toBeVisible();
  const authorize = page.waitForRequest(request => request.url().startsWith(provider + '/login/oauth/authorize?'));
  await app.getByRole('button', { name: 'Authorize on GitHub' }).click();
  await authorize;
  await check(app.getByText('Authorized', { exact: true })).toBeVisible();

  await page.getByRole('button', { name: 'Connect another account' }).click();
  await dialog.getByLabel('Personal access token').fill(process.env.LGTM_BOT_PERSONAL_TOKEN);
  await dialog.getByRole('button', { name: 'Connect', exact: true }).click();
  const token = page.getByRole('row').filter({ has: page.getByText('Personal token', { exact: true }) });
  await check(token).toContainText('Octo');
  await check(app).toBeVisible();
  const picker = page.getByRole('group', { name: 'GitHub uses' });
  const appMode = picker.getByRole('button', { name: 'GitHub App' });
  const tokenMode = picker.getByRole('button', { name: 'Personal token' });
  const serviceIdentity = page.getByRole('group', { name: 'Pushes and pull requests appear as' });
  await check(appMode).toHaveAttribute('aria-pressed', 'true');
  await serviceIdentity.getByRole('button', { name: 'Me' }).click();
  await check(serviceIdentity.getByRole('button', { name: 'Me' })).toHaveAttribute('aria-pressed', 'true');
  const projectURL = '/#/p/' + process.env.LGTM_BOT_PROJECT + '/settings';
  const projectName = page.getByRole('textbox', { name: 'Name', exact: true });
  const identity = page.getByRole('combobox', { name: 'On GitHub, appear as' });
  await page.goto(projectURL);
  await check(projectName).toBeVisible();
  await check(identity).toHaveValue('me');
  await page.goto(settings);
  await tokenMode.click();
  await check(tokenMode).toHaveAttribute('aria-pressed', 'true');
  await check(serviceIdentity).toHaveCount(0);
  await page.goto(projectURL);
  await check(projectName).toBeVisible();
  await check(identity).toHaveCount(0);
  await page.goto(settings);
  await appMode.click();
  await check(serviceIdentity.getByRole('button', { name: 'Me' })).toHaveAttribute('aria-pressed', 'true');
  await page.goto(projectURL);
  await check(identity).toHaveValue('me');
} finally {
  await browser?.close();
  await closeProvider();
  await closeStudio();
}
`

func TestBotIdentityStandInWritesTreesAndServesGit(t *testing.T) {
	t.Parallel()
	g := newBotGitHub(t)
	checkout, _, _ := gitCheckout(t)
	g.seed(t, checkout)
	repo := g.repository("shop")
	base := sprintSevenGit(t, checkout, "rev-parse", "HEAD")
	baseTree := sprintSevenGit(t, checkout, "rev-parse", "HEAD^{tree}")
	if err := os.Remove(filepath.Join(checkout, "subfolder", "tracked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a linked target", filepath.Join(checkout, "link")); err != nil {
		t.Fatal(err)
	}
	tip := botCommit(t, checkout, "another-file", "A file, a deletion and a symbolic link")
	token := g.addInstallationToken("shop")

	call := func(method, action string, fields any, status int) string {
		t.Helper()
		body, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "/repos/Octo/shop/git/"+action, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s returned %d, want %d: %s", action, w.Code, status, w.Body)
		}
		var reply struct{ SHA string }
		if json.Unmarshal(w.Body.Bytes(), &reply) != nil {
			t.Fatal("The stand-in returned invalid object JSON.")
		}
		return reply.SHA
	}
	blob := call("POST", "blobs", map[string]string{
		"content": base64.StdEncoding.EncodeToString([]byte("A file, a deletion and a symbolic link\n")), "encoding": "base64",
	}, http.StatusCreated)
	link := call("POST", "blobs", map[string]string{
		"content": base64.StdEncoding.EncodeToString([]byte("a linked target")), "encoding": "base64",
	}, http.StatusCreated)
	tree := call("POST", "trees", map[string]any{"base_tree": baseTree, "tree": []map[string]any{
		{"path": "subfolder/tracked", "mode": "100644", "type": "blob", "sha": nil},
		{"path": "another-file", "mode": "100644", "type": "blob", "sha": blob},
		{"path": "link", "mode": "120000", "type": "blob", "sha": link},
	}}, http.StatusCreated)
	if want := sprintSevenGit(t, checkout, "rev-parse", tip+"^{tree}"); tree != want {
		t.Fatalf("The stand-in wrote tree %s, want %s.", tree, want)
	}
	commit := call("POST", "commits", map[string]any{
		"tree": tree, "message": "Publish the changed tree", "parents": []string{base},
	}, http.StatusCreated)
	call("PATCH", "refs/heads/main", map[string]any{"sha": commit, "force": false}, http.StatusOK)
	call("PATCH", "refs/heads/main", map[string]any{"sha": base, "force": false}, http.StatusUnprocessableEntity)
	if got := sprintSevenGit(t, repo, "rev-parse", "refs/heads/main"); got != commit {
		t.Fatal("The stand-in did not retain the last fast-forward head.")
	}

	server := g.serve(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = checkout
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + s1RepoGitHubToken))
		cmd.Env = append(fixtureGitEnv(), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: Basic "+basic, "GIT_TERMINAL_PROMPT=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Git smart HTTP %s failed: %v. %s", args[0], err, out)
		}
		return string(out)
	}
	address := server + "/Octo/shop.git"
	git("push", address, tip+":refs/heads/over-http")
	if read := git("ls-remote", address, "refs/heads/over-http"); !strings.HasPrefix(read, tip+"\t") {
		t.Fatal("The stand-in's smart HTTP branch does not have the pushed commit.")
	}
}

func TestBotIdentityStandInChecksAppAndRotatesOwnerTokens(t *testing.T) {
	t.Parallel()
	g := newBotGitHub(t)
	now := g.now().Unix()
	encode := base64.RawURLEncoding.EncodeToString
	claims, err := json.Marshal(map[string]any{"iss": botClientID, "iat": now - 60, "exp": now + 540})
	if err != nil {
		t.Fatal(err)
	}
	unsigned := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(nil, g.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	jwt := unsigned + "." + encode(sig)
	var mint struct {
		Token     string
		ExpiresAt time.Time `json:"expires_at"`
	}
	request := func(path, credential, contentType, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+credential)
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s returned HTTP %d, want %d.", path, w.Code, want)
		}
		return w
	}
	const mintPath = "/app/installations/" + botInstallID + "/access_tokens"
	const selected = `{"repositories":["shop"],"permissions":{"contents":"write","pull_requests":"write","workflows":"write"}}`
	w := request(mintPath, jwt, "application/json", selected, http.StatusCreated)
	if json.Unmarshal(w.Body.Bytes(), &mint) != nil || !mint.ExpiresAt.Equal(g.now().Add(time.Hour)) {
		t.Fatal("The installation reply did not contain its one-hour expiry.")
	}
	if repository, valid := g.installationScope(mint.Token); !valid || repository != "shop" {
		t.Fatal("The minted token did not carry the selected repository.")
	}
	request(mintPath, unsigned+".invalid", "application/json", selected, http.StatusUnauthorized)
	request(mintPath, jwt, "application/json", strings.Replace(selected, "shop", "outside", 1), http.StatusUnprocessableEntity)
	g.revoked.Store(true)
	request(mintPath, jwt, "application/json", selected, http.StatusUnauthorized)
	if _, valid := g.installationScope(mint.Token); valid {
		t.Fatal("The revoked App's installation token remained valid.")
	}

	exchange := func(form url.Values) map[string]any {
		t.Helper()
		form.Set("client_id", botClientID)
		form.Set("client_secret", botClientSecret)
		w := request("/login/oauth/access_token", "", "application/x-www-form-urlencoded", form.Encode(), http.StatusOK)
		var reply map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	first := exchange(url.Values{"code": {"paired-owner-code"}})
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {botInitialRefresh}}
	second := exchange(refresh)
	refused := exchange(refresh)
	if first["access_token"] != botOwnerAccess(0) || second["access_token"] != botOwnerAccess(1) ||
		second["refresh_token"] != botOwnerRefresh(1) || refused["error"] != "bad_refresh_token" ||
		g.isOwnerToken(botOwnerAccess(0)) || !g.isOwnerToken(botOwnerAccess(1)) {
		t.Fatal("Refreshing did not replace both credentials and refuse reuse.")
	}
}
