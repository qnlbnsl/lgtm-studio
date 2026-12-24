package checkout

import (
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

func TestSavedExternalCheckoutOpensReadOnly(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(base, "workspace")
	dir := t.TempDir()
	repo := filepath.Join(base, "external")
	other := filepath.Join(base, "other")
	for _, path := range []string{repo, other} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		run(t, path, "init", "-q", "-b", "main")
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(repo, alias); err != nil {
		t.Fatal(err)
	}
	locator := Locator{Workspace: workspace, StateDir: dir}
	requireUnknown := func(path string) {
		t.Helper()
		opened, err := locator.Open(t.Context(), path)
		_ = opened.Close()
		if kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			t.Fatalf("open %s: got %v, want NOT_FOUND", filepath.Base(path), err)
		}
	}
	requireUnknown(repo)
	if err := state.RememberRepository(dir, repo); err != nil {
		t.Fatal(err)
	}

	// A new locator reads the persisted registration and resolves the checkout alias.
	locator = Locator{Workspace: workspace, StateDir: dir}
	opened, err := locator.Open(t.Context(), alias)
	if err != nil {
		t.Fatalf("the saved external checkout should open: %v", err)
	}
	defer opened.Close()
	if opened.Path != repo || !opened.ReadOnly {
		t.Fatalf("opened %q with read-only %v, want the saved main checkout read-only", opened.Path, opened.ReadOnly)
	}
	requireUnknown(other)
}
