package importscope

import (
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestEstimateRatesAndScale(t *testing.T) {
	inv := &web.RepositoryInventory{Files: 5000, Components: []*web.ArchitectureComponent{
		{Name: "api", Tests: 400}, {Name: "docs"}, {Name: "web", Tests: 10, Screens: 10},
	}}
	got := Estimate(inv)
	want := []struct {
		part     web.ImportPart
		comp     string
		low, hig uint32
		score    web.ImportComplexity
	}{
		{web.ImportPart_IMPORT_PART_DISCOVERY, "", 5, 15, web.ImportComplexity_IMPORT_COMPLEXITY_SMALL},
		{web.ImportPart_IMPORT_PART_GUIDE, "", 60, 100, web.ImportComplexity_IMPORT_COMPLEXITY_LARGE},
		{web.ImportPart_IMPORT_PART_WORKSPACE, "", 5, 20, web.ImportComplexity_IMPORT_COMPLEXITY_SMALL},
		{web.ImportPart_IMPORT_PART_TESTS, "api", 8, 20, web.ImportComplexity_IMPORT_COMPLEXITY_SMALL},
		{web.ImportPart_IMPORT_PART_TESTS, "web", 1, 1, web.ImportComplexity_IMPORT_COMPLEXITY_TRIVIAL},
		{web.ImportPart_IMPORT_PART_INTERFACE, "web", 30, 80, web.ImportComplexity_IMPORT_COMPLEXITY_MODERATE},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries: %v", len(got), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Part != w.part || g.Component != w.comp || g.MinutesLow != w.low || g.MinutesHigh != w.hig || g.Complexity != w.score {
			t.Errorf("entry %d: got %v, want %+v", i, g, w)
		}
	}
	if got := Estimate(&web.RepositoryInventory{}); len(got) != 3 || got[0].MinutesLow != 1 || got[0].MinutesHigh != 2 {
		t.Errorf("an empty scan: %v", got)
	}
	if Complexity(300) != web.ImportComplexity_IMPORT_COMPLEXITY_VERY_LARGE {
		t.Error("300 minutes is very large")
	}
}
