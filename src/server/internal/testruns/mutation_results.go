package testruns

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

// A command's exit status cannot distinguish an assertion from a compiler or
// setup error. Require positive evidence that a test actually failed. Unknown
// reporters and truncated diagnostics are inconclusive, never a catch.
var (
	typeScriptAssertion    = regexp.MustCompile(`\b(AssertionError|ERR_ASSERTION)\b|expect\([^\n]*\)\.(?:not\.)?to[A-Z]`)
	typeScriptCompileError = regexp.MustCompile(`(?i)\b(?:SyntaxError|TSError|TransformError|TS[0-9]{4,5}|ERR_INVALID_TYPESCRIPT_SYNTAX|ERR_UNKNOWN_FILE_EXTENSION)\b|failed to compile|build failed`)
)

func mutationAssertion(plugin, item, output string) bool {
	switch plugin {
	case "go":
		_, name, ok := strings.Cut(item, " ")
		if !ok || name == "[build failed]" || strings.Contains(output, "[build failed]") {
			return false
		}
		for line := range strings.SplitSeq(output, "\n") {
			if strings.HasPrefix(line, "--- FAIL: "+name+" (") {
				return true
			}
		}
	case "typescript":
		return !typeScriptCompileError.MatchString(output) && typeScriptAssertion.MatchString(output)
	}
	return false
}

// Match the exact selected test on the same operating system in the original
// run. Missing items, skips, timeouts and runner failures prove nothing.
func mutationVerdict(ctx context.Context, tx *store.Tx, parent, id, outcome string, selection testdefinition.Selection, def Definition) (string, []string, error) {
	if outcome != legPassed && outcome != legFailed {
		return "inconclusive", nil, nil
	}
	type itemKey struct{ suite, os, item string }
	want := map[itemKey]string{}
	for _, s := range def.Suites {
		for _, os := range s.OS {
			for _, item := range selection.Suites[s.Key] {
				want[itemKey{s.Key, os, item}] = s.Plugin
			}
		}
	}
	rows, err := tx.Query(ctx, `
SELECT r.suite_key, r.os, r.item, r.outcome, coalesce(r.output, ''), coalesce(b.outcome, 0),
       p.accepted_failures <> '[]'
FROM test_results r JOIN test_runs p ON p.id=$2 LEFT JOIN test_results b ON b.run_id = $2 AND (b.suite_key, b.os, b.item) = (r.suite_key, r.os, r.item)
WHERE r.run_id = $1 ORDER BY r.suite_key, r.os, r.item`, id, parent)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var caught []string
	valid := len(want) != 0
	for rows.Next() {
		var key itemKey
		var actual, original int32
		var accepted bool
		var output string
		if err := rows.Scan(&key.suite, &key.os, &key.item, &actual, &output, &original, &accepted); err != nil {
			return "", nil, err
		}
		plugin := want[key]
		delete(want, key)
		// A known failure cannot catch the edit. Its recurrence must not
		// hide a newly failing assertion in a different selected test.
		if accepted && plugin != "" && original == int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED) &&
			actual == original && mutationAssertion(plugin, key.item, output) {
			continue
		}
		if plugin == "" || original != int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED) {
			valid = false
			continue
		}
		switch linkv1.TestItemOutcome(actual) {
		case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED:
		case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED:
			if mutationAssertion(plugin, key.item, output) {
				caught = append(caught, key.suite+" "+key.os+" "+key.item)
			} else {
				valid = false
			}
		default:
			valid = false
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	if valid && len(want) == 0 {
		if len(caught) != 0 && outcome == legFailed {
			return "caught", caught, nil
		}
		if len(caught) == 0 && outcome == legPassed {
			return "survived", nil, nil
		}
	}
	return "inconclusive", nil, nil
}

func finishMutation(ctx context.Context, tx *store.Tx, id, outcome string) error {
	var parent, repository, text string
	var selected testdefinition.Selection
	err := tx.QueryRow(ctx, `
SELECT p.id, p.repository_id, p.definition, c.selection
FROM test_mutations m JOIN test_runs p ON p.id = m.parent_id JOIN test_runs c ON c.id = m.run_id
WHERE m.run_id = $1 FOR UPDATE OF p`, id).Scan(&parent, &repository, &text, &selected)
	if err != nil {
		return err
	}
	def, err := ParseDefinition(text)
	if err != nil {
		return err
	}
	state, caught, err := mutationVerdict(ctx, tx, parent, id, outcome, selected, def)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE test_mutations SET state = $2, caught_by = $3 WHERE run_id = $1`, id, state, nonNil(caught)); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
SELECT source_path, line_number, byte_offset, original, replacement, state
FROM test_mutations WHERE parent_id = $1 ORDER BY source_path, byte_offset`, parent)
	if err != nil {
		return err
	}
	defer rows.Close()
	verdict := "passed"
	var findings []string
	for rows.Next() {
		var name, from, to, result string
		var line, offset int
		if err := rows.Scan(&name, &line, &offset, &from, &to, &result); err != nil {
			return err
		}
		switch result {
		case "pending":
			return nil
		case "survived":
			verdict = "failed"
			findings = append(findings, fmt.Sprintf("No test caught the change from %q to %q at %s:%d (byte %d).", from, to, name, line, offset))
		case "inconclusive":
			if verdict != "failed" {
				verdict = "inconclusive"
			}
			findings = append(findings, fmt.Sprintf("The change from %q to %q at %s:%d (byte %d) produced no reliable test result.", from, to, name, line, offset))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// The server stopped the proof with a reason. A change that no test caught stays the more useful answer.
	var stopped string
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(c.selection_error), '') FROM test_mutations m JOIN test_runs c ON c.id = m.run_id WHERE m.parent_id = $1 AND c.state = 'stopped'", parent).Scan(&stopped); err != nil {
		return err
	}
	if stopped != "" && verdict != "failed" {
		verdict, findings = "unavailable", []string{stopped}
	}
	if err := saveMutationState(ctx, tx, parent, verdict, findings); err != nil {
		return err
	}
	return recordRun(tx, repository, parent)
}
