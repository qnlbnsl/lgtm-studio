package mockups

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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
	scan := func() *webv1.RepositoryInventory {
		result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_RepositoryScan{RepositoryScan: &linkv1.RepositoryScan{}}}})
		if err != nil {
			return nil
		}
		return result.Reply.GetRepositoryScan()
	}
	inv := scan()
	if inv == nil {
		return "", "Studio could not scan the import checkout. Reconnect the client and retry.", nil
	}
	if branch == "" || inv.Branch != branch || !validCommit(inv.Head) || inv.Changed {
		return "", "Commit the import on its own branch and leave the working tree clean.", nil
	}
	if reason := importscope.SetupProblem(inv); reason != "" {
		return "", reason, nil
	}
	if inv.Summary != "" && !validCommit(inv.Source) {
		return "", "The committed .lgtm/studio.json is invalid. Preserve existing work and correct the setup on the import branch.", nil
	}
	design, err := selectDesign(ctx, tx, repo)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	designFile := design.record.GetFile()
	if design.record != nil {
		paths, err := designPaths(design.record)
		if err != nil || !s.importObjectsMatch(ctx, p, design.record.Commit, inv.Head, paths) {
			return "", "Include the recorded design and its supporting sources unchanged in the import commit.", nil
		}
	}
	mock, err := selectMock(ctx, tx, "project:"+project, "", 0)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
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
		if err != nil || !s.importObjectsMatch(ctx, p, mock.record.Commit, inv.Head, paths) {
			return "", "Integrate the recorded mockup pages and states into the import branch before delivery.", nil
		}
	}
	// Generate from recorded data only. Never export chat text or private
	// settings into Git. Rechecking before publication must not write.
	if inv.Summary == "" || inv.BasicSetup {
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
		setup := &linkv1.CommitSetup{ImportBranch: branch, Head: inv.Head, Identity: git.Identity, Summary: summary, Design: designFile, Screens: screens}
		saved, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{Changes: true, Kind: &linkv1.MachineCall_CommitSetup{CommitSetup: setup}}})
		commit := saved.Reply.GetCommitSetup().GetCommit()
		if err != nil || !validCommit(commit) {
			return "", "Studio could not commit .lgtm/studio.json. Check the client version, Git identity and import worktree before retrying.", nil
		}
		inv = scan()
		if inv == nil || importscope.SetupProblem(inv) != "" || inv.Changed || inv.Head != commit || inv.Branch != branch || inv.Source != setup.Head || inv.Summary != summary {
			return "", "Studio could not verify its setup commit. Check the import branch and retry.", nil
		}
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
	return inv.Head, "", nil
}

func (s *Service) importObjectsMatch(ctx context.Context, p place, before, after string, paths []string) bool {
	if len(paths) == 0 {
		return true
	}
	a, err := s.resolveObjects(ctx, p, before, paths)
	if err != nil {
		return false
	}
	b, err := s.resolveObjects(ctx, p, after, paths)
	if err != nil {
		return false
	}
	for path, hash := range a {
		if b[path] != hash {
			return false
		}
	}
	return true
}
