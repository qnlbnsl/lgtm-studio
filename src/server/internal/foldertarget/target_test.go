package foldertarget_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// root returns a root commit identifier of 40 hexadecimal characters made of digit.
func root(digit string) string { return strings.Repeat(digit, 40) }

// TestTheRuleOfIdentity is the table of the server's comparison (issue 2033, review round 1): the
// saved set and the folder's set are compared only when both are known and not empty, and then
// they must share a root. It is the same table as the runner's.
func TestTheRuleOfIdentity(t *testing.T) {
	t.Parallel()
	a, b, c := root("a"), root("b"), root("c")
	for _, tc := range []struct {
		name          string
		saved, folder []string
		want          bool
	}{
		{"the same root", []string{a}, []string{a}, true},
		{"a history that gained a root", []string{a}, []string{a, b}, true},
		{"a history that lost a root", []string{a, b}, []string{b}, true},
		{"another repository", []string{a}, []string{c}, false},
		{"two sets that share none", []string{a, b}, []string{c}, false},
		{"no saved roots and a folder with roots", nil, []string{a}, true},
		{"saved roots and a folder without a commit or with unknown roots", []string{a}, nil, true},
		{"no roots on either side", nil, nil, true},
	} {
		if got := foldertarget.SharesRoot(tc.saved, tc.folder); got != tc.want {
			t.Errorf("%s: SharesRoot(%v, %v) = %v, want %v", tc.name, tc.saved, tc.folder, got, tc.want)
		}
	}
}

// TestReportedRoots checks the roots of a folder report: a sorted set of at most 32 identifiers,
// whose least is the first commit, and none for a shallow history.
func TestReportedRoots(t *testing.T) {
	t.Parallel()
	a, b := root("a"), root("b")
	long := strings.Repeat("c", 64)
	many := make([]string, 33)
	for i := range many {
		many[i] = strings.Repeat("0", 38) + string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16])
	}
	for _, tc := range []struct {
		name  string
		facts *linkv1.FolderFacts
		want  []string
		valid bool
	}{
		{"two roots", &linkv1.FolderFacts{RootCommits: []string{a, b}, FirstCommit: &a}, []string{a, b}, true},
		{"a SHA-256 root", &linkv1.FolderFacts{RootCommits: []string{long}, FirstCommit: &long}, []string{long}, true},
		{"no commit", &linkv1.FolderFacts{}, nil, true},
		{"a shallow history", &linkv1.FolderFacts{RootsUnknown: true}, nil, true},
		{"roots of a shallow history", &linkv1.FolderFacts{RootCommits: []string{a}, FirstCommit: &a, RootsUnknown: true}, nil, false},
		{"unsorted roots", &linkv1.FolderFacts{RootCommits: []string{b, a}, FirstCommit: &b}, nil, false},
		{"a repeated root", &linkv1.FolderFacts{RootCommits: []string{a, a}, FirstCommit: &a}, nil, false},
		{"an upper-case root", &linkv1.FolderFacts{RootCommits: []string{strings.ToUpper(a)}}, nil, false},
		{"a short root", &linkv1.FolderFacts{RootCommits: []string{"abc"}}, nil, false},
		{"a first commit that is not the least root", &linkv1.FolderFacts{RootCommits: []string{a, b}, FirstCommit: &b}, nil, false},
		{"roots without a first commit", &linkv1.FolderFacts{RootCommits: []string{a}}, nil, false},
		{"a first commit without roots", &linkv1.FolderFacts{FirstCommit: &a}, nil, false},
		{"33 roots", &linkv1.FolderFacts{RootCommits: many, FirstCommit: &many[0]}, nil, false},
	} {
		got, valid := foldertarget.ReportedRoots(tc.facts)
		if valid != tc.valid || !slices.Equal(got, tc.want) {
			t.Errorf("%s: ReportedRoots gave %v and %v, want %v and %v", tc.name, got, valid, tc.want, tc.valid)
		}
	}
}

// TestRecordRoots holds rule 3 in the database: a folder and its repository that know no roots
// take the reported set together, a set that shares a root replaces the stored one, and a set that
// shares none changes nothing.
func TestRecordRoots(t *testing.T) {
	t.Parallel()
	a, b, c := root("a"), root("b"), root("c")
	db, observer, _ := authtest.ClockStore(t, time.Now(), auth.Migrations(), machines.Migrations(), projects.Migrations())
	storetest.Exec(t, observer, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repository', 'lake', 'main', false)`)
	storetest.Exec(t, observer, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ('folder', 'repository', 'machine', '/work/lake')`)
	record := func(roots []string) {
		t.Helper()
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return foldertarget.RecordRoots(ctx, tx, "folder", roots)
		}); err != nil && !errors.Is(err, foldertarget.ErrDisjoint) {
			t.Fatal(err)
		}
	}
	require := func(label string, want []string) {
		t.Helper()
		folder := storetest.Scalar[[]string](t, observer, `SELECT root_commits FROM repository_folders WHERE id = 'folder'`)
		repository := storetest.Scalar[[]string](t, observer, `SELECT root_commits FROM repositories WHERE id = 'repository'`)
		first := storetest.Scalar[string](t, observer, `SELECT coalesce(first_commit, '') FROM repository_folders WHERE id = 'folder'`)
		repositoryFirst := storetest.Scalar[string](t, observer, `SELECT coalesce(first_commit, '') FROM repositories WHERE id = 'repository'`)
		wantFirst := ""
		if len(want) > 0 {
			wantFirst = want[0]
		}
		if !slices.Equal(folder, want) || !slices.Equal(repository, want) || first != wantFirst || repositoryFirst != wantFirst {
			t.Errorf("%s: the folder holds %v from %q and the repository %v from %q, want %v from %q", label,
				folder, first, repository, repositoryFirst, want, wantFirst)
		}
	}
	record(nil)
	require("no reported roots", []string{})
	record([]string{a})
	require("the first roots of a folder that knew none", []string{a})
	record([]string{a, b})
	require("a history that gained a root", []string{a, b})
	record([]string{c})
	require("another repository", []string{a, b})
	record([]string{b})
	require("a history that lost a root", []string{b})
}

// TestRecordRootsDerivesTheRepositorysSet is the review's scenario of issue 2033: one checkout holds
// roots A and B, a second checkout holds A and C, and the first then reports B alone. The
// repository's comparison set is the union of its attachments' sets, so a third checkout with B
// alone still joins the repository. A folder whose saved roots share none with a report is refused
// before anything changes.
func TestRecordRootsDerivesTheRepositorysSet(t *testing.T) {
	t.Parallel()
	a, b, c := root("a"), root("b"), root("c")
	db, observer, _ := authtest.ClockStore(t, time.Now(), auth.Migrations(), machines.Migrations(), projects.Migrations())
	storetest.Exec(t, observer, `
INSERT INTO repositories (id, name, main_branch, remote_omitted, root_commits, first_commit)
VALUES ('repository', 'lake', 'main', false, $1, $2)`, []string{a, c}, a)
	storetest.Exec(t, observer, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, root_commits, first_commit) VALUES
('one', 'repository', 'machine-1', '/work/lake', $1, $3), ('two', 'repository', 'machine-2', '/work/lake', $2, $3)`,
		[]string{a, b}, []string{a, c}, a)
	record := func(folder string, roots []string) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return foldertarget.RecordRoots(ctx, tx, folder, roots)
		})
	}
	if err := record("one", []string{b}); err != nil {
		t.Fatal(err)
	}
	folder := storetest.Scalar[[]string](t, observer, `SELECT root_commits FROM repository_folders WHERE id = 'one'`)
	repository := storetest.Scalar[[]string](t, observer, `SELECT root_commits FROM repositories WHERE id = 'repository'`)
	if !slices.Equal(folder, []string{b}) || !slices.Equal(repository, []string{a, b, c}) {
		t.Fatalf("the folder holds %v and the repository %v, want [B] and [A B C]", folder, repository)
	}
	if !foldertarget.SharesRoot(repository, []string{b}) {
		t.Fatal("a third checkout with B alone would be refused by the repository's set")
	}
	if err := record("two", []string{b}); !errors.Is(err, foldertarget.ErrDisjoint) {
		t.Fatalf("a report that shares no root with the locked folder gave %v, want ErrDisjoint", err)
	}
	if two := storetest.Scalar[[]string](t, observer, `SELECT root_commits FROM repository_folders WHERE id = 'two'`); !slices.Equal(two, []string{a, c}) {
		t.Fatalf("the refused report changed the folder to %v", two)
	}
}

// TestRecordRootsWaitsForTheRemovalOfItsRepository is the review's deadlock of issue 2033: a Look
// records the roots of an attached folder while the removal of its repository holds the repository
// and then deletes its folders. The Look locks the repository before the folder, so it waits for
// the removal and then finds the folder gone, and neither write is aborted.
func TestRecordRootsWaitsForTheRemovalOfItsRepository(t *testing.T) {
	t.Parallel()
	a := root("a")
	db, observer, _ := authtest.ClockStore(t, time.Now(), auth.Migrations(), machines.Migrations(), projects.Migrations())
	storetest.Exec(t, observer, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repository', 'lake', 'main', false)`)
	storetest.Exec(t, observer, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ('folder', 'repository', 'machine', '/work/lake')`)

	locked, looked := make(chan struct{}), make(chan error, 1)
	removed := make(chan error, 1)
	go func() {
		removed <- db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT FROM repositories WHERE id = 'repository' FOR UPDATE`); err != nil {
				return err
			}
			close(locked)
			// The removal deletes the folders once the Look waits on a lock.
			deadline := time.Now().Add(10 * time.Second)
			for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
				if err := observer.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
					return err
				}
				if time.Now().After(deadline) {
					return errors.New("the Look never waited")
				}
			}
			_, err := tx.Exec(ctx, `DELETE FROM repository_folders WHERE repository_id = 'repository'`)
			return err
		})
	}()
	<-locked
	go func() {
		looked <- db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return foldertarget.RecordRoots(ctx, tx, "folder", []string{a})
		})
	}()
	if err := <-removed; err != nil {
		t.Fatalf("the removal was aborted: %v", err)
	}
	if err := <-looked; err != nil {
		t.Fatalf("the Look was aborted: %v", err)
	}
	if storetest.Scalar[bool](t, observer, `SELECT EXISTS (SELECT FROM repository_folders)`) {
		t.Fatal("the removal kept the folder")
	}
}
