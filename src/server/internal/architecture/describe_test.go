package architecture

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The tests of this file cover the owner's brief of 2026-12-18: an agent that gives no boundaries
// leaves a folder map marked incomplete and never replaces a good map, a retry runs the agent
// again on the kept scan, and the descriptions arrive in bounded batches that survive an
// interruption without being written twice.

// onBothStores runs a test on SQLite and, with LGTM_TEST_POSTGRES, on PostgreSQL, because the
// new columns and queries must hold on both.
func onBothStores(t *testing.T, test func(*testing.T, *fixture)) {
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, newFixture(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, newPostgresFixture(t))
	})
}

// largeScan has count server files that need a description, beside the files of goodPlan.
func largeScan(count int) (*linkv1.ArchitectureScan, []string) {
	files := map[string]string{"web/app.ts": "1", "legacy/old.go": "1"}
	var paths []string
	for i := range count {
		path := fmt.Sprintf("server/part%03d.go", i)
		files[path] = "1"
		paths = append(paths, path)
	}
	return makeScan("rev1", files), paths
}

// batch writes one description for each path, each with its own sentence.
func batch(paths []string) []*lgtmv1.ArchitecturePlanDescription {
	var out []*lgtmv1.ArchitecturePlanDescription
	for _, path := range paths {
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path, "server/part"), ".go"))
		label, summary := distinctText(n)
		out = append(out, description(path, label, summary))
	}
	return out
}

// count reads one number from the database.
func (f *fixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	f.write(func(ctx context.Context, tx *store.Tx) error { return tx.QueryRow(ctx, query, args...).Scan(&n) })
	return n
}

// retry starts a retry of the first repository's analysis.
func (f *fixture) retry() (*lgtmv1.StartArchitectureAnalysisResponse, error) {
	request := f.startRequest(true, false)
	request.Retry = true
	response, err := f.svc.StartArchitectureAnalysis(f.t.Context(), connect.NewRequest(request))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func TestDescriptionsOfALargeRepositoryResumeWithoutDuplicateWork(t *testing.T) {
	t.Parallel()
	onBothStores(t, descriptionsOfALargeRepositoryResumeWithoutDuplicateWork)
}

func descriptionsOfALargeRepositoryResumeWithoutDuplicateWork(t *testing.T, f *fixture) {
	scan, paths := largeScan(450)
	f.hub.set(func(h *fakeHub) { h.next = scan })
	f.engine.mu.Lock()
	f.engine.described = paths
	f.engine.mu.Unlock()

	first := f.startJob(true, false)
	f.planning(first.GetId())
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result)
	}
	f.until("the job describes", func() bool { return f.job(first.GetId()).describing() })
	// The person reads the graph while the agent describes, and it says that it is incomplete.
	early := f.state(f.repo)
	if early.GetGraph() == nil || early.GetGraph().GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL ||
		early.GetJob().GetStage() != lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING || early.GetJob().GetDescriptionsRequired() != 450 {
		t.Fatalf("The early graph and the job do not show the describing step: %v", early)
	}
	// A batch larger than the bound is refused whole.
	if result := f.describe("agent-1", batch(paths[:41])...).GetArchitecture(); result.GetAccepted() || !strings.Contains(result.GetText(), "at most 40") {
		t.Fatalf("An oversized batch was not refused: %q", result.GetText())
	}
	pending := f.describe("agent-1").GetArchitecture().GetText()
	if !strings.Contains(pending, "The next 40 of 450 items") || !strings.Contains(pending, "f:server/part000.go") {
		t.Fatalf("The first pending list is wrong: %q", pending[:min(len(pending), 400)])
	}
	for start := 0; start < 200; start += 40 {
		if result := f.describe("agent-1", batch(paths[start:start+40])...).GetArchitecture(); !result.GetAccepted() {
			t.Fatalf("The batch at %d was refused: %q", start, result.GetText())
		}
	}
	if job := f.job(first.GetId()); job.descriptionsDone != 200 {
		t.Fatalf("The job counts %d descriptions, want 200", job.descriptionsDone)
	}
	// The turn ends midway: the agent is asked to continue. Two ends without progress end the
	// job, and the graph keeps the 200 descriptions and says why it is incomplete.
	f.turnEnds("agent-1", f.machine)
	f.until("the agent is asked to continue", func() bool { _, sends := f.chats.counts(); return sends == 1 })
	if text := f.chats.lastSend().text; !strings.Contains(text, "200 of 450") || !strings.Contains(text, "architecture_describe") {
		t.Fatalf("The message does not ask for the rest: %q", text)
	}
	f.until("the round is recorded", func() bool { return f.job(first.GetId()).turnsEnded == 0 })
	f.turnEnds("agent-1", f.machine)
	f.until("the agent is asked again", func() bool { _, sends := f.chats.counts(); return sends == 2 })
	f.until("the second round is recorded", func() bool { return f.job(first.GetId()).turnsEnded == 0 })
	f.turnEnds("agent-1", f.machine)
	ended := f.ended(first.GetId())
	view := jobView(ended)
	if ended.state != jobSucceeded || ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL ||
		!strings.Contains(ended.incompleteSentence, "250 of 450") || !view.GetRetryAvailable() {
		t.Fatalf("A stalled agent did not end in a partial analysis with a retry: %+v", view)
	}
	info := f.state(f.repo).GetGraph()
	if info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || info.GetIncompleteSentence() == "" {
		t.Fatalf("The saved graph claims more than it has: %v", info)
	}

	// The retry describes the rest on the same graph, without a new scan.
	scansBefore := f.hub.count("start")
	retried, err := f.retry()
	if err != nil {
		t.Fatalf("The retry did not start: %v", err)
	}
	if !retried.GetJob().GetRetry() || retried.GetJob().GetStage() != lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING {
		t.Fatalf("The retry did not start at the describing step: %v", retried.GetJob())
	}
	again, err := f.retry()
	if err != nil || !again.GetAlreadyRunning() {
		t.Fatalf("A second click on Retry started another job: %v %v", again, err)
	}
	f.until("the agent is reached", func() bool { _, sends := f.chats.counts(); return sends == 3 })
	pending = f.describe("agent-1").GetArchitecture().GetText()
	if !strings.Contains(pending, "The next 40 of 250 items") || strings.Contains(pending, "f:server/part000.go") ||
		!strings.Contains(pending, "f:server/part200.go") {
		t.Fatalf("The retry does not start at the first missing item: %q", pending[:min(len(pending), 400)])
	}
	for start := 200; start < 450; start += 40 {
		end := min(start+40, 450)
		if result := f.describe("agent-1", batch(paths[start:end])...).GetArchitecture(); !result.GetAccepted() {
			t.Fatalf("The batch at %d was refused: %q", start, result.GetText())
		}
	}
	done := f.ended(retried.GetJob().GetId())
	if done.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || done.incompleteSentence != "" {
		t.Fatalf("The retry did not complete the analysis: %+v", jobView(done))
	}
	if info := f.state(f.repo).GetGraph(); info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || info.GetId() != ended.graphID {
		t.Fatalf("The graph is not the same graph, now complete: %v", info)
	}
	if f.hub.count("start") != scansBefore {
		t.Fatal("The retry scanned the checkout again")
	}
	// Each item was written once: the first job's 200 rows were never written again.
	if rows := f.count(`SELECT count(*) FROM architecture_descriptions WHERE repository_id = $1`, f.repo); rows != 450 {
		t.Fatalf("The repository holds %d descriptions, want 450", rows)
	}
	if kept := f.count(`SELECT count(*) FROM architecture_descriptions WHERE repository_id = $1 AND job_id = $2`, f.repo, first.GetId()); kept != 200 {
		t.Fatalf("The retry rewrote descriptions of the first job: %d of 200 kept", kept)
	}
}

func TestAgentWithoutBoundariesNeverReplacesAGoodMap(t *testing.T) {
	t.Parallel()
	onBothStores(t, agentWithoutBoundariesNeverReplacesAGoodMap)
}

func agentWithoutBoundariesNeverReplacesAGoodMap(t *testing.T, f *fixture) {
	good := f.startJob(true, false)
	f.planning(good.GetId())
	f.submit("agent-1", goodPlan())
	goodJob := f.ended(good.GetId())
	if goodJob.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The first analysis is not complete: %+v", jobView(goodJob))
	}

	// The next analysis gets one refused plan and then no plan at all.
	failing := f.startJob(true, false)
	f.planning(failing.GetId())
	agent := f.state(f.repo).GetAgentId()
	bad := goodPlan()
	bad.Areas[2].Paths = []string{"missing/**"}
	f.submit(agent, bad)
	f.turnEnds(agent, f.machine)
	f.until("the reminder is recorded", func() bool { return f.job(failing.GetId()).nudged })
	f.turnEnds(agent, f.machine)
	failed := f.ended(failing.GetId())
	view := jobView(failed)
	if failed.state != jobFailed || failed.failure != lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_AGENT ||
		!strings.Contains(failed.failureSentence, "refused the agent's boundaries 1 times") ||
		!strings.Contains(failed.failureSentence, "areas[2].paths[0]") || !failed.hasScan || !view.GetRetryAvailable() {
		t.Fatalf("The failed agent did not keep the scan with a specific reason: %+v", view)
	}
	if info := f.state(f.repo).GetGraph(); info.GetId() != goodJob.graphID || info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("A folder map replaced the good map: %v", info)
	}

	// Retry runs the agent again on the kept scan.
	scansBefore := f.hub.count("start")
	retried, err := f.retry()
	if err != nil {
		t.Fatalf("The retry did not start: %v", err)
	}
	f.planning(retried.GetJob().GetId())
	if result := f.submit(f.state(f.repo).GetAgentId(), goodPlan()); !result.GetAccepted() {
		t.Fatalf("The retry's plan was refused: %v", result)
	}
	done := f.ended(retried.GetJob().GetId())
	if done.state != jobSucceeded || done.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || f.hub.count("start") != scansBefore {
		t.Fatalf("The retry did not finish on the kept scan: %+v, %d scans", jobView(done), f.hub.count("start")-scansBefore)
	}
	if f.job(failing.GetId()).hasScan {
		t.Fatal("The kept scan is stored twice")
	}
	if _, err := f.retry(); err == nil {
		t.Fatal("A retry started with nothing to retry")
	}
}

func TestFirstAnalysisWithoutBoundariesIsAnIncompleteFolderMap(t *testing.T) {
	t.Parallel()
	onBothStores(t, firstAnalysisWithoutBoundariesIsAnIncompleteFolderMap)
}

func firstAnalysisWithoutBoundariesIsAnIncompleteFolderMap(t *testing.T, f *fixture) {
	started := f.startJob(true, false)
	f.planning(started.GetId())
	f.turnEnds("agent-1", f.machine)
	f.until("the reminder is recorded", func() bool { return f.job(started.GetId()).nudged })
	f.turnEnds("agent-1", f.machine)
	job := f.ended(started.GetId())
	info := f.state(f.repo).GetGraph()
	if job.state != jobSucceeded || info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS ||
		!strings.Contains(info.GetIncompleteSentence(), "without submitting boundaries") || !jobView(job).GetRetryAvailable() {
		t.Fatalf("The fallback map does not say that the analysis is incomplete: %v %+v", info, jobView(job))
	}
	// The living agent redraws the folder map. The new graph is the agent's, and the kept scan can no
	// longer draw a map over it.
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
		t.Fatalf("The redraw was refused: %v", result)
	}
	redrawn := f.state(f.repo)
	if redrawn.GetGraph().GetId() == job.graphID || redrawn.GetGraph().GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE ||
		redrawn.GetGraph().GetIncompleteSentence() != "" || redrawn.GetJob().GetRetryAvailable() {
		t.Fatalf("The redrawn graph keeps the folder map's analysis or its Retry: %v %v", redrawn.GetGraph(), redrawn.GetJob())
	}
	// A refresh without the agent keeps the boundaries that the agent drew.
	without := f.succeed(true)
	if without.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || !f.state(f.repo).GetGraph().GetAgentReviewed() {
		t.Fatalf("A refresh after the redraw lost the agent's boundaries: %v", without.analysis)
	}
}

func TestCancelWhileDescribingKeepsThePartialGraph(t *testing.T) {
	t.Parallel()
	onBothStores(t, cancelWhileDescribingKeepsThePartialGraph)
}

func cancelWhileDescribingKeepsThePartialGraph(t *testing.T, f *fixture) {
	scan, paths := largeScan(10)
	f.hub.set(func(h *fakeHub) { h.next = scan })
	f.engine.mu.Lock()
	f.engine.described = paths
	f.engine.mu.Unlock()
	started := f.startJob(true, false)
	f.planning(started.GetId())
	f.submit("agent-1", goodPlan())
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	f.describe("agent-1", batch(paths[:3])...)
	// The sentence of the graph counts what is still missing after each batch.
	if sentence := f.state(f.repo).GetGraph().GetIncompleteSentence(); !strings.Contains(sentence, "7 of 10 important files and routes") {
		t.Fatalf("The sentence does not follow the batch: %q", sentence)
	}
	cancelled := f.cancel(started.GetId())
	if cancelled.GetState() != jobCancelled || cancelled.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL {
		t.Fatalf("The cancel did not end the describing step as partial: %v", cancelled)
	}
	info := f.state(f.repo).GetGraph()
	if info.GetId() != f.job(started.GetId()).graphID || info.GetDescriptionsDone() != 3 || !strings.Contains(info.GetIncompleteSentence(), "stopped the analysis") {
		t.Fatalf("The partial graph does not say what happened: %v", info)
	}
	if len(f.chats.interrupted()) == 0 {
		t.Fatal("The agent was not stopped")
	}
}

func TestGraphsSavedBeforeTheAnalysisStillWork(t *testing.T) {
	t.Parallel()
	onBothStores(t, graphsSavedBeforeTheAnalysisStillWork)
}

// graphsSavedBeforeTheAnalysisStillWork turns a saved graph into one of an older server, which
// recorded no analysis and no description counts, and reads, describes and refreshes it.
func graphsSavedBeforeTheAnalysisStillWork(t *testing.T, f *fixture) {
	started := f.startJob(true, false)
	f.planning(started.GetId())
	f.submit("agent-1", goodPlan())
	job := f.ended(started.GetId())
	old := f.state(f.repo).GetGraph()
	old.Analysis, old.IncompleteSentence, old.DescriptionsDone, old.DescriptionsRequired = 0, "", 0, 0
	blob, err := proto.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET analysis = 0, incomplete_sentence = '', info = $2 WHERE id = $1`, job.graphID, blob)
		return err
	})
	// A new process reads the graph from the database, as after an upgrade.
	f.stop()
	f.restart()
	if info := f.state(f.repo).GetGraph(); info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_UNSPECIFIED || !info.GetAgentReviewed() {
		t.Fatalf("The older graph does not read as it was saved: %v", info)
	}
	if board, err := f.board(job.graphID); err != nil || board.GetFocus() == nil {
		t.Fatalf("The board of the older graph does not open: %v %v", board, err)
	}
	if result := f.describe("agent-1").GetArchitecture(); !strings.Contains(result.GetText(), "Progress:") {
		t.Fatalf("The agent cannot describe the older graph: %q", result.GetText())
	}
	// A refresh without the agent keeps the agent's boundaries of the older graph.
	refreshed := f.succeed(true)
	if info := f.state(f.repo).GetGraph(); info.GetId() != refreshed.graphID || !info.GetAgentReviewed() ||
		info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The refresh of the older graph is wrong: %v", info)
	}
}

func TestScanWithoutTheAgentIsAScanOnlyMap(t *testing.T) {
	t.Parallel()
	onBothStores(t, scanWithoutTheAgentIsAScanOnlyMap)
}

// scanWithoutTheAgentIsAScanOnlyMap draws a repository without the agent. The map claims no
// analysis, needs no descriptions and offers no Retry.
func scanWithoutTheAgentIsAScanOnlyMap(t *testing.T, f *fixture) {
	job := f.succeed(false)
	info := f.state(f.repo)
	if job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_SCAN_ONLY || info.GetGraph().GetAgentReviewed() ||
		info.GetGraph().GetIncompleteSentence() != "" || info.GetJob().GetRetryAvailable() {
		t.Fatalf("A scan without the agent claims an analysis: %v %v", info.GetGraph(), info.GetJob())
	}
}

func TestRetryScansAgainWhenTheCheckoutChanged(t *testing.T) {
	t.Parallel()
	onBothStores(t, retryScansAgainWhenTheCheckoutChanged)
}

// retryScansAgainWhenTheCheckoutChanged keeps a retry honest: the kept scan is used only while the
// checkout still holds what it read. A changed checkout, or a runner that cannot say, is scanned
// again, and the retry still runs the agent.
func retryScansAgainWhenTheCheckoutChanged(t *testing.T, f *fixture) {
	for _, change := range []string{"changed", "unanswered"} {
		started := f.startJob(true, false)
		f.planning(started.GetId())
		agent := f.state(f.repo).GetAgentId()
		f.turnEnds(agent, f.machine)
		f.until("the reminder is recorded", func() bool { return f.job(started.GetId()).nudged })
		f.turnEnds(agent, f.machine)
		if ended := f.ended(started.GetId()); !jobView(ended).GetRetryAvailable() {
			t.Fatalf("%s: the run kept no scan for a retry: %+v", change, jobView(ended))
		}
		scans := f.hub.count("start")
		f.hub.set(func(h *fakeHub) {
			if change == "changed" {
				h.probeReply = &linkv1.ArchitectureProbeReply{Revision: "rev2", Files: 4, Bytes: 400, Fingerprint: "fp-rev2"}
			} else {
				h.refuseProbe = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: "The checkout cannot be read."}
			}
		})
		retried, err := f.retry()
		if err != nil {
			t.Fatalf("%s: the retry did not start: %v", change, err)
		}
		f.until("the retry scans again", func() bool { return f.hub.count("start") > scans })
		f.hub.set(func(h *fakeHub) { h.probeReply, h.refuseProbe = nil, nil })
		f.planning(retried.GetJob().GetId())
		f.submit(f.state(f.repo).GetAgentId(), goodPlan())
		if job := f.ended(retried.GetJob().GetId()); job.state != jobSucceeded || job.retry {
			t.Fatalf("%s: the retry on a new scan did not finish: %v %s", change, job.state, job.failureSentence)
		}
	}
}
