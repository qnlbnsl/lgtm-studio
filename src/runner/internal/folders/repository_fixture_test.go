package folders

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "folder-init" {
		os.Exit(InitRepositoryMain())
	}
	os.Exit(testgit.WithEmptyHome(m.Run))
}

func newMakeRepositoryFixture(t *testing.T) (checkoutFixture, string, RepositoryOptions) {
	t.Helper()
	f := newCheckoutFixture(t)
	useCheckoutHome(t, f)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatalf("clear an inherited Git setting: %T", err)
			}
		}
	}
	t.Setenv("PATH", filepath.Dir(f.git))
	template := filepath.Join(f.home, "template")
	makeCheckoutDir(t, template)
	writeCheckoutFile(t, filepath.Join(template, "fixture-template"), nil, 0o600)
	writeCheckoutFile(t, filepath.Join(f.home, ".gitconfig"),
		[]byte("[init]\n\tdefaultBranch = other\n\ttemplateDir = ~/template\n"), 0o600)
	root := filepath.Join(f.base, "repositories")
	makeCheckoutDir(t, root)
	return f, root, RepositoryOptions{
		SafeKey:    func(string) bool { return true },
		InitGit:    runRepositoryInitFixture,
		CanPublish: func() bool { return true },
	}
}

func runRepositoryInitFixture(ctx context.Context, dir *os.File) error {
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	if !platform.Private(dir, info) {
		return errors.New("the staging directory is not private")
	}
	helper, err := os.Executable()
	if err != nil {
		return err
	}
	return RunRepositoryInit(ctx, helper, dir)
}

func requireMakeRepositoryRefusal(t *testing.T, facts *linkv1.FolderFacts, refusal linkv1.RepositoryRefusal, err error, want linkv1.RepositoryRefusal) {
	t.Helper()
	if facts != nil || refusal != want || err != nil {
		t.Fatalf("expected %s alone (facts present %t, refusal %s, error %T)", want, facts != nil, refusal, err)
	}
}

func requireRepositoryEntries(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(names) {
		t.Fatalf("unexpected number of entries in the fixture directory (got %d, want %d, error %T)", len(entries), len(names), err)
	}
	for i, entry := range entries {
		if entry.Name() != names[i] {
			t.Fatal("the fixture directory contains an unexpected name")
		}
	}
}
