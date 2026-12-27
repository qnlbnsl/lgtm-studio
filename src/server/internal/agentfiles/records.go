package agentfiles

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of the repository file (rules 32 and 34b).
const (
	MaxRepositoryFileBytes = 32 << 10
	// maxApprovals bounds the approved contents that a start carries, the newest first.
	maxApprovals = 64
	// approvalsTopic is the feed topic of the approvals. A change's key is the repository.
	approvalsTopic = "repository_file_approvals"
)

var (
	errNoApproval = store.NewDomainError("The repository has no such file content.")
	errNoAgent    = store.NewDomainError("The agent does not exist.")
	errNotStarted = store.NewDomainError("The agent has not started.")
)

// repositoryOf returns the repository of a project, or "" for an unknown project.
func repositoryOf(ctx context.Context, q machines.Querier, projectID string) (string, error) {
	var repositoryID string
	err := q.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id = $1", projectID).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return repositoryID, err
}

// approvedContents returns the SHA-256 values that the owner approved for the repository, the
// newest first (rule 34a).
func approvedContents(ctx context.Context, q machines.Querier, repositoryID string) ([][]byte, error) {
	if repositoryID == "" {
		return nil, nil
	}
	rows, err := q.Query(ctx, `
SELECT sha256 FROM repository_file_approvals WHERE repository_id = $1 AND decision = 'approved'
ORDER BY decided_at DESC, sha256 LIMIT $2`, repositoryID, maxApprovals)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var approved [][]byte
	for rows.Next() {
		var hash []byte
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		approved = append(approved, hash)
	}
	return approved, rows.Err()
}

// listApprovals returns every content of a repository's file that the server saw.
func listApprovals(ctx context.Context, q machines.Querier, repositoryID string) ([]*lgtmv1.RepositoryFileApproval, error) {
	rows, err := q.Query(ctx, `
SELECT sha256, name, decision, text, seen_at, decided_at FROM repository_file_approvals
WHERE repository_id = $1 AND name = 'CLAUDE.md' ORDER BY seen_at DESC, sha256`, repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	approvals := []*lgtmv1.RepositoryFileApproval{}
	for rows.Next() {
		var a lgtmv1.RepositoryFileApproval
		var decision string
		var seen time.Time
		var decided *time.Time
		if err := rows.Scan(&a.Sha256, &a.Name, &decision, &a.Text, &seen, &decided); err != nil {
			return nil, err
		}
		switch decision {
		case "waiting":
			a.Decision = lgtmv1.RepositoryFileDecision_REPOSITORY_FILE_DECISION_WAITING
		case "approved":
			a.Decision = lgtmv1.RepositoryFileDecision_REPOSITORY_FILE_DECISION_APPROVED
		default:
			a.Decision = lgtmv1.RepositoryFileDecision_REPOSITORY_FILE_DECISION_REFUSED
		}
		a.SeenAt = timestamppb.New(seen)
		if decided != nil {
			a.DecidedAt = timestamppb.New(*decided)
		}
		approvals = append(approvals, &a)
	}
	return approvals, rows.Err()
}

// decide records the owner's decision on a content that the server saw (rules 34c and 34e). A
// withdrawal is a refusal of an approved content.
func decide(ctx context.Context, tx *store.Tx, repositoryID string, hash []byte, approve bool) error {
	decision := "refused"
	if approve {
		decision = "approved"
	}
	tag, err := tx.Exec(ctx, `
UPDATE repository_file_approvals SET decision = $3, decided_at = clock_timestamp()
WHERE repository_id = $1 AND sha256 = $2 AND name = 'CLAUDE.md'`, repositoryID, hash, decision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNoApproval
	}
	if err := tx.Record(store.ChangeRef{Topic: approvalsTopic, Key: repositoryID, Change: store.Saved}); err != nil {
		return err
	}
	return recordAgentsChanged(tx)
}

// validRepositoryFile checks the shape of a repository file that AgentStarted names.
func validRepositoryFile(file *linkv1.RepositoryFile) bool {
	if file == nil || (file.GetName() != "CLAUDE.md" && file.GetName() != "AGENTS.md") || len(file.GetSha256()) != sha256.Size {
		return false
	}
	if file.Text == nil {
		return true
	}
	text := file.GetText()
	sum := sha256.Sum256([]byte(text))
	return len(text) <= MaxRepositoryFileBytes && utf8.ValidString(text) && string(sum[:]) == string(file.GetSha256())
}

// ObserveAgentStarted saves the start receipt before Agents applies the report.
// Only a CLAUDE.md fallback may request approval, even from an older runner.
func (s *Service) ObserveAgentStarted(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	report := event.GetAgentStarted()
	digest := report.GetAppliedFilesSha256()
	file := report.GetRepositoryFile()
	if len(digest) != 0 && len(digest) != sha256.Size || len(digest) == 0 && file == nil && report.GetToolGuide() == "" {
		return nil
	}
	var data []byte
	if file != nil {
		if !validRepositoryFile(file) {
			return nil
		}
		shown := &lgtmv1.RepositoryFile{Name: file.GetName(), Size: file.GetSize(), Sha256: file.GetSha256(), Given: file.GetGiven()}
		var err error
		if data, err = proto.Marshal(shown); err != nil {
			return err
		}
	}
	// The first report may arrive before Agents binds its run. Later reports must
	// match that binding. A repeat without a receipt never clears a previous match.
	tag, err := tx.Exec(ctx, `
UPDATE agent_start_setups
SET repository_file = COALESCE($4, repository_file), files_applied = files_applied OR $5,
    tool_guide = CASE WHEN $8 = '' THEN tool_guide ELSE $8 END
WHERE agent_id = $1 AND start_id = $2 AND machine_id = $3
  AND (NOT $5 OR files_sha256 = $6)
  AND EXISTS (SELECT 1 FROM agents WHERE id = $1 AND start_id = $2 AND machine_id = $3
              AND state IN ('starting', 'working', 'idle') AND (run_id IS NULL OR run_id = $7))`,
		report.GetAgentId(), report.GetStartId(), machineID, data, len(digest) != 0, digest, report.GetRunId(), report.GetToolGuide())
	if err != nil || tag.RowsAffected() == 0 || file == nil || file.Text == nil || file.GetName() == "AGENTS.md" {
		return err
	}
	var projectID string
	err = tx.QueryRow(ctx, "SELECT project_id FROM agents WHERE id = $1 AND machine_id = $2", report.GetAgentId(), machineID).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	repositoryID, err := repositoryOf(ctx, tx, projectID)
	if err != nil || repositoryID == "" {
		return err
	}
	tag, err = tx.Exec(ctx, `
INSERT INTO repository_file_approvals (repository_id, sha256, name, decision, text, seen_at)
VALUES ($1, $2, $3, 'waiting', $4, clock_timestamp())
ON CONFLICT (repository_id, sha256) DO UPDATE SET name = excluded.name
WHERE repository_file_approvals.name = 'AGENTS.md'`, repositoryID, file.GetSha256(), file.GetName(), file.GetText())
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: approvalsTopic, Key: repositoryID, Change: store.Saved})
}

// agentsTopicKey is the key of the level topic that tells every level watch to count the changed
// agents again.
const agentsTopicKey = "agents"

// recordAgentsChanged tells every level watch that the count of changed agents may differ.
func recordAgentsChanged(tx *store.Tx) error {
	return tx.RecordOnce(store.ChangeRef{Topic: topic, Key: agentsTopicKey, Change: store.Saved})
}
