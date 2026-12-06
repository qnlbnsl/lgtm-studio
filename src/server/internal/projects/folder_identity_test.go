package projects_test

import (
	"context"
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

// TestRepositoryAddRecognizesTheSavedFolderByItsGitInformation holds issue 2033 on the server: a
// saved folder is recognized by its resolved path, its first commit and its remote. A fresh clone
// of the same repository at the same path is added again without any step. A folder at the path
// that holds another repository, by its first commit or by its remote, is refused with the sentence
// of another repository and changes nothing. A folder that had no commit when it was attached takes
// the first commit that a later report names.
func TestRepositoryAddRecognizesTheSavedFolderByItsGitInformation(t *testing.T) {
	f := newReportFixture(t, reportControls{})
	const checkout = "/workspace/identified"
	remote := "https://example.test/team/identified.git"
	add := func(origin repositoryOrigin) reportOperation {
		t.Helper()
		op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
		applyFolderSeenForTest(t, f, origin.report(op, checkout))
		result := caller.Wait(t)
		if f.row(t, op).state == "succeeded" {
			requireRepositoryAdd(t, f, op, result)
		}
		return op
	}
	requireOutcome := func(op reportOperation, state, failure, why string) {
		t.Helper()
		if row := f.row(t, op); row.state != state || row.failure != failure {
			t.Fatalf("%s ended %s with %q, want %s with %q", why, row.state, row.failure, state, failure)
		}
	}
	stored := func() *string {
		t.Helper()
		return repositoryObserve[*string](t, f,
			"SELECT first_commit FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2", f.machine, checkout)
	}
	folders := func() int64 {
		t.Helper()
		return repositoryObserve[int64](t, f, "SELECT count(*) FROM repository_folders WHERE resolved_path = $1", checkout)
	}

	first := "1111111111111111111111111111111111111111"
	requireOutcome(add(repositoryOrigin{remote: &remote, first: &first}), "succeeded", "", "the first Add")
	row := repositoryObserve[string](t, f, "SELECT id FROM repository_folders WHERE resolved_path = $1", checkout)

	// A fresh clone of the same repository at the same path reports the same first commit and remote,
	// which may differ in the case of its host.
	clone := "https://EXAMPLE.test/team/identified.git"
	requireOutcome(add(repositoryOrigin{remote: &clone, first: &first}), "succeeded", "", "a fresh clone at the same path")
	requireOutcome(add(repositoryOrigin{first: &first}), "succeeded", "", "the same history without a remote")

	other := "2222222222222222222222222222222222222222"
	elsewhere := "https://example.test/team/elsewhere.git"
	for why, origin := range map[string]repositoryOrigin{
		"another first commit":     {remote: &remote, first: &other},
		"no first commit":          {remote: &remote},
		"another remote":           {remote: &elsewhere, first: &first},
		"another repository whole": {remote: &elsewhere, first: &other},
	} {
		requireOutcome(add(origin), "failed", "other_repository", "a folder with "+why)
		if got := stored(); got == nil || *got != first || folders() != 1 {
			t.Fatalf("a folder with %s changed the saved folder to the first commit %v", why, got)
		}
	}
	if got := repositoryObserve[string](t, f, "SELECT id FROM repository_folders WHERE resolved_path = $1", checkout); got != row {
		t.Fatalf("the saved folder %s was replaced by %s", row, got)
	}

	// A folder that had no commit when it was attached takes the first commit of a later report.
	f.exec(t, "UPDATE repository_folders SET first_commit = NULL WHERE resolved_path = $1", checkout)
	requireOutcome(add(repositoryOrigin{remote: &remote, first: &other}), "succeeded", "", "a folder that had no commit")
	if got := stored(); got == nil || *got != other {
		t.Fatalf("the folder that had no commit holds the first commit %v, want %s", got, other)
	}
}

// TestInspectThroughAnotherSpellingComparesTheSavedFolder holds issues 1977 and 2033: an inspection
// typed with another spelling of a saved folder's path is compared with the saved folder at the
// resolved path. Another first commit is another repository, and the saved one passes.
func TestInspectThroughAnotherSpellingComparesTheSavedFolder(t *testing.T) {
	f := newReportFixture(t, reportControls{})
	const checkout = "/workspace/checkout"
	first := "first-commit"
	op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
	applyFolderSeenForTest(t, f, repositoryOrigin{first: &first}.report(op, checkout))
	requireRepositoryAdd(t, f, op, caller.Wait(t))

	other := "another-first-commit"
	for _, tc := range []struct {
		name, state, failure string
		first                *string
	}{
		{"another first commit", "failed", "other_repository", &other},
		{"no first commit", "failed", "other_repository", nil},
		{"the saved first commit", "succeeded", "", &first},
	} {
		inspect := f.admit(t, "inspect with "+tc.name, false)
		seen := inspect.facts()
		if seen.GetFacts().GetResolvedPath() != checkout {
			t.Fatalf("the fixture's facts name %s, want the saved folder", seen.GetFacts().GetResolvedPath())
		}
		seen.GetFacts().FirstCommit = tc.first
		applyFolderSeenForTest(t, f, seen)
		if row := f.row(t, inspect); row.state != tc.state || row.failure != tc.failure {
			t.Errorf("an inspection with %s ended %s with %q, want %s with %q", tc.name, row.state, row.failure, tc.state, tc.failure)
		}
	}
}
