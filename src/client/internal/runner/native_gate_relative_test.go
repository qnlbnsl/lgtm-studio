package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestNativePermissionResolvesRelativePaths covers the owner's decision of 2026-12-06: a folder rule
// answers a relative path too. The path is resolved against the working folder that the permission
// hook reports, with its links followed in the order that the file system follows them, and the
// request names it only when the result lies inside the agent's folder. A request without a reported
// working folder, a working folder outside the agent's folder, a path that leaves the agent's folder,
// a link followed by a parent component that leads out of it, and a parent component that does not
// resolve keep the files unresolved, so the request stays a card (review round 1, finding 1). A new
// file whose directories exist inside the agent's folder is named, and a working folder reported
// through a link into the agent's folder is resolved first (review round 2, finding 1).
func TestNativePermissionResolvesRelativePaths(t *testing.T) {
	t.Parallel()
	checkout, outside := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(checkout, "src", "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	// checkout/link leads to outside/deep, so checkout/link/../x is outside/x for the file system,
	// and checkout/x for a path that is cleaned first.
	if err := os.MkdirAll(filepath.Join(outside, "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{filepath.Join(checkout, "x"), filepath.Join(outside, "x"),
		filepath.Join(checkout, "src", "main.go"), filepath.Join(checkout, "README.md")} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "deep"), filepath.Join(checkout, "link")); err != nil {
		t.Fatal(err)
	}
	// outside/alias is a second name of the checkout, as a working folder may be reported, and
	// checkout/dangling is a link whose target is missing (review round 2, finding 1).
	if err := os.Symlink(checkout, filepath.Join(outside, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "missing"), filepath.Join(checkout, "dangling")); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(outside, "alias", "src")
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	resolved, _ := filepath.EvalSymlinks(checkout)
	describer := &acpSession{harness: claudeHarness, filter: outputFixtureOptions(&outputEventRecorder{}).Filter, dir: dir}
	files := func(input string) *linkv1.RequestFiles {
		t.Helper()
		var hook nativePermissionInput
		if err := json.Unmarshal([]byte(input), &hook); err != nil {
			t.Fatal(err)
		}
		p, ok := nativePermission(hook, checkout)
		if !ok {
			t.Fatalf("%s was not described", input)
		}
		asked, _ := describer.describePermission(p, requestCall{}, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
		return asked.GetFiles()
	}
	sub := filepath.Join(checkout, "src")
	for input, want := range map[string]string{
		`{"tool_name":"Edit","tool_input":{"file_path":"notes/plan.md"},"cwd":"` + checkout + `"}`: filepath.Join(resolved, "notes", "plan.md"),
		`{"tool_name":"Read","tool_input":{"file_path":"./deep/../main.go"},"cwd":"` + sub + `"}`:  filepath.Join(resolved, "src", "main.go"),
		`{"tool_name":"Write","tool_input":{"file_path":"../README.md"},"cwd":"` + sub + `"}`:      filepath.Join(resolved, "README.md"),
		`{"tool_name":"Read","tool_input":{"file_path":"deep"},"cwd":"` + sub + `/"}`:              filepath.Join(resolved, "src", "deep"),
		`{"tool_name":"Write","tool_input":{"file_path":"../new.md"},"cwd":"` + sub + `"}`:         filepath.Join(resolved, "new.md"),
		`{"tool_name":"Read","tool_input":{"file_path":"./main.go"},"cwd":"` + alias + `"}`:        filepath.Join(resolved, "src", "main.go"),
		`{"tool_name":"Write","tool_input":{"file_path":"../new.md"},"cwd":"` + alias + `"}`:       filepath.Join(resolved, "new.md"),
	} {
		got := files(input)
		if got.GetUnresolved() || !slices.Equal(got.GetPaths(), []string{want}) {
			t.Errorf("%s is described with the files %v, want %s", input, got, want)
		}
	}
	for _, input := range []string{
		`{"tool_name":"Edit","tool_input":{"file_path":"notes/plan.md"}}`,
		`{"tool_name":"Edit","tool_input":{"file_path":"notes/plan.md"},"cwd":"src"}`,
		`{"tool_name":"Edit","tool_input":{"file_path":"../escape.md"},"cwd":"` + checkout + `"}`,
		`{"tool_name":"Read","tool_input":{"file_path":"../../x"},"cwd":"` + sub + `"}`,
		`{"tool_name":"Read","tool_input":{"file_path":"x"},"cwd":"` + outside + `"}`,
		`{"tool_name":"Edit","tool_input":{"file_path":"link/../x"},"cwd":"` + checkout + `"}`,
		`{"tool_name":"Edit","tool_input":{"file_path":"../x"},"cwd":"` + filepath.Join(checkout, "link") + `"}`,
		`{"tool_name":"Write","tool_input":{"file_path":"missing/../new.md"},"cwd":"` + checkout + `"}`,
		`{"tool_name":"Write","tool_input":{"file_path":"dangling"},"cwd":"` + checkout + `"}`,
		`{"tool_name":"Write","tool_input":{"file_path":"src/../dangling"},"cwd":"` + checkout + `"}`,
		`{"tool_name":"Write","tool_input":{"file_path":"../new.md"},"cwd":"` + filepath.Join(checkout, "link") + `"}`,
	} {
		got := files(input)
		if !got.GetUnresolved() || len(got.GetPaths()) != 0 {
			t.Errorf("%s is described with the files %v, want unresolved", input, got)
		}
	}
}
