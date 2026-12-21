package architecture

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestTechnicalSentencesAreCheckedSavedAndShown follows Floorplan's descriptions for developers. The
// agent may give an area and an item a sentence in developer terms beside the plain one. A sentence
// that repeats the plain one is refused by its field. An accepted one is saved with the
// description, survives a restart of the server, and is on the card.
func TestTechnicalSentencesAreCheckedSavedAndShown(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, technicalSentencesAreCheckedSavedAndShown)
}

func technicalSentencesAreCheckedSavedAndShown(t *testing.T, f *fixture) {
	started := f.startJob(true, false)
	f.planning(started.GetId())
	plan := realPlan()
	plan.Areas[0].Technical = plan.Areas[0].Summary
	if result := f.submit("agent-1", plan); result.GetAccepted() || !strings.Contains(result.GetText(), "areas[0].technical") || !strings.Contains(result.GetText(), "repeats the plain one") {
		t.Fatalf("A technical sentence that repeats the plain one was not refused by its field: %s", result.GetText())
	}
	plan.Areas[0].Technical = "A Preact single-page application that posts JSON to the backend."
	if result := f.submit("agent-1", plan); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %s", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })

	descriptions := shopDescriptions()
	descriptions[3].Technical = "A Go repository over database/sql that inserts each order in one transaction."
	descriptions[2].Technical = descriptions[2].Summary
	result := f.describe("agent-1", descriptions...).GetArchitecture().GetText()
	if !strings.Contains(result, "descriptions[3]") || !strings.Contains(result, "repeats the plain one") {
		t.Fatalf("The repeated technical sentence was not refused: %s", result)
	}
	descriptions[2].Technical = ""
	f.describe("agent-1", descriptions[2])
	job := f.ended(started.GetId())
	if job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The run is not complete: %s", job.incompleteSentence)
	}

	f.stop()
	f.restart()
	card := func(item string) *lgtmv1.ArchitectureCard {
		t.Helper()
		reply, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: item}))
		if err != nil {
			t.Fatal(err)
		}
		return reply.Msg.GetItem().GetCard()
	}
	if got := card("server/orders/store.go"); got.GetTechnical() != descriptions[3].Technical || got.GetSummary() != descriptions[3].Summary {
		t.Errorf("The order store's card is %q / %q", got.GetSummary(), got.GetTechnical())
	}
	if got := card("a:storefront"); got.GetTechnical() != plan.Areas[0].Technical {
		t.Errorf("The storefront's card has the technical sentence %q", got.GetTechnical())
	}
	if got := card("server/main.go"); got.GetTechnical() != "" || got.GetSummary() == "" {
		t.Errorf("A description without a technical sentence shows %q / %q", got.GetSummary(), got.GetTechnical())
	}
}
