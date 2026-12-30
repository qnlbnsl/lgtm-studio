package architecture

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// meetReport runs a step that reaches an agent, and lets a report of the agent's machine come at the
// moment at which the step wants that machine. The report holds the machine and takes the repository.
// The step and the report must each need one try, because a deadlock ends one of the two.
func (f *fixture) meetReport(name, machine string, step func()) {
	f.t.Helper()
	var once sync.Once
	reached, held, reported := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	contacts := 0
	f.chats.mu.Lock()
	f.chats.contact = func(ctx context.Context, tx *store.Tx) error {
		once.Do(func() { close(reached) })
		select {
		case <-held:
		case <-time.After(300 * time.Millisecond):
		}
		f.chats.mu.Lock()
		contacts++
		f.chats.mu.Unlock()
		_, err := tx.Exec(ctx, "UPDATE machines SET name=name WHERE id=$1", machine)
		return err
	}
	f.chats.mu.Unlock()
	go func() {
		<-reached
		reported <- f.db.Write(context.Background(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE machines SET name=name WHERE id=$1", machine); err != nil {
				return err
			}
			close(held)
			_, err := lockRepo(ctx, tx, f.repo)
			return err
		})
	}()
	step()
	select {
	case err := <-reported:
		if err != nil {
			f.t.Fatalf("%s: the report of the machine got %v.", name, err)
		}
	case <-time.After(20 * time.Second):
		f.t.Fatalf("%s: no report came, or it did not end.", name)
	}
	f.chats.mu.Lock()
	defer f.chats.mu.Unlock()
	f.chats.contact = nil
	if contacts != 1 {
		f.t.Fatalf("%s: the step reached the agent %d times.", name, contacts)
	}
}

func (f *fixture) ask(text string) {
	f.t.Helper()
	if _, err := f.svc.AskArchitecture(f.t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{
		RepositoryId: f.repo, Text: text, Harness: "codex", SignInId: "sign-in-2", EffortId: "high"})); err != nil {
		f.t.Fatalf("The question got %v.", err)
	}
}

// TestAStepThatReachesAnAgentMeetsAReportOfItsMachine checks the order of the locks in every kind of step
// that starts, tells or stops the Architecture agent: the machine comes before the repository.
func TestAStepThatReachesAnAgentMeetsAReportOfItsMachine(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		scan, paths := largeScan(10)
		f.hub.set(func(h *fakeHub) { h.next = scan })
		f.engine.mu.Lock()
		f.engine.described = paths
		f.engine.mu.Unlock()

		var id string
		f.meetReport("the start of the planning", f.machine, func() {
			id = f.startJob(true, false).GetId()
			f.planning(id)
		})
		f.meetReport("the reminder", f.machine, func() {
			f.turnEnds(f.agentNow(), f.machine)
			f.until("the reminder is recorded", func() bool { return f.job(id).nudged })
		})
		if result := f.submit(f.agentNow(), goodPlan()); !result.GetAccepted() {
			t.Fatalf("The plan was refused: %v", result)
		}
		f.until("the job describes", func() bool { return f.job(id).describing() })
		f.describe(f.agentNow(), batch(paths[:3])...)
		f.meetReport("the next round of descriptions", f.machine, func() {
			f.turnEnds(f.agentNow(), f.machine)
			f.until("the round is recorded", func() bool { return f.job(id).describeRounds == 1 })
		})
		f.meetReport("the cancel", f.machine, func() { f.cancel(id) })
		f.idle()
		f.meetReport("the retry of the descriptions", f.machine, func() {
			reply, err := f.retry()
			if err != nil {
				t.Fatal(err)
			}
			id = reply.GetJob().GetId()
			f.until("the retry describes", func() bool { return f.job(id).describing() && f.job(id).describingStartedAt != nil })
		})
		f.cancel(id)
		f.idle()
		f.meetReport("the first question", f.machine, func() { f.ask("How does a request reach the server?") })
		f.meetReport("the next question", f.machine, func() { f.ask("Which part answers it?") })
		f.meetReport("the start of a blueprint", f.machine, func() {
			id = f.startBlueprint(breadSpecification, "docs/bakery.md", "").GetId()
			f.until("the blueprint is planned", func() bool { return f.job(id).planningStartedAt != nil })
		})
		f.turnEnds(f.agentNow(), f.machine)
		f.until("the blueprint is reminded", func() bool { return f.job(id).nudged })
		f.meetReport("the end of a blueprint", f.machine, func() {
			f.turnEnds(f.agentNow(), f.machine)
			f.ended(id)
		})
	})
}

// TestTheLimitOfThePlanningMeetsAReportOfTheMachine checks the step that stops an agent which plans too long.
func TestTheLimitOfThePlanningMeetsAReportOfTheMachine(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		f.stop()
		f.limits.PlanningLimit = time.Second
		f.restart()
		id := f.startJob(true, false).GetId()
		f.planning(id)
		f.meetReport("the end of the planning time", f.machine, func() { f.ended(id) })
	})
}

// TestADecisionMeetsAPlanningStart is the case of an import: the map starts its agent while the owner
// goes on without it, and the lead of the import hears about that on the same machine.
func TestADecisionMeetsAPlanningStart(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		project, _ := waitingImport(t, f)
		reached, decided := make(chan struct{}), make(chan error, 1)
		var once sync.Once
		starts := 0
		f.chats.mu.Lock()
		f.chats.contact = func(ctx context.Context, tx *store.Tx) error {
			once.Do(func() { close(reached) })
			time.Sleep(300 * time.Millisecond)
			starts++
			_, err := tx.Exec(ctx, "UPDATE machines SET name=name WHERE id=$1", f.machine)
			return err
		}
		f.chats.mu.Unlock()
		f.reconciled()
		go func() {
			<-reached
			decided <- f.decide(project, "architecture", goOn)
		}()
		if err := <-decided; err != nil {
			t.Fatalf("The decision got %v.", err)
		}
		_, job, _ := f.importPart(project)
		f.planning(job)
		f.chats.mu.Lock()
		defer f.chats.mu.Unlock()
		if starts != 1 || len(f.chats.starts) != 1 {
			t.Fatalf("The planning needed %d tries and started %d agents.", starts, len(f.chats.starts))
		}
	})
}

// TestAnAgentOnAnotherMachineIsLockedFirst checks a new conversation that ends an earlier one on another
// machine. The step takes both machines before the repository, and it looks again when an agent appeared
// on a further machine while it waited.
func TestAnAgentOnAnotherMachineIsLockedFirst(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		f.succeed(false)
		f.idle()
		f.chats.mu.Lock()
		f.chats.living = []string{f.otherMachine}
		f.chats.mu.Unlock()
		f.meetReport("the question", f.otherMachine, func() { f.ask("How does a request reach the server?") })
	})
}

// TestAWriteTakesAMachineThatAppearsWhileItWaits checks an agent that starts on a further machine while a
// step waits for the first one. The step begins again and holds both machines.
func TestAWriteTakesAMachineThatAppearsWhileItWaits(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		reads, writes := 0, 0
		err := f.svc.write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			writes++
			_, err := lockMachinesAndRepo(ctx, tx, f.repo, func() ([]string, error) {
				if reads++; reads == 1 {
					return []string{f.machine}, nil
				}
				return []string{f.otherMachine, f.machine}, nil
			})
			return err
		})
		if err != nil || writes != 2 || reads != 4 {
			t.Fatalf("The write ran %d times with %d reads and got %v.", writes, reads, err)
		}
	})
}

// TestTheEndOfAnImportMeetsAReportOfItsMachine ends an import whose map plans, once by the owner and once
// by a step of the map that finds the ended import. A report holds the machine before either begins, and
// it takes the repository while they wait. Both stop the Architecture agent, so they need the machine too.
func TestTheEndOfAnImportMeetsAReportOfItsMachine(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(f *fixture, project, job string) error{
		"the end by the owner": func(f *fixture, project, _ string) error {
			return f.db.Write(context.Background(), func(ctx context.Context, tx *store.Tx) error { return f.svc.CancelImport(ctx, tx, project) })
		},
		"a step of the map": func(f *fixture, _, job string) error {
			_, err := f.svc.mutate(context.Background(), job, holdRepository, func(context.Context, *store.Tx, *jobRow, repoRow) error {
				return errors.New("the step changed the map of an ended import")
			})
			if errors.Is(err, errStopped) {
				return nil
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			onBothStores(t, func(t *testing.T, f *fixture) {
				project, _ := waitingImport(t, f)
				f.reconciled()
				_, job, _ := f.importPart(project)
				f.planning(job)
				if name == "a step of the map" {
					f.write(func(ctx context.Context, tx *store.Tx) error {
						_, err := tx.Exec(ctx, "UPDATE projects SET import_end_requested=true WHERE id=$1", project)
						return err
					})
				}
				done := make(chan error, 1)
				f.write(func(ctx context.Context, tx *store.Tx) error {
					if _, err := tx.Exec(ctx, "UPDATE machines SET name=name WHERE id=$1", f.machine); err != nil {
						return err
					}
					go func() { done <- end(f, project, job) }()
					select {
					case err := <-done:
						t.Fatalf("The end did not wait for the machine: %v", err)
					case <-time.After(400 * time.Millisecond):
					}
					_, err := lockRepo(ctx, tx, f.repo)
					return err
				})
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if state := f.job(job).state; state != jobCancelled || len(f.chats.interrupted()) != 1 {
					t.Fatalf("The job is %v, and its agent was stopped %d times.", state, len(f.chats.interrupted()))
				}
			})
		})
	}
}
