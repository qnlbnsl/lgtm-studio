package projects_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestOneImportProjectForARepository holds the database rule behind the owner's import action: a
// repository has at most one import project that is neither archived nor deleted.
func TestOneImportProjectForARepository(t *testing.T) {
	f := newMergeFixture(t)
	insert := func(project, lead string) error {
		_, err := f.observer.Exec(t.Context(), `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target)
VALUES ($1, $2, $3, $4, $5, 'Import', 'Document the repository.', 'import', 'lgtm/import-' || $1, 'main')`,
			project, f.repository, f.main, f.machine, lead)
		return err
	}
	first := mergeID(t)
	if err := insert(first, mergeID(t)); err != nil {
		t.Fatalf("The first import project was refused: %v", err)
	}
	var refusal *pgconn.PgError
	if err := insert(mergeID(t), mergeID(t)); !errors.As(err, &refusal) || refusal.Code != "23505" {
		t.Fatalf("A second live import project for the repository was stored or failed otherwise: %v", err)
	}
	f.exec(t, "UPDATE projects SET archived = true WHERE id = $1", first)
	if err := insert(mergeID(t), mergeID(t)); err != nil {
		t.Fatalf("An import project after an archived one was refused: %v", err)
	}
}
