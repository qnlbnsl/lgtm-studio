package mockups

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// DeliverLocal runs only after CheckImport verifies the integrated revision.
// An interrupted reply is safe to retry. The client accepts the same commit.
func (s *Service) DeliverLocal(ctx context.Context, tx *store.Tx, project, head string) (bool, error) {
	var base, branch, source string
	var p place
	err := tx.QueryRow(ctx, `SELECT d.base_commit,d.base_branch,p.branch,f.machine_id,f.resolved_path
 FROM import_local_delivery d JOIN projects p ON p.id=d.project_id
 JOIN repository_folders f ON f.id=p.folder_id AND f.machine_id=p.machine_id AND f.repository_id=p.repository_id
 WHERE d.project_id=$1 AND p.merge_target=d.base_branch AND p.import_start_commit IS NOT NULL
 AND NOT p.archived AND NOT p.deleted FOR UPDATE`, project).Scan(&base, &branch, &source, &p.machine, &p.checkout)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !validCommit(base) || !validCommit(head) || (source != importdestination.Branch && source != importdestination.LocalBranch(project)) || branch == "" {
		return false, nil
	}
	setup := &linkv1.CommitSetup{Head: base, ImportBranch: source, LocalTargetBranch: branch, LocalImportCommit: head}
	saved, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{Changes: true, Kind: &linkv1.MachineCall_CommitSetup{CommitSetup: setup}}})
	if err != nil || saved.Reply.GetCommitSetup().GetCommit() != head {
		return false, nil
	}
	_, err = tx.Exec(ctx, "UPDATE import_local_delivery SET delivered_commit=$2 WHERE project_id=$1", project, head)
	return err == nil, err
}
