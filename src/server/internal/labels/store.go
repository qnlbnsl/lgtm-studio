package labels

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The limits of labels.
const (
	// maxPathBytes is the longest path inside a checkout.
	maxPathBytes = 4096
	// maxIdentifier is the longest identifier that a request may carry.
	maxIdentifier = 128
	// maxLabels is the most labelled paths of a repository, as FileLabels carries them.
	maxLabels = 2000
	// maxLabelsBytes bounds the encoded FileLabels, so that the command stays within the link's
	// limit of a command with its envelope.
	maxLabelsBytes = 40 << 10
)

// validPath reports whether a path is a relative path inside a checkout: elements joined by `/`,
// none empty, `.`, `..` or `.git`, at most 4,096 bytes of UTF-8 without a zero byte.
func validPath(path string) bool {
	if path == "" || len(path) > maxPathBytes || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return false
	}
	for element := range strings.SplitSeq(path, "/") {
		if element == "" || element == "." || element == ".." || element == ".git" {
			return false
		}
	}
	return true
}

func validIdentifier(id string) bool {
	return id != "" && len(id) <= maxIdentifier && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}

// readLabels reads every labelled path of a repository, by path in byte order.
func readLabels(ctx context.Context, q machines.Querier, repositoryID string) ([]*lgtmv1.LabeledPath, error) {
	rows, err := q.Query(ctx, `
SELECT path, label FROM file_labels WHERE repository_id = $1 ORDER BY path COLLATE "C"`, repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []*lgtmv1.LabeledPath{}
	for rows.Next() {
		var path string
		var label int16
		if err := rows.Scan(&path, &label); err != nil {
			return nil, err
		}
		list = append(list, &lgtmv1.LabeledPath{Path: path, Label: lgtmv1.FileLabel(label)})
	}
	return list, rows.Err()
}

// readLabel reads the label of one path, which is unspecified without one.
func readLabel(ctx context.Context, q machines.Querier, repositoryID, path string) (lgtmv1.FileLabel, error) {
	var label int16
	err := q.QueryRow(ctx, `SELECT label FROM file_labels WHERE repository_id = $1 AND path = $2`,
		repositoryID, path).Scan(&label)
	if errors.Is(err, pgx.ErrNoRows) {
		return lgtmv1.FileLabel_FILE_LABEL_UNSPECIFIED, nil
	}
	return lgtmv1.FileLabel(label), err
}

// covering returns the label that covers a path: its own, or the nearest folder's above it.
func covering(labels map[string]lgtmv1.FileLabel, path string) lgtmv1.FileLabel {
	for at := path; at != ""; {
		if label, ok := labels[at]; ok {
			return label
		}
		slash := strings.LastIndexByte(at, '/')
		if slash < 0 {
			break
		}
		at = at[:slash]
	}
	return lgtmv1.FileLabel_FILE_LABEL_UNSPECIFIED
}

// labelMap reads the labels of a repository by path.
func labelMap(ctx context.Context, q machines.Querier, repositoryID string) (map[string]lgtmv1.FileLabel, error) {
	list, err := readLabels(ctx, q, repositoryID)
	if err != nil {
		return nil, err
	}
	labels := make(map[string]lgtmv1.FileLabel, len(list))
	for _, labelled := range list {
		labels[labelled.GetPath()] = labelled.GetLabel()
	}
	return labels, nil
}

// readRevision reads the revision of a repository's labels, and 0 when it never had one.
func readRevision(ctx context.Context, q machines.Querier, repositoryID string) (uint64, error) {
	var revision int64
	err := q.QueryRow(ctx, `SELECT revision FROM file_label_revisions WHERE repository_id = $1`, repositoryID).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return uint64(revision), err
}

// nextRevision raises the revision of a repository's labels and returns it.
func nextRevision(ctx context.Context, tx *store.Tx, repositoryID string) (uint64, error) {
	var revision int64
	err := tx.QueryRow(ctx, `
INSERT INTO file_label_revisions (repository_id, revision) VALUES ($1, 1)
ON CONFLICT (repository_id) DO UPDATE SET revision = file_label_revisions.revision + 1
RETURNING revision`, repositoryID).Scan(&revision)
	return uint64(revision), err
}

// repositoryExists reports whether the server knows the repository.
func repositoryExists(ctx context.Context, q machines.Querier, repositoryID string) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM repositories WHERE id = $1)`, repositoryID).Scan(&exists)
	return exists, err
}

// folder is a folder of a repository on a machine: its main checkout there.
type folder struct {
	id, repositoryID, machineID, path string
	// roots are the root commits that the server stored for the folder, which name it to its
	// runner (issue 2033).
	roots []string
}

func readFolders(ctx context.Context, q machines.Querier, condition string, arg string) ([]folder, error) {
	rows, err := q.Query(ctx, `
SELECT id, repository_id, machine_id, resolved_path, root_commits FROM repository_folders f WHERE `+condition+`
AND NOT EXISTS (SELECT FROM repositories r WHERE r.id = f.repository_id AND r.scratch)
ORDER BY machine_id COLLATE "C", id COLLATE "C"`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []folder
	for rows.Next() {
		var f folder
		if err := rows.Scan(&f.id, &f.repositoryID, &f.machineID, &f.path, &f.roots); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

// repositoryFolders reads the folders of a repository, by machine.
func repositoryFolders(ctx context.Context, q machines.Querier, repositoryID string) ([]folder, error) {
	return readFolders(ctx, q, `repository_id = $1`, repositoryID)
}

// machineFolders reads the folders of repositories on a machine.
func machineFolders(ctx context.Context, q machines.Querier, machineID string) ([]folder, error) {
	return readFolders(ctx, q, `machine_id = $1`, machineID)
}

// errNoCheckout is a checkout that the server does not know.
var errNoCheckout = store.NewDomainError("The checkout was not found.")

// checkoutRepository finds the repository of a checkout that the website names, and the folder of
// that repository on the checkout's machine: the folder itself, or for an agent's worktree, the
// main checkout on the agent's machine. The folder is empty when the machine holds none.
func checkoutRepository(ctx context.Context, q machines.Querier, ref *lgtmv1.CheckoutRef) (string, folder, error) {
	switch place := ref.GetPlace().(type) {
	case *lgtmv1.CheckoutRef_FolderId:
		if !validIdentifier(place.FolderId) {
			return "", folder{}, errInvalid
		}
		list, err := readFolders(ctx, q, `id = $1`, place.FolderId)
		if err != nil {
			return "", folder{}, err
		}
		if len(list) == 0 {
			return "", folder{}, errNoCheckout
		}
		return list[0].repositoryID, list[0], nil
	case *lgtmv1.CheckoutRef_AgentId:
		if !validIdentifier(place.AgentId) {
			return "", folder{}, errInvalid
		}
		var repositoryID, machineID string
		err := q.QueryRow(ctx, `
SELECT p.repository_id, a.machine_id FROM agents a JOIN projects p ON p.id = a.project_id WHERE a.id = $1`,
			place.AgentId).Scan(&repositoryID, &machineID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", folder{}, errNoCheckout
		}
		if err != nil {
			return "", folder{}, err
		}
		list, err := repositoryFolders(ctx, q, repositoryID)
		if err != nil {
			return "", folder{}, err
		}
		for _, f := range list {
			if f.machineID == machineID {
				return repositoryID, f, nil
			}
		}
		return repositoryID, folder{}, nil
	default:
		return "", folder{}, errInvalid
	}
}

// agentRepository reads the repository of an agent's project.
func agentRepository(ctx context.Context, q machines.Querier, agentID string) (string, error) {
	var repositoryID string
	err := q.QueryRow(ctx, `
SELECT p.repository_id FROM agents a JOIN projects p ON p.id = a.project_id WHERE a.id = $1`, agentID).Scan(&repositoryID)
	return repositoryID, err
}
