package board

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportTaskTitle(t *testing.T) {
	proposal := []string{"Record design sources: file, contract, tokens and flows", "Mockups project: website screens with sample data"}
	for _, tc := range []struct {
		number     int
		goal, want string
	}{
		{1, "The design file and contract are recorded alongside their sources.", "Record design sources"},
		{2, "The screens are served against a sample dataset.", "Mockups project"},
		{4, "Verify sample data. The test must include empty states.", "Verify sample data"},
		{5, "Read DESIGN.md: check the component states.", "Read DESIGN.md"},
	} {
		if got := importTaskTitle(proposal, tc.number, tc.goal); got != tc.want {
			t.Errorf("task %d: got %q, want %q", tc.number, got, tc.want)
		}
	}
	for _, title := range []string{strings.Repeat("資料", 64), strings.Repeat("a long description ", 7)} {
		got := importTaskTitle([]string{title}, 1, "Detailed requirement")
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > 42 || len(strings.Fields(got)) > 7 || got == "" {
			t.Fatalf("unbounded title %q", got)
		}
	}
}

func TestImportTaskKeepsRenameAfterRequirementEdit(t *testing.T) {
	f := newFixture(t)
	f.write("prepare an import and change a queued requirement", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_deliverables text;
UPDATE projects SET import_request_id='import',import_deliverables='["Record design sources: file, tokens and flows"]' WHERE id='p1'`); err != nil {
			return err
		}
		if err := seedImport(ctx, tx, "p1"); err != nil {
			return err
		}
		p, _, err := readProject(ctx, tx, "p1")
		if err != nil {
			return err
		}
		stage, _, err := readStage(ctx, tx, "p1")
		if err != nil {
			return err
		}
		if _, err := prepareImportAssignments(ctx, tx, p, stage); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE sprints SET name='Catalog artwork' WHERE project_id='p1';
UPDATE end_result_statements SET text='Include the revised artwork and tokens.' WHERE project_id='p1'`); err != nil {
			return err
		}
		summary, err := prepareImportAssignments(ctx, tx, p, stage)
		if err != nil {
			return err
		}
		var name, goal string
		if err := tx.QueryRow(ctx, "SELECT name,goal FROM sprints WHERE project_id='p1'").Scan(&name, &goal); err != nil {
			return err
		}
		if name != "Catalog artwork" || !strings.Contains(summary, name) || goal != "Include the revised artwork and tokens." {
			t.Fatal("the task lost its rename or the new requirement")
		}
		return nil
	})
}
