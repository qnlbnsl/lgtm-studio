package architecture

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func mapRequest(kind linkv1.ArchitectureLookupKind, query, item, to string) *linkv1.ArchitectureToolRequest {
	return &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{
		Lookup: &linkv1.ArchitectureLookup{Kind: kind, Query: query, Item: item, To: to}}}
}

// mapLookup sends one map tool for a repository and returns the text or the refusal.
func (f *fixture) mapLookup(repositoryID string, request *linkv1.ArchitectureToolRequest) (string, bool) {
	f.t.Helper()
	var response *linkv1.CallToolResponse
	f.write(func(ctx context.Context, tx *store.Tx) error {
		var err error
		response, err = f.svc.MapLookup(ctx, tx, repositoryID, request)
		return err
	})
	if refusal := response.GetRefusal(); refusal != nil {
		return refusal.GetSentence(), true
	}
	return response.GetArchitecture().GetText(), false
}

func (f *fixture) shareMap(repositoryID string, on bool) {
	f.t.Helper()
	if _, err := f.svc.SetArchitectureMapForAgents(f.t.Context(), connect.NewRequest(&lgtmv1.SetArchitectureMapForAgentsRequest{
		RepositoryId: repositoryID, On: on})); err != nil {
		f.t.Fatalf("The consent could not be set: %v", err)
	}
	if got := f.state(repositoryID).GetMapForAgents(); got != on {
		f.t.Fatalf("The page shows the consent as %t, want %t.", got, on)
	}
}

var (
	mapFind = linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND
	mapShow = linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW
	mapPath = linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH
)

// TestTeamAgentsReadOnlyTheSavedMapOfTheirRepositoryWithConsent covers the map tools of leads and
// builders: the consent and its revocation, the lookups that answer, the requests that stay
// refused, the missing map, and the repository that the caller does not belong to.
func TestTeamAgentsReadOnlyTheSavedMapOfTheirRepositoryWithConsent(t *testing.T) {
	t.Parallel()
	f, job := withAgent(t)
	find := mapRequest(mapFind, "app", "", "")

	// Off until the owner turns it on.
	if text, refused := f.mapLookup(f.repo, find); refused || text != mapNoConsent {
		t.Fatalf("A lookup without consent answered %q (refused %t).", text, refused)
	}
	f.shareMap(f.repo, true)
	text, refused := f.mapLookup(f.repo, find)
	if refused || !strings.Contains(text, "From the saved map "+job.graphID) || !strings.Contains(text, "ARCHITECTURE_LOOKUP_KIND_FIND of 4 files") {
		t.Fatalf("A lookup with consent answered %q (refused %t).", text, refused)
	}
	show, _ := f.mapLookup(f.repo, mapRequest(mapShow, "", "web/app.ts", ""))
	path, _ := f.mapLookup(f.repo, mapRequest(mapPath, "", "web/app.ts", "server/main.go"))
	if !strings.Contains(show, "ARCHITECTURE_LOOKUP_KIND_SHOW") || !strings.Contains(path, "ARCHITECTURE_LOOKUP_KIND_PATH") || !strings.HasPrefix(path, "From the saved map "+job.graphID) {
		t.Fatalf("show answered %q and path answered %q.", show, path)
	}

	// The tools of the dedicated agent stay refused: an overview, a file list, a source read, a plan,
	// an answer and descriptions. None of them changes the repository.
	for name, request := range map[string]*linkv1.ArchitectureToolRequest{
		"an overview":   mapRequest(linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW, "", "", ""),
		"a file list":   mapRequest(linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES, "", "", ""),
		"a source read": readSource("web/app.ts", 1, 10),
		"a plan":        {Action: &linkv1.ArchitectureToolRequest_SubmitPlan{SubmitPlan: goodPlan()}},
		"an answer":     answer("An answer.", false, "web/app.ts", "server/main.go", "legacy/old.go"),
		"descriptions": {Action: &linkv1.ArchitectureToolRequest_Describe{Describe: &linkv1.ArchitectureDescriptionBatch{
			Descriptions: []*lgtmv1.ArchitecturePlanDescription{description("web/app.ts", "App", "Starts the app for buyers.")}}}},
	} {
		if text, refused := f.mapLookup(f.repo, request); !refused || text != MapNotYours {
			t.Errorf("%s answered %q (refused %t).", name, text, refused)
		}
	}
	if f.rows("architecture_answers", f.repo) != 0 || f.rows("architecture_graphs", f.repo) != 1 || f.state(f.repo).GetGraph().GetId() != job.graphID {
		t.Fatalf("A refused map tool changed the repository.")
	}

	// The other repository has no saved map, and no lookup starts an analysis for it, even with
	// consent. Its caller never sees the first repository's items.
	f.shareMap(f.other, true)
	if text, _ := f.mapLookup(f.other, find); text != mapNoGraph {
		t.Fatalf("A repository without a map answered %q.", text)
	}
	if state := f.state(f.other); state.GetJob() != nil || state.GetGraph() != nil {
		t.Fatalf("A lookup started an analysis: %v", state)
	}

	// Revoked, the next lookup gets the consent sentence again.
	f.shareMap(f.repo, false)
	if text, _ := f.mapLookup(f.repo, find); text != mapNoConsent || strings.Contains(text, "ARCHITECTURE_LOOKUP_KIND") {
		t.Fatalf("A lookup after the consent was revoked answered %q.", text)
	}
}

// TestMapLookupsReadTheNewestSavedGraphOnly checks that a lookup never answers from the graph that
// a question of the dedicated agent is about, and that the heading names the graph that answered.
func TestMapLookupsReadTheNewestSavedGraphOnly(t *testing.T) {
	t.Parallel()
	f, first := withAgent(t)
	f.shareMap(f.repo, true)
	second := f.succeed(true)
	if second.graphID == first.graphID {
		t.Fatal("The refresh saved no new graph.")
	}
	// The dedicated agent's question is about the first graph.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE architecture_repositories SET question_graph_id = $2 WHERE repository_id = $1`, f.repo, first.graphID)
		return err
	})
	text, _ := f.mapLookup(f.repo, mapRequest(mapFind, "app", "", ""))
	if !strings.HasPrefix(text, "From the saved map "+second.graphID) {
		t.Fatalf("A lookup did not answer from the newest saved graph %s: %q", second.graphID, text)
	}
	// A running refresh's provisional graph is not read either.
	running := f.startJob(false, true)
	text, _ = f.mapLookup(f.repo, mapRequest(mapFind, "app", "", ""))
	if !strings.HasPrefix(text, "From the saved map "+second.graphID) {
		t.Fatalf("A lookup during the job %s answered %q.", running.GetId(), text)
	}
	f.ended(running.GetId())
}

// TestMapHeadingsSayHowCompleteAndHowFreshTheMapIs checks the quality line of the heading: a
// complete analysis says so and asks for no check, and every other analysis warns and asks the
// agent to verify a missing result against the source. A stale checkout is named.
func TestMapHeadingsSayHowCompleteAndHowFreshTheMapIs(t *testing.T) {
	t.Parallel()
	// A scan without the agent is not an analysis.
	scan := newFixture(t)
	scanJob := scan.succeed(false)
	scan.shareMap(scan.repo, true)
	text, _ := scan.mapLookup(scan.repo, mapRequest(mapFind, "app", "", ""))
	if !strings.Contains(text, mapScan) || !strings.Contains(text, mapVerify) || strings.Contains(text, "is complete") {
		t.Fatalf("The scan's heading is %q.", text)
	}
	if !strings.Contains(text, scanJob.graphID) {
		t.Fatalf("The heading names no graph: %q", text)
	}

	// A first analysis whose agent drew no boundaries is a folder map.
	folders := newFixture(t)
	started := folders.startJob(true, false)
	folders.planning(started.GetId())
	folders.turnEnds("agent-1", folders.machine)
	folders.until("the reminder is recorded", func() bool { return folders.job(started.GetId()).nudged })
	folders.turnEnds("agent-1", folders.machine)
	folders.ended(started.GetId())
	folders.shareMap(folders.repo, true)
	text, _ = folders.mapLookup(folders.repo, mapRequest(mapFind, "app", "", ""))
	if folders.state(folders.repo).GetGraph().GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS ||
		!strings.Contains(text, mapFolders) || !strings.Contains(text, mapVerify) {
		t.Fatalf("The folder map's heading is %q.", text)
	}

	// The agent's complete map says so, and asks for no check.
	f, job := withAgent(t)
	f.shareMap(f.repo, true)
	if analysis := f.state(f.repo).GetGraph().GetAnalysis(); analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The fixture's graph is %v.", analysis)
	}
	complete, _ := f.mapLookup(f.repo, mapRequest(mapFind, "app", "", ""))
	if !strings.Contains(complete, "The analysis of this map is complete.") || strings.Contains(complete, mapVerify) ||
		strings.Contains(complete, "has changed since") {
		t.Fatalf("The complete map's heading is %q.", complete)
	}

	// The same graph with boundaries lent by an earlier graph is partial, and says why.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET incomplete_cause = $2 WHERE id = $1`, job.graphID, incompleteKeptPlan)
		return err
	})
	f.svc.cache.drop(job.graphID)
	partial, _ := f.mapLookup(f.repo, mapRequest(mapFind, "app", "", ""))
	if !strings.Contains(partial, mapPartial+": "+incompleteKeptPlan) || !strings.Contains(partial, mapVerify) || strings.Contains(partial, "is complete") {
		t.Fatalf("The partial map's heading is %q.", partial)
	}
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET incomplete_cause = '' WHERE id = $1`, job.graphID)
		return err
	})
	f.svc.cache.drop(job.graphID)

	// A checkout that moved on since the graph is named, with the number of files.
	fresh, err := proto.Marshal(&lgtmv1.ArchitectureFreshness{Stale: true, Compared: true, ChangedFiles: 7})
	if err != nil {
		t.Fatal(err)
	}
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE architecture_repositories SET freshness = $2, freshness_graph_id = $3 WHERE repository_id = $1`,
			f.repo, fresh, job.graphID)
		return err
	})
	stale, _ := f.mapLookup(f.repo, mapRequest(mapFind, "app", "", ""))
	if !strings.Contains(stale, "The checkout has changed since: 7 files differ") {
		t.Fatalf("The stale map's heading is %q.", stale)
	}
	// A client that could not count the files says only that the checkout moved on, and names no count.
	uncounted, err := proto.Marshal(&lgtmv1.ArchitectureFreshness{Stale: true})
	if err != nil {
		t.Fatal(err)
	}
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE architecture_repositories SET freshness = $2 WHERE repository_id = $1`, f.repo, uncounted)
		return err
	})
	stale, _ = f.mapLookup(f.repo, mapRequest(mapFind, "app", "", ""))
	if !strings.Contains(stale, "The checkout has changed since, so check the code") || strings.Contains(stale, "files differ") {
		t.Fatalf("The heading of a stale map without a count is %q.", stale)
	}

	// A graph saved before the analysis was recorded warns as well.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET analysis = 0 WHERE id = $1`, job.graphID)
		return err
	})
	f.svc.cache.drop(job.graphID)
	legacy, _ := f.mapLookup(f.repo, mapRequest(mapFind, "app", "", ""))
	if !strings.Contains(legacy, mapLegacy) || !strings.Contains(legacy, mapVerify) {
		t.Fatalf("The legacy map's heading is %q.", legacy)
	}
}
