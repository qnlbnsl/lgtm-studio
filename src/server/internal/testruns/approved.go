package testruns

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

type Definition = testdefinition.Definition
type Suite = testdefinition.Suite
type Needs = testdefinition.Needs
type ToolNeed = testdefinition.ToolNeed

const suiteLimit = testdefinition.SuiteLimit

// ParseDefinition checks a repository's test definition.
func ParseDefinition(text string) (Definition, error) {
	return testdefinition.Parse(text)
}

// approvedDefinition is the definition that the owner approved for a repository.
type approvedDefinition struct {
	Text   string
	SHA256 []byte
}

// readApproved returns the approved definition of a repository, and false when it has none.
func readApproved(ctx context.Context, q machines.Querier, repositoryID string) (approvedDefinition, bool, error) {
	var approved approvedDefinition
	err := q.QueryRow(ctx, `SELECT definition, sha256 FROM test_definitions WHERE repository_id = $1`,
		repositoryID).Scan(&approved.Text, &approved.SHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		return approvedDefinition{}, false, nil
	}
	return approved, err == nil, err
}

// proposeDefinition stores the file of a source as a proposal of the repository, once for each
// digest, when it differs from the approved definition (rule 27). It reports whether the file
// differs.
func proposeDefinition(ctx context.Context, tx *store.Tx, repositoryID, runID, text string, approved []byte) (bool, error) {
	sum := sha256.Sum256([]byte(text))
	if bytes.Equal(sum[:], approved) {
		return false, nil
	}
	_, problem := ParseDefinition(text)
	if err := insertProposal(ctx, tx, repositoryID, runID, text, sum, problem, false); err != nil {
		return false, err
	}
	return true, nil
}

// Only an addition rebuilt from current settings may repeat a prior approval.
// An explicit rejection still suppresses the same bytes in both paths.
func insertProposal(ctx context.Context, tx *store.Tx, repositoryID, runID, text string, sum [32]byte, validation error, addition bool) error {
	id, err := store.NewID()
	if err != nil {
		return err
	}
	var problem *string
	if validation != nil {
		sentence := validation.Error()
		problem = &sentence
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO test_proposals (id, repository_id, definition, sha256, error, run_id)
SELECT $1, $2, $3, $4, $5, $6
WHERE NOT EXISTS (SELECT 1 FROM test_proposals
 WHERE repository_id=$2 AND sha256=$4 AND decision IS NOT NULL AND (decision='rejected' OR NOT $7))
ON CONFLICT (repository_id, sha256) WHERE decision IS NULL DO NOTHING`, id, repositoryID, text, sum[:], problem, runID, addition)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return tx.Record(store.ChangeRef{Topic: bellTopic, Key: id, Change: store.Saved})
	}
	return nil
}

// RegisterDefinition validates and proposes the exact checkout file. The
// owner controls execution separately in Tests, even for a valid definition.
func RegisterDefinition(ctx context.Context, tx *store.Tx, repo, text string) error {
	if len(text) > link.TestDefinitionLimit || strings.ContainsRune(text, 0) {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-test-runs:' || $1::text, 0))", repo); err != nil {
		return err
	}
	approved, _, err := readApproved(ctx, tx, repo)
	if err != nil {
		return err
	}
	_, err = proposeDefinition(ctx, tx, repo, "", text, approved.SHA256)
	return err
}
