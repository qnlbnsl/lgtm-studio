package testrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/devenv/devtest"
)

// checkoutTools provides two local Node installations. Only the older one
// starts on PATH. Each package manager checks which Node it would run with.
func checkoutTools(t *testing.T) []string {
	t.Helper()
	home := devtest.ToolDir(t)
	t.Setenv("HOME", home)
	t.Setenv("NVM_DIR", filepath.Join(home, ".nvm"))
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	nodes := filepath.Join(home, ".nvm", "versions", "node")
	for node, pnpm := range map[string]string{"24.14.0": "10.1.2", "26.13.0": "12.16.1"} {
		bin := filepath.Join(nodes, "v"+node, "bin")
		write(filepath.Join(bin, "node"), "#!/bin/sh\necho v"+node+"\n")
		write(filepath.Join(bin, "pnpm"), "#!/bin/sh\n[ \"$(node --version)\" = v"+node+" ] && echo "+pnpm+"\n")
	}
	goRoot := filepath.Join(home, "go-tool")
	write(filepath.Join(goRoot, "src", "runtime", "runtime.go"), "package runtime\n")
	write(filepath.Join(goRoot, "bin", "go"), "#!/bin/sh\n[ \"$GOTOOLCHAIN\" = local ] && echo 'go version go1.26.11 linux/amd64'\n")
	return []string{"PATH=" + filepath.Join(nodes, "v24.14.0", "bin") + ":" + filepath.Join(goRoot, "bin") + ":/bin:/usr/bin"}
}

func TestScanReportsAvailableVersionsAndKeepsDefaults(t *testing.T) {
	// Serial. This case changes the process environment.
	env := checkoutTools(t)
	r := testRunner(t, t.TempDir(), nil, newRecorder(), func(o *Options) {
		o.Env, o.SystemEnv = env, append(slices.Clone(env), "HOME="+os.Getenv("HOME"))
	})
	report := r.ScanTools(t.Context())
	versions := make(map[string][]string)
	for _, tool := range report.GetTools() {
		versions[tool.GetName()] = append(versions[tool.GetName()], tool.GetVersion())
	}
	if !slices.Equal(versions["node"], []string{"24.14.0", "26.13.0"}) ||
		!slices.Equal(versions["pnpm"], []string{"10.1.2", "12.16.1"}) {
		t.Fatalf("The server cannot match both installations: %v", versions)
	}
	defaults, _ := r.knownTools(t.Context())
	if defaults["node"] != "24.14.0" || defaults["pnpm"] != "10.1.2" {
		t.Fatalf("The runner lost its defaults: %v", defaults)
	}
}

func TestCIIsolationAlternatesCheckouts(t *testing.T) {
	// Serial. This case changes the process environment.
	env := checkoutTools(t)
	original, path := slices.Clone(env), os.Getenv("PATH")
	checkout := func(node, pnpm string) *testSource {
		return packSource(t, map[string]string{
			".nvmrc":       node,
			"package.json": `{"packageManager":"pnpm@` + pnpm + `"}`,
			"go.mod":       "module example.com/demo\ngo 1.26.0\ntoolchain go1.26.11\n",
			"check.sh": fmt.Sprintf(`#!/bin/sh
set -eu
[ "$(node --version)" = v%s ]
[ "$(pnpm --version)" = %s ]
[ "$(go version)" = 'go version go1.26.11 linux/amd64' ]
for tool in node pnpm go; do
    test ! -w "$(command -v "$tool")"
done
case "$HOME" in */tests/parts/*/home) ;; *) exit 1 ;; esac
case "$1" in
    prepare) echo "$PATH" > "$HOME/selected" ;;
    list) test "$(cat "$HOME/selected")" = "$PATH" && echo check ;;
    check) test "$(cat "$HOME/selected")" = "$PATH" ;;
esac
`, node, pnpm),
		})
	}
	first, second := checkout("24.14.0", "10.1.2"), checkout("26.13.0", "12.16.1")
	rec := newRecorder()
	r := newTestRunner(t, t.TempDir(), nil, rec, func(o *Options) {
		o.Env, o.SystemEnv = env, append(slices.Clone(env), "HOME="+os.Getenv("HOME"))
		o.Fetch = func(ctx context.Context, id, tree string, w io.Writer) error {
			if tree == first.tree {
				return first.fetch(ctx, id, tree, w)
			}
			return second.fetch(ctx, id, tree, w)
		}
	})
	for _, source := range []*testSource{first, second, first} {
		needs := []string{"node>=24", "pnpm>=10", "go>=1.26"}
		if source == second {
			needs = []string{"node>=26.13", "pnpm>=12", "go>=1.26"}
		}
		def := definitionText(t, map[string]any{
			"key": "tools", "kind": "command", "needs": map[string]any{"tools": needs},
			"env":     map[string]string{"GOTOOLCHAIN": "auto"},
			"prepare": []string{"./check.sh prepare"},
			"command": map[string]string{"list": "./check.sh list", "run": "./check.sh {item}"},
		})
		list, _ := listCommand(source, def, "tools")
		if r.Begin(list, 1) != outcomeDone {
			t.Fatal("The list was refused.")
		}
		part := runListed(t, r, rec, list, 1)
		if ended := rec.ended(t, part, 20*time.Second); ended.GetFault() != faultNone {
			t.Fatalf("The checkout failed for %v: %v", needs, ended)
		}
		if item := rec.results(part)["check"]; item.GetOutcome() != outcomePassed {
			t.Fatalf("The check failed for %v: %v", needs, item)
		}
		if !slices.Equal(env, original) || os.Getenv("PATH") != path {
			t.Fatal("The job changed the runner's search path.")
		}
	}
}

func TestCheckoutBlocksIncompatibleJobsBeforePrepare(t *testing.T) {
	// Serial. This case changes the process environment.
	env := checkoutTools(t)
	for _, tc := range []struct{ pin, need, detail string }{
		{"99.0.0", "node", "99.0.0"},
		{"24.14.0", "node>=26.13", "test suite node >=26.13"},
	} {
		source := packSource(t, map[string]string{".nvmrc": tc.pin})
		rec := newRecorder()
		r := testRunner(t, t.TempDir(), source, rec, func(o *Options) {
			o.Env, o.SystemEnv = env, append(slices.Clone(env), "HOME="+os.Getenv("HOME"))
			o.SandboxProgram = func(context.Context) (string, error) {
				t.Error("A job with unsatisfied requirements reached the launcher.")
				return "", errors.New("unexpected sandbox launch")
			}
		})
		def := definitionText(t, map[string]any{
			"key": "tools", "kind": "command", "needs": map[string]any{"tools": []string{tc.need}},
			"prepare": []string{"exit 1"}, "command": map[string]string{"whole": "true"},
		})
		list, id := listCommand(source, def, "tools")
		if r.Begin(list, 1) != outcomeDone {
			t.Fatal("The list was refused.")
		}
		ended := rec.ended(t, id, 20*time.Second)
		if ended.GetFault() != faultToolMissing || !strings.Contains(ended.GetOutput(), tc.detail) {
			t.Fatalf("Expected a tool error naming %q, got %v", tc.detail, ended)
		}
	}
}

func TestScanRefusesCheckoutVersionProbes(t *testing.T) {
	t.Parallel()
	root := devtest.ToolDir(t)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	yarn := filepath.Join(root, "yarn")
	if err := os.WriteFile(yarn, []byte("#!/bin/sh\necho ran > \"$0.ran\"\necho 1.2.3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ScanTools(t.Context(), []string{"HOME=" + t.TempDir(), "PATH=" + root + ":/usr/bin:/bin"})
	if _, err := os.Stat(yarn + ".ran"); !os.IsNotExist(err) {
		t.Fatal("version probe ran checkout code")
	}
}
