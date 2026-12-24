package actions

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	errApproval = store.NewDomainError("The owner must approve this exact workflow revision in Actions before it can run.")
	errChanged  = store.NewDomainError("The workflow changed. Refresh Actions and review the file again.")
)

func validDigest(s string) bool { return len(s) == 64 && validCommit(s) }

func approved(ctx context.Context, tx *store.Tx, repo, path, digest string) (bool, error) {
	if !validDigest(digest) {
		return false, nil
	}
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM action_approvals
        WHERE repository_id = $1 AND path = $2 AND workflow_sha256 = $3 FOR UPDATE)`,
		repo, path, digest).Scan(&ok)
	return ok, err
}

// SetActionApproval is an owner write. A listing refresh alone cannot approve a file.
// A stale withdrawal never deletes an approval for a later revision.
func (p *Part) SetActionApproval(ctx context.Context, req *connect.Request[webv1.SetActionApprovalRequest]) (*connect.Response[webv1.SetActionApprovalResponse], error) {
	m := req.Msg
	pl := place{projectID: m.GetProjectId(), repositoryID: m.GetRepositoryId()}
	path, digest := m.GetPath(), m.GetWorkflowSha256()
	if !validActionPath(path) || !validDigest(digest) || !pl.valid() {
		return nil, publicError(errInvalid)
	}
	_, err := p.writeOnce(ctx, req.Header(), lgtmv1connect.ActionServiceSetActionApprovalProcedure, m,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			where, err := resolvePlace(ctx, tx, pl)
			if err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-action-approval:' || $1::text, 0))", where.repositoryID); err != nil {
				return nil, err
			}
			if m.GetApproved() {
				file, err := readCachedFile(ctx, tx, pl.scope(), path)
				if err != nil {
					return nil, err
				}
				if file.options.WorkflowSHA256 != digest {
					return nil, errChanged
				}
				if _, err = tx.Exec(ctx, "DELETE FROM studio_action_triggers WHERE repository_id=$1 AND path=$2 AND workflow_sha256<>$3", where.repositoryID, path, digest); err != nil {
					return nil, err
				}
				_, err = tx.Exec(ctx, `INSERT INTO action_approvals (repository_id, path, workflow_sha256)
                    VALUES ($1, $2, $3) ON CONFLICT (repository_id, path) DO UPDATE
                    SET workflow_sha256 = EXCLUDED.workflow_sha256`, where.repositoryID, path, digest)
				if err != nil {
					return nil, err
				}
				rows, err := tx.Query(ctx, `DELETE FROM action_agent_waits WHERE repository_id=$1 AND path=$2 AND workflow_sha256=$3 RETURNING agent_id`, where.repositoryID, path, digest)
				if err != nil {
					return nil, err
				}
				ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
				if err != nil {
					return nil, err
				}
				// Empty machine queues the notice for delivery under the destination lock.
				if p.notice != nil {
					for _, id := range ids {
						if err := p.notice(ctx, tx, "", id, fmt.Sprintf("The owner approved workflow %q at revision %.12s. Check whether the requested action is still needed before retrying.", path, digest)); err != nil {
							return nil, err
						}
					}
				}
				return []byte{}, nil
			}
			_, err = tx.Exec(ctx, `DELETE FROM action_approvals WHERE repository_id = $1 AND path = $2 AND workflow_sha256 = $3`,
				where.repositoryID, path, digest)
			return []byte{}, err
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&webv1.SetActionApprovalResponse{}), nil
}

// Review the whole file, not the truncated step previews. Refuse even a single
// changed byte between the listing and this separate machine call.
func (p *Part) reviewContent(ctx context.Context, where target, path string, files []*linkv1.ActionFile) ([]byte, error) {
	const limit = 1 << 20
	for _, file := range files {
		if file.GetPath() != path {
			continue
		}
		result, err := p.call(ctx, where.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
			CheckoutPath: where.checkoutPath, Kind: &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{
				Path: path, Length: limit,
			}},
		}, Download: limit})
		if err != nil {
			return nil, err
		}
		if len(result.Data) > limit || result.Reply.GetReadFile().GetSize() != uint64(len(result.Data)) ||
			fmt.Sprintf("%x", sha256.Sum256(result.Data)) != file.GetWorkflowSha256() {
			return nil, errChanged
		}
		return result.Data, nil
	}
	return nil, errNoAction
}

// CheckCommandWorkflow rejects an outbox replay after a withdrawal or cancellation.
// The link holds the machine lock through the transport write.
func CheckCommandWorkflow(ctx context.Context, tx *store.Tx, machineID string, command *linkv1.RunAction) (bool, error) {
	if !validDigest(command.GetWorkflowSha256()) {
		return false, nil
	}
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM action_runs r JOIN action_approvals a
        ON a.repository_id = r.repository_id AND a.path = r.path AND a.workflow_sha256 = r.workflow_sha256
        WHERE r.id = $1 AND r.machine_id = $2 AND r.path = $3 AND r.workflow_sha256 = $4
        AND (r.subscription_id='' OR EXISTS(SELECT 1 FROM studio_action_triggers t JOIN action_triggers e ON e.key=r.studio_event_key WHERE t.id=r.subscription_id AND e.handled_at>$6))
        AND r.commit = $5 AND r.sent AND NOT r.cancel_sent AND r.state <= 2 FOR UPDATE)`,
		command.GetRunId(), machineID, command.GetFile(), command.GetWorkflowSha256(), command.GetCommit(), time.Now().Add(-triggerHorizon)).Scan(&ok)
	return ok, err
}
