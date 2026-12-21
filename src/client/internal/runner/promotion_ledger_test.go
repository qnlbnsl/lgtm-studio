//go:build linux || darwin

package runner

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
)

type ledgerFixture struct {
	t      *testing.T
	runner runnerFixture
	repo   *folders.Reserved
	state  string
}

func newLedgerFixture(t *testing.T) *ledgerFixture {
	t.Helper()
	f := &ledgerFixture{t: t, runner: runnerFixture{ctx: t.Context(), root: t.TempDir()}, state: t.TempDir()}
	path := f.runner.repo(t, "source")
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	f.repo = &folders.Reserved{Path: path, Dir: dir}
	f.write("tracked", "first\nold\nlast\n")
	f.write("unrelated", "owner\n")
	f.write(".gitignore", "ignored\n")
	f.runner.git(t, path, "add", ".")
	f.runner.git(t, path, "commit", "--quiet", "-m", "Initial")
	return f
}

func (f *ledgerFixture) write(name, text string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.repo.Path, name), []byte(text), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *ledgerFixture) start(agent string) *promotionLedger {
	f.t.Helper()
	opts := Options{StateDir: f.state}
	l, err := opts.startPromotionLedger(f.t.Context(), agent, f.repo)
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

func (f *ledgerFixture) read(agent string) ([]promotionEdit, error) {
	return promotionEdits(f.t.Context(), f.state, agent, f.repo.Path)
}

func (f *ledgerFixture) frames(l *promotionLedger, updates ...string) {
	f.t.Helper()
	opts := outputFixtureOptions(&outputEventRecorder{})
	opts.promotion = l
	opts.checkoutPath = f.repo.Path
	out := newACPTurnOutput(opts)
	for _, update := range updates {
		reader := bufio.NewReader(strings.NewReader(toolUpdateFrame(strings.ReplaceAll(update, "\n", ""))))
		if err := decodeACPFrame(out.readCtx, reader, outputSession, out.sink); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := out.finish(io.EOF); err != nil {
		f.t.Fatal(err)
	}
}

const ledgerEditStart = `"toolCallId":"id1","sessionUpdate":"tool_call","kind":"edit","status":"in_progress","title":"Edit",`
const ledgerEditFinish = `"toolCallId":"id1","sessionUpdate":"tool_call_update","status":"completed"`

func TestPromotionLedgerSeparateChatsAndRestart(t *testing.T) {
	t.Parallel()
	f := newLedgerFixture(t)
	f.write("unrelated", "owner change")
	a, b := f.start("a"), f.start("b")
	f.write("tracked", "first\nnew\nlast\n")
	f.write("other", "from b")
	f.write("unattributed", "not observed")
	f.frames(a, ledgerEditStart+`"rawInput":{"file_path":`+outputJSON(filepath.Join(f.repo.Path, "tracked"))+`,"old_string":"old","new_string":"new"}`, ledgerEditFinish)
	f.frames(b, ledgerEditStart+`"content":[{"type":"diff","path":"other","oldText":null,"newText":"from b"}]`, ledgerEditFinish)
	a = f.start("a")
	f.write("tracked", "first\nnext\nlast")
	f.frames(a, ledgerEditStart+`"content":[{"type":"diff","path":"tracked","oldText":"first\nnew\nlast\n","newText":"first\nnext\nlast"}]`, ledgerEditFinish)
	edits, err := f.read("a")
	if err != nil || len(edits) != 1 || edits[0].Path != "tracked" || string(edits[0].Before) != "first\nold\nlast\n" || string(edits[0].After) != "first\nnext\nlast" || edits[0].BeforeMode != 0600 || edits[0].AfterMode != 0600 {
		t.Fatalf("first chat after restart = %#v, %v", edits, err)
	}
	edits, err = f.read("b")
	if err != nil || len(edits) != 1 || edits[0].Path != "other" || edits[0].BeforeMode != 0 || edits[0].AfterMode != 0600 {
		t.Fatalf("second chat = %#v, %v", edits, err)
	}
	f.write("other", "from another writer")
	if checkPromotionSource(t.Context(), f.repo.Path, edits) == nil {
		t.Fatal("promotion accepted a later write")
	}
}

func TestPromotionLedgerRejectsAmbiguousOwnership(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, path, initial, actual, evidence string }{
		{"dirty tracked", "tracked", "owner", "new", `"rawInput":{"file_path":"tracked","content":"new"}`},
		{"dirty untracked", "mine", "owner", "new", `"rawInput":{"file_path":"mine","content":"new"}`},
		{"ignored", "ignored", "", "new", `"rawInput":{"file_path":"ignored","content":"new"}`},
		{"unverified old", "tracked", "", "new", `"content":[{"type":"diff","path":"tracked","oldText":"others","newText":"new"}]`},
		{"overlap", "tracked", "", "first\nnew\nother", `"rawInput":{"file_path":"tracked","old_string":"old","new_string":"new"}`},
		{"name alone", "tracked", "", "new", `"locations":[{"path":"tracked"}]`},
		{"outside", "tracked", "", "new", `"rawInput":{"file_path":"../tracked","content":"new"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLedgerFixture(t)
			if tc.initial != "" {
				f.write(tc.path, tc.initial)
			}
			l := f.start("agent")
			f.write(tc.path, tc.actual)
			f.frames(l, ledgerEditStart+tc.evidence, ledgerEditFinish)
			if edits, err := f.read("agent"); !errors.Is(err, errPromotionEvidence) || len(edits) != 0 {
				t.Fatalf("accepted uncertain ownership: %#v, %v", edits, err)
			}
			if tc.path == "tracked" {
				f.write("tracked", "first\nold\nlast\n")
				if edits, err := f.read("agent"); err != nil || len(edits) != 0 {
					t.Fatalf("restoring the file did not resolve the conflict: %#v, %v", edits, err)
				}
			}
		})
	}
}

func TestPromotionLedgerInterruptedAndMissingEvidence(t *testing.T) {
	t.Parallel()
	f := newLedgerFixture(t)
	if _, err := f.read("unknown"); err == nil {
		t.Fatal("missing ledger accepted")
	}
	l := f.start("agent")
	f.frames(l, ledgerEditStart+`"rawInput":{"file_path":"created","content":"new"}`)
	if _, err := f.read("agent"); err == nil {
		t.Fatal("promotion raced a pending write while the checkout was clean")
	}
	f.write("created", "new")
	if _, err := f.read("agent"); err == nil {
		t.Fatal("unconfirmed write accepted")
	}
	reopened, err := openPromotionLedger(f.state, "agent", f.repo)
	if err != nil || reopened.recoverInterrupted(t.Context()) || !reopened.unknown {
		t.Fatalf("recovered evidence on a dirty checkout: %v", err)
	}
	if err := os.WriteFile(l.path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.read("agent"); err == nil {
		t.Fatal("corrupt ledger accepted")
	}
}

func TestPromotionLedgerNoOwnershipFromTerminalOrFailedTool(t *testing.T) {
	t.Parallel()
	f := newLedgerFixture(t)
	l := f.start("agent")
	f.write("tracked", "new")
	f.frames(l, `"sessionUpdate":"tool_call","toolCallId":"shell","kind":"execute","title":"Run","status":"completed","rawOutput":"wrote tracked"`,
		ledgerEditStart+`"rawInput":{"file_path":"tracked","content":"new"}`, `"toolCallId":"id1","sessionUpdate":"tool_call_update","status":"failed"`)
	if edits, err := f.read("agent"); err != nil || len(edits) != 0 {
		t.Fatalf("attributed unproven edits: %#v, %v", edits, err)
	}
}

func TestPromotionLedgerStageOmitsRestoredAndCommittedFiles(t *testing.T) {
	t.Parallel()
	f := newLedgerFixture(t)
	l := f.start("agent")
	f.write("tracked", "restored later")
	f.write("committed", "committed later")
	f.write("pending", "still pending")
	f.frames(l, ledgerEditStart+`"content":[
		{"type":"diff","path":"tracked","oldText":"first\nold\nlast\n","newText":"restored later"},
		{"type":"diff","path":"committed","newText":"committed later"},
		{"type":"diff","path":"pending","newText":"still pending"}
	]`, ledgerEditFinish)
	f.write("tracked", "first\nold\nlast\n")
	f.runner.git(t, f.repo.Path, "add", "committed")
	f.runner.git(t, f.repo.Path, "commit", "--quiet", "-m", "Saved")
	record, err := f.read("agent")
	if err != nil {
		t.Fatal(err)
	}
	edits, err := pendingPromotionEdits(t.Context(), f.repo.Path, record)
	if err != nil || len(edits) != 1 || edits[0].Path != "pending" {
		t.Fatalf("stage = %#v, %v", edits, err)
	}
	if err := os.Remove(filepath.Join(f.repo.Path, "pending")); err != nil {
		t.Fatal(err)
	}
	all, err := f.read("agent")
	if err != nil || len(all) != 3 || all[1].Path != "pending" {
		t.Fatalf("cleanup replay lost staged record: %#v, %v", all, err)
	}
}

func TestPromotionLedgerTextReplacementAndDeletion(t *testing.T) {
	t.Parallel()
	f := newLedgerFixture(t)
	l := f.start("agent")
	// Simulate a native Write before its result and a deletion whose
	// adapter reports both sides after the file has disappeared.
	l.observe(t.Context(), toolFrame{id: "native", kind: "edit", start: true}, promotionFrame{
		input: []byte(`{"file_path":"added","content":"written"}`),
	})
	f.write("added", "written")
	l.observe(t.Context(), toolFrame{id: "native", status: "completed"}, promotionFrame{})
	if err := os.Remove(filepath.Join(f.repo.Path, "tracked")); err != nil {
		t.Fatal(err)
	}
	f.frames(l, `"sessionUpdate":"tool_call","kind":"delete","title":"Delete","toolCallId":"id1","status":"in_progress","content":[{"type":"diff","path":"tracked","oldText":"first\nold\nlast\n","newText":""}]`, ledgerEditFinish)
	edits, err := f.read("agent")
	if err != nil || len(edits) != 2 || edits[0].Path != "added" || string(edits[0].After) != "written" || edits[1].Path != "tracked" || edits[1].AfterMode != 0 {
		t.Fatalf("write and deletion = %#v, %v", edits, err)
	}
}

func TestPromotionLedgerRefusesParallelWriters(t *testing.T) {
	t.Parallel()
	f := newLedgerFixture(t)
	l := f.start("agent")
	start := ledgerEditStart + `"rawInput":{"file_path":"tracked","content":"parallel"}`
	f.write("tracked", "parallel")
	f.frames(l, start, strings.Replace(start, "id1", "id2", 1), ledgerEditFinish, strings.Replace(ledgerEditFinish, "id1", "id2", 1))
	if _, err := f.read("agent"); err == nil {
		t.Fatal("parallel changes were attributed to one call")
	}
}
