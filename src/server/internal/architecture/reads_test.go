package architecture

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// summary reads what the newest graph of a repository says about the whole repository.
func (f *fixture) summary(repositoryID, graphID string) (*lgtmv1.ArchitectureGraph, error) {
	response, err := f.svc.GetArchitectureGraph(f.t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: repositoryID, GraphId: graphID}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetGraph(), nil
}

func TestEstimateMakesOneProbeAndStartsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.hub.set(func(h *fakeHub) {
		h.probeReply = &linkv1.ArchitectureProbeReply{Revision: "abc", Dirty: true, Files: 6000, Bytes: 80 << 20, Fingerprint: "fp", FilesCached: 3000}
	})
	estimate := func(repositoryID, folderID string) (*lgtmv1.ArchitectureEstimate, error) {
		response, err := f.svc.EstimateArchitectureAnalysis(t.Context(), connect.NewRequest(&lgtmv1.EstimateArchitectureAnalysisRequest{
			RepositoryId: repositoryID, Checkout: f.checkout(folderID),
		}))
		if err != nil {
			return nil, err
		}
		return response.Msg.GetEstimate(), nil
	}
	got, err := estimate(f.repo, f.folder)
	if err != nil {
		t.Fatal(err)
	}
	if got.GetFiles() != 6000 || got.GetBytes() != 80<<20 || got.GetRevision() != "abc" || !got.GetDirty() || got.GetFilesCached() != 3000 ||
		got.GetScanSecondsLow() == 0 || got.GetScanSecondsHigh() < got.GetScanSecondsLow() || got.GetScanSecondsHigh() > 900 ||
		got.GetAgentMinutesLow() == 0 || got.GetAgentMinutesHigh() <= got.GetAgentMinutesLow() {
		t.Fatalf("The estimate does not hold the measure and its ranges: %v", got)
	}
	if f.hub.count("") != 1 || f.hub.count("probe") != 1 || f.hub.probes[0].GetFingerprint() != "" {
		t.Fatalf("An estimate made other calls than one probe: %v", f.hub.calls)
	}
	if f.rows("architecture_jobs", f.repo) != 0 || f.rows("architecture_graphs", f.repo) != 0 {
		t.Fatalf("An estimate left a job or a graph.")
	}
	// With a graph of the same checkout, the probe compares with it.
	f.succeed(false)
	if _, err := estimate(f.repo, f.folder); err != nil || f.hub.probes[1].GetFingerprint() != "fp-rev1" || f.hub.probes[1].GetRevision() != "rev1" {
		t.Fatalf("The probe did not name the saved scan: %v %v", f.hub.probes, err)
	}
	if _, err := estimate(f.repo, f.otherFolder); code(err) != connect.CodeNotFound {
		t.Fatalf("A folder of another repository was measured: %v", err)
	}
	if _, err := estimate("", f.folder); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("An empty repository was not refused: %v", err)
	}
	// An older client knows no Architecture call. The estimate asks for an update.
	f.hub.set(func(h *fakeHub) {
		h.refuseProbe = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED}
	})
	if _, err := estimate(f.repo, f.folder); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Update the client") {
		t.Fatalf("An older client was not reported as too old: %v", err)
	}
	f.hub.set(func(h *fakeHub) { h.refuseProbe = nil })
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	if _, err := estimate(f.repo, f.folder); code(err) != connect.CodeUnavailable {
		t.Fatalf("An offline client was not reported: %v", err)
	}
}

func TestRefreshKeepsThePlanReportsChangesAndTellsTheAgent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.startJob(true, false)
	f.planning(first.GetId())
	f.submit("agent-1", goodPlan())
	firstJob := f.ended(first.GetId())

	// The checkout changes: one file changed, one was added, and the old importer is gone.
	f.hub.set(func(h *fakeHub) {
		h.next = makeScan("rev2", map[string]string{"web/app.ts": "2", "server/main.go": "1", "server/new.go": "1", ".env": "1"})
	})
	second := f.ended(f.startJob(false, true).GetId())
	if second.state != jobSucceeded || !second.refresh || second.baseGraphID != firstJob.graphID {
		t.Fatalf("The refresh did not succeed: %+v", second)
	}
	if !slices.Contains(second.warnings, `The area "Old importer" lost all its files and was left out.`) {
		t.Fatalf("The refresh did not warn about the area that lost its files: %q", second.warnings)
	}
	built := f.engine.last()
	if len(built.Plan.GetAreas()) != 2 || built.Plan.GetName() != "Shop" || !built.AgentReviewed || built.Previous.GetRevision() != "rev1" {
		t.Fatalf("The refresh did not keep the earlier plan and the earlier scan: %+v", built.Plan)
	}
	summary, err := f.summary(f.repo, "")
	if err != nil {
		t.Fatal(err)
	}
	var changes []string
	for _, change := range summary.GetRecentChanges() {
		changes = append(changes, change.GetChange()+" "+change.GetPath())
	}
	if !slices.Equal(changes, []string{"added server/new.go", "changed web/app.ts", "deleted legacy/old.go"}) {
		t.Fatalf("The graph does not report the changes since the graph before it: %q", changes)
	}
	state := f.state(f.repo)
	if state.GetGraph().GetRevision() != "rev2" || !state.GetGraph().GetAgentReviewed() || len(state.GetHistory()) != 1 ||
		state.GetHistory()[0].GetId() != firstJob.graphID {
		t.Fatalf("The state does not show the refreshed graph with its history: %v", state)
	}
	if starts, sends := f.chats.counts(); starts != 1 || sends != 0 {
		t.Fatalf("A refresh without the agent reached the conversations.")
	}

	// A refresh with the agent tells the living conversation what changed.
	f.hub.set(func(h *fakeHub) {
		h.next = makeScan("rev3", map[string]string{"web/app.ts": "2", "web/cart.ts": "1", "server/main.go": "1", "server/new.go": "1", ".env": "1"})
	})
	third := f.startJob(true, true)
	f.planning(third.GetId())
	if starts, sends := f.chats.counts(); starts != 1 || sends != 1 {
		t.Fatalf("The refresh did not reuse the conversation: %d starts, %d sends.", starts, sends)
	}
	told := f.chats.lastSend()
	if told.chatID != "chat-1" || !strings.Contains(told.text, "1 files were added, 0 changed and 0 were deleted") ||
		!strings.Contains(told.text, "- web/cart.ts") || !strings.Contains(told.text, "architecture_submit_plan") {
		t.Fatalf("The agent was not told what changed: %q", told.text)
	}
	// The agent reads the new scan with the earlier boundaries.
	if text := f.lookup("agent-1").GetArchitecture().GetText(); !strings.Contains(text, `5 files with the plan "Shop" at rev3`) {
		t.Fatalf("The lookup did not read the new scan with the earlier plan: %q", text)
	}
	// The saved graph stays readable while the refresh runs.
	if board, err := f.board(second.graphID); err != nil || len(board.GetCards()) != 4 {
		t.Fatalf("The saved graph is not readable while the refresh runs: %v", err)
	}
	f.turnEnds("agent-1", f.machine)
	f.until("the reminder is recorded", func() bool { return f.job(third.GetId()).nudged })
	f.turnEnds("agent-1", f.machine)
	thirdJob := f.ended(third.GetId())
	if thirdJob.state != jobSucceeded || !slices.Contains(thirdJob.warnings, warnKeptPlan) {
		t.Fatalf("The refresh without a new plan did not keep the earlier one: %+v", thirdJob)
	}
	if built := f.engine.last(); len(built.Plan.GetAreas()) != 2 || !built.AgentReviewed || built.Previous.GetRevision() != "rev2" {
		t.Fatalf("The refresh without a new plan was not built from the earlier plan: %+v", built.Plan)
	}

	// A conversation that is gone starts anew, with the refresh in its opening.
	f.chats.sendErr = ErrNoConversation
	fourth := f.startJob(true, true)
	f.planning(fourth.GetId())
	if starts, _ := f.chats.counts(); starts != 2 || !strings.Contains(f.chats.lastStart().text, "This is a refresh.") {
		t.Fatalf("A lost conversation was not started anew for the refresh.")
	}
	if state := f.state(f.repo); state.GetChatId() != "chat-2" || state.GetAgentId() != "agent-2" {
		t.Fatalf("The state does not show the new conversation: %v", state)
	}
	// The earlier agent is no longer the agent of the repository.
	if refusal := f.lookup("agent-1").GetRefusal(); refusal.GetSentence() != toolNotYours {
		t.Fatalf("The earlier agent still reads the graph.")
	}
	f.cancel(fourth.GetId())
}

func TestCorrectionsSurviveEveryRefresh(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	save := func(repositoryID string, correction *lgtmv1.ArchitectureCorrection) (*lgtmv1.ArchitectureCorrection, error) {
		response, err := f.svc.SaveArchitectureCorrection(t.Context(), connect.NewRequest(&lgtmv1.SaveArchitectureCorrectionRequest{
			RepositoryId: repositoryID, Correction: correction,
		}))
		if err != nil {
			return nil, err
		}
		return response.Msg.GetCorrection(), nil
	}
	rename := func() *lgtmv1.ArchitectureCorrection {
		return &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_RENAME, ItemId: "web/app.ts", Text: "Storefront"}
	}
	if _, err := save(f.repo, rename()); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A correction without a graph was not refused: %v", err)
	}
	f.succeed(false)
	builds := f.engine.count()
	saved, err := save(f.repo, rename())
	if err != nil {
		t.Fatal(err)
	}
	if saved.GetId() == "" || saved.GetItemId() != "f:web/app.ts" || saved.GetText() != "Storefront" || !saved.GetApplied() || saved.GetCreatedAt() == nil {
		t.Fatalf("The correction was not stored with its resolved item: %v", saved)
	}
	if f.engine.count() != builds+1 || len(f.engine.last().Corrections) != 1 {
		t.Fatalf("The graph was not built again with the correction.")
	}
	if info := f.state(f.repo).GetGraph(); info.GetCorrections() != 1 {
		t.Fatalf("The state does not count the correction: %v", info)
	}
	// A read after the rebuild comes from memory.
	if _, err := f.board(f.state(f.repo).GetGraph().GetId()); err != nil || f.engine.count() != builds+1 {
		t.Fatalf("A read after the correction built the graph again: %v", err)
	}
	// A known identifier replaces the correction and keeps its time.
	replaced, err := save(f.repo, &lgtmv1.ArchitectureCorrection{
		Id: saved.GetId(), Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_NOTE, ItemId: "f:web/app.ts", Text: "Check the cart first.",
	})
	if err != nil || replaced.GetId() != saved.GetId() || replaced.GetCreatedAt().AsTime() != saved.GetCreatedAt().AsTime() ||
		replaced.GetKind() != lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_NOTE || f.rows("architecture_corrections", f.repo) != 1 {
		t.Fatalf("The correction was not replaced in place: %v %v", replaced, err)
	}
	link, err := save(f.repo, &lgtmv1.ArchitectureCorrection{
		Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_ADD_LINK, ItemId: "web/app.ts", ToItemId: "server/main.go", Text: "The website calls the server.",
	})
	if err != nil || link.GetToItemId() != "f:server/main.go" || link.GetLinkKind() != lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_OTHER {
		t.Fatalf("The stated connection was not stored: %v %v", link, err)
	}

	refusals := map[string]struct {
		repositoryID string
		correction   *lgtmv1.ArchitectureCorrection
		want         connect.Code
	}{
		"no correction":   {f.repo, nil, connect.CodeInvalidArgument},
		"no kind":         {f.repo, &lgtmv1.ArchitectureCorrection{ItemId: "sys", Text: "x"}, connect.CodeInvalidArgument},
		"unknown item":    {f.repo, &lgtmv1.ArchitectureCorrection{Kind: rename().GetKind(), ItemId: "nope.go", Text: "x"}, connect.CodeNotFound},
		"empty name":      {f.repo, &lgtmv1.ArchitectureCorrection{Kind: rename().GetKind(), ItemId: "sys", Text: " "}, connect.CodeInvalidArgument},
		"long text":       {f.repo, &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_NOTE, ItemId: "sys", Text: strings.Repeat("a", 2001)}, connect.CodeInvalidArgument},
		"status missing":  {f.repo, &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_STATUS, ItemId: "sys"}, connect.CodeInvalidArgument},
		"link to itself":  {f.repo, &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_HIDE_LINK, ItemId: "sys", ToItemId: "sys"}, connect.CodeInvalidArgument},
		"unknown id":      {f.repo, &lgtmv1.ArchitectureCorrection{Id: newID(t), Kind: rename().GetKind(), ItemId: "sys", Text: "x"}, connect.CodeNotFound},
		"other repo, own": {f.other, rename(), connect.CodeFailedPrecondition},
	}
	for name, test := range refusals {
		if _, err := save(test.repositoryID, test.correction); code(err) != test.want {
			t.Fatalf("%s: got %v, want the code %v.", name, err, test.want)
		}
	}
	if f.rows("architecture_corrections", f.repo) != 2 {
		t.Fatalf("A refused correction was stored.")
	}

	// The file of the first correction disappears. The correction is kept and no longer applied.
	f.hub.set(func(h *fakeHub) { h.next = makeScan("rev2", map[string]string{"server/main.go": "1"}) })
	f.succeed(true)
	if built := f.engine.last(); len(built.Corrections) != 2 || built.Corrections[0].GetId() != saved.GetId() {
		t.Fatalf("The refresh was built without the corrections: %v", built.Corrections)
	}
	summary, err := f.summary(f.repo, "")
	if err != nil || len(summary.GetCorrections()) != 2 || summary.GetCorrections()[0].GetApplied() || summary.GetInfo().GetCorrections() != 2 {
		t.Fatalf("The refreshed graph does not keep the correction as not applied: %v %v", summary.GetCorrections(), err)
	}

	remove := func(repositoryID, id string) error {
		_, err := f.svc.RemoveArchitectureCorrection(t.Context(), connect.NewRequest(&lgtmv1.RemoveArchitectureCorrectionRequest{
			RepositoryId: repositoryID, CorrectionId: id,
		}))
		return err
	}
	// Another repository cannot remove the correction.
	if err := remove(f.other, saved.GetId()); code(err) != connect.CodeNotFound || f.rows("architecture_corrections", f.repo) != 2 {
		t.Fatalf("A correction was removed through another repository: %v", err)
	}
	if err := remove(f.repo, saved.GetId()); err != nil {
		t.Fatal(err)
	}
	if err := remove(f.repo, saved.GetId()); code(err) != connect.CodeNotFound {
		t.Fatalf("A removed correction was removed again: %v", err)
	}
	if info := f.state(f.repo).GetGraph(); info.GetCorrections() != 1 || len(f.engine.last().Corrections) != 1 {
		t.Fatalf("The graph was not built again without the correction: %v", info)
	}
}

func TestHistoryAndScansAreBounded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var graphs []string
	for i := 1; i <= 13; i++ {
		f.hub.set(func(h *fakeHub) {
			h.next = makeScan(fmt.Sprintf("rev%d", i), map[string]string{"main.go": fmt.Sprint(i)})
		})
		graphs = append(graphs, f.succeed(i > 1).graphID)
	}
	state := f.state(f.repo)
	if state.GetGraph().GetId() != graphs[12] || state.GetGraph().GetRevision() != "rev13" || len(state.GetHistory()) != 10 ||
		state.GetHistory()[0].GetId() != graphs[11] || state.GetHistory()[9].GetId() != graphs[2] {
		t.Fatalf("The state does not hold the newest graph and ten earlier ones: %d in the history.", len(state.GetHistory()))
	}
	if f.rows("architecture_graphs", f.repo) != 11 {
		t.Fatalf("The repository keeps %d graphs.", f.rows("architecture_graphs", f.repo))
	}
	var scans int
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM architecture_graphs WHERE repository_id = $1 AND scan IS NOT NULL`, f.repo).Scan(&scans)
	}); err != nil || scans != 2 {
		t.Fatalf("%d graphs keep their scan: %v", scans, err)
	}
	// The two newest graphs can be opened. An earlier one is a summary, and a pruned one is gone.
	for _, id := range graphs[11:] {
		if _, err := f.board(id); err != nil {
			t.Fatalf("A graph with its scan cannot be opened: %v", err)
		}
	}
	if _, err := f.board(graphs[5]); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "summary") {
		t.Fatalf("An earlier graph without its scan was not reported as a summary: %v", err)
	}
	if _, err := f.board(graphs[0]); code(err) != connect.CodeNotFound {
		t.Fatalf("A pruned graph was not reported as not found: %v", err)
	}
	if jobs := f.rows("architecture_jobs", f.repo); jobs != 13 {
		t.Fatalf("The repository keeps %d jobs.", jobs)
	}
}

func TestReadsAnswerFromTheSavedGraphWhileTheClientIsOffline(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	job := f.succeed(false)
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	calls := f.hub.count("")
	// A server that starts has nothing in memory and builds the graph from the stored scan.
	f.svc.cache.drop(job.graphID)
	builds := f.engine.count()

	board, err := f.board(job.graphID)
	if err != nil || board.GetFocus().GetId() != "sys" {
		t.Fatalf("The board is not readable offline: %v", err)
	}
	if f.engine.count() != builds+1 || f.engine.last().ID != job.graphID {
		t.Fatalf("The graph was not built again from its stored scan.")
	}
	item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: "web/app.ts"}))
	if err != nil || item.Msg.GetItem().GetCard().GetId() != "f:web/app.ts" {
		t.Fatalf("The item is not readable offline: %v", err)
	}
	connection, err := f.svc.GetArchitectureConnection(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureConnectionRequest{GraphId: job.graphID, From: "web/app.ts", To: "server/main.go"}))
	if err != nil || connection.Msg.GetTotal() != 1 {
		t.Fatalf("The connection is not readable offline: %v", err)
	}
	search, err := f.svc.SearchArchitecture(t.Context(), connect.NewRequest(&lgtmv1.SearchArchitectureRequest{GraphId: job.graphID, Query: "main"}))
	if err != nil || search.Msg.GetTotal() != 1 {
		t.Fatalf("The search does not answer offline: %v", err)
	}
	trace, err := f.svc.TraceArchitecturePath(t.Context(), connect.NewRequest(&lgtmv1.TraceArchitecturePathRequest{GraphId: job.graphID, From: "web/app.ts", To: "server/main.go"}))
	if err != nil || len(trace.Msg.GetFlow().GetSteps()) != 2 {
		t.Fatalf("The path does not answer offline: %v", err)
	}
	summary, err := f.summary(f.repo, job.graphID)
	if err != nil || summary.GetInfo().GetId() != job.graphID || summary.GetInfo().GetCounts().GetFiles() != 4 {
		t.Fatalf("The graph is not readable offline: %v", err)
	}
	if f.engine.count() != builds+1 || f.hub.count("") != calls {
		t.Fatalf("The reads built the graph again or called the client.")
	}

	refusals := map[string]func() error{
		"unknown item": func() error { _, err := f.board(job.graphID + "x"); return err },
		"item of no graph": func() error {
			_, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: ""}))
			return err
		},
		"long query": func() error {
			_, err := f.svc.SearchArchitecture(t.Context(), connect.NewRequest(&lgtmv1.SearchArchitectureRequest{GraphId: job.graphID, Query: strings.Repeat("a", 201)}))
			return err
		},
		"unknown kind": func() error {
			_, err := f.svc.GetArchitectureBoard(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureBoardRequest{GraphId: job.graphID, HiddenKinds: []lgtmv1.ArchitectureLinkKind{99}}))
			return err
		},
	}
	for name, call := range refusals {
		if err := call(); code(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s: got %v, want an invalid argument.", name, err)
		}
	}
	_, err = f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: "nope.go"}))
	if code(err) != connect.CodeNotFound {
		t.Fatalf("An unknown item was not reported as not found: %v", err)
	}
	if _, err := f.board(newID(t)); code(err) != connect.CodeNotFound {
		t.Fatalf("An unknown graph was not reported as not found: %v", err)
	}
}

func TestRepositoriesNeverSeeEachOther(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	job := f.succeed(false)
	if state := f.state(f.other); state.GetGraph() != nil || state.GetJob() != nil || state.GetFreshness() != nil || len(state.GetAnswers()) != 0 {
		t.Fatalf("Another repository sees a graph or a job: %v", state)
	}
	if _, err := f.summary(f.other, job.graphID); code(err) != connect.CodeNotFound {
		t.Fatalf("A graph was read through another repository: %v", err)
	}
	if _, err := f.summary(f.other, ""); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A repository without a graph did not say so: %v", err)
	}
	_, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{
		RepositoryId: f.other, Text: "What is this?", GraphId: job.graphID, Harness: "claude", SignInId: "s",
	}))
	if code(err) != connect.CodeNotFound {
		t.Fatalf("A question about another repository's graph must hide it just like a graph read: %v", err)
	}
	// The second repository gets its own graph on its own client.
	f.hub.set(func(h *fakeHub) { h.next = makeScan("blog1", map[string]string{"post.md": "1"}) })
	started, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(&lgtmv1.StartArchitectureAnalysisRequest{
		RepositoryId: f.other, Checkout: f.checkout(f.otherFolder),
	}))
	if err != nil {
		t.Fatal(err)
	}
	otherJob := f.ended(started.Msg.GetJob().GetId())
	if otherJob.state != jobSucceeded || otherJob.machineID != f.otherMachine || f.engine.last().Previous != nil {
		t.Fatalf("The second repository's job used the first repository's data: %+v", otherJob)
	}
	if state := f.state(f.repo); state.GetGraph().GetId() != job.graphID || state.GetGraph().GetRevision() != "rev1" || len(state.GetHistory()) != 0 {
		t.Fatalf("The first repository changed with the second: %v", state.GetGraph())
	}
	if state := f.state(f.other); state.GetGraph().GetRevision() != "blog1" || state.GetGraph().GetClientId() != f.otherMachine {
		t.Fatalf("The second repository does not show its own graph: %v", state.GetGraph())
	}

	// Deleting a repository removes every row that Architecture keeps for it.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM repository_folders WHERE repository_id = $1`, f.repo); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM repositories WHERE id = $1`, f.repo)
		return err
	})
	for _, table := range []string{"architecture_repositories", "architecture_jobs", "architecture_graphs", "architecture_corrections", "architecture_answers"} {
		if f.rows(table, f.repo) != 0 {
			t.Fatalf("The table %s keeps rows of a deleted repository.", table)
		}
		if table != "architecture_corrections" && table != "architecture_answers" && f.rows(table, f.other) == 0 {
			t.Fatalf("The table %s lost the rows of the other repository.", table)
		}
	}
	if _, err := f.board(job.graphID); code(err) != connect.CodeNotFound {
		t.Fatalf("The graph of a deleted repository is still readable: %v", err)
	}
}

func TestStoredRowsHoldOnlyWhatTheClientSent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	job := f.succeed(false)
	var scan, info []byte
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT scan, info FROM architecture_graphs WHERE id = $1`, job.graphID).Scan(&scan, &info)
	}); err != nil {
		t.Fatal(err)
	}
	stored, err := decodeScan(scan, 1<<20)
	if err != nil || len(stored.GetFiles()) != 4 || stored.GetRevision() != "rev1" {
		t.Fatalf("The graph does not store the scan as the client sent it: %v", err)
	}
	if string(scan) != string(packScan(t, f.hub.next)) {
		t.Fatalf("The stored scan differs from the bytes that the client sent.")
	}
}

// The mock server reads the same cases, so the two estimates of the agent step agree.
func TestAgentMinutesMatchTheSharedCases(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../../contracts/testdata/import-estimates.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Agent []struct{ Files, Low, High uint32 }
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	for _, c := range g.Agent {
		got := estimate(&linkv1.ArchitectureProbeReply{Files: c.Files})
		if got.AgentMinutesLow != c.Low || got.AgentMinutesHigh != c.High {
			t.Errorf("%d files: got %d to %d, want %d to %d", c.Files, got.AgentMinutesLow, got.AgentMinutesHigh, c.Low, c.High)
		}
	}
}

func TestAssignmentPreviewAndInventory(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		f.hub.set(func(h *fakeHub) {
			h.hold = true
			h.next = makeScan("rev1", map[string]string{"main.go": "1", "app/pnpm-lock.yaml": "2"})
			h.next.Packages = []*linkv1.ArchitectureScanPackage{{Id: ".", Ecosystem: "go"}, {Id: "app", Ecosystem: "npm"}}
			h.preview = &lgtmv1.ArchitecturePreview{Files: []*lgtmv1.ArchitecturePreviewFile{{Path: "main.go", EntryPoint: true, Imports: []string{"fmt"}}}}
		})
		job := f.startJob(false, false)
		f.until("the reading preview reaches the watch", func() bool {
			state := f.state(f.repo)
			return state.Graph == nil && state.Job.GetId() == job.Id && len(state.Job.GetPreview().GetFiles()) == 1
		})
		f.hub.set(func(h *fakeHub) {
			h.preview = &lgtmv1.ArchitecturePreview{Files: []*lgtmv1.ArchitecturePreviewFile{{Path: "main.go"}, {Path: "app/start.ts"}}}
		})
		f.until("a second file reaches the watch", func() bool { return len(f.state(f.repo).Job.GetPreview().GetFiles()) == 2 })
		f.hub.set(func(h *fakeHub) { h.hold = false })
		ended := f.ended(job.Id)
		if f.state(f.repo).Job.Preview != nil {
			t.Fatal("preview survived publication")
		}
		summary, err := f.summary(f.repo, ended.graphID)
		if err != nil || summary.PackageCount != 2 || !slices.Equal(summary.Toolchains, []string{"Go", "Node.js", "pnpm"}) {
			t.Fatalf("inventory %v: %v", summary, err)
		}
	})
}

func TestImportBoardSurvivesNewerScans(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		f.stop()
		f.importModels = stubImportModels{}
		f.restart()
		job := f.succeed(false)
		f.write(func(ctx context.Context, tx *store.Tx) error {
			project := newID(t)
			if _, err := tx.Exec(ctx, `INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES ($1,$2,$3,$4,$5,'Import','goal')`, project, f.repo, f.folder, f.machine, newID(t)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO import_discovery(project_id,part,state,job_id) VALUES($1,'architecture','reused',$2)`, project, job.id)
			return err
		})
		for i := 2; i <= 4; i++ {
			f.hub.set(func(h *fakeHub) {
				h.next = makeScan(fmt.Sprintf("rev%d", i), map[string]string{"main.go": fmt.Sprint(i)})
			})
			f.succeed(true)
		}
		if _, err := f.board(job.graphID); err != nil {
			t.Fatalf("assigned map lost its scan: %v", err)
		}
	})
}
