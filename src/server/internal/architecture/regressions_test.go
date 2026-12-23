package architecture

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// routedScan is the real fixture's scan with one route that the order store answers.
func routedScan(revision, address, symbol string) *linkv1.ArchitectureScan {
	scan := realScan(revision)
	for _, file := range scan.GetFiles() {
		file.Signature = "offers " + file.GetPath()
		file.Hash = "same " + file.GetPath()
		if file.GetPath() == "server/orders/store.go" {
			// The handler of the route is in this file, so its content follows the handler.
			file.Hash += " " + symbol
		}
	}
	scan.Endpoints = append(scan.Endpoints, &linkv1.ArchitectureScanEndpoint{Id: "http POST " + address, Method: "POST", Address: address,
		Path: "server/orders/store.go", Line: 12, Symbol: symbol, Process: "server"})
	return scan
}

func TestAChangedRouteAsksForItsOwnDescription(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, aChangedRouteAsksForItsOwnDescription)
}

// aChangedRouteAsksForItsOwnDescription follows a route through two refreshes: a new handler of
// the same address asks for a new look at its description, and a new address is a new route that
// needs a description of its own, while the old one leaves the count.
func aChangedRouteAsksForItsOwnDescription(t *testing.T, f *fixture) {
	f.hub.set(func(h *fakeHub) { h.next = routedScan("1111111111111111111111111111111111111111", "/orders", "Save") })
	started := f.startJob(true, false)
	f.planning(started.GetId())
	if result := f.submit("agent-1", realPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %s", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	pending := f.describe("agent-1").GetArchitecture().GetText()
	if !strings.Contains(pending, "e:http POST /orders") {
		t.Fatalf("The route is not among the items that need a description: %q", pending)
	}
	f.describe("agent-1", append(shopDescriptions(), description("e:http POST /orders", "Order intake", "Accepts a new order from a buyer's basket."))...)
	if job := f.ended(started.GetId()); job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || job.descriptionsNeeded != 5 {
		t.Fatalf("The route was not counted: %v %d", job.analysis, job.descriptionsNeeded)
	}

	// The same address, answered by another handler: the description needs a new look.
	f.hub.set(func(h *fakeHub) { h.next = routedScan("2222222222222222222222222222222222222222", "/orders", "Accept") })
	f.succeed(true)
	if info := f.state(f.repo).GetGraph(); info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL ||
		!strings.Contains(info.GetIncompleteSentence(), "1 file or route") && !strings.Contains(info.GetIncompleteSentence(), "need a new look") &&
			!strings.Contains(info.GetIncompleteSentence(), "needs a new look") {
		t.Fatalf("A route with a new handler kept its description as if nothing changed: %v", info)
	}

	// A new address is a new route: it needs a description, and the old route counts no more.
	f.hub.set(func(h *fakeHub) {
		h.next = routedScan("3333333333333333333333333333333333333333", "/basket/orders", "Save")
	})
	f.succeed(true)
	info := f.state(f.repo).GetGraph()
	if info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || info.GetDescriptionsRequired() != 5 ||
		info.GetDescriptionsDone() != 4 {
		t.Fatalf("A route at a new address does not need its own description: %v", info)
	}
	if _, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: info.GetId(), ItemId: "e:http POST /orders"})); code(err) != connect.CodeNotFound {
		t.Fatalf("The old route is still on the map: %v", err)
	}
}

func TestASecondRunnerWaitsForTheRunningAnalysis(t *testing.T) {
	t.Parallel()
	onBothStores(t, aSecondRunnerWaitsForTheRunningAnalysis)
}

// aSecondRunnerWaitsForTheRunningAnalysis keeps one analysis per repository when the repository
// is checked out on two clients: a start from the second client, also a refresh, returns the
// running job of the first, and a start after it ended runs on the second client.
func aSecondRunnerWaitsForTheRunningAnalysis(t *testing.T, f *fixture) {
	laptopFolder := newID(t)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ($1, $2, $3, '/work/shop')`,
			laptopFolder, f.repo, f.otherMachine)
		return err
	})
	first := f.startJob(true, false)
	f.planning(first.GetId())
	for _, refresh := range []bool{false, true} {
		request := f.startRequest(true, refresh)
		request.Checkout = f.checkout(laptopFolder)
		response, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(request))
		if err != nil || !response.Msg.GetAlreadyRunning() || response.Msg.GetJob().GetId() != first.GetId() {
			t.Fatalf("A start from the second client did not wait for the running analysis: %v %v", response, err)
		}
	}
	if n := f.rows("architecture_jobs", f.repo); n != 1 {
		t.Fatalf("The second client started %d jobs", n)
	}
	// The dedicated agent of the first runner is the only caller of the tools.
	if response := f.tool("agent-1", f.otherMachine, &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_SubmitPlan{SubmitPlan: goodPlan()}}); response.GetRefusal() == nil {
		t.Fatalf("A plan from the second client was not refused: %v", response)
	}
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan of the first runner was refused: %s", result.GetText())
	}
	f.ended(first.GetId())
	request := f.startRequest(false, true)
	request.Checkout = f.checkout(laptopFolder)
	response, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(request))
	if err != nil || response.Msg.GetAlreadyRunning() {
		t.Fatalf("The second client could not start after the first ended: %v %v", response, err)
	}
	if job := f.ended(response.Msg.GetJob().GetId()); job.state != jobSucceeded || job.machineID != f.otherMachine {
		t.Fatalf("The analysis did not run on the second client: %v %s", job.state, job.machineID)
	}
}

func TestALostAgentEndsTheDescribingStepAtOnce(t *testing.T) {
	t.Parallel()
	onBothStores(t, aLostAgentEndsTheDescribingStepAtOnce)
}

// aLostAgentEndsTheDescribingStepAtOnce covers a connection that drops right after the plan was
// accepted, before the server asked for more descriptions: the job ends partial with a sentence
// instead of waiting for the time limit.
func aLostAgentEndsTheDescribingStepAtOnce(t *testing.T, f *fixture) {
	scan, paths := largeScan(30)
	f.hub.set(func(h *fakeHub) { h.next = scan })
	f.engine.mu.Lock()
	f.engine.described = paths
	f.engine.mu.Unlock()
	started := f.startJob(true, false)
	f.planning(started.GetId())
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result)
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	chatID := f.state(f.repo).GetChatId()
	f.chats.mu.Lock()
	if f.chats.ended == nil {
		f.chats.ended = map[string]bool{}
	}
	f.chats.ended[chatID] = true
	f.chats.mu.Unlock()
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	job := f.ended(started.GetId())
	if job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || !strings.Contains(job.incompleteSentence, "stopped describing") {
		t.Fatalf("A lost agent did not end the describing step: %v %q", job.analysis, job.incompleteSentence)
	}
}
