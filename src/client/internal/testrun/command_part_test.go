package testrun

import (
	"os"
	"slices"
	"testing"
)

func TestCommandPartFindsMissingItemsOnAnotherRunner(t *testing.T) {
	t.Parallel()
	suite := &Suite{Key: "commands", Command: &CommandSuite{List: "printf 'present\\n'", Run: "true {item}"}}
	kind := &commandKind{suite: suite}
	w := &workspace{suite: suite, folders: partFolders{source: t.TempDir()}, env: os.Environ()}
	items := []string{"absent", "present"}
	if output, err := kind.ready(t.Context(), w, items); err != nil {
		t.Fatalf("Preparing the part failed: %v\n%s", err, output)
	}
	if got := kind.missing(t.Context(), w, items); !slices.Equal(got, []string{"absent"}) {
		t.Errorf("The part found missing items %v, want [absent].", got)
	}
}
