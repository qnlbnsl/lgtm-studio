package architecture

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestImportScanRejectsChangedCheckoutBeforePlanning(t *testing.T) {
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
	info, err := proto.Marshal(&lgtmv1.ArchitectureGraphInfo{Revision: "base", AgentReviewed: true})
	if err != nil {
		t.Fatal(err)
	}
	good := graphRow{revision: "base", agentReviewed: true, hasScan: true, hasPlan: true, info: info}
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
	} {
		g := good
		mutate(&g)
		if reusableImportGraph(g, "base") {
			t.Fatalf("reused an incomplete map %+v", g)
		}
	}
}
