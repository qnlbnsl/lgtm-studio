package app

import (
	"os/exec"
	"strings"
	"testing"
)

func TestRunnerRoleDependencies(t *testing.T) {
	t.Parallel()
	const root = "github.com/qnlbnsl/lgtm-studio/src/runner/internal/"
	out, err := exec.Command("go", "list", "-f", "{{.Name}} {{join .Deps \" \"}}", "../agents", "../testrun", "../previews").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		names := strings.Fields(line)
		for _, dep := range names[1:] {
			switch strings.TrimPrefix(dep, root) {
			case "harness":
				if names[0] == "agents" {
					continue
				}
			case "agents", "testrun", "previews":
			default:
				continue
			}
			t.Errorf("%s depends on %s", names[0], dep)
		}
	}
}
