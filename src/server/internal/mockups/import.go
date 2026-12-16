package mockups

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// CheckImport inspects the lead's clean branch. A file that exists only in a
// disposable team checkout cannot satisfy the portable setup check.
func (s *Service) CheckImport(ctx context.Context, tx *store.Tx, project string) (head, problem string, err error) {
	var branch, repo string
	var p place
	err = tx.QueryRow(ctx, `SELECT p.repository_id,p.machine_id,p.branch,coalesce(a.worktree_path,'')
 FROM projects p JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.id=$1 AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted`, project).Scan(&repo, &p.machine, &branch, &p.checkout)
	if err != nil {
		return "", "", err
	}
	result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_RepositoryScan{RepositoryScan: &linkv1.RepositoryScan{}}}})
	inv := result.Reply.GetRepositoryScan()
	if err != nil || inv == nil {
		return "", "Studio could not scan the import checkout. Reconnect the client and retry.", nil
	}
	if inv.Branch != branch || !validCommit(inv.Head) || inv.Changed {
		return "", "Commit the import on its own branch and leave the working tree clean.", nil
	}
	if inv.Invalid || inv.Summary == "" || !validCommit(inv.Source) {
		return "", "Commit a valid .lgtm/studio.json with version 1, summary, source commit and approved design and screen paths.", nil
	}
	design, err := selectDesign(ctx, tx, repo)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	if design.record.GetFile() != inv.Design {
		return "", "The setup design path must match the recorded design.", nil
	}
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
	if len(mock.record.GetScreens()) != len(inv.Screens) {
		return "", "List every recorded default mockup page in the setup screens.", nil
	}
	for _, screen := range mock.record.GetScreens() {
		if !slices.Contains(inv.Screens, screen.Path) {
			return "", "A recorded mockup path is missing from the setup screens.", nil
		}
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
