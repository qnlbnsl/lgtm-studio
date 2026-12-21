package link

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/harness"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSprint5ApprovedInventoryBoundsScanOvertakes(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		f := newSprint5InventoryFixture(t, nil)
		f.seed(t)

		type probe struct {
			order   int
			release chan struct{}
		}
		probes := make(chan probe, 8)
		var probeOrder atomic.Int32
		runReportProbes.scan = func(ctx context.Context, _ harness.ScanOptions) []harness.Found {
			p := probe{order: int(probeOrder.Add(1)), release: make(chan struct{})}
			probes <- p
			select {
			case <-p.release:
				return []harness.Found{{Harness: harness.Claude, Installed: true, Version: fmt.Sprintf("1.0.%d", p.order)}}
			case <-ctx.Done():
				return nil
			}
		}

		cancel, done := f.start(t)
		defer cancel()
		stream, hello := f.open(t, false, 1, 0)
		f.runtime(t)
		stream.send(welcomeFrame(runWelcome(approvedApproval, 1, hello.GetLastEventNumber())))

		reports := make(map[int]uint64)
		results := make(map[string]*linkv1.CommandResult)
		next := hello.GetLastEventNumber() + 1
		lastProbe := 0
		var facts, starts uint64
		observe := func() {
			t.Helper()
			synctest.Wait()
			for {
				select {
				case read := <-stream.frames:
					if read.err != nil {
						t.Fatal("the approved stream closed during the scan sequence")
					}
					if read.frame.GetHeartbeat() != nil {
						stream.send(ackHeartbeat())
						continue
					}
					if result := read.frame.GetCommandResult(); result != nil {
						results[result.GetCommandId()] = result
						continue
					}
					event := read.frame.GetEvent()
					if event == nil || event.GetNumber() != next {
						t.Fatal("the approved stream broke its numbered event sequence")
					}
					next++
					switch {
					case event.GetFacts() != nil && facts == 0 && len(reports) == 0 && starts == 0:
						facts = event.GetNumber()
					case event.GetHarnessesFound() != nil && facts != 0:
						var order int
						for _, row := range event.GetHarnessesFound().GetHarnesses() {
							if row.GetName() == string(harness.Claude) {
								_, _ = fmt.Sscanf(row.GetVersion(), "1.0.%d", &order)
								break
							}
						}
						if order <= lastProbe {
							t.Fatal("an older harness observation was numbered after a newer one")
						}
						lastProbe = order
						reports[order] = event.GetNumber()
					case event.GetAgentStarts() != nil && len(reports) != 0 && starts == 0:
						starts = event.GetNumber()
					default:
						t.Fatal("the approved stream did not number Facts, HarnessesFound and AgentStarts in order")
					}
				default:
					return
				}
			}
		}
		takeProbe := func() probe {
			select {
			case p := <-probes:
				return p
			default:
				return probe{}
			}
		}

		observe()
		approved := takeProbe()
		if approved.order == 0 || facts == 0 {
			t.Fatal("the approved Facts did not precede the held harness observation")
		}

		overtakes := 0
		laterProbeStartedEarly := false
		for i := range 3 {
			if overtakes != 0 && starts == 0 && approved.order == 0 {
				t.Error("after an overtake the generation neither used the committed observation nor began its recapture")
			}
			cmd := scanCommand(i+1, 1, time.Now().Add(time.Minute))
			competesWithApproval := approved.order != 0 && starts == 0
			stream.send(commandFrame(cmd))
			observe()
			requested := takeProbe()
			if requested.order != 0 {
				if approved.order != 0 && overtakes != 0 && starts == 0 {
					laterProbeStartedEarly = true
				}
				close(requested.release)
				observe()
				if approved.order != 0 && reports[requested.order] != 0 {
					overtakes++
				}
			}

			// Give a recapture priority if the command was deferred, and give
			// every admitted command's probe a chance to finish.
			if approved.order != 0 {
				close(approved.release)
				observe()
			}
			if results[cmd.GetId()] == nil {
				pending := receiveNow(t, probes, "the requested scan neither settled nor started after the held capture was released")
				if requested.order == 0 {
					requested = pending
				}
				close(pending.release)
				observe()
			}
			result := results[cmd.GetId()]
			if result == nil || result.GetAttempt() != cmd.GetAttempt() {
				t.Fatal("the requested scan did not settle its exact attempt")
			}
			switch number := reports[requested.order]; result.GetOutcome() {
			case linkv1.CommandOutcome_COMMAND_OUTCOME_DONE:
				if number == 0 || result.GetLastEventNumber() < number {
					t.Fatal("a done scan did not cover its own numbered observation")
				}
			case linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED:
				if number != 0 {
					t.Fatal("a failed scan numbered its observation")
				}
				if !competesWithApproval {
					t.Fatal("a requested scan failed without a competing approved observation")
				}
			default:
				t.Fatal("a requested scan did not settle as done or failed")
			}
			approved = takeProbe()
		}

		if overtakes > 1 {
			t.Fatalf("requested scans overtook the approved observation %d times, want at most one", overtakes)
		}
		if laterProbeStartedEarly {
			t.Error("a later requested probe started while the protected recapture was still held")
		}
		if approved.order != 0 {
			close(approved.release)
			observe()
		}
		if starts == 0 {
			t.Fatal("AgentStarts did not take a number after the bounded scan sequence")
		}
		cancel()
		f.stop(t, done, nil)
	})
}
