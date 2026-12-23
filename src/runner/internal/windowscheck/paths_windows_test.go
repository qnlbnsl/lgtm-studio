package windowscheck

import (
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/labels"
)

func TestWindowsRelativeRepositoryFiles(t *testing.T) {
	t.Parallel()
	for _, validate := range []struct {
		name  string
		check func(string) error
	}{{"checkout", checkout.ValidPath}, {"labels", labels.ValidPath}} {
		t.Run(validate.name, func(t *testing.T) {
			t.Parallel()
			for _, name := range []string{"dir/entry", ".github/workflows/ci.yml", "My Docs/é.txt"} {
				if err := validate.check(name); err != nil {
					t.Errorf("refused %q: %v", name, err)
				}
			}
			for _, name := range []string{`dir\entry`, `C:\other`, "dir/../other", ".GiT/config", "dir/GIT~1/config",
				"file:stream", "dir/aux.txt", "dir/end.", "dir/end ", strings.Repeat("a", 256)} {
				if validate.check(name) == nil {
					t.Errorf("accepted %q", name)
				}
			}
		})
	}
}
