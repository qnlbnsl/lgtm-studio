package projects

import (
	"context"
	"encoding/json"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Only owner import actions construct a handoff. A general project start cannot
// opt in by naming a project, editing a goal or replaying a model reply.
type importHandoff struct {
	discovery             *web.ImportDiscovery
	request, folder, head string
	items, parts          []string
	replacement           bool
}

func (i *importHandoff) save(ctx context.Context, tx *store.Tx, project string) error {
	data, err := json.Marshal(i.items)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE projects SET import_request_id=$2, import_deliverables=$3, import_start_commit=$4 WHERE id=$1`, project, i.request, string(data), i.head); err != nil {
		return err
	}
	for _, part := range i.discovery.GetAssignments() {
		if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part,state,detail,single_product) VALUES($1,$2,$3,$4,$5)", project, part.Part, part.State, part.Detail, part.SingleProduct); err != nil {
			return err
		}
	}
	return nil
}

// PublishImport allows only the main-branch review path. RequestMerge can
// otherwise merge a non-base branch immediately, which an import never needs.
func (s *Service) PublishImport(ctx context.Context, tx *store.Tx, repo, id string) error {
	p, ok, err := readMergeProject(ctx, tx, id, false)
	if err != nil || !ok || p.repositoryID != repo {
		return ErrMergeUnavailable
	}
	checkout, ok, err := p.checkout(ctx, tx)
	if err != nil {
		return err
	}
	if !ok {
		return PublishProblem{"The original folder of the import is not available."}
	}
	if p.mergeTarget != checkout.baseBranch {
		return PublishProblem{"The base branch of the repository changed after the import started."}
	}
	if p.direct {
		v, err := verifiedImport(ctx, tx, id)
		if err != nil {
			return err
		}
		if v != nil {
			if _, err := ReviewedImport(ctx, tx, id, v.VerifiedCommit); err != nil {
				return PublishProblem{"Review the current import commit before publication."}
			}
		}
		if v != nil && !matchesImport(v, checkout.remote, p.mergeTarget, *p.branch) {
			return PublishProblem{"The GitHub repository or the branch of the import changed after the import started."}
		}
	}
	if _, err = s.requestMerge(ctx, tx, repo, id, "", true); err != nil {
		return err
	}
	stored, ok, err := lockStoredMerge(ctx, tx, id)
	if err != nil {
		return err
	}
	if ok && stored.phase == deliveryPush && !stored.approved {
		return nil
	}
	owner, name := settings.GitHubRepository(checkout.remote)
	switch {
	case checkout.remote == "":
		return PublishProblem{"The repository has no remote."}
	case owner == "":
		return PublishProblem{"The repository remote is not on GitHub.com."}
	case ok && stored.phase == "" && s.mergeGitHub != nil:
		reason, err := connections.MissingAccount(ctx, tx, owner+"/"+name)
		if err != nil {
			return err
		}
		return PublishProblem{reason}
	}
	return PublishProblem{"A pull request for this import is already in progress."}
}

// PublishProblem is the reason, in one sentence for the owner, why Studio cannot publish an import.
type PublishProblem struct{ sentence string }

func (p PublishProblem) Error() string         { return p.sentence }
func (p PublishProblem) OwnerSentence() string { return p.sentence }
func (PublishProblem) Unwrap() error           { return ErrMergeUnavailable }

func (s *Service) SetImportBlocked(notify func(context.Context, *store.Tx, string) error) {
	s.importBlocked = notify
}

func (s *Service) SetImportPublished(notify func(context.Context, *store.Tx, string, string) error) {
	s.importPublished = notify
}

// ImportWorkApproved guards starts and asset changes with the same decision.
func ImportWorkApproved(ctx context.Context, tx *store.Tx, id string, discovery bool) (bool, error) {
	var allowed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects p JOIN project_stages s ON s.project_id=p.id
 WHERE p.id=$1 AND NOT p.archived AND NOT p.deleted AND p.import_status=1 AND NOT p.import_end_requested
 AND (CASE WHEN $2 THEN s.phase_id='define' ELSE s.phase_id='import' AND s.end_result_agreed END))`, id, discovery).Scan(&allowed)
	return allowed, err
}

// SetImportMergeFetched reports when the machine of an import has the commit of its last merge.
func (s *Service) SetImportMergeFetched(notify func(context.Context, *store.Tx, string) error) {
	s.importMergeFetched = notify
}
