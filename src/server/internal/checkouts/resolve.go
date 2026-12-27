package checkouts

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// checkout is a checkout that the server found in its records.
type checkout struct {
	ref       *lgtmv1.CheckoutRef
	kind      lgtmv1.CheckoutKind
	label     string
	machineID string
	// path is the absolute folder on the machine. The website never sees it.
	path string
	// agentID is the agent that works in the checkout, and empty for a main checkout.
	agentID    string
	agentState string
	projectID  string
	branch     string
	// parentRef is the branch that the checkout's branch compares with, and empty without one.
	parentRef string
}

// readOnly reports whether the owner may not change the checkout. The main checkout is read-only
// here, as the mock's Files view says.
func (c checkout) readOnly() bool { return c.kind == lgtmv1.CheckoutKind_CHECKOUT_KIND_MAIN }

// The longest identifier that a reference may carry.
const maxIdentifier = 128

// agentCheckoutQuery reads the worktree of agents with the branch of the agent that started each,
// which is the parent of a team lead's and a worker's branch. A project lead's parent is the
// project's merge target.
const agentCheckoutQuery = `
SELECT a.id, a.machine_id, a.name, a.role, coalesce(a.branch, ''), coalesce(a.worktree_path, ''), a.project_id,
    a.state, coalesce(p.merge_target, ''), coalesce(starter.branch, '')
FROM agents a
JOIN projects p ON p.id = a.project_id AND NOT p.deleted
LEFT JOIN agents starter ON starter.id = a.started_by_agent_id`

// folderCheckoutQuery reads a repository's folder, its main branch, and the repository's project.
// The website opens the worktrees of a project without a repository, and not its private folder.
const folderCheckoutQuery = `
SELECT f.id, f.machine_id, f.resolved_path, r.name, r.main_branch, coalesce((
    SELECT p.id FROM projects p WHERE p.repository_id = r.id AND p.kind = 'repository' AND NOT p.archived
    ORDER BY p.id LIMIT 1), '')
FROM repository_folders f
JOIN repositories r ON r.id = f.repository_id AND NOT r.scratch`

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func scanAgentCheckout(row pgx.Row) (checkout, error) {
	var c checkout
	var role, path, mergeTarget, starterBranch string
	if err := row.Scan(&c.agentID, &c.machineID, &c.label, &role, &c.branch, &path, &c.projectID,
		&c.agentState, &mergeTarget, &starterBranch); err != nil {
		return checkout{}, err
	}
	c.path = path
	c.ref = &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: c.agentID}}
	switch role {
	case "lead":
		c.kind = lgtmv1.CheckoutKind_CHECKOUT_KIND_PROJECT
		c.parentRef = mergeTarget
	case "team_lead":
		c.kind = lgtmv1.CheckoutKind_CHECKOUT_KIND_TEAM
		c.parentRef = starterBranch
	default:
		c.kind = lgtmv1.CheckoutKind_CHECKOUT_KIND_WORKER
		c.parentRef = starterBranch
	}
	return c, nil
}

func scanFolderCheckout(row pgx.Row) (checkout, error) {
	var c checkout
	var id string
	if err := row.Scan(&id, &c.machineID, &c.path, &c.label, &c.branch, &c.projectID); err != nil {
		return checkout{}, err
	}
	c.ref = &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: id}}
	c.kind = lgtmv1.CheckoutKind_CHECKOUT_KIND_MAIN
	return c, nil
}

// resolve finds the machine and the path of a checkout that the website names. An unknown folder,
// an unknown agent, and an agent without a worktree get `not_found`.
func (s *Service) resolve(ctx context.Context, ref *lgtmv1.CheckoutRef) (checkout, error) {
	var found checkout
	var refusal *connect.Error
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		found, err = lookupCheckout(ctx, tx, ref)
		errors.As(err, &refusal)
		return err
	})
	if refusal != nil {
		return checkout{}, refusal
	}
	return found, publicerr.OrUnreachable(err)
}

func lookupCheckout(ctx context.Context, q querier, ref *lgtmv1.CheckoutRef) (checkout, error) {
	var found checkout
	var err error
	switch place := ref.GetPlace().(type) {
	case *lgtmv1.CheckoutRef_AgentId:
		if !validIdentifier(place.AgentId) {
			return checkout{}, refuse(connect.CodeInvalidArgument, sentenceInvalid)
		}
		found, err = scanAgentCheckout(q.QueryRow(ctx, agentCheckoutQuery+` WHERE a.id = $1`, place.AgentId))
	case *lgtmv1.CheckoutRef_FolderId:
		if !validIdentifier(place.FolderId) {
			return checkout{}, refuse(connect.CodeInvalidArgument, sentenceInvalid)
		}
		found, err = scanFolderCheckout(q.QueryRow(ctx, folderCheckoutQuery+` WHERE f.id = $1`, place.FolderId))
	default:
		return checkout{}, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	if errors.Is(err, pgx.ErrNoRows) || err == nil && found.path == "" {
		return checkout{}, refuse(connect.CodeNotFound, sentenceNoCheckout)
	}
	return found, err
}

// HasAgentCheckout checks whether the receiving agent still has a resolvable project worktree.
func HasAgentCheckout(ctx context.Context, q querier, agentID string) (bool, error) {
	_, err := lookupCheckout(ctx, q, &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: agentID}})
	if connect.CodeOf(err) == connect.CodeNotFound {
		return false, nil
	}
	return err == nil, err
}

// resolveForChange finds a checkout that the call changes. The main checkout refuses every change.
func (s *Service) resolveForChange(ctx context.Context, ref *lgtmv1.CheckoutRef) (checkout, error) {
	c, err := s.resolve(ctx, ref)
	if err != nil {
		return checkout{}, err
	}
	if c.readOnly() {
		return checkout{}, readOnly()
	}
	return c, nil
}

// listCheckouts reads the checkouts of a project, or of a repository.
func (s *Service) listCheckouts(ctx context.Context, projectID, repositoryID string) ([]checkout, error) {
	if (projectID == "") == (repositoryID == "") || !validIdentifier(projectID+repositoryID) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	var list []checkout
	var missing bool
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		list = nil
		var folders pgx.Rows
		var err error
		if projectID != "" {
			var folderID string
			err := tx.QueryRow(ctx, `SELECT folder_id FROM projects WHERE id = $1`, projectID).Scan(&folderID)
			if errors.Is(err, pgx.ErrNoRows) {
				missing = true
				return nil
			}
			if err != nil {
				return err
			}
			// The lead's worktree comes first, then the team leads', then the workers'. A stopped
			// agent's worktree is not listed.
			rows, err := tx.Query(ctx, agentCheckoutQuery+`
WHERE a.project_id = $1 AND a.worktree_path IS NOT NULL AND a.state <> 'stopped'
ORDER BY CASE a.role WHEN 'lead' THEN 0 WHEN 'team_lead' THEN 1 ELSE 2 END, a.name, a.id`, projectID)
			if err != nil {
				return err
			}
			agents, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (checkout, error) { return scanAgentCheckout(row) })
			if err != nil {
				return err
			}
			list = append(list, agents...)
			folders, err = tx.Query(ctx, folderCheckoutQuery+` WHERE f.id = $1`, folderID)
			if err != nil {
				return err
			}
		} else {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM repositories WHERE id = $1)`, repositoryID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				missing = true
				return nil
			}
			folders, err = tx.Query(ctx, folderCheckoutQuery+` WHERE f.repository_id = $1 ORDER BY f.id`, repositoryID)
			if err != nil {
				return err
			}
		}
		mains, err := pgx.CollectRows(folders, func(row pgx.CollectableRow) (checkout, error) { return scanFolderCheckout(row) })
		if err != nil {
			return err
		}
		for i := range mains {
			if projectID != "" {
				mains[i].projectID = projectID
			}
		}
		list = append(list, mains...)
		return nil
	})
	if err != nil {
		return nil, publicerr.OrUnreachable(err)
	}
	if missing {
		return nil, refuse(connect.CodeNotFound, sentenceNoProject)
	}
	return list, nil
}

// machineNames reads the name of each machine, or its host's name when it has none.
func (s *Service) machineNames(ctx context.Context, ids []string) (map[string]string, error) {
	names := make(map[string]string, len(ids))
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT id, coalesce(nullif(name, ''), host_name) FROM machines WHERE id = ANY($1)`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			names[id] = name
		}
		return rows.Err()
	})
	return names, err
}

func validIdentifier(id string) bool {
	return id != "" && len(id) <= maxIdentifier && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}

// maxPathBytes is the longest path inside a checkout.
const maxPathBytes = 4096

// ValidReferencePath checks a file pointer with the Files service's path rules.
func ValidReferencePath(path string) bool { return validPath(path, false) }

// validPath checks a path inside a checkout: relative, with `/`, at most 4,096 bytes, and without
// an empty, `.`, `..` or `.git` element or a zero byte. The empty path is the root, where root is
// allowed. The machine checks the path again against its file system.
func validPath(path string, root bool) bool {
	if path == "" {
		return root
	}
	if len(path) > maxPathBytes || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return false
	}
	for element := range strings.SplitSeq(path, "/") {
		if element == "" || element == "." || element == ".." || strings.EqualFold(element, ".git") {
			return false
		}
	}
	return true
}

// objectName is a full hexadecimal object name of SHA-1 or SHA-256.
var objectName = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
