package projects

import (
	"context"
	"time"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Service) ListSessionBackups(ctx context.Context, req *connect.Request[webv1.ListSessionBackupsRequest]) (*connect.Response[webv1.ListSessionBackupsResponse], error) {
	m := req.Msg
	if !projectID.MatchString(m.GetRepositoryId()) || !leadSignInID.MatchString(m.GetSignInId()) || (m.GetHarness() != "claude" && m.GetHarness() != "codex") {
		return nil, projectError(connect.CodeInvalidArgument, "The repository or account is invalid.")
	}
	out := new(webv1.ListSessionBackupsResponse)
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		predicate := sessionrecovery.Eligible
		if m.IncludeDisconnected {
			predicate = "(" + predicate + ") OR (" + sessionrecovery.Disconnected + ")"
		}
		rows, err := tx.Query(ctx, `SELECT a.id,p.name,m.name,b.saved_at,b.id,CASE WHEN a.holds_folder THEN a.start_id ELSE '' END FROM native_session_heads h
 JOIN native_session_backups b ON b.id=h.backup_id JOIN agents a ON a.id=h.agent_id
 JOIN projects p ON p.id=a.project_id JOIN machines m ON m.id=a.machine_id
 WHERE p.repository_id=$1 AND b.sign_in_id=$2 AND b.harness=$3 AND NOT p.deleted AND (`+predicate+`)
 ORDER BY b.saved_at DESC,a.id LIMIT 100`, m.RepositoryId, m.SignInId, m.Harness)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			v := new(webv1.SessionBackupSummary)
			var at time.Time
			if err := rows.Scan(&v.AgentId, &v.ProjectName, &v.MachineName, &at, &v.BackupId, &v.DisconnectedStartId); err != nil {
				return err
			}
			v.SavedAt = timestamppb.New(at)
			out.Backups = append(out.Backups, v)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, createProjectError(err)
	}
	return connect.NewResponse(out), nil
}
