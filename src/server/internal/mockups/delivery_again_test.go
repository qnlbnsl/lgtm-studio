package mockups

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestDeliveryAfterSelectingTheInterfaceAgain(t *testing.T) {
	t.Parallel()
	parts := []store.Migrations{projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), chats.Migrations(), requests.Migrations(), Migrations()}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		checkDeliveryAgain(t, migrated.NewStore(t, "delivery_again", parts...))
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db := migrated.OpenSQLite(t, parts...)
		checkDeliveryAgain(t, db)
	})
}

// importBranch answers as the runner of an import checkout does. A setup commit holds the index of
// the mockups that were recorded when it was made.
type importBranch struct {
	inventory     *web.RepositoryInventory
	setups        int
	status        *link.GitStatusReply
	rejectPending bool
	bases         []string
	// holds is the base that the branch contains. Every other base refuses the scan.
	holds   string
	missing string
}

func (b *importBranch) Call(_ context.Context, _ string, req machinecalls.Request) (machinecalls.Result, error) {
	reply := new(link.CallReply)
	switch {
	case req.Call.GetPlanImport().GetReview():
		op := req.Call.GetPlanImport()
		progress := &link.ImportReviewProgress{Commit: b.inventory.Head, Manifest: strings.Repeat("a", 64), Verdict: strings.Repeat("b", 64), Review: []byte("checked")}
		data, err := proto.Marshal(progress)
		if err != nil {
			return machinecalls.Result{}, err
		}
		sum := sha256.Sum256(data)
		reply.Result = &link.CallReply_PlanImport{PlanImport: &link.ImportReceipt{Operation: op, PlanSize: uint64(len(data)), PlanSha256: sum[:]}}
		return machinecalls.Result{Reply: reply, Data: data}, nil
	case req.Call.GetRepositoryScan() != nil && req.Call.GetRepositoryScan().ContainsCommit != b.holds:
		reply.Result = &link.CallReply_Error{Error: &link.CallError{Kind: link.CallErrorKind_CALL_ERROR_KIND_CHANGED}}
	case req.Call.GetRepositoryScan() != nil:
		reply.Result = &link.CallReply_RepositoryScan{RepositoryScan: b.inventory}
	case req.Call.GetGitStatus() != nil:
		reply.Result = &link.CallReply_GitStatus{GitStatus: b.status}
	case req.Call.GetResolveObjects().GetPreviewDependencies() && b.missing != "":
		reply.Result = &link.CallReply_Error{Error: &link.CallError{Kind: link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, PreviewPath: b.missing}}
	case req.Call.GetResolveObjects() != nil:
		objects := make([]string, len(req.Call.GetResolveObjects().Paths))
		for i := range objects {
			objects[i] = strings.Repeat("f", 40)
		}
		reply.Result = &link.CallReply_ResolveObjects{ResolveObjects: &link.ResolvedObjects{Objects: objects}}
	case req.Call.GetCommitSetup().GetLocalImportCommit() != "":
		setup := req.Call.GetCommitSetup()
		b.bases = append(b.bases, setup.Head)
		reply.Result = &link.CallReply_CommitSetup{CommitSetup: &link.GitCommitReply{Commit: setup.LocalImportCommit}}
	default:
		setup := req.Call.GetCommitSetup()
		if b.rejectPending {
			reply.Result = &link.CallReply_Error{Error: &link.CallError{Kind: link.CallErrorKind_CALL_ERROR_KIND_CHANGED}}
			break
		}
		b.inventory.Changed = false
		b.setups++
		b.inventory.SetupRead = web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID
		b.inventory.Source, b.inventory.Head = setup.Head, strings.Repeat(string(rune('b'+2*b.setups)), 40)
		b.inventory.Summary, b.inventory.Design, b.inventory.Screens, b.inventory.AssetIndex = setup.Summary, setup.Design, setup.Screens, setup.AssetIndex
		reply.Result = &link.CallReply_CommitSetup{CommitSetup: &link.GitCommitReply{Commit: b.inventory.Head}}
	}
	return machinecalls.Result{Reply: reply}, nil
}

func checkDeliveryAgain(t *testing.T, db *store.Store) {
	start := strings.Repeat("a", 40)
	branch := &importBranch{inventory: &web.RepositoryInventory{Branch: "lgtm-studio-import", Head: strings.Repeat("b", 40), RepositoryGuide: "The guide.", SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}}
	s := New(Options{Store: db, Machines: branch})
	s.StartImportReviewer = func(context.Context, *store.Tx, string, agents.WorkerStart) (agents.StartedWorker, error) {
		t.Fatal("the runner had already returned a verdict")
		return agents.StartedWorker{}, nil
	}
	s.SetImportGit(func(context.Context, settings.Querier, string) (settings.GitChoice, error) {
		return settings.GitChoice{Identity: &link.GitIdentity{Name: "Author"}}, nil
	})
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ('folder','repo','machine','/repo');
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit,import_extras)
VALUES ('import','repo','folder','machine','lead','Import','Goal','import','lgtm-studio-import','main','request','`+start+`','{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":2}]}');
INSERT INTO import_options(project_id,setup_policy) VALUES ('import','skip');
INSERT INTO import_local_delivery(project_id,base_branch,base_commit) VALUES ('import','main','`+start+`');
INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,branch,worktree_path)
VALUES ('lead','import','machine','Lead','codex',2,'working',true,'start','run',1,1,1,1,1,'lead','lgtm-studio-import','/import');
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text) VALUES ('lead',1,1,transaction_timestamp(),1,'user','Import.');`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256,end_result_agreed) VALUES ('import','repo','delivery',$1,true)", make([]byte, 32)); err != nil {
			return err
		}
		deliver := func() string {
			t.Helper()
			head, problem, err := s.CheckImport(ctx, tx, "import", true)
			if err != nil || problem != "" {
				t.Fatal("the delivery was refused", problem, err)
			}
			if ok, err := s.DeliverLocal(ctx, tx, "import", head); err != nil || !ok {
				t.Fatal("the base branch did not move", err)
			}
			if _, err := tx.Exec(ctx, "UPDATE project_stages SET phase_id='handover'"); err != nil {
				t.Fatal(err)
			}
			return head
		}
		// A failed creation leaves the new setup untracked. Publication
		// must not retry it. Delivery must ask the runner to check the bytes.
		branch.inventory.Changed = true
		pending := &link.GitChange{Path: ".lgtm/studio.json", Index: "?", Worktree: "?"}
		branch.status = &link.GitStatusReply{Head: branch.inventory.Head, Branch: new(branch.inventory.Branch), Changes: []*link.GitChange{pending}}
		refuse := func(allow bool, written int) {
			t.Helper()
			if head, why, err := s.CheckImport(ctx, tx, "import", allow); err != nil || why == "" || head != "" || branch.setups != written {
				t.Fatalf("published a pending edit: %s %s %v", head, why, err)
			}
		}
		refuse(false, 0)
		branch.rejectPending = true
		refuse(true, 0)
		branch.rejectPending = false
		branch.status.Truncated = true
		refuse(true, 0)
		branch.status.Truncated = false
		pending.Path = "manual.html"
		refuse(true, 0)
		pending.Path = ".lgtm/studio.json"
		first := deliver()
		branch.inventory.Changed = true
		refuse(true, 1)
		branch.inventory.Changed = false

		// The owner selects the interface after the delivery, and its mockups follow.
		choice := &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "web", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_NOW}}}
		if _, err := board.ReconsiderPreviews(ctx, tx, "import", choice); err != nil {
			return err
		}
		mock, err := proto.Marshal(&link.RecordMocksRequest{Commit: strings.Repeat("c", 40), Screens: []*link.MockScreenRecord{{Id: "home", Name: "Home", Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "mockups/home.html"}}})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO mockup_revisions(scope,revision,agent_id,machine_id,checkout_path,record) VALUES ('project:import',1,'lead','machine','/import',$1)", mock); err != nil {
			return err
		}
		branch.inventory.Head = strings.Repeat("c", 40)
		if _, err := tx.Exec(ctx, "UPDATE project_stages SET phase_id='delivery'"); err != nil {
			return err
		}
		branch.missing = "mockups/app.js"
		if head, why, err := s.CheckImport(ctx, tx, "import", true); err != nil || head != "" || !strings.Contains(why, branch.missing) || branch.setups != 1 {
			t.Fatalf("broken import reached delivery: %s %s %v", head, why, err)
		}
		branch.missing = ""
		branch.inventory.Changed = true
		branch.status.Head = branch.inventory.Head
		refuse(true, 1)
		pending.Index, pending.Worktree = "M", " "
		second := deliver()
		var pin string
		if err := tx.QueryRow(ctx, "SELECT commit_id FROM verified_import_results WHERE project_id='import'").Scan(&pin); err != nil || pin != second {
			t.Fatal("wrong result commit", pin, err)
		}
		if second == first || branch.setups != 2 || len(branch.inventory.Screens) != 1 {
			t.Fatal("the second delivery kept the setup of the first", first, second, branch.setups)
		}
		if len(branch.bases) != 2 || branch.bases[0] != start || branch.bases[1] != first {
			t.Fatal("the second delivery does not start from the first", branch.bases)
		}

		// GitHub merged a delivery. Its merge commit has to be in the branch before the setup is written.
		merged := strings.Repeat("9", 40)
		if _, err := tx.Exec(ctx, "INSERT INTO import_github_delivery(project_id,repository,base_branch,base_commit) VALUES ('import','octo/shop','main',$1)", merged); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO project_merges(project_id,state,target,requested_at,merged_at,github_merge_commit)
 VALUES ('import','merged','main',transaction_timestamp(),transaction_timestamp(),$1)`, merged); err != nil {
			return err
		}
		setups := branch.setups
		if head, problem, err := s.CheckImport(ctx, tx, "import", true); err != nil || head != "" || !strings.Contains(problem, "GitHub merged the last delivery at "+merged) || branch.setups != setups {
			t.Fatal("verified an import that does not contain its base", head, problem, err)
		}
		branch.holds = merged
		if head, problem, err := s.CheckImport(ctx, tx, "import", true); err != nil || problem != "" || head == "" {
			t.Fatal("refused the integrated import", problem, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("%#v", err)
	}
}
