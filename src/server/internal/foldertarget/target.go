// Package foldertarget names the folder that a command to a machine uses, so that the client
// checks it before it runs or writes there (issue 1718), and it holds the server's half of the rule
// of identity of an attached folder (issue 2033).
//
// The rule of identity, as the orchestrator decided on 2026-12-06 in review round 1 of issue 2033,
// is the same on the client (folders.sharesRoot) and here:
//
//  1. The folder at the saved path exists and is a Git repository; otherwise the refusal says which
//     of the two it is not.
//  2. Roots are a set: the root commits of the history. The saved set and the folder's set are
//     compared only when both are known and not empty, and they must share at least one root;
//     otherwise the folder holds another repository (SharesRoot).
//  3. When the saved set is empty or unknown and the folder now has roots, the folder is accepted and
//     the saved set becomes the folder's set. When both are known and share a root, the saved set
//     becomes the folder's set. The repository's set is the union of its attachments' sets, derived
//     in the same transaction (RecordRoots).
//  4. A shallow folder's roots are unknown, not empty: it is accepted, and its roots are recorded
//     after it was deepened.
//  5. The remote is not compared. It is stored and shown, and refreshed from the folder.
package foldertarget

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The client's sentences of an attached folder that it refused, one for each fault (issue 2033).
const (
	FolderGoneSentence       = "The folder at this path is gone."
	NotGitRepositorySentence = "The folder at this path is not a Git repository."
	OtherRepositorySentence  = "The folder at this path holds another repository."
)

// MaxRoots is the most root commits that a report or a target carries.
const MaxRoots = 32

// Sentence returns detail when it is one of the client's sentences of a refused folder, and
// otherwise fallback, so that a machine's text never reaches the owner unchecked.
func Sentence(detail, fallback string) string {
	switch detail {
	case FolderGoneSentence, NotGitRepositorySentence, OtherRepositorySentence:
		return detail
	}
	return fallback
}

// Querier reads one row.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// SharesRoot is rule 2: saved and folder are compared only when both are known and not empty, and
// then they must share at least one root. An unknown set is passed as empty.
func SharesRoot(saved, folder []string) bool {
	if len(saved) == 0 || len(folder) == 0 {
		return true
	}
	for _, root := range folder {
		if slices.Contains(saved, root) {
			return true
		}
	}
	return false
}

// ValidRoots checks a set of root commits: at most MaxRoots Git object identifiers of 40 or 64
// lowercase hexadecimal characters, sorted and without repeats.
func ValidRoots(roots []string) bool {
	if len(roots) > MaxRoots {
		return false
	}
	for i, root := range roots {
		if len(root) != 40 && len(root) != 64 || strings.Trim(root, "0123456789abcdef") != "" ||
			i > 0 && roots[i-1] >= root {
			return false
		}
	}
	return true
}

// ReportedRoots returns the roots that facts report, nil when they are unknown or none, and false
// when the report's roots are not valid. A report names a first commit exactly when it names roots,
// and the first commit is the least root.
func ReportedRoots(facts *linkv1.FolderFacts) ([]string, bool) {
	roots := facts.GetRootCommits()
	if !ValidRoots(roots) || facts.GetRootsUnknown() && len(roots) > 0 || (facts.FirstCommit != nil) != (len(roots) > 0) {
		return nil, false
	}
	if len(roots) > 0 && *facts.FirstCommit != roots[0] {
		return nil, false
	}
	if len(roots) == 0 {
		return nil, true
	}
	return slices.Clone(roots), true
}

// ErrDisjoint says that the folder's saved roots, read under its lock, share none with the roots
// that a report observed: the folder holds another repository than the one that was compared.
var ErrDisjoint = store.NewDomainError(OtherRepositorySentence)

// RecordRoots applies rule 3 to the folder's row and derives its repository's comparison set from
// the sets of all the repository's attachments, in the same transaction. Nothing changes for empty
// roots or for a folder that is gone. The first commit of each row becomes the least root, and a
// changed repository is recorded on its topic.
//
// The locks follow the order of every other write: the folder's machine, its repository, then the
// folder (review 2 of issue 2033). The folder is compared again after the locks, and a folder whose
// roots share none with roots is refused with ErrDisjoint before anything changes. A union larger
// than MaxRoots cannot be carried, so the repository's set becomes unknown.
func RecordRoots(ctx context.Context, tx *store.Tx, folderID string, roots []string) error {
	if len(roots) == 0 {
		return nil
	}
	var machineID, repositoryID string
	err := tx.QueryRow(ctx, `SELECT machine_id, repository_id FROM repository_folders WHERE id = $1`, folderID).
		Scan(&machineID, &repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT FROM machines WHERE id = $1 FOR NO KEY UPDATE`, machineID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT FROM repositories WHERE id = $1 FOR NO KEY UPDATE`, repositoryID); err != nil {
		return err
	}
	var stored []string
	err = tx.QueryRow(ctx, `
SELECT root_commits FROM repository_folders WHERE id = $1 AND repository_id = $2 FOR NO KEY UPDATE`,
		folderID, repositoryID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !SharesRoot(stored, roots) {
		return ErrDisjoint
	}
	if _, err := tx.Exec(ctx, `UPDATE repository_folders SET root_commits = $2, first_commit = $3 WHERE id = $1`,
		folderID, roots, roots[0]); err != nil {
		return err
	}
	var union []string
	if err := tx.QueryRow(ctx, `
SELECT coalesce(array_agg(DISTINCT root), '{}')
FROM repository_folders, unnest(root_commits) AS root WHERE repository_id = $1`, repositoryID).Scan(&union); err != nil {
		return err
	}
	slices.Sort(union)
	var first *string
	if len(union) > MaxRoots {
		union = []string{}
	}
	if len(union) > 0 {
		first = &union[0]
	}
	updated, err := tx.Exec(ctx, `
UPDATE repositories SET root_commits = $2, first_commit = $3 WHERE id = $1 AND root_commits IS DISTINCT FROM $2`,
		repositoryID, union, first)
	if err != nil || updated.RowsAffected() == 0 {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: "repositories", Key: repositoryID, Change: store.Saved})
}

// Attached names the attached folder of the row folderID by the root commits that the server
// stored for it, which are empty while it knows none.
func Attached(folderID string, roots []string) *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, FolderId: folderID,
		RootCommits: slices.Clone(roots)}
}

// ForFolder names the attached folder of the row folderID by its stored root commits.
func ForFolder(ctx context.Context, q Querier, folderID string) (*linkv1.FolderTarget, error) {
	var roots []string
	if err := q.QueryRow(ctx, `SELECT root_commits FROM repository_folders WHERE id = $1`,
		folderID).Scan(&roots); err != nil {
		return nil, err
	}
	return Attached(folderID, roots), nil
}

// Workspace names the machine's workspace folder, which only the terminal of a machine uses.
func Workspace() *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE}
}

// Worktree names a worktree that the client made for an agent from the attached folder whose roots
// are roots. The worktree shares that history, so the client checks it with the whole set (review 2
// of issue 2033).
func Worktree(roots []string) *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE, RootCommits: slices.Clone(roots)}
}

// Copy copies a target for the clean copy of a command. Nil stays nil.
func Copy(target *linkv1.FolderTarget) *linkv1.FolderTarget {
	if target == nil {
		return nil
	}
	return &linkv1.FolderTarget{Kind: target.GetKind(), FolderId: target.GetFolderId(),
		RootCommits: slices.Clone(target.GetRootCommits())}
}

// AttachedAt names the attached folder that the server holds for the machine at the resolved path,
// or nil when it holds none there.
func AttachedAt(ctx context.Context, q Querier, machineID, path string) (*linkv1.FolderTarget, error) {
	var folderID string
	var roots []string
	err := q.QueryRow(ctx, `
SELECT id, root_commits FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2 ORDER BY id LIMIT 1`,
		machineID, path).Scan(&folderID, &roots)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return Attached(folderID, roots), nil
}

// ForPath names the folder at path on a machine for a command that can run in either kind: the
// attached folder there by its root commits, or an agent's worktree there. A path that the server
// knows as neither gets no target, which the client refuses.
func ForPath(ctx context.Context, q Querier, machineID, path string) (*linkv1.FolderTarget, error) {
	attached, err := AttachedAt(ctx, q, machineID, path)
	if attached != nil || err != nil {
		return attached, err
	}
	var worktree bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM agents WHERE machine_id = $1 AND worktree_path = $2)`,
		machineID, path).Scan(&worktree); err != nil || !worktree {
		return nil, err
	}
	return Worktree(nil), nil
}
