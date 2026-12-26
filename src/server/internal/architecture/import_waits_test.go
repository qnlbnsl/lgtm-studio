package architecture

import (
	"context"
	"slices"
	"testing"
	"time"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// waitingImport is an import on a service whose loop does not tick.
func waitingImport(t *testing.T, f *fixture) (project string, notices *importNotices) {
	t.Helper()
	f.stop()
	notices = new(importNotices)
	f.importModels = &plannedModels{machine: f.machine}
	f.limits.Tick = time.Hour
	f.restart()
	f.svc.importNotices = notices
	project = f.addImport("pending", jobRow{revision: "rev1"})
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part,state,worker_id) VALUES($1,'tests','working','scout')", project); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE agents SET state='idle'")
		return err
	})
	return project, notices
}

// TestTheOwnerRetriesAPartThatStillRuns checks that a part that still waits or runs can be tried again.
// The decision names the run that the owner saw, so a second click never ends the new one.
func TestTheOwnerRetriesAPartThatStillRuns(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		project, notices := waitingImport(t, f)
		explorer := func() (state string) {
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, "SELECT state FROM import_discovery WHERE project_id=$1 AND part='tests'", project).Scan(&state)
			})
			return state
		}
		retry := func(part, attempt string) {
			t.Helper()
			if err := f.decideAttempt(project, part, tryAgain, attempt); err != nil {
				t.Fatalf("The retry of %s got %v.", part, err)
			}
		}
		// A map that waits starts at once.
		retry("architecture", "")
		state, first, _ := f.importPart(project)
		if state != "working" || first == "" {
			t.Fatalf("The waiting map is %s with the job %q.", state, first)
		}
		// A map that runs is replaced, once for each run that the owner saw.
		retry("architecture", "")
		if _, job, _ := f.importPart(project); job != first {
			t.Fatal("A retry that names no run replaced the running map.")
		}
		retry("architecture", first)
		state, second, _ := f.importPart(project)
		if state != "working" || second == first || f.job(first).state != jobCancelled || !f.job(second).running() {
			t.Fatalf("The map is %s with the job %s, and the first job is %v.", state, second, f.job(first).state)
		}
		retry("architecture", first)
		if _, job, _ := f.importPart(project); job != second {
			t.Fatal("A second click replaced the new map.")
		}

		retry("tests", "another scout")
		if explorer() != "working" || len(notices.told) != 0 {
			t.Fatalf("The decision about a former run left the explorer %s, and the lead heard %q.", explorer(), notices.told)
		}
		retry("tests", "scout")
		if explorer() != "pending" || !slices.Equal(notices.told, []string{"tests retry=true"}) {
			t.Fatalf("The explorer is %s, and the lead heard %q.", explorer(), notices.told)
		}
		// An explorer that never started goes to the lead again.
		notices.told = nil
		retry("tests", "scout")
		if explorer() != "pending" || !slices.Equal(notices.told, []string{"tests retry=true"}) {
			t.Fatalf("The waiting explorer is %s, and the lead heard %q.", explorer(), notices.told)
		}
	})
}

// TestADecisionMeetsTheLoopOfTheImports holds the lock of a repository as a decision does, lets the loop
// come, and then takes the part. Both take the repository first, so neither ends in a deadlock.
func TestADecisionMeetsTheLoopOfTheImports(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		project, _ := waitingImport(t, f)
		loop := make(chan error, 1)
		f.write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := lockRepo(ctx, tx, f.repo); err != nil {
				return err
			}
			go func() { loop <- f.svc.reconcileImports(t.Context()) }()
			select {
			case err := <-loop:
				t.Fatalf("The loop did not wait for the repository: %v", err)
			case <-time.After(400 * time.Millisecond):
			}
			_, err := readImportPart(ctx, tx, project, "architecture")
			return err
		})
		if err := <-loop; err != nil {
			t.Fatal(err)
		}
		if state, _, _ := f.importPart(project); state != "working" {
			t.Fatalf("The map is %s.", state)
		}
	})
}

// TestTheEndOfAnImportMeetsTheLoop lets the end of an import come while a write about its map holds the
// repository. The end takes the repository before the project too, so neither ends in a deadlock.
func TestTheEndOfAnImportMeetsTheLoop(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		project, _ := waitingImport(t, f)
		end := make(chan error, 1)
		f.write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := lockRepo(ctx, tx, f.repo); err != nil {
				return err
			}
			go func() {
				end <- f.svc.write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					return f.svc.CancelImport(ctx, tx, project)
				})
			}()
			select {
			case err := <-end:
				t.Fatalf("The end did not wait for the repository: %v", err)
			case <-time.After(400 * time.Millisecond):
			}
			_, err := readImportPart(ctx, tx, project, "architecture")
			return err
		})
		if err := <-end; err != nil {
			t.Fatal(err)
		}
		if state, _, _ := f.importPart(project); state != "interrupted" {
			t.Fatalf("The map is %s.", state)
		}
	})
}

// TestADecisionLeavesTheLeadUnlocked changes the lead while a decision holds its part. The notice of the
// decision waits for the settings, which a change of the lead's model holds while it waits for the lead.
func TestADecisionLeavesTheLeadUnlocked(t *testing.T) {
	t.Parallel()
	f := newPostgresFixture(t)
	project, _ := waitingImport(t, f)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := readImportPart(ctx, tx, project, "tests"); err != nil {
			return err
		}
		limited, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		return f.svc.write(limited, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET state=state WHERE id=(SELECT lead_agent_id FROM projects WHERE id=$1)", project)
			return err
		})
	})
}

// TestADecisionMeetsAReportOfTheMachine holds the lock of the machine as a report of the lead does, lets
// the owner or the loop come, and then takes the lead and the part. Whoever tells the lead needs the
// machine too, so it takes the machine before anything of the import.
func TestADecisionMeetsAReportOfTheMachine(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		project, _ := waitingImport(t, f)
		for _, tc := range []struct {
			name string
			run  func() error
		}{
			{"loop", func() error { return f.svc.reconcileImports(context.Background()) }},
			{"decision about an explorer", func() error { return f.decide(project, "tests", goOn) }},
			{"decision about the map", func() error { return f.decide(project, "architecture", goOn) }},
		} {
			done := make(chan error, 1)
			f.write(func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE machines SET name=name WHERE id=$1", f.machine); err != nil {
					return err
				}
				go func() { done <- tc.run() }()
				select {
				case err := <-done:
					t.Fatalf("The %s did not wait for the machine: %v", tc.name, err)
				case <-time.After(400 * time.Millisecond):
				}
				if _, err := lockRepo(ctx, tx, f.repo); err != nil {
					return err
				}
				_, err := readImportPart(ctx, tx, project, "tests")
				return err
			})
			if err := <-done; err != nil {
				t.Fatalf("The %s got %v.", tc.name, err)
			}
		}
	})
}

// TestAnUnchangedWaitWritesNothing keeps a write open that holds the import. The loop has nothing new to
// store about a map that still waits, so it opens no write of its own and does not wait.
func TestAnUnchangedWaitWritesNothing(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		project, _ := waitingImport(t, f)
		quiet := func(what string) {
			t.Helper()
			f.reconciled()
			f.write(func(ctx context.Context, tx *store.Tx) error {
				if _, err := lockRepo(ctx, tx, f.repo); err != nil {
					return err
				}
				if _, err := readImportPart(ctx, tx, project, "architecture"); err != nil {
					return err
				}
				limited, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				if err := f.svc.reconcileImports(limited); err != nil {
					t.Errorf("The loop writes although %s: %v", what, err)
				}
				return nil
			})
		}
		f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
		quiet("the machine is still away")
		f.chats.mu.Lock()
		f.chats.busy = true
		f.chats.mu.Unlock()
		f.write(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE architecture_repositories SET chat_id='chat' WHERE repository_id=$1", f.repo)
			return err
		})
		f.hub.set(func(h *fakeHub) { delete(h.offline, f.machine) })
		quiet("the agent still answers a question")
	})
}

// The graph of an import's map outlives newer graphs, with the scan that a refresh compares with.
func TestTheMapOfAnImportOutlivesNewerGraphs(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		save := func(job string, seq int64) string {
			id := newID(t)
			info, _ := proto.Marshal(&lgtmv1.ArchitectureGraphInfo{Revision: "rev1"})
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return insertGraph(ctx, tx, graphRow{id: id, repositoryID: f.repo, seq: seq, jobID: job, revision: "rev1", fingerprint: "fp",
					createdAt: time.Now(), folderID: f.folder, machineID: f.machine, info: info}, []byte("plan"), []byte("scan"))
			})
			return id
		}
		job := f.startJob(false, false)
		f.withImports()
		f.addImport("mapped", jobRow{id: job.GetId(), revision: "rev1"})
		mapped := save(job.GetId(), 100)
		var newer []string
		for i := range keptHistory + 3 {
			newer = append(newer, save(newID(t), int64(101+i)))
		}
		f.write(func(ctx context.Context, tx *store.Tx) error { return f.svc.pruneGraphs(ctx, tx, f.repo) })
		kept := func(id string) (exists, scan bool) {
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, "SELECT count(*)>0, count(scan)>0 FROM architecture_graphs WHERE id=$1", id).Scan(&exists, &scan)
			})
			return exists, scan
		}
		if exists, scan := kept(mapped); !exists || !scan {
			t.Errorf("The graph of the import is kept: %t, and its scan: %t.", exists, scan)
		}
		if exists, _ := kept(newer[0]); exists {
			t.Error("An old graph that no import refers to is kept.")
		}
	})
}
