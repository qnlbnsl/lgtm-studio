package architecture

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

var (
	errNoImportMap     = store.NewDomainError("The import has no architecture map to decide about.")
	errImportMapMoved  = store.NewDomainError("The architecture map of this import changed. Its new state is on the page.")
	errImportMapWaits  = store.NewDomainError("Another analysis of the repository is running.")
	errImportMapBehind = store.NewDomainError("The import is past the step that waits for its map.")
)

// DecideImportMap makes the map of an import again, or lets the import go on without it. Both need
// a map that did not complete. A map that never started counts too, so that an import whose runner
// stays away is not held for ever.
func (s *Service) DecideImportMap(ctx context.Context, req *connect.Request[lgtmv1.DecideImportMapRequest]) (*connect.Response[lgtmv1.DecideImportMapResponse], error) {
	project, decision := req.Msg.GetProjectId(), req.Msg.GetDecision()
	if !validOwnID(project) || decision != lgtmv1.ImportMapDecision_IMPORT_MAP_DECISION_RETRY && decision != lgtmv1.ImportMapDecision_IMPORT_MAP_DECISION_WITHOUT_MAP {
		return nil, publicError(errInvalid)
	}
	_, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceDecideImportMapProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			var repository string
			err := tx.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id=$1 AND kind='import' AND NOT archived AND NOT deleted", project).Scan(&repository)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && s.importModels == nil {
				return nil, errNoImportMap
			}
			if err != nil {
				return nil, err
			}
			// Every analysis of the repository takes this lock first.
			if _, err := lockRepo(ctx, tx, repository); err != nil {
				return nil, err
			}
			if decision == lgtmv1.ImportMapDecision_IMPORT_MAP_DECISION_RETRY {
				err = s.retryImportMap(ctx, tx, project)
			} else {
				err = s.skipImportMap(ctx, tx, project)
			}
			if err != nil {
				return nil, err
			}
			return proto.Marshal(&lgtmv1.DecideImportMapResponse{})
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.DecideImportMapResponse{}), nil
}

type importMapRow struct {
	state, machine, phase string
	leadRuns              bool
}

// importMap locks the Architecture part of an import in progress and reads what a decision needs.
func importMap(ctx context.Context, tx *store.Tx, project string) (m importMapRow, err error) {
	err = tx.QueryRow(ctx, `SELECT d.state,p.machine_id,ps.phase_id,a.state IN ('working','idle') FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN project_stages ps ON ps.project_id=p.id JOIN agents a ON a.id=p.lead_agent_id
 WHERE d.project_id=$1 AND d.part='architecture' AND p.import_status=$2 AND NOT p.archived AND NOT p.deleted FOR UPDATE`,
		project, int32(lgtmv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS)).Scan(&m.state, &m.machine, &m.phase, &m.leadRuns)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNoImportMap
	}
	return m, err
}

func (s *Service) skipImportMap(ctx context.Context, tx *store.Tx, project string) error {
	m, err := importMap(ctx, tx, project)
	if err != nil || m.state == "skipped" {
		return err
	}
	if m.state == "working" || m.state == "mapped" || m.state == "reused" {
		return errImportMapMoved
	}
	if m.phase != "define" {
		return errImportMapBehind
	}
	// The reason stays with the part, because the import still lacks its map.
	if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='skipped' WHERE project_id=$1 AND part='architecture'", project); err != nil {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved}); err != nil || s.importNotices == nil || !m.leadRuns {
		// A lead that starts later reads the state of the map in its opening message.
		return err
	}
	return s.importNotices.ArchitectureReady(ctx, tx, project)
}

func (s *Service) retryImportMap(ctx context.Context, tx *store.Tx, project string) error {
	m, err := importMap(ctx, tx, project)
	if err != nil || m.state == "pending" || m.state == "working" {
		return err
	}
	if m.state == "mapped" || m.state == "reused" {
		return errImportMapMoved
	}
	// The part keeps its reason until a new analysis can start.
	if !s.online(m.machine) {
		return errRunnerOffline
	}
	if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='pending',detail='' WHERE project_id=$1 AND part='architecture'", project); err != nil {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved}); err != nil {
		return err
	}
	if err := s.reconcileImport(ctx, tx, project, true); err != nil || m.phase == "define" {
		return err
	}
	// Only an import in Define waits for its turn. A later one would lose the retry silently.
	if m, err = importMap(ctx, tx, project); err == nil && m.state == "pending" {
		return errImportMapWaits
	}
	return err
}
