package architecture

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestEditedFlowStepsAndTourStopsSurviveEveryBuild follows Floorplan's edits of a flow and of the
// tour: a person changes the note and the item of a step of the agent's flow, and the title and the
// note of a stop of the tour. Both edits are drawn again after a refresh, on both stores. A step
// that is gone leaves its edit listed and not applied.
func TestEditedFlowStepsAndTourStopsSurviveEveryBuild(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, func(t *testing.T, f *fixture) {
		started := f.startJob(true, false)
		f.planning(started.GetId())
		if result := f.submit("agent-1", realPlan()); !result.GetAccepted() {
			t.Fatalf("The plan was refused: %s", result.GetText())
		}
		f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
		f.describe("agent-1", shopDescriptions()...)
		f.ended(started.GetId())
		const (
			editStep = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_EDIT_FLOW_STEP
			editStop = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_EDIT_TOUR_STOP
		)
		save := func(c *lgtmv1.ArchitectureCorrection) (*lgtmv1.ArchitectureCorrection, error) {
			saved, err := f.svc.SaveArchitectureCorrection(t.Context(), connect.NewRequest(&lgtmv1.SaveArchitectureCorrectionRequest{RepositoryId: f.repo, Correction: c}))
			if err != nil {
				return nil, err
			}
			return saved.Msg.GetCorrection(), nil
		}
		summary := func() *lgtmv1.ArchitectureGraph {
			s, err := f.summary(f.repo, "")
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		order := func() *lgtmv1.ArchitectureFlow {
			for _, flow := range summary().GetFlows() {
				if flow.GetId() == "order" {
					return flow
				}
			}
			return nil
		}
		listed := func(id string) *lgtmv1.ArchitectureCorrection {
			for _, c := range summary().GetCorrections() {
				if c.GetId() == id {
					return c
				}
			}
			t.Fatalf("The correction %s is not listed.", id)
			return nil
		}
		if flow := order(); flow == nil || len(flow.GetSteps()) != 2 || flow.GetSteps()[1].GetItemId() != "f:server/orders/store.go" {
			t.Fatalf("The agent's flow is not drawn as planned: %v", flow)
		}
		stop := summary().GetTour()[0]

		// The second step shows the server's entry instead of the store, with a note of the person.
		step, err := save(&lgtmv1.ArchitectureCorrection{Kind: editStep, FlowId: "order", Step: 1,
			ItemId: "server/orders/store.go", ToItemId: "server/main.go", Text: "The server takes the order."})
		if err != nil || !step.GetApplied() || step.GetItemId() != "f:server/orders/store.go" || step.GetToItemId() != "f:server/main.go" {
			t.Fatalf("The edit of the step was not saved: %v %v", step, err)
		}
		tour, err := save(&lgtmv1.ArchitectureCorrection{Kind: editStop, ItemId: stop.GetItemId(), Step: 0, Title: "The shop window", Text: "A customer opens the shop here."})
		if err != nil || !tour.GetApplied() || tour.GetTitle() != "The shop window" {
			t.Fatalf("The edit of the stop was not saved: %v %v", tour, err)
		}
		check := func(when string) {
			t.Helper()
			flow := order()
			if flow == nil || len(flow.GetSteps()) != 2 {
				t.Fatalf("%s: the flow is gone: %v", when, flow)
			}
			if second := flow.GetSteps()[1]; second.GetItemId() != "f:server/main.go" || second.GetNote() != "The server takes the order." ||
				second.GetCorrectionId() != step.GetId() || !second.GetCrossesProcess() {
				t.Fatalf("%s: the step does not show the edit: %v", when, second)
			}
			if first := summary().GetTour()[0]; first.GetTitle() != "The shop window" || first.GetNote() != "A customer opens the shop here." || first.GetCorrectionId() != tour.GetId() {
				t.Fatalf("%s: the stop does not show the edit: %v", when, first)
			}
		}
		check("after the save")
		f.hub.set(func(h *fakeHub) { h.next = realScan("2222222222222222222222222222222222222222") })
		f.succeed(true)
		check("after a refresh")

		// The same step edited again replaces the earlier edit.
		again, err := save(&lgtmv1.ArchitectureCorrection{Id: step.GetId(), Kind: editStep, FlowId: "order", Step: 1,
			ItemId: "server/orders/store.go", ToItemId: "server/orders/store.go", Text: "The server stores the order."})
		if err != nil || again.GetId() != step.GetId() || !again.GetApplied() || f.rows("architecture_corrections", f.repo) != 2 {
			t.Fatalf("The edit was not replaced in place: %v %v", again, err)
		}
		if second := order().GetSteps()[1]; second.GetItemId() != "f:server/orders/store.go" || second.GetNote() != "The server stores the order." {
			t.Fatalf("The replaced edit is not drawn: %v", second)
		}

		refusals := map[string]struct {
			correction *lgtmv1.ArchitectureCorrection
			want       connect.Code
		}{
			"unknown flow":    {&lgtmv1.ArchitectureCorrection{Kind: editStep, FlowId: "nowhere", ItemId: "server/main.go"}, connect.CodeNotFound},
			"no flow":         {&lgtmv1.ArchitectureCorrection{Kind: editStep, ItemId: "server/main.go"}, connect.CodeInvalidArgument},
			"saved flow":      {&lgtmv1.ArchitectureCorrection{Kind: editStep, FlowId: "saved:x", ItemId: "server/main.go"}, connect.CodeInvalidArgument},
			"item not shown":  {&lgtmv1.ArchitectureCorrection{Kind: editStep, FlowId: "order", Step: 0, ItemId: "server/main.go"}, connect.CodeNotFound},
			"to the system":   {&lgtmv1.ArchitectureCorrection{Kind: editStep, FlowId: "order", Step: 0, ItemId: "web/src/api/client.ts", ToItemId: "sys"}, connect.CodeInvalidArgument},
			"long step note":  {&lgtmv1.ArchitectureCorrection{Kind: editStep, FlowId: "order", Step: 0, ItemId: "web/src/api/client.ts", Text: strings.Repeat("a", 401)}, connect.CodeInvalidArgument},
			"stop no title":   {&lgtmv1.ArchitectureCorrection{Kind: editStop, ItemId: stop.GetItemId(), Text: "x"}, connect.CodeInvalidArgument},
			"stop not in it":  {&lgtmv1.ArchitectureCorrection{Kind: editStop, ItemId: "server/main.go", Title: "x"}, connect.CodeNotFound},
			"stop long title": {&lgtmv1.ArchitectureCorrection{Kind: editStop, ItemId: stop.GetItemId(), Title: strings.Repeat("a", 121)}, connect.CodeInvalidArgument},
		}
		for name, test := range refusals {
			if _, err := save(test.correction); code(err) != test.want {
				t.Fatalf("%s: got %v, want the code %v.", name, err, test.want)
			}
		}
		if f.rows("architecture_corrections", f.repo) != 2 {
			t.Fatalf("A refused edit was stored.")
		}

		// The store is deleted, so the flow has one step left and is not drawn. Its edit stays listed
		// and is not applied, and the edit of the tour still is.
		f.hub.set(func(h *fakeHub) {
			scan := realScan("3333333333333333333333333333333333333333")
			scan.Files = slices.DeleteFunc(scan.Files, func(file *linkv1.ArchitectureScanFile) bool { return file.GetPath() == "server/orders/store.go" })
			h.next = scan
		})
		f.succeed(true)
		if flow := order(); flow != nil {
			t.Fatalf("A flow of one step is drawn: %v", flow)
		}
		if c := listed(step.GetId()); c.GetApplied() {
			t.Fatalf("The edit of a step that is gone is applied: %v", c)
		}
		if c := listed(tour.GetId()); !c.GetApplied() {
			t.Fatalf("The edit of the stop was lost: %v", c)
		}
	})
}
