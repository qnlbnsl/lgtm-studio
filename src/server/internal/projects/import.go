package projects

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Only owner import actions construct a handoff. A general project start cannot
// opt in by naming a project, editing a goal or replaying a model reply.
type importHandoff struct {
	source, request, folder, head string
	items, parts                  []string
}

type importHistory interface {
	CopyImportHistory(context.Context, *store.Tx, string, string) (uint64, string, error)
}

// DecideImport is called only inside the owner's AnswerRequest transaction.
// Failure rolls back both the answer and all effects of project creation.
func (s *Service) DecideImport(ctx context.Context, tx *store.Tx, machine, source, request string, items []string, start bool) error {
	handoff := &importHandoff{source: source, request: request, items: items}
	msg := &webv1.CreateProjectRequest{ClientId: machine, Kind: webv1.ProjectKind_PROJECT_KIND_WORK}
	var permission webv1.PermissionLevel
	var mode webv1.RunMode
	err := tx.QueryRow(ctx, `
SELECT p.repository_id,p.folder_id,a.harness,
 CASE WHEN a.owner_harness_default THEN a.owner_model_id ELSE a.model_id END,
 CASE WHEN a.owner_harness_default THEN a.owner_effort_id ELSE a.effort_id END,
 a.sign_in_id,least(a.permission_level,a.requested_level),a.run_mode,a.owner_harness_default
FROM agents a JOIN projects p ON p.id=a.project_id AND p.lead_agent_id=a.id
JOIN repository_imports i ON i.repository_id=p.repository_id AND i.folder_id=p.folder_id
WHERE a.id=$1 AND a.machine_id=$2 AND p.machine_id=a.machine_id AND p.kind='repository'
 AND a.role='lead' AND NOT p.archived AND NOT p.deleted AND i.state='importing'
 AND i.proposal_id=$3 FOR UPDATE OF a`, source, machine, request).Scan(&msg.RepositoryId, &handoff.folder, &msg.Harness,
		&msg.ModelId, &msg.EffortId, &msg.SignInId, &permission, &mode, &msg.OwnerHarnessDefault)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewError(connect.CodeFailedPrecondition, store.NewDomainError("The repository is no longer waiting for this import decision."))
	}
	if err != nil {
		return err
	}
	state := "ready"
	if start {
		state = "importing"
	}
	if _, err := tx.Exec(ctx, "UPDATE repository_imports SET state=$3,proposal_id=NULL WHERE repository_id=$1 AND proposal_id=$2", msg.RepositoryId, request, state); err != nil {
		return err
	}
	if !start {
		return nil
	}
	if !validProjectPermission(permission) || mode == webv1.RunMode_RUN_MODE_INTERACTIVE {
		return createProjectError(ErrLeadChoiceUnavailable)
	}
	msg.PermissionLevel = &permission
	msg.RunMode = &mode
	msg.Goal = "The owner approved the import project. Continue the import conversation here as the import lead. Begin Define with these proposed deliverables:\n\n- " + strings.Join(items, "\n- ") +
		"\n\nKeep to the approved deliverables. Studio creates .lgtm/studio.json on the import branch automatically. Leave it out of the draft, proposals and tasks. Test suites stay in .lgtm/tests.json. Import records settings and assets. Never run tests, require test results, request test approvals, fix failing suites or add test checks to the import. The owner can run a separate repository health check under Tests. Publishing and merging are separate from import completion. The approved list includes any missing Studio registrations. Existing files and sample data are inputs. Record them in Studio and verify the agreed screen inventory. Do not redesign the product, delete unrelated files or propose cleanup. If the owner chose No UI, omit designs, mockups and screen work. Use record_design for a committed design and its supporting source_paths. Studio displays recorded mockups from local commits. Do not push or ask the owner to push a team branch for previews. Keep visual approval separate from publishing. These titles name the import tasks. Expand the corresponding numbered statements with write_end_result. Keep each statement number when adding details. For new requirements, start with a short action and subject. Use update_sprint to rename a task if its scope changes."
	_, err = s.startProjectFrom(ctx, tx, msg, permission, nil, handoff)
	if err != nil {
		return createProjectError(err)
	}
	return nil
}

func (i *importHandoff) save(ctx context.Context, tx *store.Tx, project string) error {
	data, err := json.Marshal(i.items)
	if err != nil {
		return err
	}
	if i.head != "" {
		_, err = tx.Exec(ctx, `UPDATE projects SET import_request_id=$2, import_deliverables=$3, import_start_commit=$4 WHERE id=$1`, project, i.request, string(data), i.head)
		if err != nil {
			return err
		}
		if len(i.parts) > 0 {
			selected := map[string]bool{"products": true}
			for _, part := range i.parts {
				if part != "guide" {
					selected[part] = true
				}
				if part == "interface" || part == "tests" {
					selected["dependencies"] = true
				}
			}
			for _, part := range []string{"products", "dependencies", "interface", "tests", "architecture"} {
				if selected[part] {
					if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part) VALUES($1,$2)", project, part); err != nil {
						return err
					}
				}
			}
			return nil
		}
		_, err = tx.Exec(ctx, `INSERT INTO import_discovery (project_id, part) VALUES
            ($1,'products'), ($1,'dependencies'), ($1,'interface'), ($1,'tests'), ($1,'architecture')`, project)
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE projects SET import_source_agent_id=$2, started_by_agent_id=$2, import_request_id=$3, import_deliverables=$4 WHERE id=$1`,
		project, i.source, i.request, string(data))
	return err
}

// Copy visible history into an independent session. The original repository
// session and files stay in place, including when approval races its final reply.
func (s *Service) bindImport(ctx context.Context, tx *store.Tx, i *importHandoff, start *linkv1.StartAgent) error {
	history, ok := s.agents.(importHistory)
	if !ok || s.stages == nil {
		return errProjectStartNotReady
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET started_by_agent_id=$2 WHERE id=$1", start.AgentId, i.source); err != nil {
		return err
	}
	turn, historyExcerpt, err := history.CopyImportHistory(ctx, tx, i.source, start.AgentId)
	if err != nil {
		return err
	}
	start.OpeningTurn = turn
	start.Goal = PromotionPrompt(start.Goal, historyExcerpt, "")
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
	if err != nil || !ok || p.mergeTarget != checkout.baseBranch {
		return ErrMergeUnavailable
	}
	if p.direct {
		v, err := verifiedImport(ctx, tx, id)
		if err != nil {
			return err
		}
		if v != nil && !matchesImport(v, checkout.remote, p.mergeTarget, *p.branch) {
			return ErrMergeUnavailable
		}
	}
	if _, err = s.requestMerge(ctx, tx, repo, id, "", true); err != nil {
		return err
	}
	stored, ok, err := lockStoredMerge(ctx, tx, id)
	if err != nil || !ok || stored.phase != deliveryPush || stored.approved {
		return ErrMergeUnavailable
	}
	return nil
}

func (s *Service) SetImportBlocked(notify func(context.Context, *store.Tx, string) error) {
	s.importBlocked = notify
}

func (s *Service) SetImportPublished(notify func(context.Context, *store.Tx, string, string) error) {
	s.importPublished = notify
}
