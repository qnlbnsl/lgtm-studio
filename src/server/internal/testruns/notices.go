package testruns

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// accountLimit is the most bytes of a notice or of the account of read_test_run.
const accountLimit = 32 << 10

// listedFailures is the most failed results that an account names.
const listedFailures = 20

// outputExcerpt is the most bytes of one result's output in an account.
const outputExcerpt = 2 << 10

// RunPending reports whether a run started by one of the agents still owes it a result. A run whose jobs
// are all on machines that are away owes none. A job without a machine ends by itself when none connects.
func RunPending(ctx context.Context, tx *store.Tx, agentIDs, away []string) (bool, error) {
	var pending bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM test_runs r
 WHERE agent_id=ANY($1) AND (notice_pending OR `+pendingComparison+` OR finished_at IS NULL AND (
  NOT EXISTS (SELECT 1 FROM test_jobs j WHERE j.run_id=r.id AND j.state IN ('queued','sent'))
  OR EXISTS (SELECT 1 FROM test_jobs j WHERE j.run_id=r.id AND j.state IN ('queued','sent') AND NOT coalesce(j.machine_id,'')=ANY($2)))))`,
		agentIDs, append([]string{}, away...)).Scan(&pending)
	return pending, err
}

// deliverNotices sends the end of each finished run to the agent that made it, one write for each
// run, with the lock of the agent's machine. Without a delivery installed, the notices wait.
func (p *Part) deliverNotices(ctx context.Context) error {
	if p.notice == nil {
		return nil
	}
	// Give a failed list a short window for its final, screened output.
	// A disconnected runner must not hold the notification indefinitely.
	type pending struct{ ID, AgentID, MachineID string }
	var notices []pending
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT id, agent_id, agent_machine_id FROM test_runs r
WHERE notice_pending AND mutation_state <> 'pending'
  AND NOT EXISTS (SELECT 1 FROM test_jobs j WHERE j.run_id=r.id AND j.kind='list'
     AND j.state='errored' AND j.wall_ms IS NULL AND j.ended_at > $1)
ORDER BY finished_at, id LIMIT 100`, time.Now().Add(-2*time.Second))
		if err != nil {
			return err
		}
		notices, err = pgx.CollectRows(rows, pgx.RowToStructByPos[pending])
		return err
	})
	if err != nil {
		return err
	}
	for _, notice := range notices {
		err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := p.registry.Lock(ctx, tx, notice.MachineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
				return err
			} else if err == nil {
				var still, limited bool
				var problem string
				if err := tx.QueryRow(ctx, `SELECT notice_pending,comparison_limited,comparison_problem FROM test_runs WHERE id = $1 FOR UPDATE`, notice.ID).Scan(&still, &limited, &problem); err != nil || !still {
					return err
				}
				text, err := runAccount(ctx, tx, notice.ID, true)
				if err != nil {
					return err
				}
				if err := p.notice(ctx, tx, notice.MachineID, notice.AgentID, text); err != nil {
					return err
				}
				if limited {
					var lead string
					if err := tx.QueryRow(ctx, `SELECT coalesce(a.started_by_agent_id,p.lead_agent_id,'')
 FROM agents a JOIN projects p ON p.id=a.project_id WHERE a.id=$1`, notice.AgentID).Scan(&lead); err != nil && !errors.Is(err, pgx.ErrNoRows) {
						return err
					}
					if lead != "" && lead != notice.AgentID {
						if err := p.notice(ctx, tx, notice.MachineID, lead, "Test run "+notice.ID+": "+problem); err != nil {
							return err
						}
					}
				}
			}
			_, err := tx.Exec(ctx, `UPDATE test_runs SET notice_pending = false WHERE id = $1`, notice.ID)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// runAccount writes the account of a run that an agent reads: its outcome, each leg, the unmet
// needs, and the first failed results with an excerpt of their output. It is at most 32 KiB.
func runAccount(ctx context.Context, q machines.Querier, runID string, notice bool) (string, error) {
	runs, err := readRuns(ctx, q, runFilter{runID: runID, limit: 1})
	if err != nil {
		return "", err
	}
	if len(runs) == 0 {
		return "", errNoRun
	}
	run := runs[0]
	var b strings.Builder
	if notice {
		fmt.Fprintf(&b, "Test run %s ended: %s.\n", run.GetId(), stateWord(run.GetState().String(), "TEST_RUN_STATE_"))
	} else {
		fmt.Fprintf(&b, "Test run %s is %s.\n", run.GetId(), stateWord(run.GetState().String(), "TEST_RUN_STATE_"))
	}
	if run.GetItemsFailed() > 0 && run.GetFinishedAt() != nil {
		if err := writeComparison(ctx, q, &b, runID); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "For all recorded failures and their saved output, call read_test_run with run_id %s%s0 and follow each next page.\n", runID, failurePageMarker)
	}
	fmt.Fprintf(&b, "Items: %d, done %d, failed %d. Test time %d ms.", run.GetItems(), run.GetItemsDone(), run.GetItemsFailed(), run.GetTestMilliseconds())
	if run.GetFinishedAt() != nil {
		fmt.Fprintf(&b, " Wall time %d ms.", run.GetWallMilliseconds())
	}
	b.WriteByte('\n')
	if proof := run.GetProofStatus(); proof != "" {
		b.WriteString(proof + "\n")
	}
	if sentence, ok := runFailureSentences[run.GetFailure()]; ok {
		b.WriteString(sentence + "\n")
	}
	if run.GetDefinitionDiffers() {
		var preset *bool
		if err := q.QueryRow(ctx, "SELECT used_preset FROM test_runs WHERE id=$1", runID).Scan(&preset); err != nil {
			return "", err
		}
		switch {
		case preset == nil:
			b.WriteString("This earlier run used a different test definition than the checkout. Its source was not recorded.\n")
		case *preset:
			b.WriteString("No test definition was approved. This run used a built-in preset instead of the checkout's .lgtm/tests.json.\n")
		default:
			b.WriteString("This run used an approved test definition that differs from the checkout's .lgtm/tests.json.\n")
		}
	}
	for _, leg := range run.GetLegs() {
		fmt.Fprintf(&b, "Leg %s on %s: %s, %d items, %d failed.", leg.GetSuiteKey(), leg.GetOs(),
			stateWord(leg.GetState().String(), "TEST_LEG_STATE_"), leg.GetItems(), leg.GetItemsFailed())
		if leg.SetupError != "" {
			fmt.Fprintf(&b, " Runner diagnostic: %s", leg.SetupError)
		}
		if len(leg.GetUnmet()) > 0 {
			var needs []string
			for _, need := range leg.GetUnmet() {
				needs = append(needs, stateWord(need.GetKind().String(), "TEST_NEED_KIND_")+" "+need.GetValue())
			}
			fmt.Fprintf(&b, " No machine meets: %s.", strings.Join(needs, ", "))
		}
		b.WriteString("\n")
	}
	failed, err := readResults(ctx, q, runID, "outcome = ANY($2)", "suite_key, os, item", listedFailures, 0)
	if err != nil {
		return "", err
	}
	for _, result := range failed {
		fmt.Fprintf(&b, "\n%s on %s: %s %s in %d ms.\n", result.GetSuiteKey(), result.GetOs(), result.GetItem(),
			stateWord(result.GetOutcome().String(), "TEST_RESULT_OUTCOME_"), result.GetDurationMilliseconds())
		if output := result.GetOutput(); output != "" {
			b.WriteString(outputTail(output))
			b.WriteString("\n")
		}
	}
	if run.GetItemsFailed() > listedFailures {
		fmt.Fprintf(&b, "\n%d more items failed.\n", run.GetItemsFailed()-listedFailures)
	}
	// The tests over budget and the ten slowest tests (rule 49), as GetTestRun reads them.
	for _, list := range []struct{ title, where string }{
		{"Over budget", "duration_ms > budget_ms"}, {"Slowest", "true"},
	} {
		results, err := readResults(ctx, q, runID, list.where, "duration_ms DESC, item", 10, 0)
		if err != nil {
			return "", err
		}
		if len(results) > 0 {
			fmt.Fprintf(&b, "\n%s:\n", list.title)
		}
		for _, result := range results {
			fmt.Fprintf(&b, "%s on %s: %s in %d ms.\n", result.GetSuiteKey(), result.GetOs(), result.GetItem(), result.GetDurationMilliseconds())
		}
	}
	return clip(b.String(), accountLimit), nil
}

// stateWord turns an enumeration name into a lowercase word, such as over budget.
func stateWord(name, prefix string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(name, prefix)), "_", " ")
}

// clip shortens a text to at most limit bytes on a rune boundary.
func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func outputTail(output string) string {
	start := max(0, len(output)-outputExcerpt)
	for start < len(output) && !utf8.RuneStart(output[start]) {
		start++
	}
	return output[start:]
}

// Failure pages reuse the run reference so existing runners can follow them.
// Only finished runs have stable result ordering. Each read checks repository
// access in ReadTestRun before resolving the reference.
const failurePageMarker = "#failures-"

func failurePage(ctx context.Context, q machines.Querier, runID string, offset int) (string, error) {
	rows, err := readResults(ctx, q, runID, "outcome = ANY($2) AND EXISTS (SELECT 1 FROM test_runs tr WHERE tr.id=r.run_id AND tr.finished_at IS NOT NULL)", "r.suite_key, r.os, r.item", listedFailures+1, offset)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Test run %s. Recorded failures beginning at %d.\n", runID, offset+1)
	for i, item := range rows {
		line := fmt.Sprintf("\n%d. %s on %s: %s %s in %d ms.\n%s\n", offset+i+1, item.GetSuiteKey(), item.GetOs(), item.GetItem(), stateWord(item.GetOutcome().String(), "TEST_ITEM_OUTCOME_"), item.GetDurationMilliseconds(), item.GetOutput())
		// One screened result fits within the account limit. Keep room for
		// the next reference and never split a result across two pages.
		if i == listedFailures || b.Len()+len(line) > accountLimit-200 {
			fmt.Fprintf(&b, "\nNext page: call read_test_run with run_id %s%s%d\n", runID, failurePageMarker, offset+i)
			return b.String(), nil
		}
		b.WriteString(line)
	}
	b.WriteString("\nEnd of recorded failures.\n")
	return b.String(), nil
}

// Give the builder the base identifiers even while the comparison is pending.
func writeComparison(ctx context.Context, q machines.Querier, b *strings.Builder, id string) error {
	var problem string
	if err := q.QueryRow(ctx, "SELECT comparison_problem FROM test_runs WHERE id=$1", id).Scan(&problem); err != nil {
		return err
	}
	rows, err := q.Query(ctx, `SELECT c.suite_key,r.base_commit,b.id,b.state,r.accepted_failures<>'[]'
 FROM test_run_comparisons c JOIN test_runs r ON r.id=c.run_id JOIN test_runs b ON b.id=c.base_run_id
 WHERE r.id=$1 ORDER BY c.suite_key`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var accepted, any, pending bool
	for rows.Next() {
		var key, base, run, state string
		if err := rows.Scan(&key, &base, &run, &state, &accepted); err != nil {
			return err
		}
		fmt.Fprintf(b, "Base comparison for %s at %s uses run %s (%s).\n", key, base, run, strings.ReplaceAll(state, "_", " "))
		any = true
		pending = pending || state == runQueued || state == runRunning
	}
	switch {
	case accepted:
		b.WriteString("Studio verified that every current failure also failed on the base. The other completion checks still apply.\n")
	case problem != "":
		b.WriteString(problem + "\n")
	case pending:
		b.WriteString("The comparison is pending. Studio is checking the failures below against the base. Wait for the result before finishing.\n")
	case any:
		b.WriteString("Studio could not verify the failures because the run was incomplete or included unsupported results.\n")
	}
	return rows.Err()
}
