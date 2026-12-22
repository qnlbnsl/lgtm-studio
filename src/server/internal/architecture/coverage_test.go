package architecture

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// realOnBothStores runs a test with the real graph engine on the local store and on PostgreSQL.
func realOnBothStores(t *testing.T, test func(*testing.T, *fixture)) {
	real := func(f *fixture) *fixture {
		f.stop()
		f.real = true
		f.restart()
		f.hub.set(func(h *fakeHub) { h.next = realScan("1111111111111111111111111111111111111111") })
		return f
	}
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, real(newFixture(t)))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, real(newPostgresFixture(t)))
	})
}

// workerScan is the real fixture's scan with 96 more files of code under server/jobs/, so that the
// four files of the fixture are 4 of 100.
func workerScan(revision string) (*linkv1.ArchitectureScan, []string) {
	scan := realScan(revision)
	var workers []string
	for i := 4; i < 100; i++ {
		path := fmt.Sprintf("server/jobs/worker%d.go", i)
		workers = append(workers, path)
		scan.Files = append(scan.Files, &linkv1.ArchitectureScanFile{Path: path, Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Process: "server", Lines: 32, Bytes: 960, Hash: revision + path})
	}
	return scan, workers
}

// thinPlan places one file of 100, as the agent of the original report did.
func thinPlan() *lgtmv1.ArchitecturePlan {
	plan := realPlan()
	plan.Areas = plan.Areas[:1]
	plan.Areas[0].Paths = []string{"web/src/main.tsx"}
	plan.Flows = nil
	plan.Descriptions = []*lgtmv1.ArchitecturePlanDescription{description("web/src/main.tsx", "Shop entry point", "Starts the storefront and routes shoppers to their order history.")}
	return plan
}

// describeEvery describes every file of code that the pending list names, in batches of 40.
func describeEvery(t *testing.T, f *fixture, agent string, paths []string) {
	t.Helper()
	for start := 0; start < len(paths); start += 40 {
		var batch []*lgtmv1.ArchitecturePlanDescription
		for _, path := range paths[start:min(start+40, len(paths))] {
			n := strings.TrimSuffix(path[strings.LastIndex(path, "/")+1:], ".go")
			n = strings.TrimPrefix(n, "worker")
			batch = append(batch, description(path, "Background task "+n, "Runs background task "+n+" so the shop stays current for buyers."))
		}
		if result := f.describe(agent, batch...).GetArchitecture(); !result.GetAccepted() {
			t.Fatalf("A batch of descriptions was refused: %s", result.GetText())
		}
	}
}

func TestAPlanThatMapsLittleCodeIsRefusedThenRepairedAndStaysCompleteAfterReopen(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, aPlanThatMapsLittleCodeIsRefusedThenRepaired)
}

// aPlanThatMapsLittleCodeIsRefusedThenRepaired is the regression of the original report: Studio
// accepted a plan that placed 1 of 100 files of code and saved the graph as complete. The plan is
// now refused with the folders to place, the repaired plan is accepted, the descriptions complete
// it, and a restart reopens it with the same analysis and coverage.
func aPlanThatMapsLittleCodeIsRefusedThenRepaired(t *testing.T, f *fixture) {
	scan, workers := workerScan("1111111111111111111111111111111111111111")
	f.hub.set(func(h *fakeHub) { h.next = scan })
	started := f.startJob(true, false)
	f.planning(started.GetId())

	refused := f.submit("agent-1", thinPlan())
	if refused.GetAccepted() || !strings.Contains(refused.GetText(), "99 of 100 files of product code") ||
		!strings.Contains(refused.GetText(), "server/jobs/ (96)") || !strings.Contains(refused.GetText(), "attempt 1 of 4") {
		t.Fatalf("The plan that places 1 of 100 files was not refused with its folders: %v", refused.GetText())
	}
	if f.state(f.repo).GetGraph() != nil || !f.job(started.GetId()).planning() {
		t.Fatal("A refused plan saved a graph or ended the planning.")
	}

	// The repair places the workers, and the plan is accepted.
	repaired := realPlan()
	repaired.Areas = append(repaired.Areas, &lgtmv1.ArchitecturePlanArea{Id: "jobs", Parent: "orders", Label: "Background jobs",
		Summary: "Runs the shop's work in the background.", Paths: []string{"server/jobs/**"}})
	if result := f.submit("agent-1", repaired); !result.GetAccepted() {
		t.Fatalf("The repaired plan was refused: %s", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	early := f.state(f.repo).GetGraph()
	cov := early.GetCoverage()
	if early.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || early.GetDescriptionsRequired() != 100 ||
		cov.GetCodeFiles() != 100 || cov.GetCodeMapped() != 100 || cov.GetCodeUnassigned() != 0 {
		t.Fatalf("The repaired graph does not count all 100 files of code: %v", early)
	}
	describeEvery(t, f, "agent-1", append([]string{"web/src/main.tsx", "web/src/api/client.ts", "server/main.go", "server/orders/store.go"}, workers...))
	job := f.ended(started.GetId())
	info := f.state(f.repo).GetGraph()
	if job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE ||
		info.GetDescriptionsDone() != 100 || info.GetIncompleteSentence() != "" {
		t.Fatalf("The described graph is not complete: %v %v", job.analysis, info)
	}

	// Reopen: a new process reads the same graph, and the same rule judges it the same way.
	f.stop()
	f.restart()
	reopened := f.state(f.repo).GetGraph()
	if reopened.GetId() != info.GetId() || reopened.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE ||
		reopened.GetCoverage().GetCodeUnassigned() != 0 || reopened.GetCoverage().GetCodeFiles() != 100 {
		t.Fatalf("The reopened graph lost its analysis or its coverage: %v", reopened)
	}
	read, err := f.svc.GetArchitectureGraph(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: f.repo}))
	if err != nil || read.Msg.GetGraph().GetInfo().GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The graph read after the reopen disagrees: %v %v", read, err)
	}

	// New folders: a refresh without the agent finds 15 new files of code that no area claims. The
	// same rule judges the refreshed graph partial and names the folder; the boundaries stay.
	grown, _ := workerScan("3333333333333333333333333333333333333333")
	for i := range 15 {
		path := fmt.Sprintf("admin/panel%d.go", i)
		grown.Files = append(grown.Files, &linkv1.ArchitectureScanFile{Path: path, Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Lines: 20, Bytes: 600, Hash: "h" + path})
	}
	f.hub.set(func(h *fakeHub) { h.next = grown })
	refreshed := f.succeed(true)
	info = f.state(f.repo).GetGraph()
	if info.GetId() != refreshed.graphID || !info.GetAgentReviewed() || info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL ||
		!strings.Contains(info.GetIncompleteSentence(), "15 of 115 files of product code") || info.GetCoverage().GetUnassignedFolders()[0].GetFolder() != "admin" {
		t.Fatalf("A refresh with new folders kept a complete analysis: %v", info)
	}
}

func TestFourRefusedPlansEndThePlanningAndKeepTheLastGoodMap(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, fourRefusedPlansEndThePlanning)
}

// fourRefusedPlansEndThePlanning bounds the repair: the fourth refused plan of a job ends its
// planning. A first analysis then leaves an incomplete folder map that says why, and a later run
// keeps the agent's good map.
func fourRefusedPlansEndThePlanning(t *testing.T, f *fixture) {
	scan, _ := workerScan("1111111111111111111111111111111111111111")
	f.hub.set(func(h *fakeHub) { h.next = scan })
	started := f.startJob(true, false)
	f.planning(started.GetId())
	for attempt := 1; attempt <= 4; attempt++ {
		result := f.submit("agent-1", thinPlan())
		if result.GetAccepted() || !strings.Contains(result.GetText(), fmt.Sprintf("attempt %d of 4", attempt)) {
			t.Fatalf("Attempt %d: %s", attempt, result.GetText())
		}
	}
	job := f.ended(started.GetId())
	info := f.state(f.repo).GetGraph()
	if job.state != jobSucceeded || info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS ||
		!strings.Contains(info.GetIncompleteSentence(), "refused the agent's boundaries 4 times") ||
		!strings.Contains(info.GetIncompleteSentence(), "99 of 100 files of product code") || !jobView(job).GetRetryAvailable() {
		t.Fatalf("Four refusals do not leave an incomplete folder map that says why: %v %+v", info, jobView(job))
	}
	// The folder map stores the scan that a retry reuses, so the job keeps no second copy.
	var jobScans, graphScans int
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM architecture_jobs WHERE repository_id = $1 AND scan IS NOT NULL`, f.repo).Scan(&jobScans); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM architecture_graphs WHERE repository_id = $1 AND scan IS NOT NULL`, f.repo).Scan(&graphScans)
	})
	if jobScans != 0 || graphScans != 1 {
		t.Fatalf("The scan is stored %d times in jobs and %d times in graphs, want once in the graph", jobScans, graphScans)
	}

	// The ended conversation can submit no more plans, so the repair ends here.
	if result := f.submit("agent-1", thinPlan()); result.GetAccepted() {
		t.Fatalf("A fifth plan was accepted after the planning ended: %s", result.GetText())
	}

	// A new run whose agent draws a good map, then a run whose four plans are refused: the good map stays.
	scan, workers := workerScan("2222222222222222222222222222222222222222")
	f.hub.set(func(h *fakeHub) { h.next = scan })
	second := f.startJob(true, true)
	f.planning(second.GetId())
	repaired := realPlan()
	repaired.Areas = append(repaired.Areas, &lgtmv1.ArchitecturePlanArea{Id: "jobs", Parent: "orders", Label: "Background jobs",
		Summary: "Runs the shop's work in the background.", Paths: []string{"server/jobs/**"}})
	agent := f.state(f.repo).GetAgentId()
	if result := f.submit(agent, repaired); !result.GetAccepted() {
		t.Fatalf("The good plan was refused: %s", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(second.GetId()).describing() })
	describeEvery(t, f, agent, append([]string{"web/src/main.tsx", "web/src/api/client.ts", "server/main.go", "server/orders/store.go"}, workers...))
	f.ended(second.GetId())
	good := f.state(f.repo).GetGraph()
	if !good.GetAgentReviewed() || good.GetCoverage().GetCodeUnassigned() != 0 {
		t.Fatalf("The second run is not the agent's map: %v", good)
	}
	again := f.startJob(true, false)
	f.planning(again.GetId())
	agent = f.state(f.repo).GetAgentId()
	for attempt := 1; attempt <= 4; attempt++ {
		f.submit(agent, thinPlan())
	}
	failed := f.ended(again.GetId())
	if failed.state != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_FAILED || failed.failure != lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_AGENT {
		t.Fatalf("Four refusals after a good map did not fail the run: %v %v %s", failed.state, failed.failure, failed.failureSentence)
	}
	if now := f.state(f.repo).GetGraph(); now.GetId() != good.GetId() {
		t.Fatalf("Four refusals replaced the agent's good map: %v", now)
	}
	// A refresh whose four plans are refused keeps the agent's boundaries on the new scan, and says so.
	refresh := f.startJob(true, true)
	f.planning(refresh.GetId())
	agent = f.state(f.repo).GetAgentId()
	for attempt := 1; attempt <= 4; attempt++ {
		f.submit(agent, thinPlan())
	}
	kept := f.ended(refresh.GetId())
	info = f.state(f.repo).GetGraph()
	if kept.state != jobSucceeded || !info.GetAgentReviewed() || info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL ||
		!strings.Contains(info.GetIncompleteSentence(), "4 times") || !strings.Contains(info.GetIncompleteSentence(), incompleteKeptPlan) ||
		info.GetCoverage().GetCodeUnassigned() != 0 {
		t.Fatalf("A refused refresh does not keep the boundaries and say why: %v", info)
	}
}

func TestAnEarlierGraphKeepsItsOwnDescriptionsAfterEvictionAndARollback(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, earlierGraphKeepsItsOwnDescriptions)
}

// shopDescriptions describes the four files of code of the real fixture.
func shopDescriptions() []*lgtmv1.ArchitecturePlanDescription {
	return []*lgtmv1.ArchitecturePlanDescription{
		description("web/src/main.tsx", "Shop entry point", "Starts the storefront that shoppers browse."),
		description("web/src/api/client.ts", "Order sender", "Sends a shopper's order to the shop's backend."),
		description("server/main.go", "Backend start", "Starts the backend that takes the shop's orders."),
		description("server/orders/store.go", "Order keeper", "Keeps every placed order for later delivery."),
	}
}

// earlierGraphKeepsItsOwnDescriptions covers the second review's finding: a later graph that
// described a changed file replaced the only saved description of it, so the earlier graph, rebuilt
// after the cache let it go, showed the later sentence and counted it for review, and a checkout
// that returned to the earlier content asked for a new description.
func earlierGraphKeepsItsOwnDescriptions(t *testing.T, f *fixture) {
	const revA, revB, revC = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccccccccccc"
	card := func(graphID string) *lgtmv1.ArchitectureCard {
		t.Helper()
		item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: graphID, ItemId: "server/orders/store.go"}))
		if err != nil {
			t.Fatalf("The order store did not open on graph %s: %v", graphID, err)
		}
		return item.Msg.GetItem().GetCard()
	}
	run := func(scan *linkv1.ArchitectureScan, refresh bool, descriptions ...*lgtmv1.ArchitecturePlanDescription) string {
		t.Helper()
		f.hub.set(func(h *fakeHub) { h.next = scan })
		started := f.startJob(true, refresh)
		f.planning(started.GetId())
		agent := f.state(f.repo).GetAgentId()
		if result := f.submit(agent, realPlan()); !result.GetAccepted() {
			t.Fatalf("The plan was refused: %s", result.GetText())
		}
		if len(descriptions) > 0 {
			f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
			if result := f.describe(agent, descriptions...).GetArchitecture(); !result.GetAccepted() || strings.Contains(result.GetText(), "refused") {
				t.Fatalf("The descriptions were refused: %s", result.GetText())
			}
		}
		job := f.ended(started.GetId())
		if job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
			t.Fatalf("The run on %s is not complete: %v %s", scan.GetRevision()[:1], job.analysis, f.state(f.repo).GetGraph().GetIncompleteSentence())
		}
		return job.graphID
	}

	// signed gives each file the signature of what it offers, as the client's scan does, so that
	// only a file that changed what it offers needs a new description.
	signed := func(scan *linkv1.ArchitectureScan, changed string) *linkv1.ArchitectureScan {
		for _, file := range scan.GetFiles() {
			file.Signature = "offers " + file.GetPath()
			if file.GetPath() == changed {
				file.Signature += " and Cancel"
				file.Symbols = append(file.Symbols, &linkv1.ArchitectureScanSymbol{Name: "Cancel", Kind: "function", Line: 40, EndLine: 50, Exported: true})
			}
		}
		return scan
	}
	graphA := run(signed(realScan(revA), ""), false, shopDescriptions()...)

	// B changes what the order store offers, so its description needs a new one.
	changed := signed(realScan(revB), "server/orders/store.go")
	graphB := run(changed, true, description("server/orders/store.go", "Order archive", "Keeps and withdraws the orders that buyers place."))
	if got := card(graphB).GetSummary(); got != "Keeps and withdraws the orders that buyers place." {
		t.Fatalf("Graph B does not carry its own description: %q", got)
	}

	// The cache lets A go; rebuilt, A still carries its own description and is still complete.
	f.stop()
	f.restart()
	if got := card(graphA).GetSummary(); got != "Keeps every placed order for later delivery." {
		t.Fatalf("Graph A, rebuilt, carries a later description: %q", got)
	}
	read, err := f.svc.GetArchitectureGraph(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: f.repo, GraphId: graphA}))
	if err != nil || read.Msg.GetGraph().GetInfo().GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("Graph A, rebuilt, is no longer complete: %v %v", read.Msg.GetGraph().GetInfo(), err)
	}

	// The checkout returns to A's content: the run needs no new description.
	back := signed(realScan(revA), "")
	back.Revision, back.Fingerprint = revC, "fp-"+revC
	graphC := run(back, true)
	if got := card(graphC).GetSummary(); got != "Keeps every placed order for later delivery." {
		t.Fatalf("The rollback does not take the description of its content: %q", got)
	}
}

func TestDescriptionsFollowARenameAndLeaveWithADeletedFile(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, descriptionsFollowARenameAndLeaveWithADeletedFile)
}

// descriptionsFollowARenameAndLeaveWithADeletedFile keeps the table of descriptions to the files
// that a rebuildable graph holds: the description of a renamed file moves to its new path and
// survives the old path's pruning, and the description of a deleted file goes once no graph that
// keeps its scan holds the file.
func descriptionsFollowARenameAndLeaveWithADeletedFile(t *testing.T, f *fixture) {
	const revA, revB, revC = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccccccccccc"
	items := func() []string {
		t.Helper()
		var out []string
		f.write(func(ctx context.Context, tx *store.Tx) error {
			list, err := listDescriptions(ctx, tx, f.repo)
			for _, d := range list {
				out = append(out, d.Item)
			}
			return err
		})
		return out
	}
	f.hub.set(func(h *fakeHub) { h.next = realScan(revA) })
	started := f.startJob(true, false)
	f.planning(started.GetId())
	if result := f.submit("agent-1", realPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %s", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	f.describe("agent-1", shopDescriptions()...)
	if job := f.ended(started.GetId()); job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The first run is not complete: %s", job.incompleteSentence)
	}

	// B renames the order store with the same content and deletes nothing yet.
	renamed := func(revision string) *linkv1.ArchitectureScan {
		scan := realScan(revision)
		for _, file := range scan.GetFiles() {
			file.Hash = revA + file.GetPath()
			if file.GetPath() == "server/orders/store.go" {
				file.Path = "server/orders/keeper.go"
			}
			for _, imp := range file.GetImports() {
				for i, path := range imp.GetFiles() {
					if path == "server/orders/store.go" {
						imp.Files[i] = "server/orders/keeper.go"
					}
				}
			}
		}
		return scan
	}
	f.hub.set(func(h *fakeHub) { h.next = renamed(revB) })
	f.succeed(true)
	if info := f.state(f.repo).GetGraph(); info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The rename lost a description: %s", info.GetIncompleteSentence())
	}

	// C deletes the website's client. Only B and C keep scans now, so the old path and the deleted
	// file lose their descriptions, and the renamed file keeps its own.
	deleted := renamed(revC)
	deleted.Files = slices.DeleteFunc(deleted.Files, func(file *linkv1.ArchitectureScanFile) bool { return file.GetPath() == "web/src/api/client.ts" })
	deleted.Files[0].Imports = nil
	f.hub.set(func(h *fakeHub) { h.next = deleted })
	job := f.succeed(true)
	got := items()
	if slices.Contains(got, "f:server/orders/store.go") || !slices.Contains(got, "f:server/orders/keeper.go") ||
		!slices.Contains(got, "f:web/src/api/client.ts") {
		t.Fatalf("After C, the descriptions are of %q; want the renamed file, and the deleted one while B holds it", got)
	}
	f.hub.set(func(h *fakeHub) { h.next = deleted })
	f.succeed(true)
	if got = items(); slices.Contains(got, "f:web/src/api/client.ts") {
		t.Fatalf("The deleted file keeps its description after no kept scan holds it: %q", got)
	}
	f.stop()
	f.restart()
	if card, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: "server/orders/keeper.go"})); err != nil ||
		card.Msg.GetItem().GetCard().GetSummary() != "Keeps every placed order for later delivery." {
		t.Fatalf("The renamed file lost its description after a rebuild: %v %v", card, err)
	}
}

func TestTheSharedSentenceRuleFoldsCaseBeyondASCII(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, func(t *testing.T, f *fixture) {
		scan, _ := workerScan("1111111111111111111111111111111111111111")
		f.hub.set(func(h *fakeHub) { h.next = scan })
		started := f.startJob(true, false)
		f.planning(started.GetId())
		repaired := realPlan()
		repaired.Areas = append(repaired.Areas, &lgtmv1.ArchitecturePlanArea{Id: "jobs", Parent: "orders", Label: "Background jobs",
			Summary: "Runs the shop's work in the background.", Paths: []string{"server/jobs/**"}})
		if result := f.submit("agent-1", repaired); !result.GetAccepted() {
			t.Fatalf("The plan was refused: %s", result.GetText())
		}
		f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
		first := f.describe("agent-1",
			description("server/jobs/worker4.go", "Bestellung öffnen", "Öffnet die Bestellungen für Käufer."),
			description("server/jobs/worker5.go", "Bestellung zeigen", "Öffnet die Bestellungen für Käufer.")).GetArchitecture().GetText()
		if strings.Contains(first, "refused") {
			t.Fatalf("Two items with one sentence were refused: %s", first)
		}
		third := f.describe("agent-1", description("server/jobs/worker6.go", "Bestellung laden", "ÖFFNET DIE BESTELLUNGEN FÜR KÄUFER.")).GetArchitecture().GetText()
		if !strings.Contains(third, "Other items already carry the same sentence") {
			t.Fatalf("A third item with the sentence in other case was accepted: %s", third)
		}
	})
}
