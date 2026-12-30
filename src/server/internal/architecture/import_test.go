package architecture

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestImportScanRejectsChangedCheckoutBeforePlanning(t *testing.T) {
	t.Parallel()
	for _, scan := range []*linkv1.ArchitectureScan{
		{}, {Revision: "other"}, {Revision: "base", Dirty: true}, {Revision: "base", DirtyPaths: []string{"edit"}},
	} {
		if matchesImport("base", scan) {
			t.Fatalf("accepted changed scan %v", scan)
		}
		if !matchesImport("", scan) {
			t.Fatal("manual analysis must still permit local changes")
		}
	}
	if !matchesImport("base", &linkv1.ArchitectureScan{Revision: "base"}) {
		t.Fatal("rejected the clean worktree")
	}
}

func TestImportReusesOnlyReviewedMapsOfTheSameCleanRevision(t *testing.T) {
	t.Parallel()
	info, err := proto.Marshal(&lgtmv1.ArchitectureGraphInfo{Revision: "base", AgentReviewed: true})
	if err != nil {
		t.Fatal(err)
	}
	good := graphRow{revision: "base", agentReviewed: true, hasScan: true, hasPlan: true, info: info,
		analysis: lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE}
	if !reusableImportGraph(good, "base") {
		t.Fatal("current map was not reused")
	}
	if reusableImportGraph(good, "next") {
		t.Fatal("reused a stale map")
	}
	for _, mutate := range []func(*graphRow){
		func(g *graphRow) { g.agentReviewed = false },
		func(g *graphRow) { g.hasScan = false },
		func(g *graphRow) { g.hasPlan = false },
		func(g *graphRow) { g.info = nil },
		func(g *graphRow) {
			g.info, _ = proto.Marshal(&lgtmv1.ArchitectureGraphInfo{Revision: "base", Dirty: true})
		},
		// A complete analysis is required: a partial one, a folder map, a scan and an unjudged graph
		// never complete an import, even with reviewed boundaries of the right revision.
		func(g *graphRow) { g.analysis = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL },
		func(g *graphRow) { g.analysis = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS },
		func(g *graphRow) { g.analysis = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_SCAN_ONLY },
		func(g *graphRow) { g.analysis = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_UNSPECIFIED },
	} {
		g := good
		mutate(&g)
		if reusableImportGraph(g, "base") {
			t.Fatalf("reused an incomplete map %+v", g)
		}
	}
}

// TestAnImportSaysWhatAGraphLacks checks the sentence of an import that a graph does not complete.
// A partial analysis with reviewed boundaries reports its own sentence, not a missing boundary.
func TestAnImportSaysWhatAGraphLacks(t *testing.T) {
	t.Parallel()
	info, _ := proto.Marshal(&lgtmv1.ArchitectureGraphInfo{Revision: "base", AgentReviewed: true})
	partial := graphRow{revision: "base", agentReviewed: true, hasScan: true, hasPlan: true, info: info,
		analysis: lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL, incompleteSentence: "The agent described 250 of 450 files."}
	if got := importShortfall(partial, "base"); got != "The agent described 250 of 450 files." {
		t.Errorf("A partial graph says %q.", got)
	}
	if got := importShortfall(partial, "next"); !strings.Contains(got, "another revision") {
		t.Errorf("A graph of another revision says %q.", got)
	}
	folders := partial
	folders.agentReviewed, folders.hasPlan = false, false
	folders.analysis = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS
	folders.incompleteSentence = "The agent could not start. The account has no session."
	if got := importShortfall(folders, "base"); got != folders.incompleteSentence {
		t.Errorf("A folder map says %q.", got)
	}
	folders.incompleteSentence = ""
	if got := importShortfall(folders, "base"); !strings.Contains(got, "No reviewed boundaries") {
		t.Errorf("A folder map without a cause says %q.", got)
	}
}

func TestImportMapNotice(t *testing.T) {
	for _, state := range []string{"failed", "interrupted", "blocked", "working", "mapped", "partial", "reused"} {
		mapped := state == "mapped" || state == "partial" || state == "reused"
		ready := state == "mapped" || state == "reused"
		if importMapNotice("delivery", state, false, true) || importMapNotice("import", state, true, true) != mapped ||
			importMapNotice("define", state, false, true) != (state != "working") || importMapNotice("define", state, false, false) != ready {
			t.Fatal(state)
		}
	}
}
