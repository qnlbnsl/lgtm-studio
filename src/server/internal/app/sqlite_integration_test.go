package app

import (
	"context"
	"crypto/ed25519"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/attachments"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/checkouts"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/labels"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/signins"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func sqliteCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A damaged database must stop startup with useful guidance even when
// the affected table is empty. The user should never see a raw SQL error.
func TestSQLitePropertyRecoveryGuidance(t *testing.T) {
	t.Parallel()
	cfg, keys := localConfig(t), new(testUserKeys)
	closeApp(t, startLocal(t, cfg, keys))
	db, err := openLocalStore(t.Context(), cfg.DataFolder, false)
	sqliteCheck(t, err)
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "ALTER TABLE test_statement_properties DROP COLUMN byte_offset")
		return err
	})
	db.Close()
	sqliteCheck(t, err)

	server, err := StartWithLinkSeams(t.Context(), cfg, nil, LinkSeams{LocalKeys: keys})
	if err == nil {
		closeApp(t, server)
		t.Fatal("server started without the required edit fields")
	}
	message := err.Error()
	for _, text := range []string{"0009_properties.sql", "test evidence", "copy the entire data folder", "Restore a known-good backup"} {
		if !strings.Contains(message, text) {
			t.Fatalf("startup omitted %q: %v", text, err)
		}
	}
	if strings.Contains(message, cfg.DataFolder) || strings.Contains(message, cfg.Password) {
		t.Fatal("startup included private workspace details")
	}
}

func sqliteMigrate(t *testing.T, db *store.Store) {
	t.Helper()
	ctx := t.Context()
	parts := []store.Migrations{
		auth.Migrations(), vault.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), agents.Migrations(), roles.Migrations(), teams.Migrations(),
		connections.Migrations(), usage.Migrations(), board.Migrations(), workflow.Migrations(),
		requests.Migrations(), signins.Migrations(), testruns.Migrations(), attachments.Migrations(),
		settings.Migrations(), terminals.Migrations(), notify.Migrations(), previews.Migrations(),
		actions.Migrations(), agentfiles.Migrations(), harnesssettings.Migrations(), mockups.Migrations(),
		labels.Migrations(), checkouts.Migrations(), modelpolicy.Migrations(), chats.Migrations(),
		architecture.Migrations(),
	}
	sqliteCheck(t, db.Migrate(ctx, parts...))
	sqliteCheck(t, db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		for _, part := range parts {
			files, err := fs.ReadDir(part.Files, ".")
			if err != nil {
				return err
			}
			var version int
			if err := tx.QueryRow(ctx, "SELECT version FROM schema_migrations WHERE part=$1", part.Part).Scan(&version); err != nil {
				return err
			}
			if version != len(files) {
				t.Errorf("%s schema version is %d, want %d", part.Part, version, len(files))
			}
		}
		return nil
	}))
	sqliteCheck(t, db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := settings.LockGitHubMode(ctx, tx); err != nil {
			return err
		}
		return settings.ReconcileGitHubMode(ctx, tx)
	}))
}

// Each boot owns its listener, lock, database and feed. The test supplies a fixed synthetic
// signing key and uses the production website and machine services over loopback HTTP/2.
func sqliteServices(t *testing.T, path string, owner *http.Client, password string, hooks ...func(*store.Store, *requests.Service, *board.Board)) *projectApp {
	t.Helper()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, path)
	sqliteCheck(t, err)
	t.Cleanup(db.Close)
	lock, err := db.AcquireServerInstance(ctx, time.Second)
	sqliteCheck(t, err)
	t.Cleanup(func() { sqliteCheck(t, lock.Close(context.Background())) })
	sqliteCheck(t, lock.Check(ctx))
	sqliteMigrate(t, db)
	pw, err := auth.NewPassword(password)
	sqliteCheck(t, err)
	sqliteCheck(t, auth.Reconcile(ctx, db, &pw))

	registry, hub := machines.NewRegistry(), link.NewHub()
	state := link.NewState(db, registry, hub)
	sqliteCheck(t, state.ClearConnections(ctx))
	follower, err := store.StartFollower(ctx, db, func(err error) { t.Errorf("following changes: %v", err) })
	sqliteCheck(t, err)
	t.Cleanup(follower.Close)
	sessions := auth.NewSessions(db, pw)
	repos := projects.NewService(db, sessions, registry, state, follower, ctx)
	leads := agents.NewService(db, sessions, registry, state, repos, follower, ctx, agents.Limits{})
	policy := modelpolicy.New(modelpolicy.Options{
		Store: db, Sessions: sessions, Follower: follower, Shutdown: ctx,
		Online: hub.Online, RequireRunnerPolicy: true, ReadUsage: modelPolicyUsage,
	})
	leads.SetModelPolicy(policy)
	state.SetCommandPolicy(leads.CheckCommandModel)
	repos.SetAgentLifecycle(leads)
	library := &roles.Library{}
	library.UseStartSetup(agentfiles.Starts{Record: link.RecordStartFiles})
	repos.SetRoles(library)
	leads.SetRoles(library)
	workflows := workflow.NewService(db)
	work := board.New(db, registry, workflows)
	work.SetModelPolicy(policy)
	repos.SetProjectStages(work)
	repos.SetSavedReadUp(chats.SavedReadUp)
	agentFiles := agentfiles.NewService(agentfiles.Options{Store: db, Sessions: sessions, Follower: follower, Shutdown: ctx})
	repos.SetProjectText(projectText(agentFiles))
	tools := teams.New(leads)
	tools.SetRepositoryChats(chats.New(db, leads, repos))
	sqliteCheck(t, tools.Register(state))
	repos.SetProjectRuleRemovals(requests.RecordDeletedProjectRules)
	sqliteCheck(t, registerAgentHooks(state, leads, nil))
	sqliteCheck(t, leads.ForgetUnconnectedDialogs(ctx))
	sqliteCheck(t, registerProjectHooks(state, repos))
	reqs := requests.NewService(db, sessions, registry, state, follower, ctx)
	reqs.SetAgentMessages(leads.SendOwnerAnswer)
	reqs.SetExtrasNotice(leads.SendNotice)
	sqliteCheck(t, registerRequestHooks(state, reqs, leads))
	for _, hook := range hooks {
		hook(db, reqs, work)
	}
	sqliteCheck(t, state.SealSprintFiveParts())

	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	url := "http://" + server.Listener.Addr().String()
	origins, err := auth.NewOriginPolicy(url, nil)
	sqliteCheck(t, err)
	site := settings.NewService(db, sessions, follower, ctx, settings.Options{FallbackAddress: url, ModelDefaults: policy})
	sqliteCheck(t, site.LoadWebsiteAccess(ctx))
	key := ed25519.NewKeyFromSeed(fixtureSeed[:])
	tokens := machines.NewTokens(db, registry, machines.Issuer{PublicURL: url, ServerKey: key.Public().(ed25519.PublicKey)})
	clients := machines.NewService(db, sessions, registry, tokens).
		WithFollower(follower).WithWatchShutdown(ctx).WithLink(state).WithCommands(state)
	stream := link.NewStreamingService(ctx, db, tokens, registry, state, hub, key, link.Options{Commands: state})
	calls := machinecalls.NewHub(machinecalls.Limits{})
	tools.SetMockups(mockups.New(mockups.Options{Store: db, Machines: calls}).CallTool)
	stream.SetServe(func(ctx context.Context, machineID, streamID string, stream link.ServeStream) error {
		return calls.ServeForLink(ctx, machineID, streamID, stream, hub.Wake)
	})
	// The consent for the map tools of the Architecture part decides the map tools of a start, as
	// in the server (issue 2447).
	maps, err := architecture.New(architecture.Options{Store: db, Sessions: sessions, Follower: follower, Shutdown: ctx})
	sqliteCheck(t, err)
	leads.SetMapConsent(maps.MapForAgents)
	files := checkouts.New(db, calls, machinecalls.NewReceipts(db), leads)
	files.SetRemoteCommands(state)
	files.SetStartImport(repos.StartImport, testruns.StageImport)
	var workers sync.WaitGroup
	workers.Go(func() { stream.Run(ctx, follower) })
	t.Cleanup(workers.Wait)
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Config.Handler = api.NewHandler(api.Options{
		Sessions: sessions, Origins: origins, Session: api.NewSessionService(pw, sessions),
		Clients: clients, Link: stream, Projects: repos, Agents: leads, Settings: site, Requests: reqs, Files: files.Files(),
		Architecture: maps, Workspaces: repos, AgentFiles: agentFiles,
	})
	server.Start()
	return &projectApp{
		cfg: config.Config{PublicURL: url, Password: password}, http: owner,
		web:      lgtmv1connect.NewProjectServiceClient(owner, url),
		machines: lgtmv1connect.NewRunnerServiceClient(owner, url),
		session:  lgtmv1connect.NewSessionServiceClient(owner, url),
		link:     linkv1connect.NewLinkServiceClient(&http.Client{Transport: owner.Transport}, url),
	}
}

// A simulated runner answers the command sent after its installed harness report.
// The command and the acknowledgement can reach the runner in either order.
func sqliteDescribeHarness(t *testing.T, peer *projectPeer) {
	t.Helper()
	number := peer.mark + 1
	peer.send(t, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: &linkv1.Event{
		Number: number, Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{
			Harnesses: []*linkv1.Harness{{Name: "codex", Version: proto.String("fixture-harness")}},
		}},
	}}})
	var command *linkv1.Command
	for i := 0; i < 2; i++ {
		frame := peer.receive(t)
		switch {
		case frame.GetEventAck().GetThrough() == number:
			peer.mark = number
		case frame.GetCommand().GetDescribeHarness().GetHarness() == "codex":
			command = frame.GetCommand()
		default:
			t.Fatal("Unexpected frame during harness discovery.")
		}
	}
	if peer.mark != number || command.GetId() == "" {
		t.Fatal("The runner must receive the acknowledgement and a description command.")
	}
	const model = "gpt-6.1-sol"
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
		CommandId: command.Id, Harness: "codex",
		Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
			AdapterVersion: "fixture-adapter", SignedIn: true,
			Models: []*linkv1.HarnessModel{{
				Id: model, Label: "Sol", CanonicalModel: proto.String(model),
				LaunchTiers: []webv1.ModelLaunchTier{webv1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD},
				Efforts:     []*linkv1.HarnessOption{{Id: "medium", Label: "Medium"}, {Id: "high", Label: "High"}},
			}},
			Modes: []*linkv1.HarnessOption{{Id: "agent", Label: "Automatic review"}},
		}},
	}}})
	peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
}

func TestSQLiteWorkspaceRestart(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	owner := appClient(t)
	const goal = "Explain how the fixture sorts an empty list."
	const answer = "It returns an empty list."
	const followUp = "Which test covers that case?"
	const title = "Empty list behavior"
	var repo *webv1.Repository
	var projectID, agentID string
	var position uint64
	send := func(ctx context.Context, client lgtmv1connect.AgentServiceClient) (*connect.Response[webv1.SendMessageResponse], error) {
		return client.SendMessage(ctx, projectRequest(&webv1.SendMessageRequest{AgentId: agentID, Text: followUp}, "sqlite-prompt"))
	}
	// Returning from each subtest joins the workers and closes the database before the next boot.
	if !t.Run("create", func(t *testing.T) {
		// Serial. Each step reopens the database left by the preceding step.
		ctx := t.Context()
		f := sqliteServices(t, path, owner, fixturePassword)
		requireSignedIn(t, owner, f.cfg, false)
		signIn(t, owner, f.cfg)
		machine := f.join(t)
		capacity := &linkv1.Facts{Os: "Fixture", Cores: 2, AgentLimit: 2, Isolation: &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		}}
		peer := f.onlineWithFacts(t, machine, capacity)
		sqliteDescribeHarness(t, peer)

		repositories := f.watch(t)
		before := nextProjectFrame(t, repositories)
		if before.GetAll() == nil || len(before.GetAll().GetRepositories()) != 0 {
			t.Fatal("A new workspace must have no repositories.")
		}
		const folder = "/work/fixture"
		facts := projectFacts(folder, "fixture", "https://git.example.test/team/fixture")
		added := requireProjectAdd(t, f.add(t, peer, machine.ID, folder, "sqlite-add", nil, facts), machine.ID, folder)
		saved := nextProjectFrame(t, repositories)
		if !proto.Equal(saved.GetSaved(), added.GetRepository()) || saved.GetPosition().GetValue() <= before.GetPosition().GetValue() {
			t.Fatal("The repository watch missed the new folder or failed to advance.")
		}
		update, err := f.web.UpdateRepository(ctx, projectRequest(&webv1.UpdateRepositoryRequest{
			RepositoryId: added.GetRepository().GetId(), MainBranch: "stable",
		}, "sqlite-main"))
		sqliteCheck(t, err)
		repo = update.Msg.GetRepository()
		if repo.GetMainBranch() != "stable" || !proto.Equal(nextProjectFrame(t, repositories).GetSaved(), repo) {
			t.Fatal("The repository watch did not publish the main branch change.")
		}

		create := &webv1.CreateProjectRequest{
			RunnerId: machine.ID, RepositoryId: repo.GetId(), Kind: webv1.ProjectKind_PROJECT_KIND_WORK,
			Goal: goal, Harness: "codex",
		}
		if _, err := f.web.CreateProject(ctx, projectRequest(create, "sqlite-unavailable")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("A machine without Codex isolation received a start or the wrong refusal: %v", err)
		}
		capacity.Isolation.NestedHarnesses = []string{"codex"}
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_Facts{Facts: capacity}})
		created, err := f.web.CreateProject(ctx, projectRequest(create, "sqlite-create"))
		sqliteCheck(t, err)
		projectID, agentID = created.Msg.GetProjectId(), created.Msg.GetLeadAgentId()
		start := peer.receive(t).GetCommand()
		resolution := created.Msg.GetModelResolution()
		if projectID == "" || agentID == "" || start.GetStartAgent().GetAgentId() != agentID ||
			start.GetStartAgent().GetWorktreeStartPoint() != "stable" || resolution == nil {
			t.Fatal("The lead command does not match the project, its branch or its model selection.")
		}
		observed := &webv1.ModelObservedSelection{
			ResolutionId: resolution.Id, Selection: resolution.Selection, Placement: resolution.Placement,
		}
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
			AgentId: agentID, StartId: start.Id, RunId: machine.RunID, SessionId: "fixture-session",
			ObservedSelection: observed, WorktreePath: proto.String("/work/fixture-lead"),
		}}})
		peer.result(t, start, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
		client := lgtmv1connect.NewAgentServiceClient(owner, f.cfg.PublicURL)
		thread, err := client.WatchThread(ctx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: agentID}))
		sqliteCheck(t, err)
		defer thread.Close()
		if !thread.Receive() || len(thread.Msg().GetAll().GetItems()) != 1 ||
			thread.Msg().GetAll().GetItems()[0].GetText() != goal {
			t.Fatalf("The opening thread lost the goal: %v", thread.Err())
		}
		position = thread.Msg().GetPosition().GetValue()
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
			AgentId: agentID, StartId: start.Id, RunId: machine.RunID, Turn: 1, ItemId: projectTestID(t),
			Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
			Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: answer}},
		}}})
		if !thread.Receive() || thread.Msg().GetSaved().GetText() != answer || thread.Msg().GetPosition().GetValue() <= position {
			t.Fatalf("The thread watch did not deliver the answer at a newer position: %v", thread.Err())
		}
		position = thread.Msg().GetPosition().GetValue()
		finish := func(turn uint64) {
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
				AgentId: agentID, StartId: start.Id, RunId: machine.RunID, Turn: turn,
				Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: observed,
			}}})
		}
		finish(1)
		sent, err := send(ctx, client)
		sqliteCheck(t, err)
		command := peer.receive(t).GetCommand()
		if sent.Msg.GetItem() != 3 || command.GetPrompt().GetTurn() != sent.Msg.GetTurn() || command.GetPrompt().GetText() != followUp {
			t.Fatal("The stored follow-up did not dispatch as a new turn.")
		}
		peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
		finish(sent.Msg.GetTurn())
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: agentID, StartId: start.Id, RunId: machine.RunID, WorktreeRemoved: true,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED, ObservedSelection: observed,
		}}})
		updated, err := f.web.UpdateProject(ctx, projectRequest(&webv1.UpdateProjectRequest{
			ProjectId: projectID, Name: proto.String(title),
		}, "sqlite-rename"))
		sqliteCheck(t, err)
		if updated.Msg.GetProject().GetName() != title {
			t.Fatal("The rename did not take effect.")
		}
	}) {
		return
	}

	if !t.Run("reopen", func(t *testing.T) {
		// Serial. Each step reopens the database left by the preceding step.
		ctx := t.Context()
		f := sqliteServices(t, path, owner, fixturePassword)
		requireSignedIn(t, owner, f.cfg, true)
		reopened := nextProjectFrame(t, f.watch(t))
		if reopened.GetPosition().GetValue() <= position {
			t.Fatal("The durable feed position was lost on restart.")
		}
		checkProjectSnapshot(t, reopened, reopened.GetPosition().GetValue(), []*webv1.Repository{repo})
		projects, err := f.web.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
		sqliteCheck(t, err)
		defer projects.Close()
		if !projects.Receive() || len(projects.Msg().GetAll().GetProjects()) != 1 {
			t.Fatalf("The project did not survive restart: %v", projects.Err())
		}
		p := projects.Msg().GetAll().GetProjects()[0]
		if p.GetId() != projectID || p.GetName() != title || p.GetLeadAgentId() != agentID || p.GetGoal() != goal {
			t.Fatal("The project and its thread lost their association on restart.")
		}
		client := lgtmv1connect.NewAgentServiceClient(owner, f.cfg.PublicURL)
		replay, err := send(ctx, client)
		sqliteCheck(t, err)
		if replay.Msg.GetItem() != 3 {
			t.Fatal("The repeated request did not return its original receipt.")
		}
		page := func() *connect.Request[webv1.ListThreadItemsRequest] {
			return connect.NewRequest(&webv1.ListThreadItemsRequest{AgentId: agentID, Before: 100})
		}
		thread, err := client.ListThreadItems(ctx, page())
		sqliteCheck(t, err)
		var messages []string
		for _, item := range thread.Msg.GetItems() {
			if item.GetText() != "" {
				messages = append(messages, item.GetText())
			}
		}
		if len(messages) != 3 || messages[0] != goal || messages[1] != answer || messages[2] != followUp {
			t.Fatalf("Unexpected conversation after replay: %q", messages)
		}
		_, err = f.web.ArchiveProject(ctx, projectRequest(&webv1.ArchiveProjectRequest{ProjectId: projectID}, "sqlite-archive"))
		sqliteCheck(t, err)
		if !projects.Receive() || !projects.Msg().GetSaved().GetArchived() {
			t.Fatalf("The archive was not published: %v", projects.Err())
		}
		_, err = f.web.DeleteProject(ctx, projectRequest(&webv1.DeleteProjectRequest{ProjectId: projectID}, "sqlite-delete"))
		sqliteCheck(t, err)
		if !projects.Receive() || projects.Msg().GetRemovedId() != projectID {
			t.Fatalf("The deletion was not published: %v", projects.Err())
		}
		if _, err = client.ListThreadItems(ctx, page()); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("Reading a deleted project's thread returned %v", err)
		}
	}) {
		return
	}

	t.Run("rotate_password", func(t *testing.T) {
		// Serial. Each step reopens the database left by the preceding step.
		f := sqliteServices(t, path, owner, replacementPassword)
		requireSignedIn(t, owner, f.cfg, false)
		signIn(t, owner, f.cfg)
		_, err := f.session.SignOut(t.Context(), connect.NewRequest(&webv1.SignOutRequest{}))
		sqliteCheck(t, err)
		requireSignedIn(t, owner, f.cfg, false)
	})
}

// A project that starts from a workspace holds a copy of its text. The workspace keeps its members
// and its deletion on the local store.
func TestSQLiteWorkspaces(t *testing.T) {
	t.Parallel()
	owner := appClient(t)
	f := sqliteServices(t, filepath.Join(t.TempDir(), "workspaces.sqlite"), owner, fixturePassword)
	signIn(t, owner, f.cfg)
	machine := f.join(t)
	peer := f.onlineWithFacts(t, machine, &linkv1.Facts{Os: "Fixture", Cores: 2, AgentLimit: 2, Isolation: &linkv1.Isolation{
		Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		NestedHarnesses: []string{"codex"},
	}})
	sqliteDescribeHarness(t, peer)
	var ids []string
	for _, name := range []string{"site", "service"} {
		folder := "/work/" + name
		added := requireProjectAdd(t, f.add(t, peer, machine.ID, folder, "add-"+name, nil,
			projectFacts(folder, name, "https://git.example.test/team/"+name)), machine.ID, folder)
		ids = append(ids, added.GetRepository().GetId())
	}
	groups := lgtmv1connect.NewWorkspaceServiceClient(owner, f.cfg.PublicURL)
	watch, err := groups.WatchWorkspaces(t.Context(), connect.NewRequest(&webv1.WatchWorkspacesRequest{}))
	sqliteCheck(t, err)
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil || len(watch.Msg().GetAll().GetWorkspaces()) != 0 {
		t.Fatalf("A new server must have no workspace: %v", watch.Err())
	}
	const text = "Both sides share one contract."
	save := &webv1.SaveWorkspaceRequest{Name: "Shop", RepositoryIds: []string{ids[1], ids[0]}, Instructions: text}
	saved, err := groups.SaveWorkspace(t.Context(), projectRequest(save, "workspace-save"))
	sqliteCheck(t, err)
	group := saved.Msg.GetWorkspace()
	if !watch.Receive() || !proto.Equal(watch.Msg().GetSaved(), group) || len(group.GetRepositoryIds()) != 2 || group.GetRepositoryIds()[0] != ids[1] {
		t.Fatalf("The watch did not deliver the saved workspace: %v", watch.Err())
	}

	create := &webv1.CreateProjectRequest{RunnerId: machine.ID, RepositoryId: ids[0], Goal: "Draw the first page.", Harness: "codex",
		WorkspaceId: group.GetId()}
	created, err := f.web.CreateProject(t.Context(), projectRequest(create, "workspace-project"))
	sqliteCheck(t, err)
	if start := peer.receive(t).GetCommand().GetStartAgent(); start.GetAgentId() != created.Msg.GetLeadAgentId() {
		t.Fatal("The lead of the project did not start.")
	}
	files := lgtmv1connect.NewAgentFilesServiceClient(owner, f.cfg.PublicURL)
	level, err := files.WatchLevel(t.Context(), connect.NewRequest(&webv1.WatchLevelRequest{ProjectId: new(created.Msg.GetProjectId())}))
	sqliteCheck(t, err)
	defer level.Close()
	if !level.Receive() || level.Msg().GetAll().GetLevels()[0].GetText() != text {
		t.Fatalf("The project did not get the text of its workspace: %v", level.Err())
	}

	save = &webv1.SaveWorkspaceRequest{WorkspaceId: group.GetId(), BaseRevision: 1, Name: "Shop", RepositoryIds: ids[1:]}
	_, err = groups.SaveWorkspace(t.Context(), projectRequest(save, "workspace-change"))
	sqliteCheck(t, err)
	create.Goal = "Draw the second page."
	if _, err := f.web.CreateProject(t.Context(), projectRequest(create, "workspace-left")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A repository that left the workspace must be refused, got %v.", err)
	}
	_, err = groups.DeleteWorkspace(t.Context(), projectRequest(&webv1.DeleteWorkspaceRequest{WorkspaceId: group.GetId(), BaseRevision: 2}, "workspace-delete"))
	sqliteCheck(t, err)
	if !watch.Receive() || watch.Msg().GetSaved().GetRevision() != 2 || !watch.Receive() || watch.Msg().GetRemovedId() != group.GetId() {
		t.Fatalf("The watch did not deliver the change and the deletion: %v", watch.Err())
	}
}

func TestSQLiteRepositoryCreation(t *testing.T) {
	t.Parallel()
	owner := appClient(t)
	f := sqliteServices(t, filepath.Join(t.TempDir(), "creation.sqlite"), owner, fixturePassword)
	signIn(t, owner, f.cfg)
	machine := f.join(t)
	const root = "/work/repos"
	peer := f.onlineWithFacts(t, machine, &linkv1.Facts{Os: "Fixture", Cores: 2, RepositoryRoot: proto.String(root)})
	for _, name := range []string{"empty", "starter"} {
		setup := &webv1.RepositoryCreation{}
		if name == "starter" {
			setup.Files = map[string]string{".gitignore": "bin/", "README.md": "Hello"}
		}
		request := &webv1.CreateRepositoryRequest{RunnerId: machine.ID, Name: name, Setup: setup}
		key := "sqlite-create-" + name
		send := func() (*connect.Response[webv1.CreateRepositoryResponse], error) {
			return f.web.CreateRepository(t.Context(), projectRequest(request, key))
		}
		call := beginProjectRPC(t, send)
		command := peer.receive(t).GetCommand()
		makeRepo := command.GetMakeRepository()
		if makeRepo.GetSeed() == nil || makeRepo.ExpectedRoot != root || makeRepo.Name != name || makeRepo.Seed.Probe {
			t.Fatal("The SQLite service lost the reviewed setup.")
		}
		facts := &linkv1.FolderFacts{ResolvedPath: root + "/" + name, Name: name, MainBranch: "main",
			CheckedOutBranch: proto.String("main"), Clean: true}
		if len(setup.Files) > 0 {
			facts.FirstCommit = proto.String(strings.Repeat("a", 40))
			facts.CurrentCommit = facts.FirstCommit
			facts.RootCommits = []string{*facts.FirstCommit}
		}
		report := func(cmd *linkv1.Command, probe bool) {
			t.Helper()
			if cmd.GetMakeRepository().GetOperationId() != makeRepo.OperationId || cmd.GetMakeRepository().GetSeed().GetProbe() != probe {
				t.Fatal("The retained operation issued the wrong command.")
			}
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_RepositoryMade{RepositoryMade: &linkv1.RepositoryMade{
				OperationId: makeRepo.OperationId, CommandId: cmd.Id, Result: &linkv1.RepositoryMade_Facts{Facts: facts},
			}}})
			peer.result(t, cmd, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
		}
		if name == "starter" {
			// A cancellation can race with the final rename. Status can inspect
			// the resulting folder, but only an explicit retry may register it.
			peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED, peer.mark)
			if connect.CodeOf(call.Wait(t).err) != connect.CodeDeadlineExceeded {
				t.Fatal("An interrupted operation must remain unresolved.")
			}
			request.StatusOnly = true
			call = beginProjectRPC(t, send)
			report(peer.receive(t).GetCommand(), true)
			partial := call.Wait(t)
			if partial.err != nil || !partial.reply.Msg.FolderCreated || partial.reply.Msg.Repository != nil {
				t.Fatalf("The status check failed to report just the folder. %v", partial.err)
			}
			request.StatusOnly = false
			call = beginProjectRPC(t, send)
			report(peer.receive(t).GetCommand(), true)
			command = peer.receive(t).GetCommand()
		}
		report(command, false)
		got := call.Wait(t)
		if got.err != nil || !got.reply.Msg.FolderCreated || got.reply.Msg.GetRepository().GetId() == "" {
			t.Fatalf("The SQLite service did not save %s. %v", name, got.err)
		}
		request.StatusOnly = true
		status, err := f.web.CreateRepository(t.Context(), projectRequest(request, key))
		if err != nil || !proto.Equal(status.Msg, got.reply.Msg) {
			t.Fatalf("The retained result changed. %v", err)
		}
	}
}
