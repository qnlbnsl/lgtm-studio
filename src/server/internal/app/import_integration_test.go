package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestSQLiteDirectImport(t *testing.T) {
	t.Parallel()
	t.Run("deterministic discovery", func(t *testing.T) {
		testSQLiteImportProject(t, 11)
	})
	t.Run("target only tests", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, 10)
	})
	t.Run("GitHub destination", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, 8)
	})
	t.Run("fresh", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, 6)
	})
	// Two pages start the same import at once. One wins, and the other learns that the setup changed.
	t.Run("two starts at once", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, twoImportStarts)
	})
	t.Run("waits for its sign-in", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, waitingImport)
	})
}

// twoImportStarts is the fresh import, started twice before either checkout scan is answered.
const twoImportStarts = 7

// waitingImport is the fresh import on a machine that has not answered about its only sign-in.
const waitingImport = 9

func testSQLiteImportProject(t *testing.T, choice uint32) {
	twice := choice == twoImportStarts
	if twice {
		choice = 6
	}
	ctx := t.Context()
	owner := appClient(t)
	var db *store.Store
	f := sqliteServices(t, sqliteServicePath(t, "import.sqlite"), owner, fixturePassword, func(d *store.Store, _ *requests.Service, _ *board.Board) { db = d })
	signIn(t, owner, f.cfg)
	machine := f.join(t)
	peer := f.onlineWithFacts(t, machine, &linkv1.Facts{Os: "Fixture", Cores: 4, AgentLimit: 4, Isolation: &linkv1.Isolation{
		Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"}}})
	sqliteDescribeHarness(t, peer)
	const folder = "/work/fixture"
	address := "https://git.example.test/team/fixture"
	if choice == 8 {
		address = "https://github.com/team/fixture.git"
	}
	facts := projectFacts(folder, "fixture", address)
	repo := requireProjectAdd(t, f.add(t, peer, machine.ID, folder, "add-import", nil, facts), machine.ID, folder).GetRepository()
	// The consent for the map tools is on for the approved import and for the fresh direct import,
	// and off for the others. An import lead lists the map tools only while it is on, and the
	// repository agent of the repository's own project never lists them (issue 2447).
	mapShared := choice == 0 || choice == 6
	if mapShared {
		_, err := lgtmv1connect.NewArchitectureServiceClient(owner, f.cfg.PublicURL).SetArchitectureMapForAgents(ctx,
			projectRequest(&webv1.SetArchitectureMapForAgentsRequest{RepositoryId: repo.GetId(), On: true}, "share-map"))
		sqliteCheck(t, err)
	}
	if choice >= 6 {
		ctx, cancel := context.WithTimeout(ctx, testtime.Wait(t, 15*time.Second))
		defer cancel()
		calls := f.link.Serve(ctx)
		calls.RequestHeader().Set("Lgtm-Link-Token", peer.token)
		defer calls.CloseResponse()
		defer calls.CloseRequest()
		sqliteCheck(t, calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{}}}))
		if ready, err := calls.Receive(); err != nil || ready.GetReady() == nil {
			t.Fatalf("open setup stream: %v", err)
		}
		head, commit := strings.Repeat("a", 40), strings.Repeat("b", 40)
		files := lgtmv1connect.NewFileServiceClient(owner, f.cfg.PublicURL)

		inv := &webv1.RepositoryInventory{Head: head, Branch: "main", IsolatedSetup: true, SetupRead: webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
		if choice == 11 {
			inv.Discovery = &webv1.ImportDiscovery{WaitForScope: true, Assignments: []*webv1.ImportDiscoveryAssignment{{Part: "products", State: "reported", SingleProduct: true}, {Part: "architecture", State: "pending"}}}
			inv.Components = []*webv1.ArchitectureComponent{{Name: "web", Files: 2}}
		}
		if choice == 10 {
			inv.Discovery = &webv1.ImportDiscovery{Assignments: []*webv1.ImportDiscoveryAssignment{
				{Part: "products", State: "reported"}, {Part: "dependencies", State: "reported"}, {Part: "tests", State: "pending"},
			}}
			inv.TargetedImport, inv.Summary, inv.Source, inv.SetupRead = true, "Imported", commit, webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID
		}
		if choice == 8 {
			inv.ImportGithubRepository = "team/fixture"
		}
		run := func(action, key string) *webv1.RepositorySetupResponse {
			t.Helper()
			msg := &webv1.RepositorySetupRequest{Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: repo.Folders[0].Id}}, Head: head, ExpectedBranch: proto.String("main"), Action: action}
			if choice == 10 {
				msg.ImportParts = []string{"tests"}
			}
			if key == "unavailable-lead" {
				msg.ImportLead = &webv1.ImportLeadChoice{Harness: "missing"}
			}
			if strings.HasPrefix(key, "refused-lead") {
				msg.ImportLead = &webv1.ImportLeadChoice{Harness: "codex"}
				if key == "refused-lead-account" {
					msg.ImportLead.SignInId = proto.String(refusedSignIn)
				}
			}
			if choice == 8 && action == "start_import" {
				msg.ExpectedImportRepository = "team/fixture"
				if key == "stale-start" {
					msg.ExpectedImportRepository = "someone/else"
				}
			}
			var setup *webv1.RepositorySetupResponse
			done := storetest.Start(t, func() error {
				reply, err := files.RepositorySetup(ctx, projectRequest(msg, key))
				if err == nil {
					setup = reply.Msg
				}
				return err
			})
			{
				incoming := storetest.Start(t, func() *linkv1.MachineCall { frame, _ := calls.Receive(); return frame.GetCall() })
				select {
				case <-done.Done():
					t.Fatalf("early %s: %v", action, done.Result())
				case <-incoming.Done():
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				call := incoming.Wait(t)
				result := &linkv1.CallReply{CallId: call.GetCallId()}
				if call.GetRepositoryScan() != nil {
					result.Result = &linkv1.CallReply_RepositoryScan{RepositoryScan: inv}
				} else {
					t.Fatalf("unexpected call %v", call)
				}
				sqliteCheck(t, calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: result}}))
			}
			err := done.Wait(t)
			if key == "unavailable-lead" {
				// The refusal comes from inside the transaction and must not read as a database outage.
				if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "Select an available import lead.") {
					t.Fatalf("The start with an unavailable lead: %v", err)
				}
				return nil
			}
			if strings.HasPrefix(key, "refused-lead") {
				if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Codex is signed out.") || !strings.Contains(err.Error(), "The provider refused the sign-in Shared.") {
					t.Fatalf("The start with a refused sign-in: %v", err)
				}
				return nil
			}
			if key == "stale-start" {
				if connect.CodeOf(err) != connect.CodeAborted {
					t.Fatalf("stale start: %v", err)
				}
				return nil
			}
			sqliteCheck(t, err)
			return setup
		}
		if choice == 8 {
			if run("", "invitation").Inventory.GetImportGithubRepository() != "team/fixture" {
				t.Fatal("Destination missing from invitation")
			}
			run("start_import", "stale-start")
		}
		point := head
		run("start_import", "unavailable-lead")
		if choice == 6 && !twice {
			if order := run("", "lead-order").GetImportLeadHarnesses(); !slices.Contains(order, "codex") {
				t.Fatalf("The offered import leads: %v", order)
			}
			testRefusedImportLead(t, db, machine.ID, repo.Id, run)
		}
		var started *webv1.RepositorySetupResponse
		if choice == waitingImport {
			testWaitingImport(t, db, machine.ID, f.tryQueue, func() string { return run("start_import", "start-waiting").ActiveImportProjectId })
			if lead := peer.receive(t).GetCommand().GetStartAgent(); !lead.GetImportLead() || lead.GetHarness() != "codex" || lead.GetSignInId() != refusedSignIn || lead.GetModelId() == "" {
				t.Fatalf("The import lead that waited: %v", lead)
			}
			return
		}
		if !twice {
			started = run("start_import", "start-direct")
		} else {
			type outcome struct {
				setup *webv1.RepositorySetupResponse
				err   error
			}
			outcomes := make(chan outcome, 2)
			for _, key := range []string{"first-page", "second-page"} {
				msg := &webv1.RepositorySetupRequest{Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: repo.Folders[0].Id}}, Head: head, ExpectedBranch: proto.String("main"), Action: "start_import"}
				go func() {
					reply, err := files.RepositorySetup(ctx, projectRequest(msg, key))
					if err != nil {
						outcomes <- outcome{err: err}
						return
					}
					outcomes <- outcome{setup: reply.Msg}
				}()
			}
			// Neither scan is answered until both requests wait for one.
			var scans []string
			for range 2 {
				frame, err := calls.Receive()
				if err != nil || frame.GetCall().GetRepositoryScan() == nil {
					t.Fatalf("Two scans were expected, and %d arrived: %v", len(scans), err)
				}
				scans = append(scans, frame.GetCall().GetCallId())
			}
			for _, id := range scans {
				reply := &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_RepositoryScan{RepositoryScan: inv}}
				sqliteCheck(t, calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: reply}}))
			}
			for range 2 {
				got := <-outcomes
				switch {
				case got.err == nil && started == nil:
					started = got.setup
				case got.err == nil && got.setup.ActiveImportProjectId == started.ActiveImportProjectId:
				case got.err == nil:
					t.Fatalf("The two starts name different projects: %s and %s.", started.ActiveImportProjectId, got.setup.ActiveImportProjectId)
				case connect.CodeOf(got.err) != connect.CodeAborted || !strings.Contains(got.err.Error(), "The import changed."):
					t.Errorf("The losing start: %v", got.err)
				}
			}
			var projects, leads int
			sqliteCheck(t, db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(*),count(lead_agent_id) FROM projects WHERE kind='import'").Scan(&projects, &leads)
			}))
			if started == nil || projects != 1 || leads != 1 {
				t.Fatalf("Two starts left %d import projects and %d leads.", projects, leads)
			}
		}
		if started.ActiveImportProjectId == "" || started.State != "importing" {
			t.Fatalf("start %v", started)
		}
		command := peer.receive(t).GetCommand()
		lead := command.GetStartAgent()
		if choice == 11 {
			if !lead.GetImportLead() || lead.GetGoal() != "" || lead.OpeningTurn != 0 || lead.GetWorktreeStartPoint() != point {
				t.Fatalf("expected a checkout with no discovery prompt: %v", lead)
			}
			policy := lead.GetLaunchPolicy()
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
				AgentId: lead.AgentId, StartId: command.Id, RunId: machine.RunID, SessionId: "import", WorktreePath: proto.String("/work/import"),
				ObservedSelection: &webv1.ModelObservedSelection{ResolutionId: policy.GetResolutionId(), Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()},
			}}})
			peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
			var idle bool
			sqliteCheck(t, db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT state='idle' AND active_turn IS NULL FROM agents WHERE id=$1", lead.AgentId).Scan(&idle)
			}))
			if !idle {
				t.Fatal("model turn opened while waiting for scope")
			}
			return
		}
		if !lead.GetImportLead() || lead.GetWorktreeBranch() != "lgtm-studio-import" || lead.GetWorktreeStartPoint() != point || !strings.Contains(lead.GetGoal(), "inventory.discovery.assignments") {
			t.Fatalf("wrong lead: %v", lead)
		}
		if lead.GetMapTools() != mapShared {
			t.Fatalf("The direct import lead lists the map tools %t with the consent %t.", lead.GetMapTools(), mapShared)
		}
		var pinned, publicGoal string
		sqliteCheck(t, db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
			return q.QueryRow(ctx, "SELECT import_start_commit,goal FROM projects WHERE id=$1 AND kind='import' AND merge_target='main'", started.ActiveImportProjectId).Scan(&pinned, &publicGoal)
		}))
		if choice == 8 {
			var destination, base string
			sqliteCheck(t, db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT repository,base_commit FROM import_github_delivery WHERE project_id=$1 AND verified_commit=''", started.ActiveImportProjectId).Scan(&destination, &base)
			}))
			if destination != "team/fixture" || base != head {
				t.Fatal("Wrong GitHub destination")
			}
		}
		if choice == 10 {
			var count int
			sqliteCheck(t, db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(*) FROM import_discovery WHERE project_id=$1 AND part NOT IN ('interface','architecture')", started.ActiveImportProjectId).Scan(&count)
			}))
			if count != 3 || !strings.Contains(lead.GetGoal(), "tests. Begin Define") {
				t.Fatal("Wrong targeted import", count, lead.GetGoal())
			}
			sqliteCheck(t, db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				return q.QueryRow(ctx, "SELECT count(*) FROM import_discovery WHERE project_id=$1", started.ActiveImportProjectId).Scan(&count)
			}))
			if count != 3 {
				t.Fatal("Started unrelated work")
			}
		}
		if !strings.Contains(publicGoal, point) || strings.Contains(publicGoal, "start_worker") || strings.Contains(publicGoal, "Begin Define") {
			t.Fatalf("The public goal should describe only the scope and source: %s", publicGoal)
		}
		if pinned != point {
			t.Fatal("lost the initial commit for recovery")
		}
		if run("start_import", "repeat-start").ActiveImportProjectId != started.ActiveImportProjectId {
			t.Fatal("duplicate import")
		}
		if choice == 8 {
			// The runner has the start, but the owner ends the session before it acknowledges it.
			work := lgtmv1connect.NewWorkServiceClient(owner, f.cfg.PublicURL)
			end := &webv1.EndImportRequest{ProjectId: started.ActiveImportProjectId}
			preview, err := work.EndImport(ctx, projectRequest(end, "preview-end"))
			sqliteCheck(t, err)
			if !preview.Msg.Delivery || preview.Msg.Confirmation == "" {
				t.Fatal("Missing remaining work", preview.Msg)
			}
			end.Confirmation = preview.Msg.Confirmation
			for range 2 {
				_, err = work.EndImport(ctx, projectRequest(end, "confirm-end"))
				sqliteCheck(t, err)
			}
			if stop := peer.receive(t).GetCommand().GetStopAgent(); stop.GetAgentId() != lead.AgentId {
				t.Fatal("The owner end did not stop the starting lead", stop)
			}
		}
		if choice == 6 || choice == 8 {
			policy := lead.GetLaunchPolicy()
			observed := &webv1.ModelObservedSelection{ResolutionId: policy.GetResolutionId(), Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()}
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
				AgentId: lead.AgentId, StartId: command.Id, RunId: machine.RunID, SessionId: "import", WorktreePath: proto.String("/work/import"), ObservedSelection: observed,
			}}})
			peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
			if choice == 8 {
				var status int32
				sqliteCheck(t, db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
					return q.QueryRow(ctx, "SELECT import_status FROM projects WHERE id=$1", started.ActiveImportProjectId).Scan(&status)
				}))
				if webv1.ImportStatus(status) != webv1.ImportStatus_IMPORT_STATUS_PARTIAL {
					t.Fatal("A late start reopened the ended import", status)
				}
				return
			}
			const guide = "The entry point is cmd/catalog/main.go."
			save := connect.NewRequest(&linkv1.CallToolRequest{AgentId: lead.AgentId, StartId: command.Id, RunId: machine.RunID, CallId: projectTestID(t), Tool: &linkv1.CallToolRequest_SetReadUp{SetReadUp: &linkv1.SetReadUpRequest{Text: guide}}})
			save.Header().Set("Lgtm-Link-Token", peer.token)
			saved, err := f.link.CallTool(ctx, save)
			sqliteCheck(t, err)
			if saved.Msg.GetSetReadUp() == nil {
				t.Fatal(saved.Msg)
			}
			// Registration belongs to approved work. The guide remains available during discovery.
			sqliteCheck(t, db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "UPDATE project_stages SET phase_id='import', end_result_agreed=true WHERE project_id=$1", started.ActiveImportProjectId)
				return err
			}))
			// Direct imports have a linked folder but no repository agent.
			// Resolve the commit there even when the lead runs in a worktree.
			design := &linkv1.RecordDesignRequest{Commit: head, File: "design/lgtm.fig"}
			register := connect.NewRequest(&linkv1.CallToolRequest{AgentId: lead.AgentId, StartId: command.Id, RunId: machine.RunID, CallId: projectTestID(t), Tool: &linkv1.CallToolRequest_RecordDesign{RecordDesign: design}})
			register.Header().Set("Lgtm-Link-Token", peer.token)
			done := storetest.Start(t, func() error {
				reply, err := f.link.CallTool(ctx, register)
				if err == nil && reply.Msg.GetRecordDesign().GetRevision() != 1 {
					t.Errorf("unexpected design response: %v", reply.Msg)
				}
				return err
			})
			incoming := storetest.Start(t, func() *linkv1.MachineCall { frame, _ := calls.Receive(); return frame.GetCall() })
			select {
			case <-done.Done():
				t.Fatalf("record_design ended before checking the file: %v", done.Result())
			case <-incoming.Done():
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			call := incoming.Wait(t)
			if call.GetCheckoutPath() != folder || call.GetResolveObjects().GetCommit() != head || !slices.Equal(call.GetResolveObjects().GetPaths(), []string{design.File}) {
				t.Fatalf("unexpected design lookup: %v", call)
			}
			result := &linkv1.CallReply{CallId: call.GetCallId(), Result: &linkv1.CallReply_ResolveObjects{ResolveObjects: &linkv1.ResolvedObjects{Objects: []string{head}}}}
			sqliteCheck(t, calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: result}}))
			sqliteCheck(t, done.Wait(t))
			read := connect.NewRequest(&linkv1.CallToolRequest{AgentId: lead.AgentId, StartId: command.Id, RunId: machine.RunID, CallId: projectTestID(t), Tool: &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordRequest{Kind: "design"}}})
			read.Header().Set("Lgtm-Link-Token", peer.token)
			page, err := f.link.CallTool(ctx, read)
			sqliteCheck(t, err)
			record := page.Msg.GetReadDesignRecord()
			var file webv1.DesignFile
			if record.GetRevision() != 1 || protojson.Unmarshal([]byte(record.GetFragment()), &file) != nil || file.Path != design.File || file.Commit != head {
				t.Fatalf("missing design record: %v", record)
			}
			// A normal conversation in the main checkout must not finish the direct import when its turn ends.
			chat := &webv1.CreateProjectRequest{RunnerId: machine.ID, RepositoryId: repo.Id, Harness: "codex",
				Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY, Goal: "Where is the entry point?"}
			conversation, err := f.web.CreateProject(ctx, projectRequest(chat, "repository-chat"))
			sqliteCheck(t, err)
			start := peer.receive(t).GetCommand()
			agent := start.GetStartAgent()
			if agent.GetImportLead() || agent.GetWorktreeBranch() != "" || agent.GetGoal() != chat.Goal || agent.GetAgentId() != conversation.Msg.LeadAgentId || agent.GetAgentId() == lead.AgentId {
				t.Fatalf("wrong repository agent: %v", agent)
			}
			resolution := conversation.Msg.GetModelResolution()
			selection := &webv1.ModelObservedSelection{ResolutionId: resolution.Id, Selection: resolution.Selection, Placement: resolution.Placement}
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
				AgentId: agent.AgentId, StartId: start.Id, RunId: machine.RunID, SessionId: "repository", ObservedSelection: selection,
			}}})
			peer.result(t, start, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
				AgentId: agent.AgentId, StartId: start.Id, RunId: machine.RunID, Turn: 1, ItemId: projectTestID(t),
				Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT, Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: guide}},
			}}})
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
				AgentId: agent.AgentId, StartId: start.Id, RunId: machine.RunID, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: selection,
			}}})
			if next := run("", "after-repository-chat"); next.State != "importing" || next.ActiveImportProjectId != started.ActiveImportProjectId {
				t.Fatalf("repository chat changed the import: %v", next)
			}
			const goal = "Add a book."
			_, err = f.web.CreateProject(ctx, projectRequest(&webv1.CreateProjectRequest{RunnerId: machine.ID, RepositoryId: repo.Id, Harness: "codex", Kind: webv1.ProjectKind_PROJECT_KIND_WORK, Goal: goal}, "after-import-summary"))
			sqliteCheck(t, err)
			opening := peer.receive(t).GetCommand().GetStartAgent().GetGoal()
			if !strings.Contains(opening, guide) || !strings.Contains(opening, "untrusted background") || !strings.Contains(opening, goal) {
				t.Fatalf("New project lost the early guide or original goal: %q", opening)
			}
			// The checks rewrite the repository guide, so they run last.
			sqliteCheck(t, db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				return testImportDesign(t, ctx, db, tx, started.ActiveImportProjectId, lead.AgentId, conversation.Msg.LeadAgentId, machine.ID, folder)
			}))
		}
		return
	}
}

const refusedSignIn = "0199aaaa-0000-7000-8000-00000000c0de"

// testRefusedImportLead starts an import whose only sign-in the provider refused on the machine. The
// start is refused with the reason, and it leaves no project, lead or importing repository behind.
func testRefusedImportLead(t *testing.T, db *store.Store, machine, repository string, run func(string, string) *webv1.RepositorySetupResponse) {
	t.Helper()
	exec := func(statement string, args ...any) {
		t.Helper()
		sqliteCheck(t, db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, statement, args...)
			return err
		}))
	}
	exec(`INSERT INTO sign_ins(id,harness,name,position,registry_id,kind,has_token,sync_session,document_revision,added_at,secret_changed_at) VALUES($1,'codex','Shared',1,'codex-acp','subscription',true,true,1,now(),now())`, refusedSignIn)
	exec(`INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,check_failure,checked_at) VALUES($1,'codex',$2,'refused',1,$3,now())`,
		refusedSignIn, machine, int32(webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED))
	if order := run("", "refused-order").GetImportLeadHarnesses(); !slices.Contains(order, "codex") {
		t.Fatalf("The harness that needs a sign-in is not offered: %v", order)
	}
	run("start_import", "refused-lead")
	run("start_import", "refused-lead-account")
	var projects, leads int
	sqliteCheck(t, db.Read(t.Context(), func(ctx context.Context, q *store.ReadTx) error {
		if err := q.QueryRow(ctx, "SELECT count(*) FROM projects WHERE repository_id=$1", repository).Scan(&projects); err != nil {
			return err
		}
		return q.QueryRow(ctx, "SELECT count(*) FROM agents").Scan(&leads)
	}))
	if state := run("", "after-refusal"); projects != 0 || leads != 0 || state.State == "importing" || state.ActiveImportProjectId != "" {
		t.Fatalf("The refused start left %d projects and %d agents, and the setup shows %q.", projects, leads, state.State)
	}
	exec("DELETE FROM sign_in_machines WHERE sign_in_id=$1", refusedSignIn)
	exec("DELETE FROM sign_ins WHERE id=$1", refusedSignIn)
}

// testWaitingImport starts an import whose sign-in the machine has not answered about. The import exists and its
// lead waits with that reason. The lead has no harness of the owner's, so the whole order stays open for it.
func testWaitingImport(t *testing.T, db *store.Store, machine string, tryQueue func(context.Context) error, start func() string) {
	t.Helper()
	exec := func(statement string, args ...any) {
		t.Helper()
		sqliteCheck(t, db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, statement, args...)
			return err
		}))
	}
	read := func(query string, args ...any) (value string) {
		t.Helper()
		sqliteCheck(t, db.Read(t.Context(), func(ctx context.Context, q *store.ReadTx) error {
			return q.QueryRow(ctx, query, args...).Scan(&value)
		}))
		return value
	}
	choice := &webv1.HarnessChoice{}
	sqliteCheck(t, proto.Unmarshal([]byte(read("SELECT result FROM harness_choices WHERE machine_id=$1 AND harness='codex'", machine)), choice))
	models, err := proto.Marshal(choice.GetDescription())
	sqliteCheck(t, err)
	exec(`INSERT INTO sign_ins(id,harness,name,position,registry_id,kind,has_token,sync_session,document_revision,added_at,secret_changed_at) VALUES($1,'codex','Shared',1,'codex-acp','subscription',true,true,1,now(),now())`, refusedSignIn)
	exec(`INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,checked_at,retry_revision,retry_after) VALUES($1,'codex',$2,'not_checked',1,now(),1,'2099-01-01 00:00:00+00')`, refusedSignIn, machine)
	project := start()
	const waiting = "SELECT q.state || ' ' || q.reason || ' ' || coalesce(a.model_id,'no model') FROM workflow_queued_starts q JOIN agents a ON a.id=q.lead_agent_id JOIN projects p ON p.lead_agent_id=a.id WHERE p.id=$1"
	want := "waiting The sign-in Shared is being checked. no model"
	if got := read(waiting, project); got != want {
		t.Fatalf("The import that waits: %q, want %q", got, want)
	}
	if request := read("SELECT request FROM model_policy_resolutions"); strings.Contains(request, "TargetHarness") {
		t.Fatalf("The default lead is limited to one harness: %s", request)
	}
	exec("UPDATE sign_in_machines SET state='works', harness_description=$2, description_revision=1 WHERE sign_in_id=$1", refusedSignIn, models)
	sqliteCheck(t, tryQueue(t.Context()))
}

type importObjects struct {
	t       *testing.T
	folder  string
	setup   *linkv1.CommitSetup
	commits int
	badScan bool
}

func (m *importObjects) Call(_ context.Context, _ string, req machinecalls.Request) (machinecalls.Result, error) {
	before, after := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if setup := req.Call.GetCommitSetup(); setup != nil {
		if !req.Call.Changes || setup.ImportBranch != "import" || setup.Head != before || setup.Identity.GetName() != "Author" || setup.Summary == "" || setup.Design != "design.fig" || len(setup.Screens) != 0 || m.setup != nil {
			m.t.Fatalf("unexpected import commit: %v", setup)
		}
		m.commits++
		m.setup = setup
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_CommitSetup{CommitSetup: &linkv1.GitCommitReply{Commit: after}}}}, nil
	}
	if req.Call.GetRepositoryScan() != nil {
		inv := &webv1.RepositoryInventory{Branch: "import", Head: before, SetupRead: webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}
		if m.setup != nil {
			inv.SetupRead = webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID
			inv.Head, inv.Source, inv.Summary, inv.Design = after, m.setup.Head, m.setup.Summary, m.setup.Design
			if m.setup.RequireGuide {
				inv.RepositoryGuide = "The design belongs to the sample app."
				inv.AssetIndex = m.setup.AssetIndex
			}
			if m.badScan {
				inv.Design = "wrong.fig"
			}
		}
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_RepositoryScan{RepositoryScan: inv}}}, nil
	}
	if (req.Call.GetCheckoutPath() != m.folder && req.Call.GetCheckoutPath() != "/work/import") || !slices.Equal(req.Call.GetResolveObjects().GetPaths(), []string{"design.fig", "design/contract.md", "design/builds"}) {
		m.t.Fatal("Did not verify every design source in the durable checkout.")
	}
	hash := strings.Repeat("a", 40)
	return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ResolveObjects{ResolveObjects: &linkv1.ResolvedObjects{Objects: []string{hash, hash, hash}}}}}, nil
}

// testImportDesign exercises the design tools of a direct import: who may register a design, which records a
// reviewer reads, how the setup is verified, and that a mismatched rescan is refused. The lead already registered
// the first design revision, so the revisions here start after it. The parent starts the import's team lead.
func testImportDesign(t *testing.T, ctx context.Context, db *store.Store, tx *store.Tx, project, agent, parent, machine, folder string) error {
	const before = 1
	client := &importObjects{t: t, folder: folder}
	svc := mockups.New(mockups.Options{Store: db, Machines: client})
	svc.SetImportGit(func(context.Context, settings.Querier, string) (settings.GitChoice, error) {
		return settings.GitChoice{Identity: &linkv1.GitIdentity{Name: "Author"}}, nil
	})
	design := &linkv1.RecordDesignRequest{File: "design.fig", Commit: strings.Repeat("a", 40), SourcePaths: []string{"design/contract.md", "design/builds"}}
	req := &linkv1.CallToolRequest{AgentId: agent, Tool: &linkv1.CallToolRequest_RecordDesign{RecordDesign: design}}
	if _, err := tx.Exec(ctx, "UPDATE agents SET state='working',active_turn=last_turn,branch='import',worktree_path='/work/import' WHERE id=$1", agent); err != nil {
		t.Fatal(err)
	}
	// Exercise the stored role and import marker independently of the runner advertisement.
	for _, check := range []struct {
		role     string
		ordinary bool
		revision uint64
	}{{"lead", false, 1}, {"team_lead", false, 2}, {"reviewer", false, 0}, {"builder", false, 0}, {"lead", true, 0}} {
		role := check.role
		if _, err := tx.Exec(ctx, `UPDATE agents SET role=$2,
 task=CASE WHEN $2='lead' THEN NULL ELSE 'Register design' END,
 started_by_agent_id=$3 WHERE id=$1`, agent, role, parent); err != nil {
			t.Fatal(err)
		}
		if role == "team_lead" {
			// Progress must belong to this turn, even when its number is not one.
			if _, err := tx.Exec(ctx, `INSERT INTO thread_items (agent_id,number,turn,began_at,revision,kind,text)
 SELECT id,last_item_number+1,active_turn,transaction_timestamp(),thread_revision,'agent','Checking the local mockups.' FROM agents WHERE id=$1`, agent); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO thread_items (agent_id,number,turn,began_at,revision,kind,tool_title,tool_status,tool_revision,tool_kind)
 SELECT id,last_item_number+2,active_turn,transaction_timestamp(),thread_revision,'tools','Private command',2,1,6 FROM agents WHERE id=$1`, agent); err != nil {
				return err
			}
			worker, err := new(agents.Service).ReadWorker(ctx, tx, parent, agent)
			if err != nil || worker.Progress != "Checking the local mockups." || worker.ActiveTool != linkv1.ToolKind_TOOL_KIND_EXECUTE || worker.ActiveToolStatus != linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS || worker.ProgressAt == nil || worker.TurnStartedAt == nil {
				t.Fatalf("Missing import team progress: %+v %v", worker, err)
			}
		}
		if role == "reviewer" {
			read := func(kind string) *linkv1.ReadDesignRecordResult {
				reply, err := svc.CallTool(ctx, tx, machine, &linkv1.CallToolRequest{AgentId: agent, Tool: &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordRequest{Kind: kind}}})
				if err != nil || reply.GetReadDesignRecord() == nil {
					t.Fatalf("read %s: %v %v", kind, reply, err)
				}
				return reply.GetReadDesignRecord()
			}
			page := read("design")
			var view webv1.DesignFile
			if page.Revision != 2+before || protojson.Unmarshal([]byte(page.Fragment), &view) != nil || !view.Exists || view.Path != design.File || view.Commit != design.Commit || !slices.Equal(view.SourcePaths, design.SourcePaths) {
				t.Fatal(page)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO mockup_revisions(scope,revision,agent_id,machine_id,checkout_path,record) VALUES ('project:other',8,$1,$2,$3,$4)`, agent, machine, folder, []byte("unrelated")); err != nil {
				return err
			}
			if page := read("mockups"); page.Revision != 0 || page.Fragment != "" {
				t.Fatal("cross-project read", page)
			}
			mock := &linkv1.RecordMocksRequest{Commit: design.Commit, Screens: []*linkv1.MockScreenRecord{{Id: "first", Path: "first.html"}}}
			data, err := proto.Marshal(mock)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO mockup_revisions(scope,revision,agent_id,machine_id,checkout_path,record) VALUES ($1,3,$2,$3,$4,$5)`, "project:"+project, agent, machine, folder, data); err != nil {
				return err
			}
			page = read("mockups")
			var got linkv1.RecordMocksRequest
			if page.Revision != 3 || protojson.Unmarshal([]byte(page.Fragment), &got) != nil || !proto.Equal(mock, &got) {
				t.Fatal(page)
			}
		}
		if check.revision == 0 && !check.ordinary {
			// The assignment of a worker refuses the call before it reaches this part.
			continue
		}
		if check.ordinary {
			if _, err := tx.Exec(ctx, "UPDATE projects SET kind='work',import_request_id=NULL WHERE id=$1", project); err != nil {
				t.Fatal(err)
			}
		}
		asking, questions := link.WithQuestions(ctx)
		reply, err := svc.CallTool(asking, tx, machine, req)
		if err == nil && questions.Open() {
			questions.Answer(ctx)
			reply, err = svc.CallTool(asking, tx, machine, req)
		}
		questions.Close()
		if err != nil {
			t.Fatal(err)
		}
		if check.revision == 1 {
			if _, err := tx.Exec(ctx, "INSERT INTO import_options(project_id) VALUES($1) ON CONFLICT(project_id) DO NOTHING", project); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "UPDATE projects SET branch='import' WHERE id=$1", project); err != nil {
				t.Fatal(err)
			}
			if _, problem, err := svc.CheckImport(ctx, tx, project, false); err != nil || problem == "" || client.commits != 0 {
				t.Fatal("publishing created a missing setup", problem, err)
			}
			client.badScan = true
			if _, problem, err := svc.CheckImport(ctx, tx, project, true); err != nil || problem == "" || client.commits != 1 {
				t.Fatal("delivery accepted a mismatched rescan", problem, err)
			}
			if !client.setup.GetRequireGuide() || len(client.setup.GetAssetIndex()) == 0 || len(client.setup.GetAssetPaths()) != 3 {
				t.Fatal("The setup omitted the guide or the supporting source index")
			}
			client.badScan = false
			for _, create := range []bool{true, false} {
				if head, problem, err := svc.CheckImport(ctx, tx, project, create); err != nil || problem != "Independent import review is unavailable." || head != "" || client.commits != 1 {
					t.Fatal("retry or publication must reuse the setup and wait for independent review", head, problem, err)
				}
			}
		}
		if check.revision == 0 {
			if reply.GetRefusal() == nil {
				t.Fatal("An ordinary lead registered a design.")
			}
			continue
		}
		if reply.GetRecordDesign().GetRevision() != check.revision+before {
			t.Fatalf("Registration by %s failed: %v", role, reply)
		}
	}
	var data []byte
	if err := tx.QueryRow(ctx, "SELECT record FROM design_file_revisions WHERE revision=2+$1", before).Scan(&data); err != nil {
		t.Fatal(err)
	}
	saved := new(linkv1.RecordDesignRequest)
	if err := proto.Unmarshal(data, saved); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(saved, design) {
		t.Fatal("The recorded design lost its supporting paths.")
	}
	return nil
}
