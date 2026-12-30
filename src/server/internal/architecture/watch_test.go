package architecture

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// web serves the fixture's service behind the real handler of the website, with a session.
type web struct {
	client lgtmv1connect.ArchitectureServiceClient
	cookie string
}

func (f *fixture) serve() *web {
	f.t.Helper()
	password, err := auth.NewPassword("architecture-watch-fixture")
	if err != nil {
		f.t.Fatal(err)
	}
	sessions := auth.NewSessions(f.db, password)
	token, err := sessions.Issue(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	follower, err := store.StartFollower(f.t.Context(), f.db, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(follower.Close)
	f.svc.sessions, f.svc.follower = sessions, follower
	origins, err := auth.NewOriginPolicy("http://127.0.0.1:8000", nil)
	if err != nil {
		f.t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Architecture: f.svc}))
	f.t.Cleanup(server.Close)
	return &web{
		client: lgtmv1connect.NewArchitectureServiceClient(server.Client(), server.URL),
		cookie: (&http.Cookie{Name: auth.CookieName, Value: token}).String(),
	}
}

// watch opens the watch of a repository and returns a function that waits for the next state
// that satisfies a condition.
func (w *web) watch(t *testing.T, repositoryID string) func(what string, condition func(*lgtmv1.ArchitectureState) bool) *lgtmv1.ArchitectureState {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	request := connect.NewRequest(&lgtmv1.WatchArchitectureRequest{RepositoryId: repositoryID})
	request.Header().Set("Cookie", w.cookie)
	stream, err := w.client.WatchArchitecture(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	first := true
	return func(what string, condition func(*lgtmv1.ArchitectureState) bool) *lgtmv1.ArchitectureState {
		t.Helper()
		for {
			if !stream.Receive() {
				t.Fatalf("The watch ended while waiting for %s: %v", what, stream.Err())
			}
			message := stream.Msg()
			var state *lgtmv1.ArchitectureState
			if first {
				if len(message.GetAll().GetStates()) != 1 {
					t.Fatalf("The watch did not begin with one state: %v", message)
				}
				state, first = message.GetAll().GetStates()[0], false
			} else if state = message.GetSaved(); state == nil {
				t.Fatalf("The watch sent something other than a saved state: %v", message)
			}
			if state.GetRepositoryId() != repositoryID {
				t.Fatalf("The watch sent the state of another repository: %v", state.GetRepositoryId())
			}
			if condition(state) {
				return state
			}
		}
	}
}

func TestWatchingAndUnrelatedCallsStartNoAnalysis(t *testing.T) {
	t.Parallel()
	f := newFixture(t, func(l *Limits) { l.ProbeTTL = time.Millisecond })
	site := f.serve()
	next := site.watch(t, f.repo)
	state := next("the first state", func(*lgtmv1.ArchitectureState) bool { return true })
	if state.GetGraph() != nil || state.GetJob() != nil || state.GetFreshness() != nil || state.GetChatId() != "" || len(state.GetAnswers()) != 0 {
		t.Fatalf("A repository without an analysis shows one: %v", state)
	}
	// Every call that is not a start leaves the repository alone.
	ctx := t.Context()
	_, _ = f.svc.GetArchitectureGraph(ctx, connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: f.repo}))
	_, _ = f.svc.GetArchitectureBoard(ctx, connect.NewRequest(&lgtmv1.GetArchitectureBoardRequest{GraphId: newID(t)}))
	_, _ = f.svc.SearchArchitecture(ctx, connect.NewRequest(&lgtmv1.SearchArchitectureRequest{GraphId: newID(t), Query: "x"}))
	_, _ = f.svc.AskArchitecture(ctx, connect.NewRequest(&lgtmv1.AskArchitectureRequest{RepositoryId: f.repo, Text: "What is this?", Harness: "claude", SignInId: "s"}))
	_, _ = f.svc.SaveArchitectureCorrection(ctx, connect.NewRequest(&lgtmv1.SaveArchitectureCorrectionRequest{RepositoryId: f.repo,
		Correction: &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_NOTE, ItemId: "sys", Text: "x"}}))
	_, _ = f.svc.RemoveArchitectureCorrection(ctx, connect.NewRequest(&lgtmv1.RemoveArchitectureCorrectionRequest{RepositoryId: f.repo, CorrectionId: newID(t)}))
	_, _ = f.svc.CancelArchitectureAnalysis(ctx, connect.NewRequest(&lgtmv1.CancelArchitectureAnalysisRequest{JobId: newID(t)}))
	// The end of a turn of any agent, and a tool call of any agent, start nothing either.
	f.turnEnds("agent-of-a-team", f.machine)
	if refusal := f.lookup("agent-of-a-team").GetRefusal(); refusal.GetSentence() != toolNotYours {
		t.Fatalf("A tool call of another agent was answered.")
	}
	second := site.watch(t, f.repo)
	second("the first state of a second page", func(*lgtmv1.ArchitectureState) bool { return true })
	// The loop of the part runs all the while and finds nothing to do.
	time.Sleep(5 * f.limits.Tick)
	if calls := f.hub.count(""); calls != 0 {
		t.Fatalf("Watching a repository without a graph made %d machine calls: %v", calls, f.hub.calls)
	}
	for _, table := range []string{"architecture_jobs", "architecture_graphs", "architecture_answers", "architecture_corrections"} {
		if rows := f.rows(table, f.repo) + f.rows(table, f.other); rows != 0 {
			t.Fatalf("The table %s holds %d rows without any analysis.", table, rows)
		}
	}
	if starts, sends := f.chats.counts(); starts != 0 || sends != 0 {
		t.Fatalf("A call that is not a start reached the conversations.")
	}
	if f.engine.count() != 0 {
		t.Fatalf("A graph was built without any analysis.")
	}
	// A watch of an unknown repository is refused.
	request := connect.NewRequest(&lgtmv1.WatchArchitectureRequest{RepositoryId: newID(t)})
	request.Header().Set("Cookie", site.cookie)
	stream, err := site.client.WatchArchitecture(ctx, request)
	if err == nil {
		for stream.Receive() {
		}
		err = stream.Err()
		_ = stream.Close()
	}
	if code(err) != connect.CodeNotFound {
		t.Fatalf("A watch of an unknown repository was not refused: %v", err)
	}
	// A watch without a session is refused.
	stream, err = site.client.WatchArchitecture(ctx, connect.NewRequest(&lgtmv1.WatchArchitectureRequest{RepositoryId: f.repo}))
	if err == nil {
		for stream.Receive() {
		}
		err = stream.Err()
		_ = stream.Close()
	}
	if code(err) != connect.CodeUnauthenticated {
		t.Fatalf("A watch without a session was not refused: %v", err)
	}
}

// A runner that no longer holds the files of the graph, such as after an update, cannot count what differs. The state
// says that the checkout moved on, and that nothing was counted, so the page names no count of zero.
func TestWatchMarksAStaleCheckoutWhoseFilesTheRunnerCouldNotCount(t *testing.T) {
	t.Parallel()
	f := newFixture(t, func(l *Limits) { l.ProbeTTL = time.Millisecond })
	first := f.startJob(true, false)
	f.planning(first.GetId())
	f.submit("agent-1", goodPlan())
	f.ended(first.GetId())
	f.hub.set(func(h *fakeHub) {
		h.probeReply = &linkv1.ArchitectureProbeReply{Revision: "rev2", Fingerprint: "fp-rev2", Files: 5}
	})
	time.Sleep(5 * time.Millisecond)
	next := f.serve().watch(t, f.repo)
	state := next("the comparison with the checkout", func(s *lgtmv1.ArchitectureState) bool { return s.GetFreshness().GetStale() })
	if fresh := state.GetFreshness(); fresh.GetCompared() || fresh.GetChangedFiles() != 0 || len(fresh.GetPaths()) != 0 || fresh.GetRevision() != "rev2" {
		t.Fatalf("The state of an uncounted change is %v.", fresh)
	}
}

func TestWatchSendsEveryChangeOfJobGraphCorrectionsAnswersAndFreshness(t *testing.T) {
	t.Parallel()
	f := newFixture(t, func(l *Limits) { l.ProbeTTL = time.Millisecond })
	first := f.startJob(true, false)
	f.planning(first.GetId())
	f.submit("agent-1", goodPlan())
	firstJob := f.ended(first.GetId())
	// The checkout moved on since the scan. The runner says so when it is asked.
	f.hub.set(func(h *fakeHub) {
		h.probeReply = &linkv1.ArchitectureProbeReply{
			Revision: "rev2", Fingerprint: "fp-rev2", Files: 5, Compared: true, ChangedFiles: 2, ChangedPaths: []string{"web/app.ts", "web/cart.ts"},
		}
	})
	time.Sleep(5 * time.Millisecond)
	site := f.serve()
	next := site.watch(t, f.repo)

	// The first reply does not wait for the runner. It shows the saved graph as it was last known.
	state := next("the saved graph", func(*lgtmv1.ArchitectureState) bool { return true })
	if state.GetGraph().GetId() != firstJob.graphID || state.GetFreshness().GetStale() || state.GetJob().GetState() != jobSucceeded ||
		state.GetChatId() != "chat-1" {
		t.Fatalf("The first state does not show the saved graph: %v", state)
	}
	state = next("the comparison with the checkout", func(s *lgtmv1.ArchitectureState) bool { return s.GetFreshness().GetStale() })
	if fresh := state.GetFreshness(); !fresh.GetChecked() || fresh.GetRevision() != "rev2" || !fresh.GetCompared() || fresh.GetChangedFiles() != 2 ||
		len(fresh.GetPaths()) != 2 || !fresh.GetRunnerOnline() || fresh.GetCheckedAt() == nil {
		t.Fatalf("The state does not say what changed in the checkout: %v", fresh)
	}
	if f.hub.count("probe") != 1 || f.hub.probes[0].GetFingerprint() != "fp-rev1" {
		t.Fatalf("The watch made %d probes.", f.hub.count("probe"))
	}

	// A refresh shows its steps and ends in a fresh graph.
	f.hub.set(func(h *fakeHub) {
		h.next = makeScan("rev2", map[string]string{"web/app.ts": "2", "web/cart.ts": "1", "server/main.go": "1", "legacy/old.go": "1", ".env": "1"})
		h.progress = 2
	})
	refresh := f.startJob(false, true)
	state = next("the running job", func(s *lgtmv1.ArchitectureState) bool { return s.GetJob().GetId() == refresh.GetId() })
	if state.GetJob().GetState() != jobRunning || state.GetGraph().GetId() != firstJob.graphID {
		t.Fatalf("The running refresh hides the saved graph: %v", state)
	}
	state = next("the new graph", func(s *lgtmv1.ArchitectureState) bool {
		return s.GetJob().GetState() == jobSucceeded && s.GetJob().GetId() == refresh.GetId()
	})
	if state.GetGraph().GetRevision() != "rev2" || state.GetGraph().GetId() != state.GetJob().GetGraphId() || state.GetFreshness().GetStale() ||
		len(state.GetHistory()) != 1 || state.GetJob().GetFilesReused() == 0 {
		t.Fatalf("The state after the refresh does not show the new graph: %v", state)
	}

	// A correction, an answer and the runner's connection each reach the page.
	if _, err := f.svc.SaveArchitectureCorrection(t.Context(), connect.NewRequest(&lgtmv1.SaveArchitectureCorrectionRequest{RepositoryId: f.repo,
		Correction: &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_NOTE, ItemId: "web/cart.ts", Text: "New."}})); err != nil {
		t.Fatal(err)
	}
	next("the correction", func(s *lgtmv1.ArchitectureState) bool { return s.GetGraph().GetCorrections() == 1 })
	f.tool("agent-1", f.machine, answer("The cart is new.", false, "web/cart.ts", "web/app.ts", "server/main.go"))
	state = next("the answer", func(s *lgtmv1.ArchitectureState) bool { return len(s.GetAnswers()) == 1 })
	if state.GetAnswers()[0].GetText() != "The cart is new." || state.GetAnswers()[0].GetItems()[0].GetItemId() != "f:web/cart.ts" {
		t.Fatalf("The state does not show the answer: %v", state.GetAnswers())
	}
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	state = next("the offline runner", func(s *lgtmv1.ArchitectureState) bool { return !s.GetFreshness().GetRunnerOnline() })
	if state.GetFreshness().GetChecked() || state.GetGraph().GetRevision() != "rev2" {
		t.Fatalf("The state of an offline runner does not keep the graph: %v", state)
	}
	probes := f.hub.count("probe")
	f.hub.set(func(h *fakeHub) {
		h.offline[f.machine] = false
		h.probeReply = &linkv1.ArchitectureProbeReply{Revision: "rev2", Fingerprint: "fp-rev2", Files: 5, Compared: true}
	})
	state = next("the runner that came back", func(s *lgtmv1.ArchitectureState) bool {
		return s.GetFreshness().GetRunnerOnline() && s.GetFreshness().GetChecked()
	})
	if state.GetFreshness().GetStale() {
		t.Fatalf("A checkout that matches its graph is shown as stale: %v", state.GetFreshness())
	}
	f.until("the runner is asked once", func() bool { return f.hub.count("probe") == probes+1 })
	// The watch of another repository heard nothing of all this.
	if other := f.state(f.other); other.GetGraph() != nil || other.GetJob() != nil {
		t.Fatalf("Another repository changed: %v", other)
	}
}

func TestExportStreamsTheFileInParts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	job := f.succeed(false)
	site := f.serve()
	export := func(graphID string, format lgtmv1.ArchitectureExportFormat) ([]*lgtmv1.ExportArchitectureResponse, error) {
		request := connect.NewRequest(&lgtmv1.ExportArchitectureRequest{GraphId: graphID, Format: format})
		request.Header().Set("Cookie", site.cookie)
		stream, err := site.client.ExportArchitecture(t.Context(), request)
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		var parts []*lgtmv1.ExportArchitectureResponse
		for stream.Receive() {
			parts = append(parts, stream.Msg())
		}
		return parts, stream.Err()
	}
	parts, err := export(job.graphID, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for index, part := range parts {
		if len(part.GetData()) == 0 || len(part.GetData()) > 256<<10 {
			t.Fatalf("Part %d holds %d bytes.", index, len(part.GetData()))
		}
		if (index == 0) != (part.GetFileName() != "") || (index == 0) != (part.GetMediaType() != "") {
			t.Fatalf("Part %d names the file wrongly: %q %q", index, part.GetFileName(), part.GetMediaType())
		}
		total += len(part.GetData())
	}
	if len(parts) != 3 || total != exportBytes || parts[0].GetFileName() != "architecture.json" || parts[0].GetMediaType() != "application/json" {
		t.Fatalf("The export arrived as %d parts with %d bytes.", len(parts), total)
	}
	parts, err = export(job.graphID, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN)
	if err != nil || len(parts) != 1 || parts[0].GetFileName() != "architecture.md" || string(parts[0].GetData()) != "# Architecture\n" {
		t.Fatalf("The Markdown export is wrong: %v %v", parts, err)
	}
	if _, err := export(job.graphID, 0); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("An export without a format was not refused: %v", err)
	}
	if _, err := export(newID(t), lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON); code(err) != connect.CodeNotFound {
		t.Fatalf("An export of an unknown graph was not refused: %v", err)
	}
	if f.hub.count("probe") != 0 {
		t.Fatalf("An export called the runner.")
	}
}

func TestServerListsTheArchitectureService(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	site := f.serve()
	// Every procedure of the service is mounted behind the session check.
	_, err := site.client.GetArchitectureGraph(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: f.repo}))
	if code(err) != connect.CodeUnauthenticated {
		t.Fatalf("A read without a session was not refused: %v", err)
	}
	request := connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: f.repo})
	request.Header().Set("Cookie", site.cookie)
	if _, err := site.client.GetArchitectureGraph(t.Context(), request); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A read with a session did not reach the service: %v", err)
	}
}

func TestPostgresRunsAJobAndKeepsRepositoriesApart(t *testing.T) {
	t.Parallel()
	f := newPostgresFixture(t)
	started := f.startJob(true, false)
	f.planning(started.GetId())
	f.submit("agent-1", goodPlan())
	f.usage("agent-1", 1, 1000, 1000, "5000000000")
	job := f.ended(started.GetId())
	if job.state != jobSucceeded || !f.engine.last().AgentReviewed {
		t.Fatalf("The job did not succeed on PostgreSQL: %+v", job)
	}
	f.turnEnds("agent-1", f.machine)
	if job = f.job(started.GetId()); job.tokens != 1000 || job.costMicros != 5000 || !job.priced {
		t.Fatalf("The job does not show its cost on PostgreSQL: %+v", job)
	}
	f.tool("agent-1", f.machine, answer("An answer.", false, "web/app.ts", "server/main.go", "legacy/old.go"))
	if state := f.state(f.repo); state.GetGraph().GetId() != job.graphID || len(state.GetAnswers()) != 1 {
		t.Fatalf("The state on PostgreSQL is incomplete: %v", state)
	}
	if state := f.state(f.other); state.GetGraph() != nil || state.GetJob() != nil {
		t.Fatalf("Another repository sees the graph on PostgreSQL.")
	}
	// The database allows one running job for each repository.
	f.hub.set(func(h *fakeHub) { h.hold = true })
	running := f.startJob(false, true)
	duplicate := f.job(running.GetId())
	duplicate.id = newID(t)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error { return insertJob(ctx, tx, duplicate) }); err == nil {
		t.Fatalf("PostgreSQL accepted a second running job of one repository.")
	}
	f.cancel(running.GetId())
	f.idle()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM repository_folders WHERE repository_id = $1`, f.repo); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM repositories WHERE id = $1`, f.repo)
		return err
	})
	for _, table := range []string{"architecture_repositories", "architecture_jobs", "architecture_graphs", "architecture_answers"} {
		if f.rows(table, f.repo) != 0 {
			t.Fatalf("The table %s keeps rows of a deleted repository on PostgreSQL.", table)
		}
	}
}

// TestWatchAsksARunnerThatAPageSawReturn lets another change reach the page after the runner came back and
// before the loop looks. The page then knows that the runner is back, and the loop must still ask it.
func TestWatchAsksARunnerThatAPageSawReturn(t *testing.T) {
	t.Parallel()
	f, next := watchWithoutLoop(t)
	turn := func(offline bool) {
		f.hub.set(func(h *fakeHub) { h.offline[f.machine] = offline })
	}
	turn(true)
	f.svc.sweepOnline(t.Context())
	next("the offline runner", func(s *lgtmv1.ArchitectureState) bool { return !s.GetFreshness().GetRunnerOnline() })
	f.hub.set(func(h *fakeHub) {
		h.probeReply = &linkv1.ArchitectureProbeReply{Revision: "rev2", Fingerprint: "fp-rev2", Files: 5}
	})
	turn(false)
	f.write(func(_ context.Context, tx *store.Tx) error { return changed(tx, f.repo) })
	state := next("the runner that came back", func(s *lgtmv1.ArchitectureState) bool { return s.GetFreshness().GetRunnerOnline() })
	if state.GetFreshness().GetStale() {
		t.Fatalf("The page knows the new commit before the runner was asked: %v", state.GetFreshness())
	}
	f.svc.sweepOnline(t.Context())
	next("the changed checkout", func(s *lgtmv1.ArchitectureState) bool { return s.GetFreshness().GetStale() })
	if n := f.hub.count("probe"); n != 2 {
		t.Fatalf("The runner was asked %d times.", n)
	}
	f.svc.sweepOnline(t.Context())
	f.svc.working.Wait()
	if n := f.hub.count("probe"); n != 2 {
		t.Fatalf("A runner that stays was asked %d times.", n)
	}
}

// TestWatchRepeatsATurnThatItCouldNotTell fails the write that tells the pages. The next look tells them.
func TestWatchRepeatsATurnThatItCouldNotTell(t *testing.T) {
	t.Parallel()
	f, next := watchWithoutLoop(t)
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	failed, cancel := context.WithCancel(t.Context())
	cancel()
	f.svc.sweepOnline(failed)
	f.svc.sweepOnline(t.Context())
	next("the offline runner", func(s *lgtmv1.ArchitectureState) bool { return !s.GetFreshness().GetRunnerOnline() })
}

// watchWithoutLoop opens the page of a repository with a graph that was compared once. Only the test
// looks whether the runner is online.
func watchWithoutLoop(t *testing.T) (*fixture, func(string, func(*lgtmv1.ArchitectureState) bool) *lgtmv1.ArchitectureState) {
	f := newFixture(t, func(l *Limits) { l.ProbeTTL, l.Tick = time.Millisecond, time.Hour })
	f.succeed(false)
	f.idle()
	f.hub.set(func(h *fakeHub) {
		h.probeReply = &linkv1.ArchitectureProbeReply{Revision: "rev1", Fingerprint: "fp-rev1", Files: 4}
	})
	time.Sleep(5 * time.Millisecond)
	next := f.serve().watch(t, f.repo)
	next("the saved graph", func(*lgtmv1.ArchitectureState) bool { return true })
	f.until("the runner is asked", func() bool { return f.hub.count("probe") == 1 })
	f.svc.working.Wait()
	time.Sleep(5 * time.Millisecond)
	return f, next
}

func TestWatchDropsExitedAgentWithoutReload(t *testing.T) {
	t.Parallel()
	for name, event := range map[string]*linkv1.Event{
		"stopped":      {Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{AgentId: "agent-1"}}},
		"start failed": {Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{AgentId: "agent-1"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := withAgent(t)
			next := f.serve().watch(t, f.repo)
			next("the live conversation", func(s *lgtmv1.ArchitectureState) bool { return s.GetChatId() == "chat-1" })
			f.chats.mu.Lock()
			f.chats.ended = map[string]bool{"chat-1": true}
			f.chats.mu.Unlock()
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.svc.agentExited(ctx, tx, f.machine, event) })
			next("the detached conversation", func(s *lgtmv1.ArchitectureState) bool { return s.GetChatId() == "" && s.GetAgentId() == "" })
		})
	}
}

func TestDefaultArchitectureProbeTTL(t *testing.T) {
	t.Parallel()
	if got := (Limits{}).withDefaults().ProbeTTL; got != 30*time.Second {
		t.Fatalf("Default comparison interval = %v, want 30 seconds.", got)
	}
}
