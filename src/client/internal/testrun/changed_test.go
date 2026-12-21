package testrun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/testsource"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

// The paths of a suite follow Git's path patterns: a pattern names a file, a folder and everything
// in it, or a wildcard that crosses folders; the magic glob keeps * inside one folder, and an
// exclusion takes paths out (rule 55).
func TestMatchPaths(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		patterns []string
		path     string
		want     bool
	}{
		{[]string{"go.mod"}, "go.mod", true},
		{[]string{"go.mod"}, "sub/go.mod", false},
		{[]string{"src/client"}, "src/client/a/b.go", true},
		{[]string{"src/client/"}, "src/client/a/b.go", true},
		{[]string{"src/client"}, "src/clientele/b.go", false},
		{[]string{"*.go"}, "src/a/b.go", true},
		{[]string{"*.go"}, "src/a/b.go.txt", false},
		{[]string{"src/*_test.go"}, "src/a/b_test.go", true},
		{[]string{":(glob)src/*.go"}, "src/a/b.go", false},
		{[]string{":(glob)src/**/*.go"}, "src/a/b.go", true},
		{[]string{":(glob)**/testdata/**"}, "a/testdata/x/y.json", true},
		{[]string{"*.go", ":!vendor"}, "vendor/x.go", false},
		{[]string{"*.go", ":(exclude)vendor/"}, "src/x.go", true},
		{[]string{":^docs"}, "src/x.go", true},
		{[]string{":^docs"}, "docs/x.md", false},
		{[]string{":(literal)a*b"}, "a*b", true},
		{[]string{":(literal)a*b"}, "axb", false},
		{[]string{":(icase)README.md"}, "readme.MD", true},
		{[]string{"src/[ab].go"}, "src/b.go", true},
		{nil, "anything", true},
	} {
		if got := matchPaths(tt.patterns, tt.path); got != tt.want {
			t.Errorf("matchPaths(%q, %q) = %v, want %v", tt.patterns, tt.path, got, tt.want)
		}
	}
}

// A snapshot names the paths that changed since the base recorded for its folder, and they are
// unknown without a base or when there are too many (rule 54).
func TestSnapshotChangedPaths(t *testing.T) {
	t.Parallel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not on the search path")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Dir = dir
		cmd.Env = append(testgit.Env(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	write("a/a.go", "package a\n")
	write("b/b.go", "package b\n")
	write("gone.txt", "x\n")
	run("add", "-A")
	run("commit", "-q", "-m", "first")
	base := run("rev-parse", "HEAD")
	ctx := context.Background()
	opts := testsource.Options{TempDir: t.TempDir()}

	write("a/a.go", "package a\n\nvar X = 1\n")
	_ = os.Remove(filepath.Join(dir, "gone.txt"))
	source, err := testsource.Snapshot(ctx, dir, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	source.Remove()
	if source.ChangedPathsKnown || len(source.ChangedPaths) != 0 {
		t.Fatalf("without a base the paths were known: %v", source.ChangedPaths)
	}

	if err := testsource.RecordBase(ctx, dir, base, opts); err != nil {
		t.Fatal(err)
	}
	if status := run("status", "--porcelain"); strings.Contains(status, "lgtm") {
		t.Fatalf("the base shows in the folder: %s", status)
	}
	write("new/n.go", "package n\n")
	run("add", "new/n.go")
	run("commit", "-q", "-m", "second")
	source, err = testsource.Snapshot(ctx, dir, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	source.Remove()
	want := []string{"a/a.go", "gone.txt", "new/n.go"}
	if !source.ChangedPathsKnown || !slices.Equal(source.ChangedPaths, want) {
		t.Fatalf("changed %v (known %v), want %v", source.ChangedPaths, source.ChangedPathsKnown, want)
	}
	if message := source.Message(); !message.GetChangedPathsKnown() || !slices.Equal(message.GetChangedPaths(), want) {
		t.Errorf("the message carries %v", message.GetChangedPaths())
	}

	// A named commit is compared with the same base.
	head := run("rev-parse", "HEAD")
	source, err = testsource.Snapshot(ctx, dir, head, opts)
	if err != nil {
		t.Fatal(err)
	}
	source.Remove()
	if !source.ChangedPathsKnown || !slices.Equal(source.ChangedPaths, []string{"new/n.go"}) {
		t.Errorf("the named commit changed %v", source.ChangedPaths)
	}

	// More than 500 changed paths are unknown.
	for i := range 501 {
		write(filepath.Join("many", strings.Repeat("x", 3)+string(rune('a'+i%26))+strings.Repeat("y", i/26)), "x\n")
	}
	source, err = testsource.Snapshot(ctx, dir, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	source.Remove()
	if source.ChangedPathsKnown || len(source.ChangedPaths) != 0 {
		t.Errorf("501 changed paths were known (%d)", len(source.ChangedPaths))
	}
}

// The module of the selection test: b imports a, the external test of d imports a, and c stands
// alone.
var pickModule = map[string]string{
	"go.mod":            "module example.com/pick\n\ngo 1.21\n",
	"README":            "the module\n",
	"a/a.go":            "package a\n\nfunc A() int { return 1 }\n",
	"a/a_test.go":       "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
	"a/testdata/in.txt": "input\n",
	"b/b.go":            "package b\n\nimport \"example.com/pick/a\"\n\nfunc B() int { return a.A() }\n",
	"b/b_test.go":       "package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n",
	"c/c.go":            "package c\n",
	"c/c_test.go":       "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {}\n",
	"d/d.go":            "package d\n",
	"d/d_test.go":       "package d_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/pick/a\"\n)\n\nfunc TestD(t *testing.T) { _ = a.A() }\n",
}

// With the scope changed, the lister of a Go suite lists the packages whose test programs include
// a changed package, a path under testdata belongs to the package above it, a change of go.mod or
// of a file of no package runs the whole leg, and a leg whose paths match no change is not
// affected and is not prepared (rules 54 and 55).
//
// It compiles five small test programs once; the shared build cache keeps later builds quick.
func TestChangedSelectsGoPackages(t *testing.T) {
	t.Parallel()
	if lookPath("go", testEnv(t)) == "" {
		t.Skip("go is not on the search path")
	}
	source := packSource(t, pickModule)
	state := t.TempDir()
	rec := newRecorder()
	r := fixtureRunner(t, state, source, rec, func(o *Options) {
		o.Env = append(o.Env, "GOTOOLCHAIN=local")
		o.SystemEnv = append(o.SystemEnv, "GOTOOLCHAIN=local")
	})
	prepareLog := filepath.Join(t.TempDir(), "prepared")
	withPaths := definitionText(t, map[string]any{"key": "go", "kind": "go",
		"env": map[string]string{"PREPARE_LOG": prepareLog}, "prepare": []string{`echo x >> "$PREPARE_LOG"`},
		"paths": []string{"*.go", "go.mod", "go.sum", ":(glob)**/testdata/**"}})
	withoutPaths := definitionText(t, map[string]any{"key": "go", "kind": "go"})
	all := []string{"example.com/pick/a TestA", "example.com/pick/b TestB", "example.com/pick/c TestC", "example.com/pick/d TestD"}
	fromA := []string{"example.com/pick/a TestA", "example.com/pick/b TestB", "example.com/pick/d TestD"}
	for _, tt := range []struct {
		name       string
		definition string
		scope      linkv1.TestScope
		known      bool
		changed    []string
		want       []string
	}{
		{"a changed package", withPaths, linkv1.TestScope_TEST_SCOPE_CHANGED, true, []string{"a/a.go"}, fromA},
		{"testdata", withPaths, linkv1.TestScope_TEST_SCOPE_CHANGED, true, []string{"a/testdata/in.txt"}, fromA},
		{"go.mod", withPaths, linkv1.TestScope_TEST_SCOPE_CHANGED, true, []string{"go.mod"}, all},
		{"no package", withoutPaths, linkv1.TestScope_TEST_SCOPE_CHANGED, true, []string{"c/c.go", "README"}, all},
		{"scope all", withPaths, linkv1.TestScope_TEST_SCOPE_ALL, true, []string{"a/a.go"}, all},
		{"not affected", withPaths, linkv1.TestScope_TEST_SCOPE_CHANGED, true, []string{"docs/notes.md"}, nil},
	} {
		prepared := linesOf(t, prepareLog)
		cmd, job := listCommand(source, tt.definition, "go")
		list := cmd.GetListTests()
		list.Scope, list.ChangedPathsKnown, list.ChangedPaths = tt.scope, tt.known, tt.changed
		waitFor(t, func() bool { return !r.Busy() })
		if got := r.Begin(cmd, 4); got != outcomeDone {
			t.Fatalf("%s: Begin answered %v", tt.name, got)
		}
		ended := rec.ended(t, job, 3*time.Minute)
		if ended.GetFault() != faultNone {
			t.Fatalf("%s: the list ended %v: %s", tt.name, ended.GetFault(), ended.GetOutput())
		}
		items, pages := rec.listed(job)
		if !slices.Equal(items, tt.want) || len(pages) != 1 || pages[0].GetItemCount() != uint32(len(tt.want)) {
			t.Errorf("%s: listed\n%s\nwant\n%s", tt.name, strings.Join(items, "\n"), strings.Join(tt.want, "\n"))
		}
		if tt.want == nil && linesOf(t, prepareLog) != prepared {
			t.Errorf("%s: a leg that is not affected was prepared", tt.name)
		}
	}
}

// linesOf counts the lines of a file, and 0 for a file that does not exist.
func linesOf(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}
