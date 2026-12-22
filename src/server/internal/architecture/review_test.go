package architecture

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// breadReview is the review that the stand-in agent submits for breadBlueprint.
func breadReview() *lgtmv1.ArchitectureReviewDraft {
	return &lgtmv1.ArchitectureReviewDraft{Summary: "The bakery is planned soundly, but the bakery's own view of the day is missing.",
		Findings: []*lgtmv1.ArchitectureReviewFinding{
			{Kind: lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_SPECIFICATION_GAP, ItemId: "records",
				Title: "No list of the day", Detail: "The bakery must see the orders of the day, and no part shows them."},
			{Kind: lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_RISKY_DEPENDENCY, ItemId: "orders", ToItemId: "records",
				Title: "One store for everything", Detail: "Every order waits for the records, so a slow store stops the shop."},
		}}
}

// reviewRequest asks for a review of a version of the first repository's blueprint.
func (f *fixture) reviewRequest(version uint32) *connect.Request[lgtmv1.StartArchitectureReviewRequest] {
	return connect.NewRequest(&lgtmv1.StartArchitectureReviewRequest{
		RepositoryId: f.repo, Checkout: f.checkout(f.folder), Harness: "codex", SignInId: "sign-in-1", Version: version,
	})
}

// startReview starts a review of a version of the blueprint and returns the job.
func (f *fixture) startReview(version uint32) *lgtmv1.ArchitectureJob {
	f.t.Helper()
	response, err := f.svc.StartArchitectureReview(f.t.Context(), f.reviewRequest(version))
	if err != nil {
		f.t.Fatalf("The review did not start: %v", err)
	}
	if job := response.Msg.GetJob(); !job.GetReview() || !job.GetBlueprint() {
		f.t.Fatalf("The review started as %v.", job)
	}
	return response.Msg.GetJob()
}

// submitReview hands in a review as the agent of the first repository.
func (f *fixture) submitReview(agentID string, review *lgtmv1.ArchitectureReviewDraft) *linkv1.ArchitectureToolResult {
	f.t.Helper()
	response := f.tool(agentID, f.machine, &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_SubmitReview{SubmitReview: review}})
	if response.GetArchitecture() == nil {
		f.t.Fatalf("The review was refused outright: %v", response.GetRefusal().GetSentence())
	}
	return response.GetArchitecture()
}

func TestADesignReviewReadsOnlyTheBlueprintAndIsSavedWithItsVersion(t *testing.T) {
	t.Parallel()
	test := func(t *testing.T, f *fixture) {
		f.planBlueprint(breadSpecification, "docs/bakery.md", "", breadBlueprint())
		version1 := f.state(f.repo).GetBlueprint()
		if version1.GetReview() != nil {
			t.Fatalf("A blueprint shows a review before one was asked for: %v", version1.GetReview())
		}

		job := f.startReview(1)
		f.planning(job.GetId())
		// The review reads the blueprint and its specification, and asks the client for no scan.
		opening := f.chats.lastStart().text
		if !strings.Contains(opening, breadSpecification) || !strings.Contains(opening, "from docs/bakery.md") ||
			!strings.Contains(opening, `"label":"Order service"`) || !strings.Contains(opening, "Read the blueprint and the specification only") ||
			strings.Contains(opening, f.job(job.GetId()).checkoutPath) {
			t.Fatalf("The agent's opening lacks the blueprint, the specification or its limits: %q", opening)
		}
		if f.chats.lastStart().choice.Harness != "codex" {
			t.Fatalf("The review runs on %q.", f.chats.lastStart().choice.Harness)
		}
		agent := f.state(f.repo).GetAgentId()
		for name, request := range map[string]*linkv1.ArchitectureToolRequest{
			"a lookup":         {Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: &linkv1.ArchitectureLookup{Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW}}},
			"a read of source": readSource("server/main.go", 1, 10),
			"a plan":           {Action: &linkv1.ArchitectureToolRequest_SubmitPlan{SubmitPlan: breadBlueprint()}},
		} {
			if text := f.tool(agent, f.machine, request).GetArchitecture().GetText(); text != toolReviewOnly {
				t.Fatalf("%s during a review answered %q.", name, text)
			}
		}
		if f.hub.count("start") != 0 {
			t.Fatalf("The review asked the client to scan %d times.", f.hub.count("start"))
		}
		// A finding is checked against the planned parts of the reviewed version.
		wrong := breadReview()
		wrong.Findings[0].ItemId = "server/records.go"
		if result := f.submitReview(agent, wrong); result.GetAccepted() || !strings.Contains(result.GetText(), "findings[0].item_id") {
			t.Fatalf("A finding without a planned part was answered %q.", result.GetText())
		}
		if result := f.submitReview(agent, breadReview()); !result.GetAccepted() {
			t.Fatalf("A sound review was refused: %s", result.GetText())
		}
		ended := f.ended(job.GetId())
		if ended.state != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED || ended.graphID != "" {
			t.Fatalf("The review ended as %v with the graph %q: %s", ended.state, ended.graphID, ended.failureSentence)
		}

		// The review is saved with the version that it read, and its findings name the cards.
		state := f.state(f.repo)
		review := state.GetBlueprint().GetReview()
		if review.GetVersion() != 1 || review.GetBlueprintId() != version1.GetGraph().GetId() || review.GetStale() ||
			review.GetSummary() != breadReview().GetSummary() || review.GetJobId() != job.GetId() || len(review.GetFindings()) != 2 {
			t.Fatalf("The page sees the review as %v.", review)
		}
		if first, second := review.GetFindings()[0], review.GetFindings()[1]; first.GetItemId() != "a:records" || first.GetItemLabel() != "Order records" ||
			second.GetItemId() != "a:orders" || second.GetToItemId() != "a:records" || second.GetToItemLabel() != "Order records" {
			t.Fatalf("The findings are saved as %v.", review.GetFindings())
		}
		if state.GetGraph() != nil || state.GetChatId() != "" || f.rows("architecture_graphs", f.repo) != 0 || f.rows("architecture_blueprint_reviews", f.repo) != 1 {
			t.Fatal("The review wrote a scanned graph, or kept its conversation for questions.")
		}

		// A new version makes the review stale, and Undo back to the reviewed version makes it current.
		changedPlan := breadBlueprint()
		changedPlan.Areas = append(changedPlan.Areas, &lgtmv1.ArchitecturePlanArea{Id: "today", Label: "Orders of the day", Summary: "Shows the bakery the orders of the day."})
		f.planBlueprint("", "", "Show the bakery the orders of the day.", changedPlan)
		blueprint := f.state(f.repo).GetBlueprint()
		if blueprint.GetVersion() != 2 || !blueprint.GetReview().GetStale() || blueprint.GetReview().GetVersion() != 1 {
			t.Fatalf("After a new version, the review reads as %v.", blueprint.GetReview())
		}
		undone, err := f.svc.UndoArchitectureBlueprint(t.Context(), connect.NewRequest(&lgtmv1.UndoArchitectureBlueprintRequest{RepositoryId: f.repo}))
		if err != nil || undone.Msg.GetBlueprint().GetReview().GetStale() || undone.Msg.GetBlueprint().GetReview().GetVersion() != 1 {
			t.Fatalf("After Undo, the review reads as %v, %v.", undone, err)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, newFixture(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, newPostgresFixture(t))
	})
}

func TestARunningJobRefusesADesignReview(t *testing.T) {
	t.Parallel()
	test := func(t *testing.T, f *fixture) {
		if _, err := f.svc.StartArchitectureReview(t.Context(), f.reviewRequest(0)); code(err) != connect.CodeNotFound {
			t.Fatalf("A review without a blueprint answered %v.", err)
		}
		f.planBlueprint(breadSpecification, "", "", breadBlueprint())
		if _, err := f.svc.StartArchitectureReview(t.Context(), f.reviewRequest(2)); code(err) != connect.CodeFailedPrecondition {
			t.Fatalf("A review of a version that is not the newest answered %v.", err)
		}

		// While a blueprint is planned, a review is refused.
		change := f.startBlueprint("", "", "Add a café.")
		if _, err := f.svc.StartArchitectureReview(t.Context(), f.reviewRequest(0)); code(err) != connect.CodeFailedPrecondition {
			t.Fatalf("A review during a blueprint answered %v.", err)
		}
		f.cancel(change.GetId())
		f.ended(change.GetId())

		// While a review runs, a second review is refused, and an analysis or a blueprint starts nothing.
		job := f.startReview(1)
		if _, err := f.svc.StartArchitectureReview(t.Context(), f.reviewRequest(1)); code(err) != connect.CodeFailedPrecondition {
			t.Fatalf("A second review answered %v.", err)
		}
		analysis, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(f.startRequest(true, false)))
		if err != nil || !analysis.Msg.GetAlreadyRunning() || analysis.Msg.GetJob().GetId() != job.GetId() {
			t.Fatalf("An analysis during a review answered %v, %v.", analysis, err)
		}
		if _, err := f.svc.UndoArchitectureBlueprint(t.Context(), connect.NewRequest(&lgtmv1.UndoArchitectureBlueprintRequest{RepositoryId: f.repo})); code(err) != connect.CodeFailedPrecondition {
			t.Fatalf("Undo during a review answered %v.", err)
		}
		// A cancelled review saves nothing.
		f.planning(job.GetId())
		if cancelled := f.cancel(job.GetId()); cancelled.GetState() != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED {
			t.Fatalf("The review was cancelled as %v.", cancelled)
		}
		if f.rows("architecture_blueprint_reviews", f.repo) != 0 || f.state(f.repo).GetBlueprint().GetReview() != nil || f.hub.count("start") != 0 {
			t.Fatal("A cancelled review saved a review, or a review asked for a scan.")
		}
		// Outside a review, the tool refuses a review.
		f.planning(f.startJob(true, false).GetId())
		if text := f.submitReview(f.state(f.repo).GetAgentId(), breadReview()).GetText(); text != toolNoReview {
			t.Fatalf("A review during an analysis answered %q.", text)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, newFixture(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, newPostgresFixture(t))
	})
}
