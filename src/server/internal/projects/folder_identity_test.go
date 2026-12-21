package projects_test

import (
	"context"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// applyFolderSeenForTest applies a FolderSeen report under the reporting machine's lock.
func applyFolderSeenForTest(t *testing.T, f *reportFixture, seen *linkv1.FolderSeen) {
	t.Helper()
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
			return err
		}
		return f.service.ApplyFolderSeen(ctx, tx, f.machine, seen)
	}); err != nil {
		t.Fatalf("the report did not apply: %v", err)
	}
}

// TestRepositoryAddRecognizesTheSavedFolderByItsGitInformation is the table of the rule of
// identity for an Add at a saved path (issue 2033, review round 1). Each step reports the folder at
// the saved path again. The rule compares the saved roots and the reported roots only when both are
// known and not empty, and they must share one. An accepted report records its roots in the
// folder's row and the repository's row together, and its remote when it differs. The remote is
// never compared. A refused report changes nothing.
func TestRepositoryAddRecognizesTheSavedFolderByItsGitInformation(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, reportControls{})
	const checkout = "/workspace/identified"
	remote := "https://example.test/team/identified.git"
	renamed := "https://example.test/team/renamed.git"
	first, second, other := "first-root", "second-root", "other-root"
	requireState := func(why string, roots []string, wantRemote string) {
		t.Helper()
		folder := repositoryObserve[[]string](t, f, "SELECT root_commits FROM repository_folders WHERE resolved_path = $1", checkout)
		repository := repositoryObserve[[]string](t, f, `SELECT r.root_commits FROM repositories r
JOIN repository_folders f ON f.repository_id = r.id WHERE f.resolved_path = $1`, checkout)
		gotRemote := repositoryObserve[string](t, f, `SELECT coalesce(r.remote, '') FROM repositories r
JOIN repository_folders f ON f.repository_id = r.id WHERE f.resolved_path = $1`, checkout)
		want := repositoryOrigin{roots: roots}.rootSet()
		if !slices.Equal(folder, want) || !slices.Equal(repository, want) || gotRemote != wantRemote {
			t.Fatalf("after %s the folder holds %v and the repository %v with the remote %q, want %v and %q",
				why, folder, repository, gotRemote, want, wantRemote)
		}
		if n := repositoryObserve[int64](t, f, "SELECT count(*) FROM repository_folders WHERE resolved_path = $1", checkout); n != 1 {
			t.Fatalf("after %s the path has %d saved folders", why, n)
		}
	}

	// The first Add saves a folder that has no commit yet.
	op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
	applyFolderSeenForTest(t, f, repositoryOrigin{remote: &remote}.report(op, checkout))
	requireRepositoryAdd(t, f, op, caller.Wait(t))
	row := repositoryObserve[string](t, f, "SELECT id FROM repository_folders WHERE resolved_path = $1", checkout)
	requireState("the first Add", nil, remote)

	for _, step := range []struct {
		name    string
		report  repositoryOrigin
		failure string
		roots   []string
		remote  string
	}{
		{"the first commit of a folder saved without one", repositoryOrigin{remote: &remote, first: &first}, "", []string{first}, remote},
		{"a fresh clone with the host in capitals", repositoryOrigin{remote: new("https://EXAMPLE.test/team/identified.git"), first: &first}, "", []string{first}, remote},
		{"the same history without a remote", repositoryOrigin{first: &first}, "", []string{first}, remote},
		{"the same history under a renamed remote", repositoryOrigin{remote: &renamed, first: &first}, "", []string{first}, renamed},
		{"a history that gained a root", repositoryOrigin{remote: &renamed, roots: []string{first, second}}, "", []string{first, second}, renamed},
		{"a shallow clone", repositoryOrigin{remote: &renamed, shallow: true}, "", []string{first, second}, renamed},
		{"a folder without a commit", repositoryOrigin{remote: &renamed}, "", []string{first, second}, renamed},
		{"another repository", repositoryOrigin{remote: &renamed, first: &other}, "other_repository", []string{first, second}, renamed},
		{"another repository under another remote", repositoryOrigin{remote: &remote, first: &other}, "other_repository", []string{first, second}, renamed},
		{"a history that kept the second root", repositoryOrigin{remote: &renamed, first: &second}, "", []string{second}, renamed},
	} {
		op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
		applyFolderSeenForTest(t, f, step.report.report(op, checkout))
		result := caller.Wait(t)
		got := f.row(t, op)
		if step.failure == "" {
			if got.state != "succeeded" {
				t.Fatalf("an Add of %s ended %s with %q, want success", step.name, got.state, got.failure)
			}
			requireRepositoryAdd(t, f, op, result)
		} else if got.state != "failed" || got.failure != step.failure {
			t.Fatalf("an Add of %s ended %s with %q, want failed with %q", step.name, got.state, got.failure, step.failure)
		}
		requireState("an Add of "+step.name, step.roots, step.remote)
	}
	if got := repositoryObserve[string](t, f, "SELECT id FROM repository_folders WHERE resolved_path = $1", checkout); got != row {
		t.Fatalf("the saved folder %s was replaced by %s", row, got)
	}
}

// TestInspectThroughAnotherSpellingComparesTheSavedFolder holds issues 1977 and 2033: an inspection
// typed with another spelling of a saved folder's path is compared with the saved folder at the
// resolved path under the rule of identity, and an accepted inspection records the reported roots.
func TestInspectThroughAnotherSpellingComparesTheSavedFolder(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, reportControls{})
	const checkout = "/workspace/checkout"
	first := "first-commit"
	op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
	applyFolderSeenForTest(t, f, repositoryOrigin{first: &first}.report(op, checkout))
	requireRepositoryAdd(t, f, op, caller.Wait(t))

	for _, tc := range []struct {
		name, state, failure string
		origin               repositoryOrigin
		roots                []string
	}{
		{"another first commit", "failed", "other_repository", repositoryOrigin{first: new("another-first-commit")}, []string{first}},
		{"no first commit", "succeeded", "", repositoryOrigin{}, []string{first}},
		{"unknown roots", "succeeded", "", repositoryOrigin{shallow: true}, []string{first}},
		{"the saved first commit", "succeeded", "", repositoryOrigin{first: &first}, []string{first}},
		{"a second root", "succeeded", "", repositoryOrigin{roots: []string{first, "second-commit"}}, []string{first, "second-commit"}},
	} {
		inspect := f.admit(t, "inspect with "+tc.name, false)
		seen := inspect.facts()
		if seen.GetFacts().GetResolvedPath() != checkout {
			t.Fatalf("the fixture's facts name %s, want the saved folder", seen.GetFacts().GetResolvedPath())
		}
		facts := seen.GetFacts()
		facts.FirstCommit, facts.RootCommits, facts.RootsUnknown = tc.origin.firstCommit(), tc.origin.rootSet(), tc.origin.shallow
		applyFolderSeenForTest(t, f, seen)
		if row := f.row(t, inspect); row.state != tc.state || row.failure != tc.failure {
			t.Errorf("an inspection with %s ended %s with %q, want %s with %q", tc.name, row.state, row.failure, tc.state, tc.failure)
		}
		want := repositoryOrigin{roots: tc.roots}.rootSet()
		if got := repositoryObserve[[]string](t, f, "SELECT root_commits FROM repository_folders WHERE resolved_path = $1", checkout); !slices.Equal(got, want) {
			t.Errorf("after an inspection with %s the folder holds %v, want %v", tc.name, got, want)
		}
	}
}
