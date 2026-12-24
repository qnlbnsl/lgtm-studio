package linktest

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A separate runner lists the complete catalog. The server narrows the
// assigned items only for the changed run, using the owner's approved text.
func TestTestingPoolApprovedIndex(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	suite := f.suiteOf("indexed", nil, map[string]any{
		"env":     map[string]string{},
		"command": map[string]string{"list": "printf 'selected\\nneighbor\\n'", "run": "test -f logic.txt && echo {item}"},
		"index": []map[string]any{
			{"paths": []string{"logic.txt"}, "items": []string{"selected"}},
			{"paths": []string{"neighbor.txt"}, "items": []string{"neighbor"}},
		}})
	definition := f.commitSuites(t, suite)
	_, start, _ := f.lead(t, "Check the approved index", append(testingPropose(),
		nineWriteFile("logic.txt", "an uncommitted edit\n"),
		testingRun("indexed", map[string]any{"scope": "changed"}), nineWait("continue"),
		testingRun("full", nil)))
	f.approveFirst(t, start, definition)
	one := f.ended(t, f.runID(t, start, "indexed"))
	requireRunState(t, one, poolPassed)
	items := testingPoolResults(t, f, one.Run.Id)
	if len(items) != 1 || items[0].Item != "selected" || items[0].RunnerId != f.runner.id || !one.Run.WithChanges {
		t.Fatalf("Expected only the selected item on the test runner, got %v", items)
	}
	f.release(t, start, "continue")
	all := f.ended(t, f.runID(t, start, "full"))
	requireRunState(t, all, poolPassed)
	if items := testingPoolResults(t, f, all.Run.Id); len(items) != 2 || all.Run.TreeId != one.Run.TreeId {
		t.Fatalf("Expected both items for the same tree, got %v", items)
	}
}

// Run real TypeScript in a test-only runner's sandbox, including the server's
// isolated modified archive. Only the disposable agent supervisor receives the binary.
func TestTestingPoolTypeScriptProof(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil || exec.CommandContext(t.Context(), node, "-e", "process.exit(Number(process.versions.node.split('.')[0]) >= 24 ? 0 : 1)").Run() != nil {
		t.Skip("This fixture uses Node.js 24 or later for TypeScript.")
	}
	f := newTestingFixture(t)
	input, err := os.Open(node)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := os.OpenFile(filepath.Join(f.runner.opts.Getenv("HOME"), "bin", "node"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(output, input)
	if closeErr := output.Close(); err != nil || closeErr != nil {
		t.Fatalf("Could not install the fixture runtime: %v %v", err, closeErr)
	}
	// This document changes but Git leaves it out of the packed source.
	writeTestingPoolFile(t, f.checkout, ".gitattributes", "CHANGELOG.md export-ignore\n")
	const check = "import assert from 'node:assert/strict'; import {higher} from './logic.mts'; assert.equal(higher(2,1),true);"
	if err := os.WriteFile(filepath.Join(f.checkout, "check.test.mts"), []byte(check), 0600); err != nil {
		t.Fatal(err)
	}
	suite := f.suiteOf("script", nil, map[string]any{
		"env": map[string]string{}, "plugin": "typescript",
		"command": map[string]string{"list": "echo check.test.mts", "run": "node {item}"},
		"index":   []map[string]any{{"paths": []string{"logic.mts"}, "items": []string{"check.test.mts"}}},
	})
	definition := f.commitSuites(t, suite)
	_, start, _ := f.lead(t, "Prove the comparison", append(testingPropose(),
		nineWriteFile("CHANGELOG.md", "Check the comparison.\n"),
		nineWriteFile("logic.mts", "export const higher = (a: number, b: number) => a > b;\n"),
		testingRun("proof", map[string]any{"scope": "changed"})))
	f.approveFirst(t, start, definition)
	id := f.runID(t, start, "proof")
	result := f.waitRun(t, id, "the mutation verdict", func(run *webv1.TestRun) bool {
		return testingEnded(run) && !strings.Contains(run.ProofStatus, "pending")
	})
	requireRunState(t, result, poolPassed)
	if !strings.Contains(result.Run.ProofStatus, "caught every planted change") {
		t.Fatal(result.Run.ProofStatus)
	}
	var caught int
	if err := f.db.QueryRow(t.Context(), `SELECT count(*) FROM test_mutations m
JOIN test_results r ON r.run_id=m.run_id
WHERE m.parent_id=$1 AND m.state='caught' AND r.machine_id=$2 AND r.item='check.test.mts'`, id, f.runner.id).Scan(&caught); err != nil || caught != 1 {
		t.Fatalf("Expected the test runner to catch one edit, got %d (%v)", caught, err)
	}
}
