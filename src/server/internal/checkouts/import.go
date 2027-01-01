package checkouts

import (
	"cmp"
	"connectrpc.com/connect"
	"context"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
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

// adoptAssets names the drawing and the mockups that a setup of the commit recorded, or zero, and approves the mockups.
type adoptAssets func(ctx context.Context, tx *store.Tx, repo, commit string) (design, mockups int64, err error)

func (s *Service) SetImportAssets(save importAssets, adopt adoptAssets) {
	s.importAssets, s.adoptAssets = save, adopt
}

// importDefinitions reads the agent profiles and the workflows of a repository at the commit of an import.
// It answers how many wait for the owner, and the files that are not valid.
type importDefinitions func(ctx context.Context, repositoryID, machineID, checkout, commit string) (uint32, []string, error)

// SetImportDefinitions names the reader of a repository's profiles and workflows.
func (s *Service) SetImportDefinitions(read importDefinitions) { s.importDefinitions = read }

// The Agents service also handles an explicit restart of the same project.
type importResumer interface {
	ResumeImportLead(context.Context, *store.Tx, string, string, string, string) (string, error)
}

// RepositorySetup also serves Architecture. A scan never runs repository code,
// opens a chat or writes a file. A scan that finds a committed setup which Studio did not apply yet
// applies it, as the restore of the owner does.
func (s *fileService) RepositorySetup(ctx context.Context, req *connect.Request[web.RepositorySetupRequest]) (*connect.Response[web.RepositorySetupResponse], error) {
	out, _, err := s.setup(ctx, req)
	return out, err
}

// repositorySetup answers one request. The second result describes a committed setup that a scan
// found and that Studio did not apply yet. apply, when present, makes a restore that Studio does by
// itself from that description.
func (s *fileService) repositorySetup(ctx context.Context, req *connect.Request[web.RepositorySetupRequest], apply *foundSetup) (*connect.Response[web.RepositorySetupResponse], *foundSetup, error) {
	m := req.Msg
	c, err := s.resolve(ctx, m.Checkout)
	if err != nil {
		return nil, nil, err
	}
	folder := m.Checkout.GetFolderId()
	const procedure = lgtmv1connect.FileServiceRepositorySetupProcedure
	direct := m.Action == "start_import"
	triggers := m.Action == "save_triggers" || m.Action == "approve_trigger" || m.Action == "withdraw_trigger"
	if len(m.ActionTriggers) > 0 && !triggers && m.Action != "commit" && !direct {
		return nil, nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	if len(m.ImportParts) > 0 {
		if m.Action != "start_import" || len(m.ImportParts) > 5 {
			return nil, nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
		}
		seen := map[string]bool{}
		for _, part := range m.ImportParts {
			switch part {
			case "guide", "architecture", "interface", "tests", "dependencies":
			default:
				return nil, nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
			}
			if seen[part] {
				return nil, nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
			}
			seen[part] = true
		}
	}
	if (m.MergeLocalImport || m.ExpectedImportRepository != "") && m.Action != "start_import" {
		return nil, nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	var requestID string
	if m.ImportLead != nil && m.Action != "start_import" {
		return nil, nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	if m.Action != "" {
		if folder == "" || !c.readOnly() || (m.Action != "withdraw_trigger" && !objectName.MatchString(m.Head)) || (!direct && !triggers && m.Action != "restore" && m.Action != "commit" && m.Action != "finish" && m.Action != "register_tests") {
			return nil, nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
		}
		if apply == nil {
			if requestID, err = s.callIDs.CallID(ctx, req.Header(), procedure, m); err != nil {
				return nil, nil, err
			}
		}
	}
	if m.Action == "withdraw_trigger" {
		if len(m.ActionTriggers) != 1 || !studioevents.Valid(m.ActionTriggers) {
			return nil, nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
		}
		item := m.ActionTriggers[0]
		err := s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `DELETE FROM studio_action_triggers WHERE repository_id=(SELECT repository_id FROM repository_folders WHERE id=$1) AND event=$2 AND path=$3`, folder, item.Event, item.Workflow)
			return err
		})
		if err != nil {
			return nil, nil, err
		}
		return connect.NewResponse(&web.RepositorySetupResponse{}), nil, nil
	}
	result, err := s.run(ctx, call{checkout: c}, func(call *link.MachineCall) {
		call.Kind = &link.MachineCall_RepositoryScan{RepositoryScan: &link.RepositoryScan{SetupOnly: triggers || m.Action == "" && m.SetupOnly, ImportSnapshot: m.Action == "start_import", ImportParts: m.ImportParts, ContainsCommit: apply.newerThan()}}
	})
	if err != nil {
		return nil, nil, err
	}
	inv := result.Reply.GetRepositoryScan()
	if inv == nil {
		return nil, nil, wrongReply()
	}
	index := inv.AssetIndex
	inv.AssetIndex = nil
	definition := inv.TestDefinition
	inv.TestDefinition = nil
	// A setup-only read scans no source, so its counts are zero and an estimate from them would mislead.
	if !triggers && (m.Action != "" || !m.SetupOnly) {
		inv.Estimates = importscope.Estimate(inv)
	}
	out := &web.RepositorySetupResponse{Inventory: inv, MachineId: c.machineID, Design: inv.Design, Screens: inv.Screens}
	if folder == "" {
		return connect.NewResponse(out), nil, nil
	}
	out.DirectImport = inv.IsolatedSetup && s.startImport != nil
	var repo, source, remote, mainBranch, applied, stale string
	var saw setupRecords
	err = s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		err := q.QueryRow(ctx, `SELECT f.repository_id,coalesce(i.state,''),coalesce(i.commit_id,''),coalesce(i.folder_id,''),coalesce(u.body,''),coalesce(a.state,''),
 CASE WHEN ip.import_status=$5 OR ip.folder_id<>f.id OR ip.machine_id<>f.machine_id OR ip.merge_target<>$6 THEN CAST(ip.id AS text) ELSE '' END,
 CASE WHEN ip.import_status IN ($7,$8) AND ip.folder_id=f.id AND ip.machine_id=f.machine_id AND ip.merge_target=$6 THEN CAST(ip.id AS text) ELSE '' END,
 coalesce(r.remote,''),coalesce(r.main_branch,''),coalesce(i.setup_object,''),coalesce(i.setup_stale_assets,'')
 FROM repository_folders f JOIN repositories r ON r.id=f.repository_id AND NOT r.scratch LEFT JOIN repository_imports i ON i.repository_id=f.repository_id
 LEFT JOIN projects ip ON ip.repository_id=f.repository_id AND ip.import_request_id IS NOT NULL
 AND NOT ip.deleted AND NOT ip.archived AND ip.import_status IN ($5,$7,$8)
 LEFT JOIN chat_read_ups u ON u.repository_id=f.repository_id
 LEFT JOIN projects p ON p.id=$2 AND p.repository_id=f.repository_id
 LEFT JOIN agents a ON a.id=p.lead_agent_id
 WHERE f.id=$1 AND f.machine_id=$3 AND f.resolved_path=$4`, folder, c.projectID, c.machineID, c.path, int32(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS), inv.Branch, int32(web.ImportStatus_IMPORT_STATUS_PARTIAL), int32(web.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH)).Scan(&repo, &out.State, &out.Commit, &source, &out.Summary, &out.AgentState, &out.ActiveImportProjectId, &out.ResumableImportProjectId, &remote, &mainBranch, &applied, &stale)
		if err == nil && m.Action == "" && (newSetup(inv, applied) || changedAssets(inv, applied, stale)) {
			saw, err = readSetupRecords(ctx, q, repo, inv.Source)
		}
		return err
	})
	if err != nil {
		return nil, nil, publicerr.OrUnreachable(err)
	}
	out.MainCheckout = mainBranch != "" && inv.Branch == mainBranch
	if inv.LocalImportDelivery || inv.Branch != mainBranch || importdestination.Repository(remote) != inv.ImportGithubRepository {
		inv.ImportGithubRepository = ""
	}
	if m.ExpectedImportRepository != "" && (m.ExpectedImportRepository != inv.ImportGithubRepository || m.GetExpectedBranch() != mainBranch || m.MergeLocalImport) {
		return nil, nil, setupChanged()
	}
	// The repository lock covers active imports, not every future clone.
	// Only a valid committed setup can transfer a completed import. Never
	// carry a pending setup to a new folder.
	otherFolder := source != "" && source != folder
	portable := otherFolder && out.State == "ready" &&
		out.ActiveImportProjectId == "" && inv.Summary != "" &&
		importscope.SetupProblem(inv) == ""
	if m.Action == "" {
		var fresh *foundSetup
		if changedAssets(inv, applied, stale) {
			// A different set of stale previews is never a different saved setup.
			if !otherFolder && out.State == "ready" && !saw.kept && !saw.loses(inv) {
				fresh = &foundSetup{repo: repo, saw: saw, assetsOnly: true, waits: setupWaits(out) || saw.works}
			}
		} else if newSetup(inv, applied) {
			fresh = &foundSetup{repo: repo, saw: saw, waits: otherFolder && !portable || setupWaits(out) || saw.works}
			// An earlier version, or a local delivery, recorded a commit without the object of its setup.
			unnamed := applied == "" && out.Commit != ""
			switch {
			case fresh.waits:
			case !saw.loses(inv):
				fresh.base = cmp.Or(saw.appliedCommit, out.Commit)
			case unnamed && !otherFolder && inv.Head == out.Commit:
				fresh.adopt = true
			default:
				fresh, out.SavedSetupDiffers = nil, true
			}
		}
		if err := s.triggerStatus(ctx, repo, folder, out); err != nil {
			return nil, nil, publicerr.OrUnreachable(err)
		}
		if out.DirectImport && !m.SetupOnly && s.modelPolicy != nil {
			err := s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
				var err error
				out.ImportLeadHarnesses, err = s.modelPolicy.ImportHarnesses(ctx, q, repo, c.machineID)
				return err
			})
			if err != nil {
				return nil, nil, publicerr.OrUnreachable(err)
			}
		}
		if portable && (inv.SetupObject == "" || inv.SetupObject != applied) {
			// Offer restoration for this checkout even when the first one
			// already restored the same commit.
			out.State, out.Commit, out.Summary = "", "", ""
		}
		if out.State == "ready" && out.Commit == "" && inv.SetupObject != "" && inv.SetupObject == applied {
			// An import that ended without a delivery leaves the applied setup in use.
			out.Commit = inv.Head
		}
		return connect.NewResponse(out), fresh, nil
	}
	if problem := importscope.SetupProblem(inv); problem != "" {
		return nil, nil, refuse(connect.CodeFailedPrecondition, problem)
	}
	if inv.Head != m.Head || m.ExpectedBranch != nil && inv.Branch != m.GetExpectedBranch() {
		return nil, nil, refuse(connect.CodeFailedPrecondition, "The checkout changed. Refresh the setup check.")
	}
	if err := validateTriggers(m, inv); err != nil {
		return nil, nil, err
	}
	if triggers {
		if m.Action == "approve_trigger" && (out.State != "ready" || source != folder && inv.SetupObject != applied) {
			return nil, nil, refuse(connect.CodeFailedPrecondition, "Restore the setup on this checkout before approving triggers.")
		}
		reply, err := s.updateTriggers(ctx, req, c, repo, out)
		return reply, nil, err
	}
	move := portable && (m.Action == "restore" || m.Action == "start_import" && len(m.ImportParts) > 0)
	if otherFolder && !move || agentBusy(out) {
		return nil, nil, refuse(connect.CodeFailedPrecondition, "Wait for the import to stop, then refresh the original checkout.")
	}
	if m.ResumeImportProjectId != "" && (!direct || m.ResumeImportProjectId != out.ResumableImportProjectId) {
		return nil, nil, setupChanged()
	}
	if m.Action == "start_import" && out.ActiveImportProjectId != "" {
		return connect.NewResponse(out), nil, nil
	}
	if out.ActiveImportProjectId != "" || !direct && out.ResumableImportProjectId != "" {
		return nil, nil, refuse(connect.CodeFailedPrecondition, "Finish the active import project before changing the repository setup.")
	}
	if m.Action == "restore" && inv.SetupObject != "" && inv.SetupObject == applied && out.State == "ready" {
		if apply == nil || !apply.assetsOnly || stale == inv.StaleAssets || otherFolder {
			return connect.NewResponse(out), nil, nil
		}
		err = s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
			if err := apply.hold(ctx, tx, c.machineID, inv.Source); err != nil {
				return err
			}
			return s.refreshAssets(ctx, tx, repo, c, inv, index, inv.StaleAssets)
		})
		return connect.NewResponse(out), nil, err
	}
	if apply != nil && apply.assetsOnly {
		return nil, nil, setupChanged()
	}
	// Read the definitions before applying a new setup.
	if s.importDefinitions != nil && m.Action != "finish" && m.Action != "register_tests" {
		out.ProposedDefinitions, out.DefinitionProblems, err = s.importDefinitions(ctx, repo, c.machineID, c.path, inv.Head)
		if err != nil {
			return nil, nil, err
		}
	}
	if direct {
		// A restart keeps the original scope and checkout. Never restage
		// the choices or create another project for the outstanding work.
		if resumer, ok := s.notices.(importResumer); ok && !otherFolder {
			err := s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
				var err error
				out.ActiveImportProjectId, err = resumer.ResumeImportLead(ctx, tx, repo, folder, c.machineID, inv.Branch)
				if err == nil && out.ActiveImportProjectId != out.ResumableImportProjectId {
					return setupChanged()
				}
				return err
			})
			if err != nil {
				return nil, nil, err
			}
			if out.ActiveImportProjectId != "" {
				out.ResumableImportProjectId = ""
				out.State = "importing"
				return connect.NewResponse(out), nil, nil
			}
		}
		if out.ResumableImportProjectId != "" {
			return nil, nil, setupChanged()
		}
		reply, err := s.directSetup(ctx, repo, source, requestID, m, out, definition)
		return reply, nil, err
	}
	prior, priorCommit := out.State, out.Commit
	// Finishing an import releases the repository even when no portable
	// configuration has been written. The owner may still save one later.
	unsaved := prior == "importing" || prior == "ready" && out.Commit == ""
	object := inv.SetupObject
	switch m.Action {
	case "register_tests":
		if inv.Summary != "" || out.Commit != "" || inv.Branch == "" {
			return nil, nil, refuse(connect.CodeFailedPrecondition, "The setup or branch changed. Refresh the checkout before starting an import.")
		}
	case "commit":
		if !unsaved || inv.Summary != "" || c.projectID == "" {
			return nil, nil, readOnly()
		}
		git, err := s.gitChoice(ctx, c.projectID)
		if err != nil {
			return nil, nil, err
		}
		reply, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: procedure, request: m}, func(call *link.MachineCall) {
			call.Kind = &link.MachineCall_CommitSetup{CommitSetup: &link.CommitSetup{ActionTriggers: m.ActionTriggers, Head: m.Head, Identity: git.Identity, Summary: m.Summary, Design: m.Design, Screens: m.Screens}}
		})
		if err != nil {
			return nil, nil, err
		}
		out.Commit = reply.Reply.GetCommitSetup().GetCommit()
		if !objectName.MatchString(out.Commit) {
			return nil, nil, wrongReply()
		}
		out.Summary, out.Design, out.Screens, out.State = m.Summary, m.Design, m.Screens, "committed"
		object = s.committedSetup(ctx, c, out.Commit)
	case "restore":
		if inv.Summary == "" || prior != "" && !unsaved && !move && !(prior == "ready" && newSetup(inv, applied)) {
			return nil, nil, readOnly()
		}
		out.Commit, out.Summary, out.State = inv.Head, inv.Summary, "ready"
	case "finish":
		if prior != "committed" || out.Commit != inv.Head || inv.Summary == "" {
			return nil, nil, readOnly()
		}
		out.State = "ready"
	}
	err = s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
		var err error
		if apply != nil {
			err = apply.hold(ctx, tx, c.machineID, inv.Source)
		} else {
			err = lockSetup(ctx, tx, repo, c.machineID)
		}
		if err != nil {
			return err
		}
		// The approval of a trigger names its setup file, so an approval of an earlier file does not
		// cover the new one. Studio keeps it, and the owner sees that the file changed.
		if m.Action == "restore" && inv.SetupObject != "" && apply == nil {
			if _, err := tx.Exec(ctx, "DELETE FROM studio_action_triggers WHERE repository_id=$1", repo); err != nil {
				return err
			}
		}
		if definition != nil && s.registerTests != nil && (m.Action == "register_tests" || m.Action == "restore") {
			if err := s.registerTests(ctx, tx, repo, *definition); err != nil {
				return err
			}
		}
		if m.Action == "register_tests" {
			return nil
		}
		tag, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state,commit_id,setup_object)
 VALUES($1,$2,$3,$4,$8) ON CONFLICT(repository_id) DO UPDATE SET folder_id=excluded.folder_id,state=excluded.state,commit_id=excluded.commit_id,setup_object=excluded.setup_object
 WHERE repository_imports.state=$5 AND repository_imports.folder_id=$6 AND repository_imports.commit_id=$7 AND repository_imports.setup_object=$9`, repo, folder, out.State, out.Commit, prior, source, priorCommit, object, applied)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return refuse(connect.CodeAborted, "The import changed. Refresh the checkout.")
		}
		// A standalone component library can be recorded only in the index.
		if m.Action != "finish" && s.importAssets != nil && (out.Design != "" || len(out.Screens) > 0 || len(index) > 0 || inv.StaleAssets != "") {
			if err := s.importAssets(ctx, tx, repo, c.machineID, c.path, out.Commit, out.Design, out.Screens, index); err != nil {
				return err
			}
		}
		// A guide that did not exist at the check has no lock. When the owner saves one now, it stays.
		memory := setupMemory(out.Summary, inv.RepositoryGuide)
		guide := guideMark(memory)
		tag, err = tx.Exec(ctx, `INSERT INTO chat_read_ups(repository_id,body) VALUES($1,$2)
 ON CONFLICT(repository_id) DO UPDATE SET body=excluded.body WHERE $3`, repo, memory, apply == nil || apply.saw.hasGuide)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return setupChanged()
		}
		if m.Action != "finish" {
			_, err := tx.Exec(ctx, `UPDATE repository_imports SET setup_commit=$2,setup_guide=$3,setup_stale_assets=$5,
 setup_design=coalesce((SELECT max(revision) FROM design_file_revisions WHERE repository_id=$1),0),
 setup_mockups=coalesce((SELECT max(revision) FROM mockup_revisions WHERE scope=$4),0) WHERE repository_id=$1`, repo, out.Commit, guide, "repository:"+repo, inv.StaleAssets)
			if err != nil {
				return err
			}
		}
		// An open page of the repository reads the setup again.
		return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: repo, Change: store.Saved})
	})
	if err != nil {
		return nil, nil, err
	}
	return connect.NewResponse(out), nil, nil
}
