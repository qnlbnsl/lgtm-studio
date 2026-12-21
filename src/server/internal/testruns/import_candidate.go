package testruns

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// StageImport never registers a definition or starts a run. A broken file
// takes precedence over preset detection and cannot authorize execution.
func StageImport(ctx context.Context, tx *store.Tx, project string, file *string, markers, parts []string, previous string) error {
	var candidate string
	if file != nil {
		if _, err := ParseDefinition(*file); err == nil {
			candidate = *file
		}
	} else if d, found, err := selectPreset(markers); err != nil {
		return err
	} else if found {
		candidate = d.Text
	}
	_, err := tx.Exec(ctx, `INSERT INTO import_options(project_id,parts,previous_source,test_definition,test_preset) VALUES($1,$2,$3,$4,$5)`, project, strings.Join(parts, ","), previous, candidate, file == nil)
	return err
}

// StageQuestion freezes the old settings at presentation, not at merge.
// An intervening edit must never be lost to a delayed import.
func StageQuestion(ctx context.Context, tx *store.Tx, project string) (string, string, error) {
	var def, repo, head string
	err := tx.QueryRow(ctx, `SELECT o.test_definition,p.repository_id,p.import_start_commit FROM projects p JOIN import_options o ON o.project_id=p.id WHERE p.id=$1 AND o.testing=''`, project).Scan(&def, &repo, &head)
	if err != nil {
		return "", "", err
	}
	if def == "" {
		return "", "", nil
	}
	current, _, err := readApproved(ctx, tx, repo)
	if err != nil {
		return "", "", err
	}
	if _, err = tx.Exec(ctx, "UPDATE import_options SET prior_definition=$2 WHERE project_id=$1", project, current.Text); err != nil {
		return "", "", err
	}
	d, err := ParseDefinition(def)
	if err != nil {
		return "", "", err
	}
	var suites []string
	for _, s := range d.Suites {
		suites = append(suites, s.Key+" ("+strings.Join(s.OS, ", ")+")")
	}
	detail := "Proposed settings\n" + def
	if current.Text == def {
		detail = "Already configured\n" + def
	} else if current.Text != "" {
		detail += "\nCurrent settings\n" + current.Text
	}
	return fmt.Sprintf("Source %.10s · %s", head, strings.Join(suites, ", ")), detail, nil
}

func importBaseline(ctx context.Context, tx *store.Tx, project, agent, machine string, req *link.RunTestsRequest) (approvedDefinition, string, error) {
	var def, head, run, extras string
	var preset bool
	err := tx.QueryRow(ctx, `SELECT o.test_definition,o.test_preset,coalesce(nullif(o.baseline_commit,''),p.import_start_commit),o.run_id,p.import_extras
 FROM import_options o JOIN projects p ON p.id=o.project_id
 JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id
 WHERE p.id=$1 AND a.id=$2 AND p.machine_id=$3 AND a.machine_id=$3 AND p.import_request_id IS NOT NULL
 AND o.testing='baseline' AND NOT p.archived AND NOT p.deleted AND NOT o.promoted AND NOT o.baseline_deferred FOR UPDATE OF o`, project, agent, machine).Scan(&def, &preset, &head, &run, &extras)
	fail := func(reason string) (approvedDefinition, string, error) {
		return approvedDefinition{}, "", refuse(link.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, reason)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fail("No import baseline was authorized. Keep the discovered test settings and continue the import.")
	}
	if err != nil {
		return approvedDefinition{}, "", err
	}
	if run != "" {
		return approvedDefinition{}, run, nil
	}
	s := req.Source
	if def == "" || s.GetWithChanges() || s.GetCommit() != head || !matchingBaseline(extras, req.Suites) || req.Scope != link.TestScope_TEST_SCOPE_ALL || (!preset && (s.Definition == nil || s.GetDefinition() != def)) || (preset && s.Definition != nil) {
		return fail("Use scope all on the clean baseline commit for this session with the exact settings and suite keys from read_import_extras. Do not substitute another revision.")
	}
	digest := sha256.Sum256([]byte(def))
	return approvedDefinition{Text: def, SHA256: digest[:]}, "", nil
}

// CheckImportSettings checks the integrated tree, including deletion of a
// previously selected file. A preset may never silently replace a file.
func CheckImportSettings(ctx context.Context, tx *store.Tx, project string, file *string, markers []string) (string, error) {
	var def, mode, run string
	var preset, deferred bool
	var failed string
	err := tx.QueryRow(ctx, "SELECT testing,test_definition,test_preset,run_id,failed_baseline_commit,baseline_deferred FROM import_options WHERE project_id=$1 AND testing IN ('configure','baseline')", project).Scan(&mode, &def, &preset, &run, &failed, &deferred)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	matches := file != nil && !preset && *file == def
	if preset && file == nil {
		v, ok, e := selectPreset(markers)
		if e != nil {
			return "", e
		}
		matches = ok && v.Text == def
	}
	if !matches {
		return "The selected test settings changed. Restore the reviewed settings before delivery.", nil
	}
	if mode == "baseline" && !deferred {
		if failed != "" && run == "" {
			return "The baseline source could not be prepared. Retry run_tests after recovery or use defer_import_baseline with commit " + failed + " to record it as not run.", nil
		}
		if run == "" {
			return "Start the selected baseline on the assigned commit with run_tests, scope all and the exact suite keys from read_import_extras.", nil
		}
		var finished bool
		if err := tx.QueryRow(ctx, "SELECT finished_at IS NOT NULL FROM test_runs WHERE id=$1 AND project_id=$2 AND definition=$3", run, project, def).Scan(&finished); err != nil {
			return "", err
		}
		if !finished {
			return "The baseline is running. Continue independent work until Studio returns its results.", nil
		}
	}
	return "", nil
}

// Merge only the chosen suite entries into the existing policy. Keep the
// raw entries because Suite omits some runner arguments, including Go flags.
func mergeImportSuites(old, candidate string, selected []string) (string, error) {
	type suite struct {
		Key string `json:"key"`
	}
	settings := map[string]json.RawMessage{}
	var previous, proposed []json.RawMessage
	if old != "" {
		if err := json.Unmarshal([]byte(old), &settings); err != nil {
			return "", err
		}
		if err := json.Unmarshal(settings["suites"], &previous); err != nil {
			return "", err
		}
	}
	var source map[string]json.RawMessage
	if err := json.Unmarshal([]byte(candidate), &source); err != nil {
		return "", err
	}
	if err := json.Unmarshal(source["suites"], &proposed); err != nil {
		return "", err
	}
	positions := map[string]int{}
	for i, raw := range previous {
		var s suite
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", err
		}
		positions[s.Key] = i
	}
	matched := 0
	for _, raw := range proposed {
		var s suite
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", err
		}
		if !slices.Contains(selected, s.Key) {
			continue
		}
		matched++
		if pos, ok := positions[s.Key]; ok {
			previous[pos] = raw
		} else {
			previous = append(previous, raw)
		}
	}
	if matched == 0 || matched != len(selected) {
		return "", errors.New("The selected import suites do not match the definition.")
	}
	if old == "" && matched == len(proposed) && len(source) == 1 {
		return candidate, nil
	}
	suites, err := json.Marshal(previous)
	if err != nil {
		return "", err
	}
	settings["suites"] = suites
	data, err := json.Marshal(settings)
	if err != nil {
		return "", err
	}
	// Two valid inputs together can exceed the suite or file size limit.
	_, err = ParseDefinition(string(data))
	return string(data), err
}

// PromoteImport is called only after confirmed delivery. Leave a newer
// repository decision alone and surface a changed definition for inspection.
func PromoteImport(ctx context.Context, tx *store.Tx, project string) error {
	var repo, def, old, raw string
	err := tx.QueryRow(ctx, `SELECT p.repository_id,o.test_definition,o.prior_definition,p.import_extras FROM import_options o JOIN projects p ON p.id=o.project_id WHERE p.id=$1 AND o.testing IN ('baseline','configure') AND NOT o.promoted FOR UPDATE`, project).Scan(&repo, &def, &old, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = ParseDefinition(def); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-test-runs:' || $1::text, 0))", repo); err != nil {
		return err
	}
	current, _, err := readApproved(ctx, tx, repo)
	if err != nil {
		return err
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		return err
	}
	// A separate, explicit whole-definition decision has no Extras filter.
	// A conflicting edit or an oversized union needs owner review in Tests.
	review := current.Text != def && current.Text != old
	if !review && extras != nil && current.Text != def {
		merged, mergeErr := mergeImportSuites(old, def, extras.Suites)
		if mergeErr != nil {
			review = true
		} else {
			def = merged
		}
	}
	if review {
		if _, err = proposeDefinition(ctx, tx, repo, "", def, current.SHA256); err != nil {
			return err
		}
	} else {
		digest := sha256.Sum256([]byte(def))
		if _, err = tx.Exec(ctx, `INSERT INTO test_definitions(repository_id,definition,sha256) VALUES($1,$2,$3)
  ON CONFLICT(repository_id) DO UPDATE SET definition=excluded.definition,sha256=excluded.sha256,approved_at=clock_timestamp()`, repo, def, digest[:]); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE test_proposals SET decision='approved',decided_at=clock_timestamp() WHERE repository_id=$1 AND sha256=$2 AND decision IS NULL AND error IS NULL`, repo, digest[:]); err != nil {
			return err
		}
		if err := refreshAdditions(ctx, tx, repo, def, ""); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, "UPDATE import_options SET promoted=true WHERE project_id=$1", project)
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: runsTopic, Key: repo, Change: store.Saved})
}

// Classify coverage independently of whether the product tests passed.
func baselineState(state string, items, passed, failed, skipped, limited int) string {
	if passed+failed+limited == 0 {
		return "not run"
	}
	if limited > 0 || items != passed+failed+skipped || state != "passed" && state != "failed" {
		return "partial"
	}
	return "executed"
}

func recordImportBaseline(ctx context.Context, tx *store.Tx, run string) error {
	var project string
	err := tx.QueryRow(ctx, "SELECT project_id FROM import_options WHERE run_id=$1 AND testing='baseline'", run).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	summary, _, err := baselineSummary(ctx, tx, run)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE import_discovery SET detail=detail || $2 WHERE project_id=$1 AND part='tests'`, project, "\n"+summary); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

func baselineSummary(ctx context.Context, tx *store.Tx, run string) (string, bool, error) {
	rows, err := tx.Query(ctx, `SELECT l.suite_key,l.os,l.state,l.items,
 count(r.item) FILTER (WHERE r.outcome=1), count(r.item) FILTER (WHERE r.outcome IN (2,6)),
 count(r.item) FILTER (WHERE r.outcome=3),count(r.item) FILTER (WHERE r.outcome IN (4,7))
 FROM test_legs l LEFT JOIN test_results r USING (run_id,suite_key,os)
 WHERE l.run_id=$1 GROUP BY l.suite_key,l.os,l.state,l.items,l.position ORDER BY l.position,l.os`, run)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	lines := []string{"Baseline · " + run}
	complete := true
	for rows.Next() {
		var suite, platform, state string
		var items, passed, failed, skipped, limited int
		if err := rows.Scan(&suite, &platform, &state, &items, &passed, &failed, &skipped, &limited); err != nil {
			return "", false, err
		}
		coverage := baselineState(state, items, passed, failed, skipped, limited)
		complete = complete && coverage == "executed"
		lines = append(lines, fmt.Sprintf("%s (%s) · %s · %s · %d listed, %d passed, %d failed, %d skipped, %d limited", suite, platform, coverage, strings.ReplaceAll(state, "_", " "), items, passed, failed, skipped, limited))
	}
	if len(lines) == 1 {
		return lines[0] + " · not run", false, rows.Err()
	}
	return strings.Join(lines, "\n"), complete, rows.Err()
}

// PendingBaseline keeps incomplete platforms eligible for a targeted import.
func PendingBaseline(ctx context.Context, tx *store.Tx, project string) (bool, error) {
	var run string
	var deferred bool
	if err := tx.QueryRow(ctx, "SELECT run_id,baseline_deferred FROM import_options WHERE project_id=$1", project).Scan(&run, &deferred); err != nil || run == "" {
		return deferred, err
	}
	_, complete, err := baselineSummary(ctx, tx, run)
	return !complete, err
}
