package checkouts

import (
	"connectrpc.com/connect"
	"context"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func setupMemory(summary, guide string) string {
	if guide != "" {
		return guide
	}
	return summary
}

type registerTests func(context.Context, *store.Tx, string, string) error

func (s *Service) SetRegisterTests(register registerTests) { s.registerTests = register }

type importAssets func(context.Context, *store.Tx, string, string, string, string, string, []string, []byte) error

func (s *Service) SetImportAssets(save importAssets) { s.importAssets = save }

// RepositorySetup also serves Architecture. A scan never runs repository code,
// opens a chat, changes server state or writes a file.
func (s *fileService) RepositorySetup(ctx context.Context, req *connect.Request[web.RepositorySetupRequest]) (*connect.Response[web.RepositorySetupResponse], error) {
	m := req.Msg
	c, err := s.resolve(ctx, m.Checkout)
	if err != nil {
		return nil, err
	}
	folder := m.Checkout.GetFolderId()
	const procedure = lgtmv1connect.FileServiceRepositorySetupProcedure
	basicAction := m.Action == "merge_basic_github" || m.Action == "own_basic_merge" || m.Action == "retry_basic_push"
	direct := basicAction || m.Action == "start_import" || m.Action == "skip_import" || m.Action == "merge_basic"
	if len(m.ImportParts) > 0 {
		if m.Action != "start_import" || len(m.ImportParts) > 5 {
			return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
		}
		seen := map[string]bool{}
		for _, part := range m.ImportParts {
			switch part {
			case "guide", "architecture", "interface", "tests", "dependencies":
			default:
				return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
			}
			if seen[part] {
				return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
			}
			seen[part] = true
		}
	}
	if (m.MergeLocalImport || m.ExpectedImportRepository != "") && m.Action != "start_import" {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	if m.BasicDestination != "" && !basicAction && m.Action != "skip_import" {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	var requestID string
	if m.ImportLead != nil && m.Action != "start_import" {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	if m.Action != "" {
		if folder == "" || !c.readOnly() || !objectName.MatchString(m.Head) || (!direct && m.Action != "restore" && m.Action != "commit" && m.Action != "finish" && m.Action != "register_tests") {
			return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
		}
		if requestID, err = s.callIDs.CallID(ctx, req.Header(), procedure, m); err != nil {
			return nil, err
		}
	}
	result, err := s.run(ctx, call{checkout: c}, func(call *link.MachineCall) {
		call.Kind = &link.MachineCall_RepositoryScan{RepositoryScan: &link.RepositoryScan{SetupOnly: m.Action == "" && m.SetupOnly, ImportSnapshot: m.Action == "start_import"}}
	})
	if err != nil {
		return nil, err
	}
	inv := result.Reply.GetRepositoryScan()
	if inv == nil {
		return nil, wrongReply()
	}
	index := inv.AssetIndex
	inv.AssetIndex = nil
	definition := inv.TestDefinition
	inv.TestDefinition = nil
	// A setup-only read scans no source, so its counts are zero and an estimate from them would mislead.
	if m.Action != "" || !m.SetupOnly {
		inv.Estimates = importscope.Estimate(inv)
	}
	out := &web.RepositorySetupResponse{Inventory: inv, MachineId: c.machineID, Design: inv.Design, Screens: inv.Screens}
	if folder == "" {
		return connect.NewResponse(out), nil
	}
	out.DirectImport = inv.IsolatedSetup && s.startImport != nil
	var repo, source, remote, mainBranch string
	err = s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		return q.QueryRow(ctx, `SELECT f.repository_id,coalesce(i.state,''),coalesce(i.commit_id,''),coalesce(i.folder_id,''),coalesce(u.body,''),coalesce(a.state,''),
 EXISTS(SELECT 1 FROM requests r WHERE r.id=i.proposal_id AND r.open),
 coalesce((SELECT CAST(ip.id AS text) FROM projects ip JOIN project_stages ps ON ps.project_id=ip.id
  WHERE ip.repository_id=f.repository_id AND ip.import_request_id IS NOT NULL
  AND NOT ip.deleted AND NOT ip.archived AND ps.phase_id NOT IN ('handover','delivery','publishing') ORDER BY ip.id LIMIT 1),''),coalesce(i.basic_base,''),coalesce(i.basic_branch,''),coalesce(r.remote,''),coalesce(r.main_branch,''),coalesce(b.state,''),coalesce(b.remote_commit,''),coalesce(b.problem,''),coalesce(b.destination,'')
 FROM repository_folders f JOIN repositories r ON r.id=f.repository_id LEFT JOIN repository_imports i ON i.repository_id=f.repository_id
 LEFT JOIN basic_import_delivery b ON b.repository_id=i.repository_id AND b.local_commit=i.commit_id AND i.state='ready'
 LEFT JOIN chat_read_ups u ON u.repository_id=f.repository_id
 LEFT JOIN projects p ON p.id=$2 AND p.repository_id=f.repository_id
 LEFT JOIN agents a ON a.id=p.lead_agent_id
 WHERE f.id=$1 AND f.machine_id=$3 AND f.resolved_path=$4`, folder, c.projectID, c.machineID, c.path).Scan(&repo, &out.State, &out.Commit, &source, &out.Summary, &out.AgentState, &out.ProposalOpen, &out.ActiveImportProjectId, &out.BasicBase, &out.BasicBranch, &remote, &mainBranch, &out.BasicPublication, &out.BasicRemote, &out.BasicProblem, &out.BasicDestination)
	})
	if err != nil {
		return nil, publicerr.OrUnreachable(err)
	}
	if inv.LocalImportDelivery || inv.Branch != mainBranch || importdestination.Repository(remote) != inv.ImportGithubRepository {
		inv.ImportGithubRepository = ""
	}
	if m.BasicDestination != "" && (m.BasicDestination != inv.ImportGithubRepository || m.GetExpectedBranch() != mainBranch) {
		return nil, setupChanged()
	}
	if m.ExpectedImportRepository != "" && (m.ExpectedImportRepository != inv.ImportGithubRepository || m.GetExpectedBranch() != mainBranch || m.MergeLocalImport) {
		return nil, setupChanged()
	}
	// The repository lock covers active imports, not every future clone.
	// Only a valid committed setup can transfer a completed import. Never
	// carry a pending basic setup or its publication receipt to a new folder.
	otherFolder := source != "" && source != folder
	portable := otherFolder && out.State == "ready" && out.BasicBase == "" &&
		out.ActiveImportProjectId == "" && !out.ProposalOpen && inv.Summary != "" &&
		importscope.SetupProblem(inv) == ""
	if m.Action == "" {
		if portable {
			// Offer restoration for this checkout even when the first one
			// already restored the same commit.
			out.State, out.Commit, out.Summary = "", "", ""
		}
		return connect.NewResponse(out), nil
	}
	if problem := importscope.SetupProblem(inv); problem != "" {
		return nil, refuse(connect.CodeFailedPrecondition, problem)
	}
	if inv.Head != m.Head || m.ExpectedBranch != nil && inv.Branch != m.GetExpectedBranch() {
		return nil, refuse(connect.CodeFailedPrecondition, "The checkout changed. Refresh the setup check.")
	}
	move := portable && (m.Action == "restore" || m.Action == "start_import" && (len(m.ImportParts) > 0 || inv.BasicSetup))
	if otherFolder && !move || out.AgentState == "starting" || out.AgentState == "working" || out.AgentState == "waiting" {
		return nil, refuse(connect.CodeFailedPrecondition, "Wait for the import to stop, then refresh the original checkout.")
	}
	if m.Action == "start_import" && out.ActiveImportProjectId != "" {
		return connect.NewResponse(out), nil
	}
	if out.ActiveImportProjectId != "" {
		return nil, refuse(connect.CodeFailedPrecondition, "Finish the active import project before changing the repository setup.")
	}
	if out.ProposalOpen {
		return nil, refuse(connect.CodeFailedPrecondition, "Answer the import proposal before saving the setup.")
	}
	if basicAction {
		return s.basicDecision(ctx, repo, m, out)
	}
	if direct {
		return s.directSetup(ctx, call{checkout: c, header: req.Header(), procedure: procedure, request: m}, repo, source, requestID, m, out, definition)
	}
	if out.BasicBase != "" && m.Action != "restore" {
		return nil, readOnly()
	}
	prior, priorCommit := out.State, out.Commit
	// Finishing the survey releases the repository even when no portable
	// configuration has been written. The owner may still save one later.
	unsaved := prior == "importing" || prior == "ready" && out.Commit == ""
	switch m.Action {
	case "register_tests":
		if inv.Summary != "" || out.Commit != "" || inv.Branch == "" {
			return nil, refuse(connect.CodeFailedPrecondition, "The setup or branch changed. Refresh the checkout before starting an import.")
		}
	case "commit":
		if !unsaved || inv.Summary != "" || c.projectID == "" {
			return nil, readOnly()
		}
		git, err := s.gitChoice(ctx, c.projectID)
		if err != nil {
			return nil, err
		}
		reply, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: procedure, request: m}, func(call *link.MachineCall) {
			call.Kind = &link.MachineCall_CommitSetup{CommitSetup: &link.CommitSetup{Head: m.Head, Identity: git.Identity, Summary: m.Summary, Design: m.Design, Screens: m.Screens}}
		})
		if err != nil {
			return nil, err
		}
		out.Commit = reply.Reply.GetCommitSetup().GetCommit()
		if !objectName.MatchString(out.Commit) {
			return nil, wrongReply()
		}
		out.Summary, out.Design, out.Screens, out.State = m.Summary, m.Design, m.Screens, "committed"
	case "restore":
		if inv.Summary == "" || prior != "" && !unsaved && out.BasicBase == "" && !move {
			return nil, readOnly()
		}
		out.BasicBase, out.BasicBranch = "", ""
		out.Commit, out.Summary, out.State = inv.Head, inv.Summary, "ready"
	case "finish":
		if prior != "committed" || out.Commit != inv.Head || inv.Summary == "" {
			return nil, readOnly()
		}
		out.State = "ready"
	}
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if definition != nil && s.registerTests != nil && (m.Action == "register_tests" || m.Action == "restore") {
			if err := s.registerTests(ctx, tx, repo, *definition); err != nil {
				return err
			}
		}
		if m.Action == "register_tests" {
			return importscope.Capture(ctx, tx, repo, folder, inv)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state,commit_id)
 VALUES($1,$2,$3,$4) ON CONFLICT(repository_id) DO UPDATE SET folder_id=excluded.folder_id,state=excluded.state,commit_id=excluded.commit_id,basic_base='',basic_branch=''
 WHERE repository_imports.state=$5 AND repository_imports.folder_id=$6 AND repository_imports.commit_id=$7`, repo, folder, out.State, out.Commit, prior, source, priorCommit)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return refuse(connect.CodeAborted, "The import changed. Refresh the checkout.")
		}
		if m.Action != "finish" && s.importAssets != nil && (out.Design != "" || len(out.Screens) > 0) {
			if err := s.importAssets(ctx, tx, repo, c.machineID, c.path, out.Commit, out.Design, out.Screens, index); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO chat_read_ups(repository_id,body) VALUES($1,$2)
 ON CONFLICT(repository_id) DO UPDATE SET body=excluded.body`, repo, setupMemory(out.Summary, inv.RepositoryGuide))
		return err
	})
	if err != nil {
		return nil, publicerr.OrUnreachable(err)
	}
	return connect.NewResponse(out), nil
}
