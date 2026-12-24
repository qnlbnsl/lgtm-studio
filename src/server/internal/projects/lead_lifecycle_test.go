package projects_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// leadReportDouble calls Projects where Agents would hand it a correlated report.
type leadReportDouble struct {
	db       *store.Store
	observer *pgx.Conn
	service  *projects.Service
}

func newLeadReportDouble(t *testing.T) *leadReportDouble {
	t.Helper()
	at := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
	db, observer, _ := authtest.ClockStore(t, at, auth.Migrations(), machines.Migrations(), projects.Migrations(), workflow.Migrations())
	service := projects.NewService(db, nil, machines.NewRegistry(), nil, nil, t.Context())
	return &leadReportDouble{db: db, observer: observer, service: service}
}

type leadCheckout struct {
	repository, folder, machine, project, agent string
}

func (f *leadReportDouble) seedCheckout(t *testing.T, repository, path string, firstCommit *string) leadCheckout {
	t.Helper()
	c := leadCheckout{
		repository: repository,
		folder:     projectMigrationID(t),
		machine:    projectMigrationID(t),
		project:    projectMigrationID(t),
		agent:      projectMigrationID(t),
	}
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, held_by_agent_id, first_commit, root_commits)
VALUES ($1, $2, $3, $4, $5, $6, CASE WHEN $6::text IS NULL THEN '{}'::text[] ELSE ARRAY[$6::text] END)`,
		c.folder, c.repository, c.machine, path, c.agent, firstCommit)
	f.seedProject(t, c)
	return c
}

func (f *leadReportDouble) seedProject(t *testing.T, c leadCheckout) {
	t.Helper()
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, $3, $4, $5, 'Lead lifecycle', 'Exercise the explicit report write.')`,
		c.project, c.repository, c.folder, c.machine, c.agent)
}

func (f *leadReportDouble) feedHead(t *testing.T) int64 {
	t.Helper()
	return storetest.Scalar[int64](t, f.observer, "SELECT COALESCE(max(position), 0) FROM feed")
}

func (f *leadReportDouble) requireFeed(t *testing.T, head int64, topic, key string, wantSave bool) {
	t.Helper()
	want := 0
	if wantSave {
		want = 1
	}
	var total, matching int
	if err := f.observer.QueryRow(t.Context(), `
SELECT count(*), count(*) FILTER (WHERE topic = $2 AND key = $3 AND scope = '' AND change = 'saved')
FROM feed WHERE position > $1`, head, topic, key).Scan(&total, &matching); err != nil {
		t.Fatal("The observer could not read the committed report references.")
	}
	if total != want || matching != want {
		t.Errorf("The report wrote %d references, with %d matching global saves. Want %d of each.", total, matching, want)
	}
}

func requireLeadBranch(t *testing.T, ctx context.Context, q machines.Querier, c leadCheckout, want *string) {
	t.Helper()
	var matches bool
	if err := q.QueryRow(ctx, `
SELECT branch IS NOT DISTINCT FROM $2::text FROM projects WHERE id = $1`, c.project, want).
		Scan(&matches); err != nil {
		t.Fatal("The project branch could not be read.")
	}
	if !matches {
		if want == nil {
			t.Error("The detached checkout acquired a project branch.")
		} else {
			t.Error("The project did not store the reported branch.")
		}
	}
}

func TestProjectLeadBranch(t *testing.T) {
	t.Parallel()
	f := newLeadReportDouble(t)
	repository := seedSprintFiveRepository(t, f.observer)
	reported := f.seedCheckout(t, repository, "/work/lead-topic", nil)
	detached := f.seedCheckout(t, repository, "/work/lead-detached", nil)
	branch := proto.String("work/reported-topic")

	for _, tc := range []struct {
		name     string
		checkout leadCheckout
		branch   *string
		wantSave bool
	}{
		{name: "Reported", checkout: reported, branch: branch, wantSave: true},
		{name: "Repeated", checkout: reported, branch: branch},
		{name: "Detached", checkout: detached},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			head := f.feedHead(t)
			if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				if err := f.service.RecordLeadBranch(ctx, tx, tc.checkout.agent, tc.branch); err != nil {
					return err
				}
				requireLeadBranch(t, ctx, tx, tc.checkout, tc.branch)
				return nil
			}); err != nil {
				t.Fatal("The branch report write failed.")
			}
			requireLeadBranch(t, t.Context(), f.observer, tc.checkout, tc.branch)
			f.requireFeed(t, head, "projects", tc.checkout.project, tc.wantSave)
		})
	}
}

type leadCheckoutState struct {
	holder, folderCommit, repositoryCommit *string
}

func requireLeadCheckout(t *testing.T, ctx context.Context, q machines.Querier, c leadCheckout, want leadCheckoutState) {
	t.Helper()
	var holder, folderCommit, repositoryCommit bool
	if err := q.QueryRow(ctx, `
SELECT f.held_by_agent_id IS NOT DISTINCT FROM $4::text,
       f.first_commit IS NOT DISTINCT FROM $5::text AND
           f.root_commits = CASE WHEN $5::text IS NULL THEN '{}'::text[] ELSE ARRAY[$5::text] END,
       r.first_commit IS NOT DISTINCT FROM $6::text AND
           r.root_commits = CASE WHEN $6::text IS NULL THEN '{}'::text[] ELSE ARRAY[$6::text] END
FROM repository_folders f JOIN repositories r ON r.id = f.repository_id
WHERE f.id = $1 AND f.machine_id = $2 AND r.id = $3`,
		c.folder, c.machine, c.repository, want.holder, want.folderCommit, want.repositoryCommit).
		Scan(&holder, &folderCommit, &repositoryCommit); err != nil {
		t.Fatal("The exact checkout and repository could not be read.")
	}
	if !holder {
		t.Error("The checkout reservation differs from the expected holder.")
	}
	if !folderCommit {
		t.Error("The checkout first commit differs from the expected observation.")
	}
	if !repositoryCommit {
		t.Error("The repository first commit differs from the expected projection.")
	}
}

func (f *leadReportDouble) release(t *testing.T, c leadCheckout, agent string, evidence *string, want leadCheckoutState, wantSave bool) {
	t.Helper()
	head := f.feedHead(t)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.ReleaseLeadFolder(ctx, tx, agent, evidence); err != nil {
			return err
		}
		requireLeadCheckout(t, ctx, tx, c, want)
		return nil
	}); err != nil {
		t.Fatal("The cleanup report write failed.")
	}
	requireLeadCheckout(t, t.Context(), f.observer, c, want)
	f.requireFeed(t, head, "repositories", c.repository, wantSave)
}

// TestReleaseLeadFolderFirstCommit holds the release of a lead that started in an unborn checkout:
// its first commit becomes the folder's one root when the folder knows none, and the repository's
// too when the repository knows none or shares it (issue 2033, rule 3). A folder that knows its roots
// keeps them.
func TestReleaseLeadFolderFirstCommit(t *testing.T) {
	t.Parallel()
	f := newLeadReportDouble(t)
	first, other := proto.String(rootOf("first-observed-commit")), proto.String(rootOf("other-checkout-commit"))
	limit := proto.String(strings.Repeat("e", 64))

	for _, tc := range []struct {
		name         string
		before, want leadCheckoutState
		evidence     *string
		wantSave     bool
	}{
		{name: "InitiallyUnborn", evidence: first, want: leadCheckoutState{folderCommit: first, repositoryCommit: first}, wantSave: true},
		{name: "InclusiveByteLimit", evidence: limit, want: leadCheckoutState{folderCommit: limit, repositoryCommit: limit}, wantSave: true},
		{name: "AbsentEvidence", before: leadCheckoutState{folderCommit: first, repositoryCommit: other},
			want: leadCheckoutState{folderCommit: first, repositoryCommit: other}},
		{name: "EqualEvidence", before: leadCheckoutState{folderCommit: first, repositoryCommit: first},
			evidence: first, want: leadCheckoutState{folderCommit: first, repositoryCommit: first}},
		{name: "EqualFolderAndAbsentProjection", before: leadCheckoutState{folderCommit: first},
			evidence: first, want: leadCheckoutState{folderCommit: first}},
		{name: "FolderConflict", before: leadCheckoutState{folderCommit: first},
			evidence: other, want: leadCheckoutState{folderCommit: first}},
		// The repository's set is derived from its attachments' sets, so a set that no attachment
		// holds gives way (review 2 of issue 2033).
		{name: "DifferentRepositoryCommit", before: leadCheckoutState{repositoryCommit: other},
			evidence: first, want: leadCheckoutState{folderCommit: first, repositoryCommit: first}, wantSave: true},
		{name: "RepositoryCommitAgainstSavedFolderCommit", before: leadCheckoutState{folderCommit: first, repositoryCommit: other},
			evidence: other, want: leadCheckoutState{folderCommit: first, repositoryCommit: other}},
		{name: "EmptyEvidence", evidence: proto.String("")},
		{name: "ZeroByte", evidence: proto.String("commit\x00suffix")},
		{name: "InvalidUTF8", evidence: proto.String("\xff")},
		{name: "NotAnIdentifier", evidence: proto.String("first-observed-commit")},
		{name: "UpperCase", evidence: proto.String(strings.ToUpper(*first))},
		{name: "OverByteLimit", evidence: proto.String(*limit + "e")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			repository := seedSprintFiveRepository(t, f.observer)
			c := f.seedCheckout(t, repository, "/work/first-commit", tc.before.folderCommit)
			if tc.before.repositoryCommit != nil {
				execProjectMigrationSQL(t, f.observer, "UPDATE repositories SET first_commit = $2, root_commits = ARRAY[$2] WHERE id = $1",
					repository, tc.before.repositoryCommit)
			}
			f.release(t, c, c.agent, tc.evidence, tc.want, tc.wantSave)
		})
	}

	t.Run("RepositoryLockWithoutProjectionChange", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		repository := seedSprintFiveRepository(t, f.observer)
		c := f.seedCheckout(t, repository, "/work/release-lock", nil)
		head := f.feedHead(t)
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if err := f.service.ReleaseLeadFolder(ctx, tx, c.agent, nil); err != nil {
				return err
			}
			var blocked *pgconn.PgError
			var id string
			err := f.observer.QueryRow(ctx, "SELECT id FROM repositories WHERE id = $1 FOR UPDATE NOWAIT", repository).Scan(&id)
			if !errors.As(err, &blocked) || blocked.Code != "55P03" {
				t.Error("The checkout release did not retain the repository row lock in the report write.")
			}
			requireLeadCheckout(t, ctx, tx, c, leadCheckoutState{})
			return nil
		}); err != nil {
			t.Fatal("The cleanup report write failed.")
		}
		requireLeadCheckout(t, t.Context(), f.observer, c, leadCheckoutState{})
		f.requireFeed(t, head, "repositories", repository, false)
	})

	t.Run("RepositoryUpdateRollback", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		repository := seedSprintFiveRepository(t, f.observer)
		c := f.seedCheckout(t, repository, "/work/release-rollback", nil)
		execProjectMigrationSQL(t, f.observer, `
CREATE FUNCTION fail_lead_release_projection() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'The fixture refused the repository update.'
        USING ERRCODE = '23514', CONSTRAINT = 'lead_release_projection_fault';
END;
$$;
CREATE TRIGGER fail_lead_release_projection BEFORE UPDATE OF first_commit ON repositories
FOR EACH ROW WHEN (OLD.first_commit IS DISTINCT FROM NEW.first_commit)
EXECUTE FUNCTION fail_lead_release_projection();`)
		head := f.feedHead(t)
		err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.ReleaseLeadFolder(ctx, tx, c.agent, first)
		})
		var fault *store.Error
		if !errors.As(err, &fault) || fault.SQLState != "23514" || fault.Constraint != "lead_release_projection_fault" {
			t.Error("The write did not return the injected repository update fault.")
		}
		requireLeadCheckout(t, t.Context(), f.observer, c, leadCheckoutState{holder: &c.agent})
		f.requireFeed(t, head, "repositories", repository, false)

		execProjectMigrationSQL(t, f.observer, "DROP TRIGGER fail_lead_release_projection ON repositories")
		f.release(t, c, c.agent, first, leadCheckoutState{folderCommit: first, repositoryCommit: first}, true)
	})
}

func TestReleaseLeadFolderFence(t *testing.T) {
	t.Parallel()
	f := newLeadReportDouble(t)
	repository := seedSprintFiveRepository(t, f.observer)
	const path = "/work/shared-spelling"
	original := f.seedCheckout(t, repository, path, nil)
	otherMachine := f.seedCheckout(t, repository, path, nil)
	staleCommit := proto.String(rootOf("late-observation"))

	f.release(t, original, original.agent, nil, leadCheckoutState{}, false)
	requireLeadCheckout(t, t.Context(), f.observer, otherMachine, leadCheckoutState{holder: &otherMachine.agent})

	t.Run("MissingHolder", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.release(t, original, original.agent, staleCommit, leadCheckoutState{}, false)
	})

	successor := original
	successor.project, successor.agent = projectMigrationID(t), projectMigrationID(t)
	f.seedProject(t, successor)
	execProjectMigrationSQL(t, f.observer, "UPDATE repository_folders SET held_by_agent_id = $2 WHERE id = $1",
		successor.folder, successor.agent)
	want := leadCheckoutState{holder: &successor.agent}
	for _, tc := range []struct {
		name, agent string
		evidence    *string
	}{
		{name: "DuplicateCleanup", agent: original.agent},
		{name: "StaleEvidence", agent: original.agent, evidence: staleCommit},
		{name: "UnknownLead", agent: projectMigrationID(t), evidence: staleCommit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			f.release(t, successor, tc.agent, tc.evidence, want, false)
			requireLeadCheckout(t, t.Context(), f.observer, otherMachine, leadCheckoutState{holder: &otherMachine.agent})
		})
	}

	t.Run("RemovedFolder", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		execProjectMigrationSQL(t, f.observer, "DELETE FROM repository_folders WHERE id = $1", successor.folder)
		head := f.feedHead(t)
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.ReleaseLeadFolder(ctx, tx, successor.agent, staleCommit)
		}); err != nil {
			t.Fatal("The cleanup for a removed folder returned an error.")
		}
		if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM repository_folders WHERE id = $1)", successor.folder) {
			t.Error("The cleanup recreated the removed folder.")
		}
		requireLeadCheckout(t, t.Context(), f.observer, otherMachine, leadCheckoutState{holder: &otherMachine.agent})
		f.requireFeed(t, head, "repositories", repository, false)
	})
}
