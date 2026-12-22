package testrun

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestFileKindsListAndRunFiles(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		kind   string
		script string
		items  []string
	}{
		{
			"playwright", `#!/bin/sh
[ "$1" = test ] || exit 9
shift
if [ "$1" = --list ]; then
  printf '%s\n' '{"config":{"rootDir":"tests"},"suites":[{"file":"b[1].spec.ts"},{"file":"a.spec.ts"},{"file":"a.spec.ts"}]}' > "$PLAYWRIGHT_JSON_OUTPUT_FILE"
  echo 'A warning on standard error' >&2
  exit 0
fi
case "$1" in
  *'/tests/a\.spec\.ts$') exit 0 ;;
  *'/tests/b\[1\]\.spec\.ts$') echo 'failure from browser'; exit 1 ;;
esac
exit 9
`,
			[]string{"tests/a.spec.ts", "tests/b[1].spec.ts"},
		},
		{
			"pytest", `#!/bin/sh
if [ "$1" = --collect-only ]; then
  printf '%s\n' 'tests/test_b.py: 1' 'tests/test_a.py::test_one' 'tests/test_a.py::test_two' '3 tests collected in 0.01s'
  exit 0
fi
for path do :; done
case "$path" in
  */test_a.py) exit 0 ;;
  */test_b.py) echo 'failure from Python'; exit 1 ;;
esac
exit 9
`,
			[]string{"tests/test_a.py", "tests/test_b.py"},
		},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			t.Parallel()
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, tt.kind), []byte(tt.script), 0o755); err != nil {
				t.Fatal(err)
			}
			source := packSource(t, map[string]string{tt.items[0]: "", tt.items[1]: ""})
			rec := newRecorder()
			r := fixtureRunner(t, t.TempDir(), source, rec, func(o *Options) {
				o.Env = append([]string{"PATH=" + bin + ":" + os.Getenv("PATH")}, "LANG=C")
			})
			definition := definitionText(t, map[string]any{"key": "files", "kind": tt.kind})
			cmd, listID := listCommand(source, definition, "files")
			if got := r.Begin(cmd, 2); got != outcomeDone {
				t.Fatalf("Begin answered %v", got)
			}
			ended := rec.ended(t, listID, 5*time.Second)
			if ended.GetFault() != faultNone {
				t.Fatalf("listing ended with %v: %s", ended.GetFault(), ended.GetOutput())
			}
			listed, _ := rec.listed(listID)
			if !slices.Equal(listed, tt.items) {
				t.Fatalf("listed %q, want %q", listed, tt.items)
			}
			r.jobs.Wait()
			partID := newID()
			part := &linkv1.Command{Id: newID(), Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{
				RunId: cmd.GetListTests().GetRunId(), JobId: partID, SuiteKey: "files", Os: hostOS(),
				TreeId: source.tree, SourceBytes: uint64(len(source.data)), SourceSha256: source.digest,
				Definition: definition, Pages: 1, Items: tt.items,
			}}}
			if got := r.Begin(part, 2); got != outcomeDone {
				t.Fatalf("Begin answered %v", got)
			}
			ended = rec.ended(t, partID, 5*time.Second)
			if ended.GetFault() != faultNone || ended.GetResultCount() != 2 {
				t.Fatalf("part ended with %v and %d results: %s", ended.GetFault(), ended.GetResultCount(), ended.GetOutput())
			}
			results := rec.results(partID)
			if results[tt.items[0]].GetOutcome() != outcomePassed {
				t.Errorf("passing file: %v", results[tt.items[0]])
			}
			failed := results[tt.items[1]]
			if failed.GetOutcome() != outcomeFailed || !strings.Contains(failed.GetOutput(), "failure from") {
				t.Errorf("failing file: %v", failed)
			}
		})
	}
}
