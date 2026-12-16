package board

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/titles"
)

func importProposal(ctx context.Context, tx *store.Tx, projectID string) ([]string, error) {
	var raw string
	if err := tx.QueryRow(ctx, "SELECT import_deliverables FROM projects WHERE id=$1", projectID).Scan(&raw); err != nil {
		return nil, err
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, err
	}
	return items, nil
}

// The original proposal and requirement share a permanent statement number.
// Define expands the goal, while the proposal supplies the display name.
// A later addition has no proposal, so use its own short opening instead.
func importTaskTitle(proposal []string, number int, goal string) string {
	subject := goal
	if number > 0 && number <= len(proposal) {
		subject = proposal[number-1]
	}
	// Older agents often appended a description or file list to the title.
	heading, _, _ := strings.Cut(subject, ": ")
	if title := titles.FromText(heading); title != "" {
		return title
	}
	return titles.FromText(goal)
}

// The approved proposal is a draft. A separate owner action agrees the exact
// revision before any deliverable leads can be started.
func seedImport(ctx context.Context, tx *store.Tx, projectID string) error {
	items, err := importProposal(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE project_stages SET end_result_revision=1, next_steps=$2 WHERE project_id=$1`, projectID, "Review the requirements with the import lead, then approve the deliverables."); err != nil {
		return err
	}
	for n, item := range items {
		if _, err := tx.Exec(ctx, `INSERT INTO end_result_statements (project_id, number, text, exclusion, revision)
		VALUES($1,$2,$3,false,1)`, projectID, n+1, item); err != nil {
			return err
		}
	}
	return nil
}

func checkImportOrder(ctx context.Context, tx *store.Tx, sprint sprintRow) error {
	var allowed bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS(SELECT 1 FROM project_stages WHERE project_id=$1 AND end_result_agreed AND phase_id='import')
AND NOT EXISTS (SELECT 1 FROM sprints WHERE project_id=$1 AND number<$2 AND phase_id<>'done')`, sprint.ProjectID, sprint.Number).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return invalid("Agree the requirements and finish the previous import deliverables first.")
	}
	return nil
}

func importProblem(message string) error {
	return ownerError{code: codeFailedPrecondition, sentence: message}
}

// Each approved statement gets one team slot. The existing board and start_worker
// machinery can then enforce assignment, permissions and retries with no plan.
// Reopening the requirements cannot duplicate a slot or silently change a running job.
func prepareImportAssignments(ctx context.Context, tx *store.Tx, p project, stage stageRow) (string, error) {
	if stage.PhaseID == "handover" {
		return "", importProblem("This import is already complete.")
	}
	items, err := readStatements(ctx, tx, p.ID)
	if err != nil {
		return "", err
	}
	var numbers []int
	for n, item := range items {
		if !item.Removed && !item.Exclusion && !item.Pending && !item.Dropped {
			numbers = append(numbers, n)
		}
	}
	if len(numbers) == 0 || len(numbers) > maxStatementsPerWrite {
		return "", importProblem("An import needs between 1 and 128 deliverables.")
	}
	sort.Ints(numbers)
	proposal, err := importProposal(ctx, tx, p.ID)
	if err != nil {
		return "", err
	}
	rows, err := tx.Query(ctx, "SELECT number,id,name,goal,phase_id FROM sprints WHERE project_id=$1", p.ID)
	if err != nil {
		return "", err
	}
	type slot struct {
		Number                int
		ID, Name, Goal, Phase string
	}
	existing, err := pgx.CollectRows(rows, pgx.RowToStructByPos[slot])
	if err != nil {
		return "", err
	}
	slots := make(map[int]slot, len(existing))
	for _, old := range existing {
		item, exists := items[old.Number]
		if !exists || item.Removed || item.Exclusion || item.Pending || item.Dropped {
			return "", importProblem("A previously approved deliverable cannot be removed. Restore its requirement before continuing.")
		}
		if old.Phase != "queued" && item.Text != old.Goal {
			return "", importProblem("A started deliverable cannot be replaced. Add a separate requirement instead.")
		}
		slots[old.Number] = old
	}
	var summary strings.Builder
	summary.WriteString("Import deliverables in order (use the sprint_id for start_worker):")
	for _, n := range numbers {
		item := items[n]
		current, found := slots[n]
		name := current.Name
		if !found {
			name = importTaskTitle(proposal, n, item.Text)
			id, err := store.NewID()
			if err != nil {
				return "", err
			}
			current = slot{Number: n, ID: id, Phase: "queued"}
			_, err = tx.Exec(ctx, `INSERT INTO sprints
(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256,statements)
VALUES($1,$2,$3,$4,$5,$6,$7,'queued',$8,$9,$10,'',$11,$12)`,
				id, p.ID, p.RepositoryID, n, name, item.Text, int32(linkv1.SprintPriority_SPRINT_PRIORITY_NORMAL), int32(webv1.SprintLane_SPRINT_LANE_PLANNED), int64(n)*rankStep, []string{}, stage.Workflow, []int32{int32(n)})
			if err != nil {
				return "", err
			}
		} else if current.Goal != item.Text {
			// A lead may already have renamed the task with update_sprint.
			if _, err = tx.Exec(ctx, "UPDATE sprints SET goal=$2 WHERE id=$1", current.ID, item.Text); err != nil {
				return "", err
			}
		}
		if !found || current.Goal != item.Text {
			if err := recordSprint(tx, p, current.ID); err != nil {
				return "", err
			}
		}
		fmt.Fprintf(&summary, "\n%d. %s (%s, sprint_id=%s)", n, name, current.Phase, current.ID)
	}
	return summary.String(), nil
}
