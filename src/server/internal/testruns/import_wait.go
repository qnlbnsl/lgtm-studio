package testruns

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The caller holds the repository test lock. A refusal of this kind commits
// the proposal and the wait together through CallTool.
func waitForImportTests(ctx context.Context, tx *store.Tx, repo, project, text string) error {
	var id string
	var decision, problem *string
	err := tx.QueryRow(ctx, `SELECT id, decision, error FROM test_proposals
 WHERE repository_id=$1 AND definition=$2 FOR UPDATE`, repo, text).Scan(&id, &decision, &problem)
	if err != nil {
		return err
	}
	var previous string
	err = tx.QueryRow(ctx, "SELECT proposal_id FROM test_import_waits WHERE project_id=$1", project).Scan(&previous)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if previous != "" && previous != id {
		if err := tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: previous, Change: store.Saved}); err != nil {
			return err
		}
	}
	if decision != nil || problem != nil {
		if _, err = tx.Exec(ctx, "DELETE FROM test_import_waits WHERE project_id=$1", project); err != nil {
			return err
		}
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION, "No tests ran. The checkout's .lgtm/tests.json is invalid, rejected or no longer approved. Report the blocker to the import lead. Do not substitute a preset, retry unchanged or request approval through chat.")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO test_import_waits(project_id,proposal_id) VALUES ($1,$2)
 ON CONFLICT (project_id) DO UPDATE SET proposal_id=excluded.proposal_id`, project, id); err != nil {
		return err
	}
	if err = tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: id, Change: store.Saved}); err != nil {
		return err
	}
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION, "No tests ran. Studio is waiting for the owner's decision on the exact .lgtm/tests.json proposal in the import chat or Tests. Studio will notify the import lead. Do not ask another question, retry, substitute a preset or submit for review while waiting.")
}

// Delivery and consumption of the wait share a transaction. SendNotice keeps
// the message for a disconnected lead, including across a server restart.
func (p *Part) deliverImportDecisions(ctx context.Context) error {
	if p.notice == nil {
		return nil
	}
	type target struct{ Project, Proposal, Machine, Lead string }
	var pending []target
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT w.project_id,w.proposal_id,a.machine_id,a.id
   FROM test_import_waits w JOIN test_proposals t ON t.id=w.proposal_id
   JOIN projects p ON p.id=w.project_id AND p.repository_id=t.repository_id
   JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id
   WHERE t.decision IS NOT NULL AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted
   ORDER BY w.project_id LIMIT 100`)
		if err != nil {
			return err
		}
		pending, err = pgx.CollectRows(rows, pgx.RowToStructByPos[target])
		return err
	})
	if err != nil {
		return err
	}
	for _, v := range pending {
		if err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := p.registry.Lock(ctx, tx, v.Machine); err != nil {
				if errors.Is(err, machines.ErrNoMachine) {
					return nil
				}
				return err
			}
			var decision string
			var current bool
			var digest []byte
			err := tx.QueryRow(ctx, `SELECT t.decision,t.sha256,EXISTS (SELECT 1 FROM test_definitions d WHERE d.repository_id=t.repository_id AND d.sha256=t.sha256)
    FROM test_import_waits w JOIN test_proposals t ON t.id=w.proposal_id
    JOIN projects p ON p.id=w.project_id AND p.repository_id=t.repository_id
    WHERE w.project_id=$1 AND w.proposal_id=$2 AND p.lead_agent_id=$3 AND p.import_request_id IS NOT NULL
    AND NOT p.archived AND NOT p.deleted AND t.decision IS NOT NULL FOR UPDATE OF w`, v.Project, v.Proposal, v.Lead).Scan(&decision, &digest, &current)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			message := fmt.Sprintf("Studio verified the owner's decision for .lgtm/tests.json (SHA-256 %x). ", digest)
			if decision == "approved" && current {
				message += "The file is approved. Resume the blocked import deliverable now. Have the responsible team run the configured suites through run_tests on the current checkout and verify the resulting evidence. Do not repeat a run that is already in progress or ask for approval again."
			} else {
				message += "The file was rejected or superseded. Do not run it, retry unchanged or claim verification. Report the blocker and continue independent work."
			}
			if err := p.notice(ctx, tx, v.Machine, v.Lead, message); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "DELETE FROM test_import_waits WHERE project_id=$1 AND proposal_id=$2", v.Project, v.Proposal)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}
