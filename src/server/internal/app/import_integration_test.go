package app

import (
	"context"
	"path/filepath"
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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestSQLiteImportProject(t *testing.T) {
	t.Parallel()
	for _, choice := range []uint32{0, 1, 2, 3, 4, 5} {
		t.Run([]string{"approve", "defer", "no deliverables", "no interface", "cleanup instead of registration", "agent omitted the proposal"}[choice], func(t *testing.T) {
			t.Parallel()
			testSQLiteImportProject(t, choice)
		})
	}
}
func TestSQLiteDirectImport(t *testing.T) {
	t.Parallel()
	t.Run("target only tests", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, 10)
	})
	t.Run("GitHub skip", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, 9)
	})
	t.Run("GitHub destination", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, 8)
	})
	t.Run("fresh", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, 6)
	})
	t.Run("after skip", func(t *testing.T) {
		t.Parallel()
		testSQLiteImportProject(t, 7)
	})
}

func testSQLiteImportProject(t *testing.T, choice uint32) {
	ctx := t.Context()
	owner := appClient(t)
	var db *store.Store
	var reqs *requests.Service
	var work *board.Board
	f := sqliteServices(t, filepath.Join(t.TempDir(), "import.sqlite"), owner, fixturePassword, func(d *store.Store, r *requests.Service, b *board.Board) { db, reqs, work = d, r, b })
	signIn(t, owner, f.cfg)
	machine := f.join(t)
	peer := f.onlineWithFacts(t, machine, &linkv1.Facts{Os: "Fixture", Cores: 4, AgentLimit: 4, Isolation: &linkv1.Isolation{
		Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"}}})
	sqliteDescribeHarness(t, peer)
	const folder = "/work/fixture"
	address := "https://git.example.test/team/fixture"
	if choice == 8 || choice == 9 {
		address = "https://github.com/team/fixture.git"
	}
	facts := projectFacts(folder, "fixture", address)
	repo := requireProjectAdd(t, f.add(t, peer, machine.ID, folder, "add-import", nil, facts), machine.ID, folder).GetRepository()
	// The consent for the map tools is on for the approved import and for the fresh direct import,
	// and off for the others. An import lead lists the map tools only while it is on, and the
	// survey's agent of the repository's own project never lists them (issue 2447).
	mapShared := choice == 0 || choice == 6
	if mapShared {
		_, err := lgtmv1connect.NewArchitectureServiceClient(owner, f.cfg.PublicURL).SetArchitectureMapForAgents(ctx,
			projectRequest(&webv1.SetArchitectureMapForAgentsRequest{RepositoryId: repo.GetId(), On: true}, "share-map"))
		sqliteCheck(t, err)
	}
	if choice >= 6 {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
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
		if choice == 10 {
			inv.TargetedImport, inv.Summary, inv.Source, inv.SetupRead = true, "Imported", commit, webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID
		}
		if choice == 8 || choice == 9 {
			inv.ImportGithubRepository = "team/fixture"
		}
		run := func(action, key string, save bool) *webv1.RepositorySetupResponse {
			t.Helper()
			msg := &webv1.RepositorySetupRequest{Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: repo.Folders[0].Id}}, Head: head, ExpectedBranch: proto.String("main"), Action: action}
			if choice == 10 {
				msg.ImportParts = []string{"tests"}
			}
			if choice == 9 && action == "skip_import" {
				msg.BasicDestination = "team/fixture"
			}
			if choice == 8 && action == "start_import" {
				msg.ExpectedImportRepository = "team/fixture"
				if key == "stale-start" {
					msg.ExpectedImportRepository = "someone/else"
				}
			}
			if action == "start_import" && choice == 7 && key != "stale-start" {
				msg.ExpectedBasicCommit = commit
				msg.ImportLead = &webv1.ImportLeadChoice{Harness: "codex"}
			}
			var setup *webv1.RepositorySetupResponse
			done := storetest.Start(t, func() error {
				reply, err := files.RepositorySetup(ctx, projectRequest(msg, key))
				if err == nil {
					setup = reply.Msg
				}
				return err
			})
			for step := 0; step == 0 || step == 1 && save; step++ {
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
				if step == 0 && call.GetRepositoryScan() != nil {
					result.Result = &linkv1.CallReply_RepositoryScan{RepositoryScan: inv}
				} else if step == 1 && call.GetCommitSetup().GetBasicBaseBranch() == "main" && call.GetCommitSetup().GetImportBranch() == "lgtm-studio-import" {
					result.Result = &linkv1.CallReply_CommitSetup{CommitSetup: &linkv1.GitCommitReply{Commit: commit}}
				} else {
					t.Fatalf("unexpected call %v", call)
				}
				sqliteCheck(t, calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: result}}))
			}
			err := done.Wait(t)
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
			if run("", "invitation", false).Inventory.GetImportGithubRepository() != "team/fixture" {
				t.Fatal("Destination missing from invitation")
			}
			run("start_import", "stale-start", false)
		}
		if choice == 9 {
			saved := run("skip_import", "save-basic-github", true)
			if saved.BasicPublication != "pushing" || saved.Commit != commit || saved.ActiveImportProjectId != "" {
				t.Fatalf("unexpected basic publication: %v", saved)
			}
			push := peer.receive(t).GetCommand().GetPushBranch()
			proof := push.GetVerifiedImport()
			if !proof.GetBasicOnly() || proof.GetVerifiedCommit() != commit || proof.GetBaseCommit() != head || proof.GetRepository() != "team/fixture" || push.GetBranch() != "" {
				t.Fatalf("unexpected push command: %v", push)
			}
			return
		}
		point := head
		if choice == 7 {
			skipped := run("skip_import", "save-basic", true)
			if skipped.Commit != commit || skipped.BasicBase != head || skipped.State != "ready" {
				t.Fatalf("skip %v", skipped)
			}
			inv.ImportTip = commit
			if run("skip_import", "repeat-basic", false).Commit != commit {
				t.Fatal("repeat skip lost its commit")
			}
			run("start_import", "stale-start", false)
			point = commit
		}
		started := run("start_import", "start-direct", false)
		if started.ActiveImportProjectId == "" || started.State != "importing" {
			t.Fatalf("start %v", started)
		}
		command := peer.receive(t).GetCommand()
		lead := command.GetStartAgent()
		if !lead.GetImportLead() || lead.GetWorktreeBranch() != "lgtm-studio-import" || lead.GetWorktreeStartPoint() != point || !strings.Contains(lead.GetGoal(), "discovery workers") {
			t.Fatalf("wrong lead: %v", lead)
		}
		if lead.GetMapTools() != mapShared {
			t.Fatalf("The direct import lead lists the map tools %t with the consent %t.", lead.GetMapTools(), mapShared)
		}
		var pinned string
		sqliteCheck(t, db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
			return q.QueryRow(ctx, "SELECT import_start_commit FROM projects WHERE id=$1 AND import_source_agent_id IS NULL AND merge_target='main'", started.ActiveImportProjectId).Scan(&pinned)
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
		if pinned != point {
			t.Fatal("lost the initial commit for recovery")
		}
		if run("start_import", "repeat-start", false).ActiveImportProjectId != started.ActiveImportProjectId {
			t.Fatal("duplicate import")
		}
		if choice == 6 {
			policy := lead.GetLaunchPolicy()
			observed := &webv1.ModelObservedSelection{ResolutionId: policy.GetResolutionId(), Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()}
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
				AgentId: lead.AgentId, StartId: command.Id, RunId: machine.RunID, SessionId: "import", WorktreePath: proto.String("/work/import"), ObservedSelection: observed,
			}}})
			peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
			const guide = "The entry point is cmd/catalog/main.go."
			save := connect.NewRequest(&linkv1.CallToolRequest{AgentId: lead.AgentId, StartId: command.Id, RunId: machine.RunID, CallId: projectTestID(t), Tool: &linkv1.CallToolRequest_SetReadUp{SetReadUp: &linkv1.SetReadUpRequest{Text: guide}}})
			save.Header().Set("Lgtm-Link-Token", peer.token)
			saved, err := f.link.CallTool(ctx, save)
			sqliteCheck(t, err)
			if saved.Msg.GetSetReadUp() == nil {
				t.Fatal(saved.Msg)
			}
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
			// A normal conversation in the main checkout must neither create a
			// second survey nor finish the direct import when its turn ends.
			chat := &webv1.CreateProjectRequest{ClientId: machine.ID, RepositoryId: repo.Id, Harness: "codex",
				Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY, Goal: "Where is the entry point?", ImportRepository: true}
			if _, err := f.web.CreateProject(ctx, projectRequest(chat, "second-survey")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("second survey: %v", err)
			}
			chat.ImportRepository = false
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
			sqliteCheck(t, db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				_, err := reqs.AskOwner(ctx, tx, machine.ID, agent.AgentId, &linkv1.AskOwnerRequest{Question: "Start?", ImportDeliverables: []string{"Record screens"}})
				if err == nil {
					t.Fatal("a repository conversation proposed a second import")
				}
				return nil
			}))
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
				AgentId: agent.AgentId, StartId: start.Id, RunId: machine.RunID, Turn: 1, ItemId: projectTestID(t),
				Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT, Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: guide}},
			}}})
			peer.event(t, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
				AgentId: agent.AgentId, StartId: start.Id, RunId: machine.RunID, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: selection,
			}}})
			if next := run("", "after-repository-chat", false); next.State != "importing" || next.ProposalOpen || next.ActiveImportProjectId != started.ActiveImportProjectId {
				t.Fatalf("repository chat changed the import: %v", next)
			}
			const goal = "Add a book."
			_, err = f.web.CreateProject(ctx, projectRequest(&webv1.CreateProjectRequest{ClientId: machine.ID, RepositoryId: repo.Id, Harness: "codex", Kind: webv1.ProjectKind_PROJECT_KIND_WORK, Goal: goal}, "after-import-summary"))
			sqliteCheck(t, err)
			opening := peer.receive(t).GetCommand().GetStartAgent().GetGoal()
			if !strings.Contains(opening, guide) || !strings.Contains(opening, "untrusted background") || !strings.Contains(opening, goal) {
				t.Fatalf("New project lost the early guide or original goal: %q", opening)
			}
		}
		return
	}
	if choice >= 3 {
		sqliteCheck(t, db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return importscope.Capture(ctx, tx, repo.Id, repo.Folders[0].Id, &webv1.RepositoryInventory{Head: strings.Repeat("a", 40), Designs: []string{"design/app.fig"}})
		}))
	}
	created, err := f.web.CreateProject(ctx, projectRequest(&webv1.CreateProjectRequest{
		ClientId: machine.ID, RepositoryId: repo.GetId(), Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
		Goal: "Survey the design file.", Harness: "codex", ImportRepository: true}, "start-survey"))
	sqliteCheck(t, err)
	source := created.Msg.GetLeadAgentId()
	start := peer.receive(t).GetCommand()
	if start.GetStartAgent().GetMapTools() {
		t.Fatalf("The survey's agent of the repository's own project lists the map tools with the consent %t.", mapShared)
	}
	resolution := created.Msg.GetModelResolution()
	observed := &webv1.ModelObservedSelection{ResolutionId: resolution.Id, Selection: resolution.Selection, Placement: resolution.Placement}
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
		AgentId: source, StartId: start.Id, RunId: machine.RunID, SessionId: "survey", ObservedSelection: observed,
	}}})
	peer.result(t, start, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
		AgentId: source, StartId: start.Id, RunId: machine.RunID, Turn: 1, ItemId: projectTestID(t),
		Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
		Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: "I found three existing screens."}},
	}}})
	items := []string{"Capture the screens.", "Check the example data."}
	if choice == 4 {
		items = []string{"Remove stray builder report"}
	}
	ask := func() (id string, err error) {
		err = db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			result, err := reqs.AskOwner(ctx, tx, machine.ID, source, &linkv1.AskOwnerRequest{
				Question: "Start?", ImportDeliverables: items})
			id = result.GetRequestId()
			return err
		})
		return
	}
	finish := func() {
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
			AgentId: source, StartId: start.Id, RunId: machine.RunID, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: observed,
		}}})
	}
	if choice == 3 {
		var question string
		sqliteCheck(t, db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			result, err := reqs.AskOwner(ctx, tx, machine.ID, source, &linkv1.AskOwnerRequest{
				Question: "Do you want any design or user interface work for this repository?",
				Options:  []*linkv1.QuestionOption{{Label: "No UI"}, {Label: "Include design or UI"}},
			})
			question = result.GetRequestId()
			return err
		}))
		finish()
		client := lgtmv1connect.NewRequestServiceClient(owner, f.cfg.PublicURL)
		_, err := client.AnswerRequest(ctx, projectRequest(&webv1.AnswerRequestRequest{
			RequestId: question, Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: []uint32{0}}}}},
		}, "no-interface"))
		sqliteCheck(t, err)
		sqliteCheck(t, db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var surveying bool
			if err := tx.QueryRow(ctx, `SELECT state='importing' AND proposal_id IS NULL AND NOT EXISTS(SELECT 1 FROM projects WHERE kind='work') FROM repository_imports`).Scan(&surveying); err != nil {
				return err
			}
			var choice string
			if err := tx.QueryRow(ctx, "SELECT interface_choice FROM import_inventory WHERE source_agent=$1", source).Scan(&choice); err != nil {
				return err
			}
			if choice != "skip" {
				t.Fatal("lost the explicit No UI decision")
			}
			if !surveying {
				t.Fatal("The interface answer must keep the survey open without creating a project.")
			}
			return nil
		}))
		return
	}
	if choice == 2 {
		finish()
		sqliteCheck(t, db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var state string
			if err := tx.QueryRow(ctx, "SELECT state FROM repository_imports").Scan(&state); err != nil {
				return err
			}
			if state != "ready" {
				t.Fatal("An empty survey still holds the repository.")
			}
			return nil
		}))
		// The survey has released the repository, but the owner can still
		// save the setup later. Drive the real service against a test peer.
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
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
		// A different branch can have the same commit. Do not apply a
		// previous invitation to it, even if a caller asks for a short scan.
		stale := storetest.Start(t, func() error {
			_, err := files.RepositorySetup(ctx, projectRequest(&webv1.RepositorySetupRequest{
				Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: repo.Folders[0].Id}},
				Head:     head, Action: "register_tests", ExpectedBranch: proto.String("main"), SetupOnly: true,
			}, "stale-import-branch"))
			return err
		})
		frame, err := calls.Receive()
		if err != nil || frame.GetCall().GetRepositoryScan() == nil || frame.GetCall().GetRepositoryScan().GetSetupOnly() {
			t.Fatalf("expected a full rescan before a write, got %v %v", frame, err)
		}
		staleReply := &linkv1.CallReply{CallId: frame.GetCall().GetCallId(), Result: &linkv1.CallReply_RepositoryScan{
			RepositoryScan: &webv1.RepositoryInventory{Head: head, Branch: "other", SetupRead: webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING},
		}}
		sqliteCheck(t, calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: staleReply}}))
		if err := stale.Wait(t); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "checkout changed") {
			t.Fatalf("stale invitation: %v", err)
		}
		var setup *webv1.RepositorySetupResponse
		save := storetest.Start(t, func() error {
			reply, err := files.RepositorySetup(ctx, projectRequest(&webv1.RepositorySetupRequest{
				Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: repo.Folders[0].Id}},
				Head:     head, Action: "commit", Summary: "Portable summary.",
			}, "save-after-survey"))
			if err == nil {
				setup = reply.Msg
			}
			return err
		})
		for step := 0; step < 2; step++ {
			incoming := storetest.Start(t, func() *linkv1.MachineCall { frame, _ := calls.Receive(); return frame.GetCall() })
			select {
			case <-save.Done():
				t.Fatalf("save returned before machine step %d: %v", step, save.Result())
			case <-incoming.Done():
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			call := incoming.Wait(t)
			result := &linkv1.CallReply{CallId: call.GetCallId()}
			if step == 0 && call.GetRepositoryScan() != nil {
				result.Result = &linkv1.CallReply_RepositoryScan{RepositoryScan: &webv1.RepositoryInventory{Head: head, SetupRead: webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}}
			} else if step == 1 && call.GetCommitSetup().GetHead() == head && call.GetCommitSetup().GetSummary() == "Portable summary." {
				result.Result = &linkv1.CallReply_CommitSetup{CommitSetup: &linkv1.GitCommitReply{Commit: commit}}
			} else {
				t.Fatalf("unexpected setup step %d", step)
			}
			sqliteCheck(t, calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: result}}))
		}
		sqliteCheck(t, save.Wait(t))
		if setup.GetState() != "committed" || setup.GetCommit() != commit {
			t.Fatal("portable setup was not recorded")
		}

		return
	}
	var id string
	if choice == 5 {
		finish()
		sqliteCheck(t, db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, "SELECT proposal_id FROM repository_imports WHERE state='importing'").Scan(&id)
		}))
	} else {
		id, err = ask()
		sqliteCheck(t, err)
	}
	if choice >= 4 {
		sqliteCheck(t, db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var raw []byte
			if err := tx.QueryRow(ctx, "SELECT body FROM requests WHERE id=$1 AND open", id).Scan(&raw); err != nil {
				return err
			}
			q := new(linkv1.QuestionAsked)
			if err := proto.Unmarshal(raw, q); err != nil {
				return err
			}
			if !slices.Equal(q.ImportDeliverables, []string{importscope.Design, importscope.Screens}) || strings.Contains(q.Questions[0].Text, "builder report") {
				t.Fatal("bad proposal", q)
			}
			return nil
		}))
	}
	if _, err := ask(); err == nil {
		t.Fatal("Two overlapping proposals were allowed.")
	}
	if choice == 1 {
		finish()
	}
	client := lgtmv1connect.NewRequestServiceClient(owner, f.cfg.PublicURL)
	inventoryCase := choice >= 4
	if inventoryCase {
		choice = 0
	}
	approve := func(key string) error {
		_, err := client.AnswerRequest(ctx, projectRequest(&webv1.AnswerRequestRequest{
			RequestId: id, Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: []uint32{choice}}}}},
		}, key))
		return err
	}
	sqliteCheck(t, approve("approve-import"))
	sqliteCheck(t, approve("approve-import"))
	if choice == 1 {
		sqliteCheck(t, db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var ready bool
			if err := tx.QueryRow(ctx, `SELECT state='ready' AND proposal_id IS NULL AND NOT EXISTS (SELECT 1 FROM projects WHERE kind='work') FROM repository_imports`).Scan(&ready); err != nil {
				return err
			}
			if !ready {
				t.Fatal("Deferring did not release the repository cleanly.")
			}
			return nil
		}))
		return
	}
	lead := peer.receive(t).GetCommand().GetStartAgent()
	if lead.GetMapTools() != mapShared {
		t.Fatalf("The approved import lead lists the map tools %t with the consent %t.", lead.GetMapTools(), mapShared)
	}
	kickoff := "The owner approved the import project. Continue the import conversation here as the import lead. Begin Define with these proposed deliverables:\n\n- Capture the screens.\n- Check the example data."
	if inventoryCase {
		if !strings.Contains(start.GetStartAgent().GetGoal(), "Studio checked its saved records") {
			t.Fatal("survey missing saved inventory")
		}
		kickoff = "Begin Define with these proposed deliverables:\n\n- " + importscope.Design + "\n- " + importscope.Screens
		sqliteCheck(t, db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			var design, screen string
			err := tx.QueryRow(ctx, `SELECT a.text,b.text FROM end_result_statements a JOIN end_result_statements b ON a.project_id=b.project_id JOIN projects p ON p.id=a.project_id WHERE p.lead_agent_id=$1 AND a.number=1 AND b.number=2`, lead.AgentId).Scan(&design, &screen)
			if err != nil {
				return err
			}
			if !strings.Contains(design, "[design:") || !strings.Contains(screen, "[screens:") || !strings.Contains(lead.GetGoal(), kickoff) {
				t.Fatal("Missing asset requirements", design, screen)
			}
			_, err = work.WriteEndResult(ctx, tx, lead.AgentId, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Number: proto.Uint32(1), Text: "Delete the stray report."}}})
			if err == nil {
				t.Fatal("allowed unrelated cleanup in Define")
			}
			_, err = work.WriteEndResult(ctx, tx, lead.AgentId, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Number: proto.Uint32(1), Text: "Record the design and styles."}, {Number: proto.Uint32(2), Text: "Capture all sample views."}}})
			if err != nil {
				return err
			}
			var targets int
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM end_result_statements e JOIN projects p ON p.id=e.project_id WHERE p.lead_agent_id=$1 AND (e.text LIKE '%[design:%' OR e.text LIKE '%[screens:%')`, lead.AgentId).Scan(&targets); err != nil {
				return err
			}
			if targets != 2 {
				t.Fatal("prose edits dropped the targets")
			}
			return nil
		}))
		return
	}
	if !lead.GetImportLead() || lead.GetAgentId() == source || lead.GetOpeningTurn() < 2 || lead.GetWorktreeStartPoint() == "" || !strings.Contains(lead.GetGoal(), kickoff) || !strings.Contains(lead.GetGoal(), "I found three existing screens.") {
		t.Fatal("The new worktree did not receive the survey context and exact Define goal.")
	}
	sqliteCheck(t, db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var instructions string
		if err := tx.QueryRow(ctx, "SELECT text FROM role_instructions WHERE agent_id=$1", lead.AgentId).Scan(&instructions); err != nil {
			return err
		}
		if !strings.Contains(instructions, "# Repository import lead") || strings.Contains(instructions, "You run the build loop") {
			t.Fatal("the import received ordinary build instructions")
		}
		var project, phase, state string
		var count int
		if err := tx.QueryRow(ctx, `SELECT p.id,s.phase_id,i.state,(SELECT count(*) FROM end_result_statements WHERE project_id=p.id)
 FROM projects p JOIN project_stages s ON p.id=s.project_id JOIN repository_imports i ON p.repository_id=i.repository_id WHERE p.import_request_id=$1 AND p.import_source_agent_id=$2 AND p.lead_agent_id=$3`, id, source, lead.AgentId).Scan(&project, &phase, &state, &count); err != nil {
			return err
		}
		if state != "importing" || phase != "define" || count != 2 {
			t.Fatalf("unexpected initial stage %v %v %v", state, phase, count)
		}
		firstNumber := uint32(1)
		goal := "The finished capture includes all of the screens requested by the owner. " + strings.Repeat("Keep the captions intact. ", 14)
		draft, err := work.WriteEndResult(ctx, tx, lead.AgentId, &linkv1.WriteEndResultRequest{
			Statements: []*linkv1.StatementSpec{{Number: &firstNumber, Text: goal}},
		})
		if err != nil {
			return err
		}
		if err := work.AgreeEndResult(ctx, tx, project, draft.Revision); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT phase_id,(SELECT count(*) FROM sprints WHERE project_id=$1 AND phase_id='queued' AND plan='') FROM project_stages WHERE project_id=$1`, project).Scan(&phase, &count); err != nil {
			return err
		}
		if phase != "import" || count != 2 {
			t.Fatalf("expected two ordered deliverables, got %v %v", phase, count)
		}
		var first, second string
		if err := tx.QueryRow(ctx, `SELECT a.id,b.id FROM sprints a JOIN sprints b ON a.project_id=b.project_id WHERE a.project_id=$1 AND a.number=1 AND b.number=2`, project).Scan(&first, &second); err != nil {
			return err
		}
		recovered, err := work.OpeningSteps(ctx, tx, lead.AgentId)
		if err != nil {
			return err
		}
		if strings.Contains(recovered.GetText(), "Begin Define") || !strings.Contains(recovered.GetText(), "sprint_id="+first) || !strings.Contains(recovered.GetText(), "sprint_id="+second) {
			t.Fatalf("missing approved assignments after recovery: %s", recovered.GetText())
		}
		var title, fullGoal string
		if err := tx.QueryRow(ctx, "SELECT name,goal FROM sprints WHERE id=$1", first).Scan(&title, &fullGoal); err != nil {
			return err
		}
		if title != "Capture the screens" || fullGoal != goal {
			t.Fatalf("import lost its short title or full requirement: title=%q goal length=%d", title, len(fullGoal))
		}
		if err := work.CheckTeamStart(ctx, tx, lead.AgentId, first); err != nil {
			return err
		}
		if err := work.CheckTeamStart(ctx, tx, lead.AgentId, second); err != nil {
			t.Fatal("Independent import assignment blocked", err)
		}
		brief, err := board.TeamBrief(ctx, tx, first, "")
		if err != nil {
			return err
		}
		if !strings.Contains(brief, "move_sprint") || !strings.Contains(brief, first) ||
			!strings.Contains(brief, title) || !strings.Contains(brief, goal) {
			t.Fatal("The deliverable lead did not get its assignment.")
		}
		if _, err := work.MoveProject(ctx, tx, lead.AgentId, &linkv1.MoveProjectRequest{ToPhaseId: "handover"}); err == nil {
			t.Fatal("The import lead could bypass its assignments.")
		}
		if _, err := work.PlanSprint(ctx, tx, lead.AgentId, &linkv1.PlanSprintRequest{}); err == nil {
			t.Fatal("An implementation sprint was accepted.")
		}
		if _, err := tx.Exec(ctx, `UPDATE sprints SET phase_id='inventory' WHERE id=$1`, first); err != nil {
			return err
		}
		for _, step := range []struct{ phase, output string }{
			{"decompose", "An existing workspace view."},
			{"execute", "Solo: Only a single existing view needs registration."},
			{"collect", "Checked the view."},
		} {
			if _, err := work.MoveSprint(ctx, tx, lead.AgentId, &linkv1.MoveSprintRequest{SprintId: first, ToPhaseId: step.phase, Output: step.output}); err != nil {
				return err
			}
		}
		if _, err := work.MoveSprint(ctx, tx, lead.AgentId, &linkv1.MoveSprintRequest{SprintId: first, ToPhaseId: "done", Output: "Verified the screens."}); err == nil {
			t.Fatal("A self-report bypassed independent review.")
		}
		if _, err := work.MoveSprint(ctx, tx, lead.AgentId, &linkv1.MoveSprintRequest{SprintId: first, ToPhaseId: "verify", Output: "Checked the pages."}); err != nil {
			return err
		}
		if err := work.CheckTeamStart(ctx, tx, lead.AgentId, second); err != nil {
			t.Fatal("An independent assignment was blocked during review", err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,$2,1,'Review team',ARRAY[$3::text])", source, project, first); err != nil {
			t.Fatal(err)
		}
		if review, err := board.PrepareImportReview(ctx, tx, lead.AgentId, source); err != nil || review.Sprint != first {
			t.Fatalf("missing SQLite review assignment: %v %v", err, review)
		}
		return testImportDesign(t, ctx, db, tx, project, lead.AgentId, machine.ID, folder)
	}))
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

func testImportDesign(t *testing.T, ctx context.Context, db *store.Store, tx *store.Tx, project, agent, machine, folder string) error {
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
	// Exercise the stored role and import marker independently of the client advertisement.
	for _, check := range []struct {
		role     string
		ordinary bool
		revision uint64
	}{{"lead", false, 1}, {"team_lead", false, 2}, {"reviewer", false, 0}, {"builder", false, 0}, {"lead", true, 0}} {
		role := check.role
		if _, err := tx.Exec(ctx, `UPDATE agents SET role=$2,
 task=CASE WHEN $2='lead' THEN NULL ELSE 'Register design' END,
 started_by_agent_id=(SELECT import_source_agent_id FROM projects WHERE id=$3) WHERE id=$1`, agent, role, project); err != nil {
			t.Fatal(err)
		}
		if role == "team_lead" {
			// An imported lead has already copied some survey history. Progress
			// must still belong to this turn, even when its number is not one.
			var parent string
			if err := tx.QueryRow(ctx, "SELECT started_by_agent_id FROM agents WHERE id=$1", agent).Scan(&parent); err != nil {
				return err
			}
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
			if page.Revision != 2 || protojson.Unmarshal([]byte(page.Fragment), &view) != nil || !view.Exists || view.Path != design.File || view.Commit != design.Commit || !slices.Equal(view.SourcePaths, design.SourcePaths) {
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
		if check.ordinary {
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id=NULL,import_source_agent_id=NULL WHERE id=$1", project); err != nil {
				t.Fatal(err)
			}
		}
		reply, err := svc.CallTool(ctx, tx, machine, req)
		if err != nil {
			t.Fatal(err)
		}
		if check.revision == 1 {
			if _, err := tx.Exec(ctx, "INSERT INTO import_options(project_id) VALUES($1)", project); err != nil {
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
				if head, problem, err := svc.CheckImport(ctx, tx, project, create); err != nil || problem != "" || head != strings.Repeat("b", 40) || client.commits != 1 {
					t.Fatal("retry or publication failed to reuse the verified setup", head, problem, err)
				}
			}
		}
		if check.revision == 0 {
			if reply.GetRefusal() == nil {
				t.Fatal("A worker or ordinary lead registered a design.")
			}
			continue
		}
		if reply.GetRecordDesign().GetRevision() != check.revision {
			t.Fatalf("Registration by %s failed: %v", role, reply)
		}
	}
	var data []byte
	if err := tx.QueryRow(ctx, "SELECT record FROM design_file_revisions WHERE revision=2").Scan(&data); err != nil {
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
