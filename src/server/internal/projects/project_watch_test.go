package projects_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const watchedProjectTopic = "projects"

func openProjectsWatch(t *testing.T, client lgtmv1connect.ProjectServiceClient) *connect.ServerStreamForClient[webv1.WatchProjectsResponse] {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), storetest.ObservationTimeout)
	t.Cleanup(cancel)
	stream, err := client.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
	if err != nil {
		t.Fatalf("The project watch request failed before returning a stream. The code was %v.", connect.CodeOf(err))
	}
	t.Cleanup(func() { _ = stream.Close() })
	return stream
}

func nextWatchedProject(t *testing.T, stream *connect.ServerStreamForClient[webv1.WatchProjectsResponse], frame string) *webv1.WatchProjectsResponse {
	t.Helper()
	if !stream.Receive() {
		t.Fatalf("The project watch ended before %s. The code was %v.", frame, connect.CodeOf(stream.Err()))
	}
	return stream.Msg()
}

func requireProjectsWatchEnd(t *testing.T, stream *connect.ServerStreamForClient[webv1.WatchProjectsResponse], after string, code connect.Code, sentence string) {
	t.Helper()
	if stream.Receive() {
		t.Fatalf("The project watch sent a data frame after %s.", after)
	}
	var rpcErr *connect.Error
	if !errors.As(stream.Err(), &rpcErr) || rpcErr.Code() != code || rpcErr.Message() != sentence {
		t.Fatalf("The project watch returned code %v after %s. Want %v with the fixed sentence.", connect.CodeOf(stream.Err()), after, code)
	}
}

func requireWatchedProjectPosition(t *testing.T, frame *webv1.WatchProjectsResponse, position uint64) {
	t.Helper()
	if frame.GetPosition() == nil || frame.GetPosition().GetValue() != position {
		t.Fatalf("The project frame returned position %d. Want committed position %d.", frame.GetPosition().GetValue(), position)
	}
}

func requireWatchedProjectSnapshot(t *testing.T, frame *webv1.WatchProjectsResponse, position uint64, want ...*webv1.Project) {
	t.Helper()
	requireWatchedProjectPosition(t, frame, position)
	if frame.GetAll() == nil || len(frame.GetAll().GetProjects()) != len(want) {
		t.Fatalf("The first project frame must contain a ProjectList with %d projects.", len(want))
	}
	for i, got := range frame.GetAll().GetProjects() {
		if !proto.Equal(got, want[i]) {
			t.Fatalf("Snapshot entry %d did not contain the ordered, complete project with its historical identifiers and original goal.", i)
		}
	}
}

func requireWatchedProjectSave(t *testing.T, frame *webv1.WatchProjectsResponse, position uint64, want *webv1.Project) {
	t.Helper()
	requireWatchedProjectPosition(t, frame, position)
	if !proto.Equal(frame.GetSaved(), want) {
		t.Fatal("The save did not contain the complete current project with its historical identifiers and original goal.")
	}
}

func watchedProjectSeed(t *testing.T, name string) (*webv1.Project, *webv1.Repository) {
	t.Helper()
	repository := watchSeedRepository(t, name)
	return &webv1.Project{
		Id:           projectMigrationID(t),
		RepositoryId: repository.Id,
		FolderId:     projectMigrationID(t),
		RunnerId:     projectMigrationID(t),
		LeadAgentId:  projectMigrationID(t),
		Name:         name,
		Code:         "A01",
		Goal:         "  Read\tthe\nworkspace notes and preserve spacing.  ",
	}, repository
}

func insertWatchedProject(ctx context.Context, tx *store.Tx, project *webv1.Project, repository *webv1.Repository) error {
	if err := insertWatchRepository(ctx, tx, repository); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, branch)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, project.Id, project.RepositoryId, project.FolderId,
		project.RunnerId, project.LeadAgentId, project.Name, project.Goal, project.Branch)
	if err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: watchedProjectTopic, Key: project.Id, Change: store.Saved})
}

func TestWatchProjectsSnapshotAndChanges(t *testing.T) {
	t.Parallel()
	t.Run("Empty", func(t *testing.T) {
		t.Parallel()
		db := newProjectWatchStore(t, nil)
		sessions := auth.NewSessions(db, auth.Password{})
		base, _ := watchSessionContext(t, sessions)
		appendUnrelatedProjectWatchReferences(t, db, 1)
		head := projectWatchHead(t, db)
		client, deadline := serveProjectWatch(t, db, sessions, base)
		stream := openProjectsWatch(t, client)
		requireWatchedProjectSnapshot(t, nextWatchedProject(t, stream, "the empty snapshot"), head)
		if !deadline.Load() {
			t.Fatal("The project snapshot send did not set a write deadline.")
		}
	})

	t.Run("OrderedSnapshotAndSaves", func(t *testing.T) {
		t.Parallel()
		base := newOperationFixture(t)
		base.approve(t)
		f := newCreateProjectFixture(t, base)
		f.applyLimit(t, f.machine, 2)
		service := f.projectService(t, f.db, f.commands)
		sessions := auth.NewSessions(f.db, auth.Password{})
		guarded, _ := watchSessionContext(t, sessions)
		repositoryID := seedSprintFiveRepository(t, f.observer)
		folder := f.addFolder(t, f.machine, repositoryID, "/work/watched-project", nil)
		first, firstRepository := watchedProjectSeed(t, "First project")
		second, secondRepository := watchedProjectSeed(t, "Second project")
		first.Branch = proto.String("work/earlier-branch")
		if strings.Compare(first.Id, second.Id) > 0 {
			first, second = second, first
			firstRepository, secondRepository = secondRepository, firstRepository
		}
		first.Name, second.Name = "Zulu project", "Alpha project"
		// The seeded projects still have their original checkout identifiers after the memberships are gone.
		head := writeWatchSeed(t, f.db, func(ctx context.Context, tx *store.Tx) error {
			if err := insertWatchedProject(ctx, tx, second, secondRepository); err != nil {
				return err
			}
			return insertWatchedProject(ctx, tx, first, firstRepository)
		})
		client, _ := serveProjectWatch(t, f.db, sessions, guarded)
		stream := openProjectsWatch(t, client)
		requireWatchedProjectSnapshot(t, nextWatchedProject(t, stream, "the ordered snapshot"), head, first, second)

		request := createProjectRequest(f.machine, repositoryID)
		request.Goal = "  Track\tthis\nproject through branch reporting.  "
		created := requireCreatedProject(t, runCreateProject(guarded, service, request, "watch-project-create-fixture"))
		want := &webv1.Project{
			Id: created.GetProjectId(), RepositoryId: repositoryID, FolderId: folder.id,
			RunnerId: f.machine, LeadAgentId: created.GetLeadAgentId(), Name: "Track this project", Goal: request.Goal,
			// From stage 1 a work project has the server's branch and a merge target from its creation.
			Kind: webv1.ProjectKind_PROJECT_KIND_WORK, MergeTarget: "main", Code: "A01",
			Branch: proto.String(wantProjectBranch("Track this project", created.GetProjectId())),
		}
		var createdAt uint64
		if err := f.observer.QueryRow(t.Context(), `
SELECT position FROM feed WHERE topic = 'projects' AND scope = '' AND key = $1 AND change = 'saved'`, want.Id).Scan(&createdAt); err != nil {
			t.Fatal("The observer could not read the committed project create reference.")
		}
		if createdAt <= head {
			t.Fatal("The create must commit a project reference after the snapshot position.")
		}
		requireWatchedProjectSave(t, nextWatchedProject(t, stream, "the committed create"), createdAt, want)

		want.Branch = proto.String("work/reported-branch")
		branchAt := writeWatchSeed(t, f.db, func(ctx context.Context, tx *store.Tx) error {
			// Agents hands Projects the already correlated branch report through this callback.
			return service.RecordLeadBranch(ctx, tx, want.LeadAgentId, want.Branch)
		})
		if branchAt <= createdAt {
			t.Fatal("The branch report must commit a project reference after the create position.")
		}
		requireWatchedProjectSave(t, nextWatchedProject(t, stream, "the committed branch report"), branchAt, want)

		// No Sprint 5 project writer removes projects. A seeded reference tests the response arm.
		removedID := projectMigrationID(t)
		removedAt := writeWatchSeed(t, f.db, func(_ context.Context, tx *store.Tx) error {
			return tx.Record(store.ChangeRef{Topic: watchedProjectTopic, Key: removedID, Change: store.Removed})
		})
		removed := nextWatchedProject(t, stream, "the seeded removal reference")
		requireWatchedProjectPosition(t, removed, removedAt)
		if removed.GetRemovedId() != removedID {
			t.Fatal("The project watch omitted the removed identifier from the matching reference.")
		}
	})

	t.Run("AtomicSnapshot", func(t *testing.T) {
		t.Parallel()
		reachedHead, enter := storetest.Signal(t)
		releaseHead, release := storetest.Signal(t)
		defer release()
		db := newProjectWatchStore(t, &watchSnapshotBarrier{enter: enter, release: releaseHead})
		sessions := auth.NewSessions(db, auth.Password{})
		base, _ := watchSessionContext(t, sessions)
		project, repository := watchedProjectSeed(t, "Snapshot project")
		previous := writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
			return insertWatchedProject(ctx, tx, project, repository)
		})
		client, _ := serveProjectWatch(t, db, sessions, base)
		ctx, cancel := context.WithTimeout(t.Context(), storetest.ObservationTimeout)
		defer cancel()
		type snapshotResult struct {
			stream   *connect.ServerStreamForClient[webv1.WatchProjectsResponse]
			received bool
		}
		first := storetest.Start(t, func() snapshotResult {
			stream, err := client.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
			if err != nil {
				return snapshotResult{}
			}
			return snapshotResult{stream: stream, received: stream.Receive()}
		})
		select {
		case <-reachedHead:
		case <-first.Done():
			t.Fatal("The project watch ended or sent a frame before reading the snapshot feed head.")
		case <-time.After(storetest.ObservationTimeout):
			t.Fatal("The project watch did not reach the snapshot feed head query.")
		}
		changed := proto.CloneOf(project)
		changed.Branch = proto.String("work/committed-during-snapshot")
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE projects SET branch = $2 WHERE id = $1", changed.Id, changed.Branch); err != nil {
				return err
			}
			return tx.Record(store.ChangeRef{Topic: watchedProjectTopic, Key: changed.Id, Change: store.Saved})
		}); err != nil {
			t.Fatal("The competing project write did not commit while the snapshot was held.")
		}
		release()
		result := first.Wait(t)
		if result.stream != nil {
			t.Cleanup(func() { _ = result.stream.Close() })
		}
		if !result.received {
			t.Fatal("The project watch ended before the snapshot from before the competing commit.")
		}
		position := projectWatchHead(t, db)
		requireWatchedProjectSnapshot(t, result.stream.Msg(), previous, project)
		requireWatchedProjectSave(t, nextWatchedProject(t, result.stream, "the save after the snapshot head"), position, changed)
	})

	// A save names one project, and the watch loads that project, not the newest one (issue 1741).
	t.Run("OlderProjectSave", func(t *testing.T) {
		t.Parallel()
		db := newProjectWatchStore(t, nil)
		sessions := auth.NewSessions(db, auth.Password{})
		base, _ := watchSessionContext(t, sessions)
		older, olderRepository := watchedProjectSeed(t, "Older project")
		newer, newerRepository := watchedProjectSeed(t, "Newer project")
		third, thirdRepository := watchedProjectSeed(t, "Third project")
		head := writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
			for _, seed := range []struct {
				project    *webv1.Project
				repository *webv1.Repository
			}{{older, olderRepository}, {newer, newerRepository}, {third, thirdRepository}} {
				if err := insertWatchedProject(ctx, tx, seed.project, seed.repository); err != nil {
					return err
				}
			}
			return nil
		})
		ordered := []*webv1.Project{older, newer, third}
		slices.SortFunc(ordered, func(a, b *webv1.Project) int { return strings.Compare(a.Id, b.Id) })
		client, _ := serveProjectWatch(t, db, sessions, base)
		stream := openProjectsWatch(t, client)
		requireWatchedProjectSnapshot(t, nextWatchedProject(t, stream, "the snapshot of three projects"), head, ordered...)

		// The saved project has neither the highest identifier nor the last write.
		target := ordered[0]
		if target.Id == third.Id {
			target = ordered[1]
		}
		changed := proto.CloneOf(target)
		changed.Branch = proto.String("work/older-project-branch")
		position := writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE projects SET branch = $2 WHERE id = $1", changed.Id, changed.Branch); err != nil {
				return err
			}
			return tx.Record(store.ChangeRef{Topic: watchedProjectTopic, Key: changed.Id, Change: store.Saved})
		})
		requireWatchedProjectSave(t, nextWatchedProject(t, stream, "the save of the older project"), position, changed)
	})

	t.Run("Refresh", func(t *testing.T) {
		t.Parallel()
		db := newProjectWatchStore(t, nil)
		sessions := auth.NewSessions(db, auth.Password{})
		base, _ := watchSessionContext(t, sessions)
		project, repository := watchedProjectSeed(t, "Refresh project")
		head := writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
			return insertWatchedProject(ctx, tx, project, repository)
		})
		client, _ := serveProjectWatch(t, db, sessions, base)
		stream := openProjectsWatch(t, client)
		requireWatchedProjectSnapshot(t, nextWatchedProject(t, stream, "the snapshot before refresh"), head, project)

		changed := proto.CloneOf(project)
		changed.Branch = proto.String("work/refreshed-branch")
		position := writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE projects SET branch = $2 WHERE id = $1", changed.Id, changed.Branch); err != nil {
				return err
			}
			return tx.RecordOnce(store.ChangeRef{Topic: watchedProjectTopic, Key: watchRefreshReference, Change: store.Saved})
		})
		requireProjectsWatchEnd(t, stream, "the project refresh", connect.CodeAborted, "The watch fell behind and must be reopened.")
		reopened := openProjectsWatch(t, client)
		requireWatchedProjectSnapshot(t, nextWatchedProject(t, reopened, "the replacement project snapshot"), position, changed)
	})
}

func TestWatchProjectsRetainsRemovedMachineName(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t, false)
	project, _ := seedHeldRemovalProject(t, f.reportFixture)
	sessions := auth.NewSessions(f.db, auth.Password{})
	base, _ := watchSessionContext(t, sessions)
	client, _ := serveProjectWatch(t, f.db, sessions, base)
	watch := openProjectsWatch(t, client)
	requireWatchedProjectSnapshot(t, nextWatchedProject(t, watch, "the project before machine removal"), projectWatchHead(t, f.db), project)

	const lastName = "Renamed build machine"
	f.exec(t, "UPDATE machines SET name = $2 WHERE id = $1", f.machine, lastName)
	requireRemovalSuccess(t, f.remove(t.Context(), f.machine, ""))
	f.requireRemovedMachine(t, f.machine)
	reopened := openProjectsWatch(t, client)
	project.RemovedMachineName = new(lastName)
	requireWatchedProjectSnapshot(t, nextWatchedProject(t, reopened, "the project with the removed machine name"), projectWatchHead(t, f.db), project)
	requireProjectsWatchEnd(t, watch, "the machine removal", connect.CodeAborted, "The watch fell behind and must be reopened.")
}

func TestWatchProjectsSession(t *testing.T) {
	t.Parallel()
	t.Run("Unauthenticated", func(t *testing.T) {
		t.Parallel()
		db := newProjectWatchStore(t, nil)
		sessions := auth.NewSessions(db, auth.Password{})
		client, _ := serveProjectWatch(t, db, sessions, t.Context())
		requireProjectsWatchEnd(t, openProjectsWatch(t, client), "opening without a verifier", connect.CodeUnauthenticated, "Sign in to continue.")
	})

	for _, scenario := range []struct {
		name    string
		refresh bool
	}{{"ExpiredBeforeSave", false}, {"ExpiredBeforeRefresh", true}} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			start := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
			db, _, setClock := authtest.ClockStore(t, start, auth.Migrations(), machines.Migrations(), projects.Migrations(), workflow.Migrations())
			sessions := auth.NewSessions(db, auth.Password{})
			base, verifier := watchSessionContext(t, sessions)
			head := projectWatchHead(t, db)
			client, _ := serveProjectWatch(t, db, sessions, base)
			stream := openProjectsWatch(t, client)
			requireWatchedProjectSnapshot(t, nextWatchedProject(t, stream, "the snapshot before session expiry"), head)
			setClock(start.Add((auth.SessionMaxAgeSeconds + 1) * time.Second))
			if !errors.Is(sessions.Check(t.Context(), verifier), auth.ErrNoSession) {
				t.Fatal("The fixture session must expire before the change commits.")
			}
			project, repository := watchedProjectSeed(t, "Project after session expiry")
			writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
				if scenario.refresh {
					return tx.RecordOnce(store.ChangeRef{Topic: watchedProjectTopic, Key: watchRefreshReference, Change: store.Saved})
				}
				return insertWatchedProject(ctx, tx, project, repository)
			})
			requireProjectsWatchEnd(t, stream, "expiry and the committed reference", connect.CodeUnauthenticated, "Sign in again to reopen this watch.")
			requireProjectsWatchEnd(t, openProjectsWatch(t, client), "reopening with the expired verifier", connect.CodeUnauthenticated, "Sign in to continue.")
		})
	}

	t.Run("Lag", func(t *testing.T) {
		t.Parallel()
		db := newProjectWatchStore(t, nil)
		sessions := auth.NewSessions(db, auth.Password{})
		base, _ := watchSessionContext(t, sessions)
		head := projectWatchHead(t, db)
		client, writer, _ := serveHeldProjectWatch(t, db, sessions, base)
		stream := openProjectsWatch(t, client)
		requireWatchedProjectSnapshot(t, nextWatchedProject(t, stream, "the snapshot before lag"), head)
		writer.armed.Store(true)
		project, repository := watchedProjectSeed(t, "Held project save")
		writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
			return insertWatchedProject(ctx, tx, project, repository)
		})
		storetest.Receive(t, "the project watch entering its held saved send", writer.entered)
		// The held project reference counts toward the limit until its send completes.
		appendUnrelatedProjectWatchReferences(t, db, store.MaxWatchLag-1)
		storetest.Receive(t, "the lag cutoff interrupting the held project send", writer.canceled)
		requireProjectsWatchEnd(t, stream, "natural follower lag", connect.CodeAborted, "The watch fell behind and must be reopened.")
	})
}
