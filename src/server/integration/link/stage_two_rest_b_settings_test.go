package linktest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// B1. A saved revision changes enrollment, new workers and a project merge. A stale page
// cannot overwrite it. Two worker starts and a repository agent can take over 20 seconds.
func TestStageTwoRestBServiceSettings(t *testing.T) {
	t.Parallel()
	t.Run("RevisionAndEnrollment", func(t *testing.T) {
		t.Parallel()
		requirePostgres(t)
		s := startPairedServer(t, servertest.Options{Password: fixturePassword})
		page := s.Clients(t)
		settings := restBSettings(s)
		first := restBReadSettings(t, settings)
		stale := proto.CloneOf(first)
		const address = "https://studio.example.invalid"
		first.PublicAddress = address
		restBSave(t, settings, first)
		_, err := settings.SetServiceSettings(t.Context(), s1RepoKeyed(&webv1.SetServiceSettingsRequest{
			BaseRevision: stale.GetRevision(), Settings: stale,
		}))
		restBCheckError(t, err, connect.CodeAborted, "The settings changed since you opened them.")

		enrollment, err := page.CreateRunnerToken(t.Context(), connect.NewRequest(&webv1.CreateRunnerTokenRequest{}))
		if err != nil {
			t.Errorf("Could not issue the machine token: %v.", err)
			return
		}
		encoded, found := strings.CutPrefix(enrollment.Msg.GetToken(), "lgtm1_")
		wire, decodeErr := base64.RawURLEncoding.DecodeString(encoded)
		var token linkv1.JoinToken
		if !found || decodeErr != nil || proto.Unmarshal(wire, &token) != nil {
			t.Error("The new machine token did not contain a readable enrollment payload.")
		} else if token.GetAddress() != address || enrollment.Msg.GetAddress() != address {
			t.Errorf("The new machine token contains %q and the page shows %q, want %q.", token.GetAddress(), enrollment.Msg.GetAddress(), address)
		}
	})
	t.Run("WorkerIdentityPushAndMerge", restBWorkerIdentityPushAndMerge)
}

func restBWorkerIdentityPushAndMerge(t *testing.T) {
	t.Parallel()
	f := newBotPaired(t)
	f.connectApp(t)
	configureGovernedLead(t, f.sprintSixFixture, false)
	settings := f.settings
	owner := restBReadSettings(t, settings)
	owner.GithubAs, owner.RemoveAgentCredits = webv1.GithubAs_GITHUB_AS_OWNER, true
	saved := restBSave(t, settings, owner)

	const workGoal = "Verify the identity on worker commits"
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again {
			return nil
		}
		switch openingGoal(start) {
		case workGoal:
			return [][]sprintNineAction{{restBStartWorker("owner-worker"), nineWait("use-bot"),
				restBStartWorker("bot-worker"), nineText("The workers have started.")}}
		case "Merge the credit fixture":
			return [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge", ArgumentsFile: "merge-arguments"})}}
		}
		return nil
	})
	restBCaptureWorkerIdentity(f.s1RepoFixture)
	sprintSevenGit(t, f.checkout, "branch", "integration")
	target := "integration"
	project, lead := f.create(t, &webv1.CreateProjectRequest{Goal: workGoal, MergeTarget: &target})
	leadStart, _ := f.startAgentOf(t, lead)
	folderID := f.project(t, project, "the project folder", func(p *webv1.Project) bool { return p.GetFolderId() != "" }).GetFolderId()
	ownerWorker := restBWorkerID(t, f.sprintNineFixture, leadStart, "owner-worker")
	const octo = "Octo <7+Octo@users.noreply.github.com>"
	if identity := restBCommitAsWorker(t, f.s1RepoFixture, ownerWorker); identity != octo+" / "+octo {
		t.Errorf("The owner worker committed as %q, want %s as author and committer.", identity, octo)
	}
	restBPush(t, f, folderID, ownerWorker, false)

	saved.GithubAs = webv1.GithubAs_GITHUB_AS_BOT
	restBSave(t, settings, saved)
	f.release(t, leadStart, "use-bot")
	botWorker := restBWorkerID(t, f.sprintNineFixture, leadStart, "bot-worker")
	t.Run("BotIdentityAndPushToken", func(t *testing.T) {
		// Serial. The cases share the parent fixture (botWorker, f).
		const bot = botName + " <" + botEmail + ">"
		if identity := restBCommitAsWorker(t, f.s1RepoFixture, botWorker); identity != bot+" / "+bot {
			t.Errorf("The bot worker committed as %q, want the GitHub App bot as author and committer.", identity)
		}
		restBPush(t, f, folderID, botWorker, true)
	})
	f.log.wait(t, sprintSixWait, "the project lead to finish its turn", lead, sprintFiveIdle)
	worktree := f.leadWorktree(t, lead)
	if err := os.WriteFile(filepath.Join(worktree, "credits.txt"), []byte("The project change.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	projectHead := sprintNineCommit(t, worktree, "A project change")
	_, _, mergeStart := f.repositoryAgent(t, "Merge the credit fixture")
	f.writeArguments(t, mergeStart, "merge-arguments", map[string]any{"project_id": project,
		"message": "Merge the credit fixture\n\nCo-Authored-By: Coding Agent <coding-agent@example.invalid>\nGenerated with Test Harness"})
	if outcome := s1RepoText(f.fields(t, mergeStart, "merge"), "outcome"); outcome != "sent" {
		t.Errorf("The working-branch merge returned %q, want sent.", outcome)
		return
	}
	merged := f.project(t, project, "the working-branch merge", func(p *webv1.Project) bool {
		return p.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED
	})
	commit := merged.GetMerge().GetMergeCommit()
	s1RepoRequireMergeCommit(t, f.checkout, target, commit, projectHead)
	body := sprintSevenGit(t, f.checkout, "show", "-s", "--format=%B", commit)
	if !strings.Contains(body, "Merge the credit fixture") || strings.Contains(body, "Co-Authored-By:") || strings.Contains(body, "Generated with") {
		t.Errorf("The merge message is %q, want the requested title with the agent credits removed.", body)
	}
}

func restBPush(t *testing.T, f *botPaired, folderID, workerID string, bot bool) {
	t.Helper()
	var linkToken string
	for _, call := range f.relay.sideCalls() {
		if call.method == "CallTool" && !call.failed {
			linkToken = call.token
		}
	}
	if linkToken == "" || folderID == "" {
		t.Fatal("The paired runner did not provide an authenticated link and folder for the token request.")
	}
	req := connect.NewRequest(&linkv1.GetPushTokenRequest{FolderId: folderID})
	req.Header().Set(sprintSevenTokenHeader, linkToken)
	res, err := f.server.Link().GetPushToken(t.Context(), req)
	as := "the owner"
	if bot {
		as = "the bot"
	}
	if err != nil {
		t.Errorf("GetPushToken for %s returned %s, want the selected account's credentials.", as, connect.CodeOf(err))
		return
	}
	msg := res.Msg
	login := msg.GetIdentity().GetName()
	if expiry := msg.GetExpiresAt().AsTime(); expiry.Before(time.Now()) || expiry.After(time.Now().Add(time.Hour)) {
		t.Errorf("GetPushToken for %s returned an expiry outside the next hour.", as)
	}
	if bot {
		scope, valid := f.github.installationScope(msg.GetToken())
		if login != botName || msg.GetIdentity().GetEmail() != botEmail ||
			msg.GetPushPath() != linkv1.PushPath_PUSH_PATH_GITHUB_API || !valid || scope != "shop" {
			t.Error("GetPushToken did not return a separate GitHub App bot identity and token.")
			return
		}
	} else if login != "Octo" || msg.GetIdentity().GetEmail() != "7+Octo@users.noreply.github.com" ||
		msg.GetPushPath() != linkv1.PushPath_PUSH_PATH_GIT || !f.github.isOwnerToken(msg.GetToken()) {
		t.Error("GetPushToken did not return the connected owner's identity and token.")
		return
	}

	// Exercise the credentials returned beside the stream in an independent Git push to a
	// disposable remote. The remote checks them before it calls Git's backend.
	root := t.TempDir()
	repo := filepath.Join(root, "remote.git")
	sprintSevenGit(t, root, "init", "--bare", repo)
	sprintSevenGit(t, repo, "config", "http.receivepack", "true")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Root: "/",
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, token, ok := r.BasicAuth()
		if !ok || user != login || token != msg.GetToken() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer remote.Close()
	worker := f.worktreeOf(t, workerID)
	cmd := exec.CommandContext(t.Context(), git, "push", remote.URL+"/remote.git", "HEAD:refs/heads/worker")
	cmd.Dir = worker.GetWorktreePath()
	credentials := base64.StdEncoding.EncodeToString([]byte(login + ":" + msg.GetToken()))
	cmd.Env = append(fixtureGitEnv(), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic "+credentials)
	if err := cmd.Run(); err != nil {
		t.Errorf("The local Git push using the returned credentials for %s failed: %v.", as, err)
		return
	}
	if got, want := sprintSevenGit(t, repo, "rev-parse", "refs/heads/worker"),
		sprintSevenGit(t, cmd.Dir, "rev-parse", "HEAD"); got != want {
		t.Errorf("The local remote has %s, want the worker's pushed commit %s.", got, want)
	}
}

// B2. The paired lead stays in its running turn across the real server program's restart.
// Building and starting the server program and waiting for the restarted link can take over 20 seconds.
func TestStageTwoRestBAboutAndRestart(t *testing.T) {
	t.Parallel()
	t.Run("AboutUpdateAndExit", func(t *testing.T) {
		t.Parallel()
		requirePostgres(t)
		binary := restBServerProgram(t)
		server := startPairedServer(t, servertest.Options{Password: fixturePassword})
		server.Clients(t)
		settings := restBSettings(server)
		noSource, err := settings.CheckForUpdate(t.Context(), connect.NewRequest(&webv1.CheckForUpdateRequest{}))
		if err != nil || noSource.Msg.GetResult() != webv1.UpdateCheck_UPDATE_CHECK_NO_SOURCE {
			t.Errorf("The update check without a release source returned %v, %v.", noSource, err)
		}

		const newest = "9999.0.0"
		releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"version": newest})
		}))
		defer releases.Close()
		const dataFolder = "/var/lib/lgtm-rest-b-fixture"
		env := server.Environment()
		env["LGTM_RELEASE_URL"], env["LGTM_DATA_FOLDER"] = releases.URL, dataFolder
		server.Stop(t)
		process := restBStartServer(t, binary, server.URL, env)
		server.Clients(t)

		session := lgtmv1connect.NewSessionServiceClient(server.HTTPClient, server.URL)
		discovery, err := session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
		if err != nil {
			t.Fatalf("Could not read the server's website contract: %v.", err)
		}
		about, err := settings.GetServerStatus(t.Context(), connect.NewRequest(&webv1.GetServerStatusRequest{}))
		if err != nil {
			t.Errorf("About could not read the server status: %v.", err)
		} else if m := about.Msg; m.GetVersion() == "" || m.GetVersion() != discovery.Msg.GetVersion() ||
			m.GetContract() == 0 || m.GetContract() != discovery.Msg.GetContract() ||
			!m.GetStartedAt().IsValid() || m.GetDataFolder() != dataFolder || !m.GetDatabaseOk() ||
			m.GetVault() != webv1.VaultState_VAULT_STATE_READY || m.GetMachines() != 0 || m.GetMachinesOnline() != 0 ||
			m.GetLicence() != "Apache License 2.0" {
			t.Errorf("About returned %v, want the configured data folder, a version and start time, ready database and vault, zero machines and Apache License 2.0.", m)
		}
		update, err := settings.CheckForUpdate(t.Context(), connect.NewRequest(&webv1.CheckForUpdateRequest{}))
		if err != nil || update.Msg.GetResult() != webv1.UpdateCheck_UPDATE_CHECK_NEWER || update.Msg.GetNewestVersion() != newest {
			t.Errorf("The loopback release source returned %v, %v. Want newer version %s.", update, err, newest)
		}
		restBRestartServer(t, settings, process)
	})
	t.Run("WorkingLeadContinues", restBWorkingLeadContinues)
}

func restBRestartServer(t *testing.T, settings lgtmv1connect.SettingsServiceClient, process <-chan error) bool {
	t.Helper()
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	watch, err := settings.WatchServiceSettings(ctx, connect.NewRequest(&webv1.WatchServiceSettingsRequest{}))
	if err != nil {
		t.Fatalf("Could not open a settings watch before restart: %v.", err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("Could not read the settings snapshot before restart: %v.", watch.Err())
	}
	if _, err := settings.RestartServer(t.Context(), s1RepoKeyed(&webv1.RestartServerRequest{})); err != nil {
		t.Errorf("RestartServer refused the owner's request: %v.", err)
		return false
	}
	for watch.Receive() {
	}
	if ctx.Err() != nil {
		t.Error("The open settings watch did not end when the server was restarted.")
	}
	var exit *exec.ExitError
	if err := receive(t, process, "the restarted server program to exit"); !errors.As(err, &exit) || exit.ExitCode() != 75 {
		t.Errorf("The server process exited with %v, want status 75.", err)
		return false
	}
	return true
}

func restBWorkingLeadContinues(t *testing.T) {
	t.Parallel()
	f := newS1RepoFixture(t, lifecycleOptions{})
	binary := restBServerProgram(t)
	settings := restBSettings(f.server)
	f.setTurns(func(_ *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again {
			return nil
		}
		return [][]sprintNineAction{{nineMark("working"), nineWait("continue"), nineText("The same turn continued after restart.")}}
	})
	_, lead := f.create(t, &webv1.CreateProjectRequest{Goal: "Keep this lead working through a restart"})
	leadStart, _ := f.startAgentOf(t, lead)
	f.waitMarker(t, leadStart, "working")

	env := f.server.Environment()
	f.server.Stop(t)
	process := restBStartServer(t, binary, f.server.URL, env)
	f.nextWelcomed(t, "the lead's runner to reconnect to the server program")
	f.server.Clients(t)
	about, err := settings.GetServerStatus(t.Context(), connect.NewRequest(&webv1.GetServerStatusRequest{}))
	if err != nil || about.Msg.GetMachines() != 1 {
		t.Errorf("About returned %v, %v. Want one enrolled machine.", about, err)
	}
	if !restBRestartServer(t, settings, process) {
		return
	}
	restBStartServer(t, binary, f.server.URL, env)
	f.nextWelcomed(t, "the same runner to reconnect after the restart")
	f.server.Clients(t)
	f.release(t, leadStart, "continue")
	f.waitThread(t, lead, "the existing lead's turn to continue after the restart", func(items []*webv1.ThreadItem) bool {
		return hasText(items, "The same turn continued after restart.")
	})
	if got := f.startsOf(lead); len(got) != 1 || got[0] != leadStart {
		t.Errorf("The lead had %v starts, want only its original start.", got)
	}
}

// B5. The owner lowers the limit while a worker is running. The machine receives the
// setting, the next worker waits for a place, and the first worker finishes its original turn. A
// raised limit starts the waiting worker by itself.
func TestStageTwoRestBMachineLimit(t *testing.T) {
	t.Parallel()
	f := newS1RepoFixture(t, lifecycleOptions{})
	const goal = "Lower the limit during a worker turn"
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again {
			return nil
		}
		switch openingGoal(start) {
		case goal:
			return [][]sprintNineAction{{restBStartWorker("first"), nineWait("try-second"), restBStartWorker("second")}}
		case "first":
			return [][]sprintNineAction{{nineMark("running"), nineWait("finish"), nineText("The first worker completed its turn.")}}
		case "second":
			return [][]sprintNineAction{{nineMark("running")}}
		}
		return nil
	})
	_, lead := f.create(t, &webv1.CreateProjectRequest{Goal: goal})
	leadStart, _ := f.startAgentOf(t, lead)
	first := restBWorkerID(t, f.sprintNineFixture, leadStart, "first")
	firstStart, _ := f.startAgentOf(t, first)
	f.waitMarker(t, firstStart, "running")
	prior := waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE).GetAgentLimit()
	if prior <= 1 {
		t.Fatal("The test machine must advertise space for a lead and at least one worker.")
	}
	checkStanding := func(limit uint32) {
		t.Helper()
		revision := scalar[uint64](t, f.db, "SELECT state_revision FROM machines WHERE id=$1", f.id)
		delay := f.upstream.delay(t, func(cmd *linkv1.Command) bool {
			return cmd.GetSetState().GetState().GetRevision() > revision
		})
		defer delay.open()
		if _, err := f.page.SetRunnerAgentLimit(t.Context(), s1RepoKeyed(&webv1.SetRunnerAgentLimitRequest{Id: f.id, Limit: limit})); err != nil {
			t.Errorf("Could not set machine limit %d: %v.", limit, err)
			return
		}
		page := waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
		want := limit
		if want == 0 {
			want = prior
		}
		if page.GetAgentLimit() != want || page.GetAgentLimitByOwner() != (limit != 0) {
			t.Errorf("The page shows limit %d (owner set %v), want %d (owner set %v).",
				page.GetAgentLimit(), page.GetAgentLimitByOwner(), want, limit != 0)
		}
		select {
		case cmd := <-delay.arrived:
			got := cmd.GetSetState().GetState()
			if got.GetAgentLimit() != limit || (got.AgentLimit != nil) != (limit != 0) {
				t.Errorf("The machine received limit %d (present %v), want %d (present %v).",
					got.GetAgentLimit(), got.AgentLimit != nil, limit, limit != 0)
			}
			delay.open()
			waitFor(t, 5*time.Second, "the runner to acknowledge the changed standing", func() bool {
				result, ok := f.resultOf(f.leg, cmd.GetId(), cmd.GetAttempt())
				return ok && result.outcome == commandDone
			})
		case <-time.After(3 * time.Second):
			t.Errorf("Changing the machine limit to %d sent no new standing to the runner.", limit)
		}
	}
	checkStanding(1)
	f.release(t, leadStart, "try-second")
	record := f.record(t, leadStart, "second")
	var queued *linkv1.StartWorkerResult
	for _, call := range f.relay.sideCalls() {
		request, ok := call.request.(*linkv1.CallToolRequest)
		reply, answered := call.reply.(*linkv1.CallToolResponse)
		if ok && answered && request.GetAgentId() == lead && request.GetStartWorker().GetTask() == "second" {
			queued = reply.GetStartWorker()
		}
	}
	if record.refused() || queued.GetQueuedStartId() == "" || queued.GetWorkerId() != "" {
		t.Errorf("The second worker got %v, want a waiting start.", queued)
	}
	f.release(t, firstStart, "finish")
	f.waitThread(t, first, "the first worker's original turn to finish", func(items []*webv1.ThreadItem) bool {
		return hasText(items, "The first worker completed its turn.")
	})
	checkStanding(0)
	var second string
	waitFor(t, 45*time.Second, "the waiting worker to start by itself", func() bool {
		second = scalar[string](t, f.db, "SELECT coalesce((SELECT agent_id FROM workflow_queued_starts WHERE id=$1), '')", queued.GetQueuedStartId())
		return second != ""
	})
	secondStart, _ := f.startAgentOf(t, second)
	f.waitMarker(t, secondStart, "running")
}

// B6. Drive the real service stream directly so Git reads a real index and the runner sends the
// patch to the scripted adapter. The adapter's journal proves which text became the prompt. The
// Models settings choose the model for Git messages (docs/specs/2026-12-08-models-step-design.md).
func TestStageTwoRestBGeneratedMessage(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	page := server.Clients(t)
	opts := newClient(t, new(diagnostics))
	installVersionProbe(t, &opts)
	scripts := t.TempDir()
	checkout, _, _ := gitCheckout(t)
	model := modelPolicySession()
	const sonnet = "claude-sonnet-5-5"
	journal := filepath.Join(scripts, "prompts.jsonl")
	cfg := sprintSixConfig{Version: model.version, SessionID: sprintSixDescribe,
		Options: model.config(model.modes[0].id, sonnet, "medium", model.efforts)}
	const title = "Describe the indexed change"
	scenario := sprintSevenConfig{sprintSixConfig: cfg, Turns: [][]sprintSevenAction{{sevenText(title + ".\nAn explanation the page should remove.")}}}
	scenario.Journal = journal
	configure := func() {
		t.Helper()
		data, err := json.Marshal(scenario)
		if err != nil || writeLifecycleFile(filepath.Join(scripts, "describe.json"), data) != nil {
			t.Fatal("Could not configure the generation adapter.")
		}
	}
	configure()
	attachSprintFiveRunner(&opts, sprintSixTools(t, scripts, nil))
	id := join(t, page, opts, server.URL)
	// The runner knows a main checkout that lies directly in its repositories folder.
	writeItemSevenSettings(t, opts.StateDir, filepath.Dir(checkout), 4)
	approve(t, page, id, "Message generation fixture")
	startRunner(t, opts)
	waitForClient(t, page, id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	projects := projectService(server)
	repo := requireAddReply(t, addFolder(t.Context(), projects, id, newPairedID(), checkout), id, checkout)
	account := setupProjectAccounts(t, server, id, false)
	file := filepath.Join(checkout, "subfolder", "tracked")
	if err := os.WriteFile(file, []byte("index marker\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, checkout, "add", "subfolder/tracked")
	if err := os.WriteFile(file, []byte("unstaged marker\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := &webv1.ModelWorkKey{WorkKind: webv1.ModelWorkKind_MODEL_WORK_KIND_GIT_MESSAGES,
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_NONE, Complexity: webv1.ModelComplexity_MODEL_COMPLEXITY_NONE}
	saveSettingsModel(t, server, nil, key, sonnet, "medium")
	git := lgtmv1connect.NewGitServiceClient(copyProjectHTTPClient(server.HTTPClient), server.URL)
	req := &webv1.GenerateCommitMessageRequest{Checkout: &webv1.CheckoutRef{
		Place: &webv1.CheckoutRef_FolderId{FolderId: repo.GetFolder().GetId()},
	}}
	if res, err := git.GenerateCommitMessage(t.Context(), connect.NewRequest(req)); err != nil {
		t.Errorf("GenerateCommitMessage for the offered model returned %v.", err)
	} else {
		if got := res.Msg.GetModelResolution().GetSelection(); got.GetModelId() != sonnet || got.GetEffortId() != "medium" {
			t.Errorf("GenerateCommitMessage used the selection %v, want the saved model and effort.", got)
		}
		if got := res.Msg.GetMessage(); got != title {
			t.Errorf("GenerateCommitMessage returned %q, want %q.", got, title)
		}
		raw, err := os.ReadFile(journal)
		if err != nil || !strings.Contains(string(raw), "+index marker") || strings.Contains(string(raw), "unstaged marker") {
			t.Errorf("The generation adapter did not receive only the staged patch (journal read error %v).", err)
		}
	}
	// The saved choice stays when the machine stops offering its model, and then it cannot run.
	model.models = slices.DeleteFunc(model.models, func(option itemSevenOption) bool { return option.id == sonnet })
	scenario.Options = model.config(model.modes[0].id, model.models[0].id, "medium", model.efforts)
	configure()
	if _, err := page.ScanRunnerHarnesses(t.Context(), keyed(&webv1.ScanRunnerHarnessesRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	agents := lgtmv1connect.NewAgentServiceClient(copyProjectHTTPClient(server.HTTPClient), server.URL)
	waitFor(t, sprintSixWait, "the machine to stop offering the saved model", func() bool {
		choices := partThreeASnapshot(t, "harness choices", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchHarnessChoicesResponse], error) {
			return agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		}).GetAll().GetChoices()
		for _, choice := range choices {
			if choice.GetRunnerId() == id && choice.GetSignInId() == account && choice.GetDescription().GetSignedIn() {
				return !slices.ContainsFunc(choice.GetDescription().GetModels(), func(model *webv1.HarnessModel) bool { return model.GetId() == sonnet })
			}
		}
		return false
	})
	_, err := git.GenerateCommitMessage(t.Context(), connect.NewRequest(req))
	restBCheckError(t, err, connect.CodeFailedPrecondition, "The model assignment is missing, stale, blocked, or incompatible with this process. Start a newly resolved worker.")
}
