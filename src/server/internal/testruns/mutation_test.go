package testruns

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestMutationEdits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ lang, source string }{
		{"go", "package p\n//line other.go:800\nfunc f(a, b int) bool { _ = \"==\"; return a > b }"},
		{"typescript", "// !==\nconst str = '=='; const re = /[+-]/;\nconst f = (a: number, b: number) => a > b;"},
	} {
		edits := mutationEdits(tc.lang, []byte(tc.source))
		if len(edits) != 1 || edits[0] != (mutationEdit{strings.LastIndex(tc.source, ">"), 3, ">", "<="}) {
			t.Errorf("%s edits = %v", tc.lang, edits)
		}
	}
	text := []byte("export const f = () => " + strings.Repeat("1 + ", 500) + "1;")
	edits := mutationEdits("typescript", text)
	if len(edits) != mutationLimit || !slices.Equal(edits, mutationEdits("typescript", text)) {
		t.Fatalf("Unbounded or unstable edits %v", edits)
	}
}

func TestMutationRejectsBuildAndProcessFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ lang, item, output string }{
		{"go", "fixture [build failed]", "--- FAIL: [build failed] (0.02s)"},
		{"go", "fixture TestA", "--- FAIL: TestOther (0.01s)"},
		{"go", "fixture TestA", "fixture.go:4: syntax error"},
		{"typescript", "a.test.ts", "error TS2365: Operator '-' cannot be applied to types 'AssertionError' and 'number'."},
		{"typescript", "a.test.ts", "SyntaxError: ERR_ASSERTION"},
		{"typescript", "a.test.ts", "Error: Cannot find module"},
		{"typescript", "a.test.ts", "ERR_TEST_FAILURE"},
	} {
		if mutationAssertion(tc.lang, tc.item, tc.output) {
			t.Errorf("Accepted %q", tc.output)
		}
	}
	// A real string concatenation compiles. Swapping + for - does not.
	m := mutationFixtures()[0]
	m.files[m.path] = "package fixture\nfunc higher(a,b string) string {return a+b}\n"
	m.files["logic_test.go"] = "package fixture\nimport \"testing\"\nfunc TestHigher(t *testing.T) {if higher(\"a\",\"b\") != \"ab\" {t.Fail()}}\n"
	original := m.archive(t)
	m.execute(t, original, true)
	source := []byte(m.files[m.path])
	edits := mutationEdits("go", source)
	if len(edits) != 1 {
		t.Fatal(edits)
	}
	variant, err := mutationArchive(original, m.path, source, edits[0])
	if err != nil {
		t.Fatal(err)
	}
	output := m.execute(t, variant, false)
	if mutationAssertion(m.language, m.item, output) || !strings.Contains(output, "build failed") {
		t.Fatalf("Expected a compiler error, got %s", output)
	}
}

const mutationGoDefinition = `{"suites":[{"key":"unit","kind":"go","index":[
    {"paths":["logic.go"],"items":["fixture TestHigher"],"tests":["logic_test.go"]},
    {"paths":["other.go"],"items":["fixture TestOther"]}]}]}`
const mutationTSDefinition = `{"suites":[{"key":"unit","kind":"command","plugin":"typescript",
    "command":{"list":"echo check.test.mts","run":"node {item}"},
    "index":[{"paths":["logic.mts"],"items":["check.test.mts"]}]}]}`

type mutationFixture struct {
	language, definition, path, item string
	files                            map[string]string
	command                          []string
}

func mutationFixtures() []mutationFixture {
	return []mutationFixture{
		{"go", mutationGoDefinition, "logic.go", "fixture TestHigher", map[string]string{
			"go.mod":        "module fixture\n\ngo 1.23\n",
			"logic.go":      "package fixture\nfunc higher(a,b int) bool {return a > b}\n",
			"logic_test.go": "package fixture\nimport \"testing\"\nfunc TestHigher(t *testing.T) {if !higher(2,1) {t.Fatal(\"wrong order\")}}\n",
			"other.go":      "package fixture\nfunc other() bool {return true}\n",
		}, []string{"go", "test", "-count=1", "-v", "-run", "^TestHigher$"}},
		{"typescript", mutationTSDefinition, "logic.mts", "check.test.mts", map[string]string{
			"logic.mts":      "export const higher = (a: number, b: number) => a > b;\n",
			"check.test.mts": "import assert from 'node:assert/strict';\nimport {higher} from './logic.mts';\nassert.equal(higher(2,1), true);",
		}, []string{"node", "check.test.mts"}},
	}
}

func (m mutationFixture) archive(t *testing.T, extra ...*tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	compressed := gzip.NewWriter(&buf)
	writer := tar.NewWriter(compressed)
	for _, header := range extra {
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range m.files {
		if err := writer.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(text)), Mode: 0644}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Execute only the disposable sources in mutationFixtures, in a new directory.
// No package installation or network access is needed.
func (m mutationFixture) execute(t *testing.T, archive []byte, pass bool) string {
	t.Helper()
	files, err := archiveFiles(archive)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, source := range files {
		if name != m.path && string(source) != m.files[name] {
			t.Fatalf("Mutation changed %q", name)
		}
		if err := os.WriteFile(filepath.Join(dir, name), source, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := exec.LookPath(m.command[0]); err != nil {
		t.Skipf("%s is unavailable", m.command[0])
	}
	cmd := exec.CommandContext(t.Context(), m.command[0], m.command[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOENV=off", "GOFLAGS=", "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local", "NODE_OPTIONS=")
	output, err := cmd.CombinedOutput()
	if (err == nil) != pass {
		t.Fatalf("%v returned %v, expected pass=%v. Output %s", m.command, err, pass, output)
	}
	return string(output)
}

func TestMutationRealFixtures(t *testing.T) {
	t.Parallel()
	for _, m := range mutationFixtures() {
		t.Run(m.language, func(t *testing.T) {
			t.Parallel()
			archive := m.archive(t)
			files, err := archiveFiles(archive)
			if err != nil {
				t.Fatal(err)
			}
			def, err := ParseDefinition(m.definition)
			if err != nil {
				t.Fatal(err)
			}
			plan, reason := planMutations(def, []string{m.path}, files)
			if len(plan) != 1 || !slices.Equal(plan[0].selection.Suites["unit"], []string{m.item}) {
				t.Fatalf("Wrong plan %#v (%s)", plan, reason)
			}
			variant, err := mutationArchive(archive, m.path, files[m.path], plan[0].edit)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mutationArchive(archive, m.path, []byte("wrong"), plan[0].edit); !errors.Is(err, errSourceMismatch) {
				t.Fatalf("A mismatched source returned %v", err)
			}
			m.execute(t, archive, true)
			if output := m.execute(t, variant, false); !mutationAssertion(m.language, m.item, output) {
				t.Fatalf("Did not recognize assertion failure in %s", output)
			}
		})
	}
}

func TestMutationProofFromScheduledJobs(t *testing.T) {
	t.Parallel()
	for _, m := range mutationFixtures() {
		t.Run(m.language, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "test_mutation_"+m.language)
			runner := f.addMachine(t, "runner", "linux", "amd64", true)
			archive, tree := m.archive(t), strings.Repeat("c", 40)
			if _, err := f.upload(t, f.header(tree, archive), archive); err != nil {
				t.Fatal(err)
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				sum := sha256.Sum256([]byte(m.definition))
				_, err := tx.Exec(ctx, "INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, $3)", f.repository, m.definition, sum[:])
				return err
			})
			source := &linkv1.TestSource{TreeId: tree, ChangedPathsKnown: true, ChangedPaths: []string{m.path}}
			next := func() *linkv1.Command {
				t.Helper()
				if err := f.part.pass(t.Context()); err != nil {
					t.Fatal(err)
				}
				commands := f.commands.take(runner)
				if len(commands) != 1 {
					t.Fatalf("Expected one command, got %v", commands)
				}
				return commands[0]
			}
			for _, verdict := range []string{"passed", "failed", "inconclusive"} {
				listed := []string{m.item, "fixture TestOther"}
				runID := startPoolLeg(t, f, source, runner, listed)
				baseline := next().GetRunTestPart()
				if !slices.Equal(baseline.GetItems(), []string{m.item}) {
					t.Fatalf("Wrong baseline %v", baseline)
				}
				finishPoolPart(t, f, runner, baseline, 1)
				child := next().GetListTests()
				if child.GetRunId() == runID || child.GetTreeId() == tree || child.GetScope() != linkv1.TestScope_TEST_SCOPE_ALL {
					t.Fatalf("The mutation did not have a private job and source. Got %v", child)
				}
				var variant []byte
				err := f.part.SendTestSource(t.Context(), runner, child.GetJobId(), child.GetTreeId(), func(part *linkv1.GetTestSourceResponse) error {
					variant = append(variant, part.GetData()...)
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.part.GetTestRun(t.Context(), connect.NewRequest(&lgtmv1.GetTestRunRequest{RunId: child.GetRunId()})); connect.CodeOf(err) != connect.CodeNotFound {
					t.Fatalf("A synthetic run was visible: %v", err)
				}
				f.report(t, runner, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
					JobId: child.GetJobId(), Pages: 1, ItemCount: uint32(len(listed)), Items: listed,
				}}})
				part := next().GetRunTestPart()
				if !slices.Equal(part.GetItems(), []string{m.item}) || part.GetRunId() != child.GetRunId() {
					t.Fatalf("Wrong mutation items %v", part)
				}
				if verdict == "failed" {
					finishPoolPart(t, f, runner, part, 1)
				} else {
					output := "build failed"
					if verdict == "passed" {
						output = m.execute(t, variant, false)
					}
					f.report(t, runner, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
						JobId: part.GetJobId(), Results: []*linkv1.TestItemResult{{Item: m.item, Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED, Output: &output}},
					}}})
					f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
						JobId: part.GetJobId(), ResultCount: 1,
					}}})
				}
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					var state string
					var findings, caught []string
					var hash []byte
					err := tx.QueryRow(ctx, `SELECT proof_state, mutation_findings, caught_by, l.source_sha256
FROM test_property_ledger l JOIN test_runs r ON r.id = l.parent_id
WHERE l.parent_id = $1 AND mutation_run_id = $2 AND l.tree_id = $3`, runID, child.GetRunId(), tree).Scan(&state, &findings, &caught, &hash)
					if err != nil {
						return err
					}
					sum := sha256.Sum256([]byte(m.files[m.path]))
					if state != verdict || !bytes.Equal(hash, sum[:]) || (len(caught) == 1) != (verdict == "passed") || (len(findings) == 1) != (verdict != "passed") {
						t.Fatalf("Ledger for %s reported %q, %q, %q", verdict, state, findings, caught)
					}
					return nil
				})
			}
		})
	}
}

// The original assertion is held until every child finishes. All survivors
// remain in the findings, even when the same operator occurs on one line.
func TestMutationSiblingsResolveTogether(t *testing.T) {
	t.Parallel()
	m := mutationFixtures()[0]
	m.files[m.path] = "package fixture\nfunc higher(a,b int) bool {return a > b && a > 0}\n"
	f := newFixture(t, "test_mutation_siblings")
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	archive, tree := m.archive(t), strings.Repeat("d", 40)
	if _, err := f.upload(t, f.header(tree, archive), archive); err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, sha256(convert_to($2,'UTF8')))`, f.repository, m.definition)
		return err
	})
	source := &linkv1.TestSource{TreeId: tree, ChangedPathsKnown: true, ChangedPaths: []string{m.path}}
	runID := startPoolLeg(t, f, source, runner, []string{m.item})
	next := func() *linkv1.Command {
		t.Helper()
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		commands := f.commands.take(runner)
		if len(commands) != 1 || len(f.notices) != 0 {
			t.Fatalf("Got %v and %v", commands, f.notices)
		}
		return commands[0]
	}
	finishPoolPart(t, f, runner, next().GetRunTestPart(), 1)
	for i := range 3 {
		child := next().GetListTests()
		f.report(t, runner, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
			JobId: child.GetJobId(), Pages: 1, ItemCount: 1, Items: []string{m.item},
		}}})
		finishPoolPart(t, f, runner, next().GetRunTestPart(), 1)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var state string
			var findings []string
			err := tx.QueryRow(ctx, "SELECT mutation_state, mutation_findings FROM test_runs WHERE id = $1", runID).Scan(&state, &findings)
			if err != nil {
				return err
			}
			if i < 2 && state != "pending" || i == 2 && (state != "failed" || len(findings) != 3) {
				t.Fatalf("After mutation %d, got %s %q", i+1, state, findings)
			}
			return nil
		})
	}
	if err := f.part.pass(t.Context()); err != nil || len(f.notices) != 1 {
		t.Fatalf("Expected one notice after the final mutation, got %v and %v", f.notices, err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE test_definitions SET definition = $1, sha256 = sha256(convert_to($1, 'UTF8'))`, goDefinition); err != nil {
			return err
		}
		var stale int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM test_property_ledger WHERE parent_id = $1 AND proof_state = 'stale'`, runID).Scan(&stale)
		if err == nil && stale != 3 {
			t.Fatalf("Only %d ledger entries marked stale after a definition change", stale)
		}
		return err
	})
}
