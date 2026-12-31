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
	errNoImportPart     = store.NewDomainError("The import has no such discovery part.")
	errImportPartMoved  = store.NewDomainError("This discovery part has its result now.")
	errImportMapWaits   = store.NewDomainError("Another analysis of the repository is running.")
	errImportPartBehind = store.NewDomainError("The import is past its discovery.")
)

// DecideImportDiscovery tries a part of an import's discovery again that has no result, or lets the
// import go on without it. A part that never started counts too, so that an import whose machine or
// lead stays away is not held for ever.
func (s *Service) DecideImportDiscovery(ctx context.Context, req *connect.Request[lgtmv1.DecideImportDiscoveryRequest]) (*connect.Response[lgtmv1.DecideImportDiscoveryResponse], error) {
	project, part, decision := req.Msg.GetProjectId(), req.Msg.GetPart(), req.Msg.GetDecision()
	const retry, goOn = lgtmv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_RETRY, lgtmv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_GO_ON
	if !validOwnID(project) || decision != retry && decision != goOn {
		return nil, publicError(errInvalid)
	}
	_, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceDecideImportDiscoveryProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			var repository, machine string
			err := tx.QueryRow(ctx, "SELECT repository_id,machine_id FROM projects WHERE id=$1 AND kind='import' AND NOT archived AND NOT deleted", project).Scan(&repository, &machine)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && s.importModels == nil {
				return nil, errNoImportPart
			}
			if err != nil {
				return nil, err
			}
			// A report of the lead holds its machine while it takes the rest, and a message to the lead needs
			// the machine as well. A retry of the map can also stop the agent of the running analysis. An
			// explorer has no share in the repository's analyses.
			if part == "architecture" {
				_, err = s.lockForAgent(ctx, tx, repository, machine)
			} else {
				err = lockMachine(ctx, tx, machine)
			}
			if err != nil {
				return nil, err
			}
			p, err := readImportPart(ctx, tx, project, part)
			switch {
			case err != nil:
			case p.done():
				err = errImportPartMoved
			case decision == goOn:
				err = s.waiveImportPart(ctx, tx, project, p)
			case part == "architecture":
				err = s.retryImportMap(ctx, tx, repository, project, p, req.Msg.GetAttempt())
			default:
				err = s.retryExplorer(ctx, tx, project, p, req.Msg.GetAttempt())
			}
			if err != nil {
				return nil, err
			}
			return proto.Marshal(&lgtmv1.DecideImportDiscoveryResponse{})
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.DecideImportDiscoveryResponse{}), nil
}

type importPart struct {
	name, state, machine, phase string
	// attempt is the job of the map, or the explorer of another part.
	attempt          string
	waived, leadRuns bool
}

func (p importPart) done() bool {
	return p.state == "mapped" || p.state == "reported" || p.state == "reused"
}

// readImportPart locks one part of the discovery of an import in progress.
// It leaves the lead unlocked: a change of the lead's model takes the settings before the agent, and the
// notice of a decision takes the settings after this lock.
func readImportPart(ctx context.Context, tx *store.Tx, project, part string) (importPart, error) {
	p := importPart{name: part}
	err := tx.QueryRow(ctx, `SELECT d.state,CASE WHEN d.part='architecture' THEN d.job_id ELSE d.worker_id END,d.waived,p.machine_id,ps.phase_id,a.state IN ('working','idle') FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN project_stages ps ON ps.project_id=p.id JOIN agents a ON a.id=p.lead_agent_id
 WHERE d.project_id=$1 AND d.part=$2 AND p.import_status=$3 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted FOR NO KEY UPDATE OF d, p`,
		project, part, int32(lgtmv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS)).Scan(&p.state, &p.attempt, &p.waived, &p.machine, &p.phase, &p.leadRuns)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNoImportPart
	}
	return p, err
}

// waiveImportPart keeps the state and its reason, because the import still lacks the result.
func (s *Service) waiveImportPart(ctx context.Context, tx *store.Tx, project string, p importPart) error {
	// A resumed or refreshed import repeats its map after Define. The explorers belong to Define.
	if p.phase != "define" && p.name != "architecture" {
		return errImportPartBehind
	}
	if p.waived {
		return nil
	}
	// The decision holds for the commit that the part is about.
	if _, err := tx.Exec(ctx, `UPDATE import_discovery SET waived=true,
 waived_commit=(SELECT coalesce(nullif(import_checked_commit,''),import_start_commit,'') FROM projects WHERE id=$1) WHERE project_id=$1 AND part=$2`, project, p.name); err != nil {
		return err
	}
	return s.tellImportDecision(ctx, tx, project, p, false)
}

// retryExplorer hands the part back to the import lead, which starts every explorer. The part no longer
// takes the report of an explorer that still runs, and the start of the next one stops it.
func (s *Service) retryExplorer(ctx context.Context, tx *store.Tx, project string, p importPart, attempt string) error {
	if p.phase != "define" {
		return errImportPartBehind
	}
	if p.state == "working" && p.attempt != attempt {
		return nil
	}
	waits := ""
	if !p.leadRuns {
		waits = "The import lead is not running."
	}
	if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='pending',detail=$3,waived=false,waived_commit='' WHERE project_id=$1 AND part=$2", project, p.name, waits); err != nil {
		return err
	}
	// The lead reviews the new result, so the last step of the discovery repeats.
	if _, err := tx.Exec(ctx, "UPDATE projects SET import_finalized=false WHERE id=$1", project); err != nil {
		return err
	}
	return s.tellImportDecision(ctx, tx, project, p, true)
}

// tellImportDecision tells a lead that runs. One that starts later reads the part in its opening message.
func (s *Service) tellImportDecision(ctx context.Context, tx *store.Tx, project string, p importPart, retry bool) error {
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved}); err != nil || s.importNotices == nil || !p.leadRuns {
		return err
	}
	return s.importNotices.DiscoveryDecided(ctx, tx, project, p.name, retry)
}

// retryImportMap starts the analysis again. A running one is cancelled first when the owner saw it run.
func (s *Service) retryImportMap(ctx context.Context, tx *store.Tx, repository, project string, p importPart, attempt string) error {
	if p.state == "working" && (p.attempt == "" || p.attempt != attempt) {
		return nil
	}
	// The part keeps its reason until a new analysis can start.
	if !s.online(p.machine) {
		return errRunnerOffline
	}
	if p.state == "working" {
		if err := s.cancelJob(ctx, tx, p.attempt); err != nil && !errors.Is(err, errNoJob) {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='pending',detail='',waived=false,waived_commit='' WHERE project_id=$1 AND part='architecture'", project); err != nil {
		return err
	}
	// The lead reviews the new result, so the last step of the discovery repeats.
	if _, err := tx.Exec(ctx, "UPDATE projects SET import_finalized=false WHERE id=$1", project); err != nil {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved}); err != nil {
		return err
	}
	if err := s.reconcileImport(ctx, tx, repository, project, true); err != nil || p.phase == "define" {
		return err
	}
	// Only an import in Define waits for its turn. A later one would lose the retry silently.
	p, err := readImportPart(ctx, tx, project, p.name)
	if err == nil && p.state == "pending" {
		return errImportMapWaits
	}
	return err
}
