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
// hook reports and cleaned, and the request names it only when the result lies inside the agent's
// folder. A request without a reported working folder, a working folder outside the agent's folder
// and a path that leaves the agent's folder keep the files unresolved, so the request stays a card.
func TestNativePermissionResolvesRelativePaths(t *testing.T) {
	checkout, outside := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(checkout, "src", "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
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
	} {
		got := files(input)
		if !got.GetUnresolved() || len(got.GetPaths()) != 0 {
			t.Errorf("%s is described with the files %v, want unresolved", input, got)
		}
	}
}
