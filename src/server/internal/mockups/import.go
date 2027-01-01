package mockups

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
)

// CheckImport inspects the lead's clean branch. A file that exists only in a
// disposable team checkout cannot satisfy the portable setup check.
func (s *Service) CheckImport(ctx context.Context, tx *store.Tx, project string, allowSetup bool) (head, problem string, err error) {
	var branch, repo string
	var p place
	err = tx.QueryRow(ctx, `SELECT p.repository_id,p.machine_id,p.branch,coalesce(a.worktree_path,'')
 FROM projects p JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.id=$1 AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted`, project).Scan(&repo, &p.machine, &branch, &p.checkout)
	if err != nil {
		return "", "", err
	}
	// The next delivery of a merged import starts from the merge commit on GitHub.
	var merged string
	err = tx.QueryRow(ctx, `SELECT d.base_commit FROM import_github_delivery d JOIN project_merges m ON m.project_id=d.project_id
 WHERE d.project_id=$1 AND m.state='merged' AND m.github_merge_commit=d.base_commit`, project).Scan(&merged)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	apart := false
	scan := func() *webv1.RepositoryInventory {
		result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_RepositoryScan{RepositoryScan: &linkv1.RepositoryScan{ContainsCommit: merged}}}})
		if err != nil {
			return nil
		}
		apart = merged != "" && result.Reply.GetError().GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED
		return result.Reply.GetRepositoryScan()
	}
	inv := scan()
	if apart {
		return "", "GitHub merged the last delivery at " + merged + ". Merge this commit into the import branch in the import worktree, then call move_project to delivery again.", nil
	}
	if inv == nil {
		return "", "Studio could not scan the import checkout. Reconnect the runner and retry.", nil
	}
	if branch == "" || inv.Branch != branch || !validCommit(inv.Head) || inv.Changed && !allowSetup {
		return "", "Commit the import on its own branch and leave the working tree clean.", nil
	}
	if reason := importscope.SetupProblem(inv); reason != "" {
		return "", reason, nil
	}
	if inv.Summary != "" && !validCommit(inv.Source) {
		return "", "The committed .lgtm/studio.json is invalid. Preserve existing work and correct the setup on the import branch.", nil
	}
	if problem, err := testruns.CheckImportSettings(ctx, tx, project, inv.TestDefinition, inv.TestMarkers); err != nil || problem != "" {
		return "", problem, err
	}
	var previous, parts string
	err = tx.QueryRow(ctx, "SELECT previous_source,parts FROM import_options WHERE project_id=$1", project).Scan(&previous, &parts)
	direct := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	// A reviewer may have repaired the guide or an indexed asset after
	// the first setup commit. Replace only the committed setup we scanned.
	if direct && inv.Summary != "" && (inv.StaleAssets != "" || slices.Contains(inv.OutstandingParts, "guide")) {
		previous = inv.Source
	}
	needsSetup := inv.Summary == "" || previous != "" && inv.Source == previous
	// A cancelled write can leave exactly the generated document pending.
	// Never deliver a dirty tree. CommitSetup rechecks the branch, index
	// and exact bytes, then the normal post-commit scan must be clean.
	if inv.Changed && (!needsSetup || !s.pendingSetup(ctx, p, inv, previous != "")) {
		return "", "Commit the import on its own branch and leave the working tree clean.", nil
	}
	triggers := inv.ActionTriggers
	if direct {
		var raw, start string
		if err := tx.QueryRow(ctx, "SELECT import_extras_inventory,import_start_commit FROM projects WHERE id=$1", project).Scan(&raw, &start); err != nil {
			return "", "", err
		}
		if pinned := importscope.PinnedInventory(raw, start); pinned != nil {
			triggers = pinned.ActionTriggers
		}
	}
	var assets []string
	design, err := selectStoredDesign(ctx, tx, repo)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	designFile := design.record.GetFile()
	if design.record != nil {
		design.record.SourcePaths = slices.DeleteFunc(design.record.SourcePaths, importpaths.DesignGuide)
		paths, err := designPaths(design.record)
		assets = append(assets, paths...)
		if err == nil {
			err = s.checkImportObjects(ctx, p, design.record.Commit, inv.Head, paths)
		}
		if problem, ok := err.(*previewProblem); ok {
			return "", problem.Error(), nil
		}
		if err != nil {
			return "", "Include the recorded design and its supporting sources unchanged in the import commit.", nil
		}
	}
	mock, err := selectMock(ctx, tx, "project:"+project, "", 0)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	if previous != "" && len(inv.AssetIndex) > 0 {
		prior, e := readPortable(inv.AssetIndex, inv.Head, inv.Design, inv.Screens)
		if e != nil {
			return "", "Review the saved mockups before replacing this setup.", nil
		}
		if mock.record == nil {
			mock.record = prior.Mockups
		}
		if design.record == nil {
			design.record = prior.Design
			designFile = prior.Design.GetFile()
			if prior.Design != nil {
				paths, _ := designPaths(prior.Design)
				assets = append(assets, paths...)
			}
		}
	}
	var screens []string
	for _, screen := range mock.record.GetScreens() {
		screens = append(screens, screen.Path)
	}
	if mock.record != nil {
		for _, field := range mock.record.Fields {
			if field.Match == linkv1.FieldMatch_FIELD_MATCH_UNCHECKED {
				return "", "Compare the unchecked mockup fields with the contract and record the corrected mockups.", nil
			}
		}
		paths, err := mockPaths(mock.record)
		assets = append(assets, paths...)
		if err == nil {
			err = s.checkImportObjects(ctx, p, mock.record.Commit, inv.Head, paths)
		}
		if problem, ok := err.(*previewProblem); ok {
			return "", problem.Error(), nil
		}
		if err != nil {
			return "", "Integrate the recorded mockup pages and states into the import branch before delivery.", nil
		}
	}
	// Generate from recorded data only. Never export chat text or private
	// settings into Git. Rechecking before publication must not write.
	if previous != "" && inv.Source == previous && len(inv.Screens) > 0 && mock.record == nil {
		return "", "Restore the saved screen inventory before updating the setup.", nil
	}
	if needsSetup {
		if !allowSetup {
			return "", "The verified setup is missing. Restore the verified commit before publishing.", nil
		}
		if s.importGit == nil {
			return "", "Studio cannot read the import commit identity.", nil
		}
		git, err := s.importGit(ctx, tx, project)
		if err != nil {
			return "", "", err
		}
		summary := "Repository imported into LGTM Studio."
		if designFile != "" {
			summary += " The design source is recorded."
		}
		if len(screens) > 0 {
			summary += fmt.Sprintf(" Mockup pages recorded: %d.", len(screens))
		}
		setup := &linkv1.CommitSetup{ActionTriggers: triggers, ImportBranch: branch, Head: inv.Head, Identity: git.Identity, Summary: summary, Design: designFile, Screens: screens}
		if direct {
			setup.RequireGuide = true
			setup.PreviousSetupSource = previous
			setup.AssetIndex, err = portableIndex(design.record, mock.record)
			if err != nil {
				return "", "", err
			}
			slices.Sort(assets)
			assets = slices.Compact(assets)
			setup.AssetPaths = assets
			pending, err := testruns.PendingBaseline(ctx, tx, project)
			if err != nil {
				return "", "", err
			}
			if pending {
				setup.DeferredParts = append(setup.DeferredParts, "tests")
			}
			var mapIncomplete, manual bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_discovery WHERE project_id=$1 AND part='architecture' AND state NOT IN ('mapped','reused')),setup_policy='manual' FROM import_options WHERE project_id=$1`, project).Scan(&mapIncomplete, &manual); err != nil {
				return "", "", err
			}
			if mapIncomplete {
				setup.DeferredParts = append(setup.DeferredParts, "architecture")
			}
			if manual {
				setup.DeferredParts = append(setup.DeferredParts, "dependencies")
			}
			for _, part := range inv.OutstandingParts {
				if part != "guide" && !slices.Contains(strings.Split(parts, ","), part) && !slices.Contains(setup.DeferredParts, part) {
					setup.DeferredParts = append(setup.DeferredParts, part)
				}
			}
		}
		request, err := machinecalls.SetupRequest(setup)
		if err != nil {
			return "", "", err
		}
		saved, err := s.call(ctx, p, request)
		if problem := previewFailure(saved.Reply.GetError()); problem != nil {
			return "", problem.Error(), nil
		}
		commit := saved.Reply.GetCommitSetup().GetCommit()
		if err != nil || !validCommit(commit) {
			return "", "Studio could not commit .lgtm/studio.json. Check the runner version, Git identity and import worktree before retrying.", nil
		}
		inv = scan()
		if inv == nil || importscope.SetupProblem(inv) != "" || inv.Changed || inv.Head != commit || inv.Branch != branch || inv.Source != setup.Head || inv.Summary != summary {
			return "", "Studio could not verify its setup commit. Check the import branch and retry.", nil
		}
	}
	if !slices.EqualFunc(triggers, inv.ActionTriggers, func(a, b *webv1.StudioActionTrigger) bool {
		return a.GetEvent() == b.GetEvent() && a.GetWorkflow() == b.GetWorkflow()
	}) {
		return "", "The committed Studio triggers differ from the reviewed import.", nil
	}
	if direct && inv.RepositoryGuide == "" {
		return "", "Commit .lgtm/repository.md and check the saved guide before delivery.", nil
	}
	index, err := portableIndex(design.record, mock.record)
	if err != nil {
		return "", "", err
	}
	if direct && (inv.StaleAssets != "" || !bytes.Equal(inv.AssetIndex, index)) {
		return "", "Recheck the current design sources and interactive preview files. Their saved index is missing or stale.", nil
	}

	if inv.Design != designFile {
		return "", "The setup design path must match the recorded design.", nil
	}
	if len(screens) != len(inv.Screens) {
		return "", "List every recorded default mockup page in the setup screens.", nil
	}
	for _, file := range screens {
		if !slices.Contains(inv.Screens, file) {
			return "", "A recorded mockup path is missing from the setup screens.", nil
		}
	}
	if direct {
		if s.StartImportReviewer == nil {
			return "", "Independent import review is unavailable.", nil
		}
		if problem, err := s.reviewCandidate(ctx, tx, p, project, inv, assets); err != nil || problem != "" {
			return "", problem, err
		}
		manifest, err := projects.ReviewedImport(ctx, tx, project, inv.Head)
		if err != nil {
			return "", "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE sprints SET accepted_sha256=$2 WHERE project_id=$1 AND phase_id='done'`, project, manifest); err != nil {
			return "", "", err
		}
		if _, err = tx.Exec(ctx, "UPDATE import_options SET verified_source=$2 WHERE project_id=$1", project, inv.Source); err != nil {
			return "", "", err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO chat_read_ups(repository_id,body) VALUES($1,$2)
  ON CONFLICT(repository_id) DO UPDATE SET body=excluded.body`, repo, inv.RepositoryGuide); err != nil {
			return "", "", err
		}
		_, err = tx.Exec(ctx, `INSERT INTO verified_import_results(repository_id,project_id,commit_id) VALUES($1,$2,$3)
   ON CONFLICT(repository_id) DO UPDATE SET project_id=excluded.project_id,commit_id=excluded.commit_id,applied=false
   WHERE verified_import_results.commit_id<>excluded.commit_id OR verified_import_results.project_id<>excluded.project_id`, repo, project, inv.Head)
		if err != nil {
			return "", "", err
		}
	}
	return inv.Head, "", nil
}

func (s *Service) pendingSetup(ctx context.Context, p place, inv *webv1.RepositoryInventory, replace bool) bool {
	result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_GitStatus{GitStatus: &linkv1.GitStatus{}}}})
	if err != nil {
		return false
	}
	st := result.Reply.GetGitStatus()
	if st == nil || st.GetBranch() != inv.Branch || st.Head != inv.Head || st.Truncated || st.Merge != nil || len(st.Changes) != 1 {
		return false
	}
	change := st.Changes[0]
	if change.GetPath() != ".lgtm/studio.json" || change.OldPath != nil {
		return false
	}
	pair := change.Index + change.Worktree
	if replace {
		return pair == " M" || pair == "M "
	}
	return pair == "??" || pair == "A "
}

func (s *Service) checkImportObjects(ctx context.Context, p place, before, after string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	current, err := s.resolveObjects(ctx, p, after, paths)
	if err != nil || before == after {
		return err
	}
	recorded, err := s.resolveObjects(ctx, p, before, paths)
	if err != nil {
		return err
	}
	for _, name := range paths {
		if current[name] != recorded[name] {
			return &previewProblem{detail: fmt.Sprintf("The recorded file %q or a local dependency changed. Check it and record the current version before delivery.", name)}
		}
	}
	return nil
}
