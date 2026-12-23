package testrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

func testSandboxProgram(t *testing.T) string {
	t.Helper()
	program, ok := sandbox.Choose(os.Getenv("LGTM_TEST_BUBBLEWRAP"))
	if !ok {
		t.Skip("The system sandbox is unavailable. On Linux, LGTM_TEST_BUBBLEWRAP can name a pinned copy.")
	}
	return program
}

func TestCIIsolation(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	source := packSource(t, map[string]string{"check.sh": `#!/bin/sh
set -eu
for file in "$CLIENT" "$OTHER" "$OUTSIDE"; do
    if cat "$file" 2>/dev/null || (echo changed > "$file") 2>/dev/null; then exit 2; fi
done
test "$WORD" = 'two words'
test -z "${LGTM_TEST_ENV_0+x}"
case "$1" in
prepare)
    touch "$HOME/home" "$TMPDIR/temp" ./prepared
    mkdir -p "$GOCACHE"
    touch "$GOCACHE/built"
    mkdir -p "$GOMODCACHE/module"
    touch "$GOMODCACHE/module/file"
    chmod 0555 "$GOMODCACHE/module"
    ;;
list|run)
    test -f "$HOME/home"
    test -f "$TMPDIR/temp"
    test -f ./prepared
    test -f "$GOCACHE/built"
    echo test
    ;;
esac
`})
	rec := newRecorder()
	r := newTestRunner(t, state, source, rec, nil)
	env := map[string]string{
		"CLIENT":  filepath.Join(state, "client"),
		"OTHER":   filepath.Join(state, "tests", "parts", newID(), "private"),
		"OUTSIDE": filepath.Join(t.TempDir(), "host"),
	}
	for _, path := range env {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("unchanged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env["WORD"] = "two words"
	definition := definitionText(t, map[string]any{
		"key": "private", "kind": "command", "env": env,
		"prepare": []string{"./check.sh prepare"},
		"command": map[string]string{"list": "./check.sh list", "run": "./check.sh run {item}"},
	})
	list, _ := listCommand(source, definition, "private")
	if r.Begin(list, 1) != outcomeDone {
		t.Fatal("The list was refused.")
	}
	part := runListed(t, r, rec, list, 1)
	ended := rec.ended(t, part, 20*time.Second)
	if ended.GetFault() != faultNone {
		t.Fatalf("Job failed: %v %s", ended.GetFault(), ended.GetOutput())
	}
	if item := rec.results(part)["test"]; item.GetOutcome() != outcomePassed {
		t.Fatalf("Unexpected item result: %v", item)
	}
	if _, err := os.Stat(r.folder("parts", list.GetListTests().GetJobId())); !errors.Is(err, os.ErrNotExist) {
		t.Error("The job left its read-only module cache behind.")
	}
	for _, key := range []string{"CLIENT", "OTHER", "OUTSIDE"} {
		if data, err := os.ReadFile(env[key]); err != nil || string(data) != "unchanged" {
			t.Errorf("The job changed %s: %v", key, err)
		}
	}
}

func TestCIIsolationRequired(t *testing.T) {
	t.Parallel()
	source := packSource(t, map[string]string{"x": ""})
	rec := newRecorder()
	r := testRunner(t, t.TempDir(), source, rec, nil)
	r.opts.SandboxProgram = func(context.Context) (string, error) { return "", sandbox.ErrMissing }
	def := definitionText(t, map[string]any{"key": "private", "kind": "command", "prepare": []string{"exit 1"}, "command": map[string]string{"whole": "true"}})
	list, id := listCommand(source, def, "private")
	if r.Begin(list, 1) != outcomeDone {
		t.Fatal("The list was refused.")
	}
	if ended := rec.ended(t, id, 20*time.Second); ended.GetFault() != faultPrepare || !strings.Contains(ended.GetOutput(), sandbox.ErrMissing.Error()) {
		t.Fatalf("Expected a missing sandbox error before prepare: %v", ended)
	}
}

func TestJobFolderMustBeNew(t *testing.T) {
	t.Parallel()
	if _, err := newPartFolders(t.TempDir()); !errors.Is(err, os.ErrExist) {
		t.Fatalf("A job could reuse an existing folder: %v", err)
	}
}

func TestCIIsolationTools(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	folders, err := newPartFolders(filepath.Join(state, "tests", "parts", newID()))
	if err != nil {
		t.Fatal(err)
	}
	program := testSandboxProgram(t)
	opts := Options{
		SandboxProgram: func(context.Context) (string, error) { return program, nil },
		StateDir:       state, Env: testEnv(t), SystemEnv: append(testEnv(t), "HOME="+os.Getenv("HOME")),
	}
	wrap, err := jobSandbox(t.Context(), opts, folders, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	launch := launcher{wrap: wrap}
	env := partEnvironment(opts.Env, folders, &Suite{})
	for _, tool := range toolProbes {
		switch tool.name {
		case "go", "node", "pnpm", "git", "python3":
		default:
			continue
		}
		path := lookPath(tool.program, opts.Env)
		if path == "" || probeVersion(t.Context(), path, tool.args, opts.SystemEnv) == "" {
			continue
		}
		t.Run(tool.name, func(t *testing.T) {
			// Serial. The cases share the parent fixture (env, folders).
			result := launch.run(t.Context(), process{argv: append([]string{tool.program}, tool.args...), dir: folders.source, env: env, limit: 30 * time.Second})
			if result.failed() {
				t.Errorf("The installed tool did not run in the job: %s %v", result.output, result.err)
			}
		})
	}
}

func TestPlaywrightReportStaysInJob(t *testing.T) {
	t.Parallel()
	folders, err := newPartFolders(filepath.Join(t.TempDir(), "job"))
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "report.json"), []byte(`{"config":{"rootDir":"tests"},"suites":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(folders.root, "redirect")); err != nil {
		t.Fatal(err)
	}
	if _, err := readPlaywrightFiles(folders, "redirect/report.json"); err == nil {
		t.Fatal("The client opened another folder's report.")
	}
}
