package importscope

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

type golden struct {
	Scans []struct {
		Name       string
		Files      uint32
		Components []struct {
			Name           string
			Tests, Screens uint32
			TestsPartial   bool
			ScreensPartial bool
		}
		Expect [][]any
	}
}

// The mock server reads the same file, so the two estimators agree.
func TestEstimateMatchesTheSharedCases(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../../contracts/testdata/import-estimates.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	for _, c := range g.Scans {
		inv := &web.RepositoryInventory{Files: c.Files}
		for _, k := range c.Components {
			inv.Components = append(inv.Components, &web.ArchitectureComponent{Name: k.Name, Tests: k.Tests, Screens: k.Screens, TestsPartial: k.TestsPartial, ScreensPartial: k.ScreensPartial})
		}
		got := Estimate(inv)
		if len(got) != len(c.Expect) {
			t.Errorf("%s: %d entries: %v", c.Name, len(got), got)
			continue
		}
		for i, w := range c.Expect {
			e := got[i]
			part := strings.ToLower(strings.TrimPrefix(e.Part.String(), "IMPORT_PART_"))
			if part != w[0] || e.Component != w[1] || float64(e.Count) != w[2] || float64(e.MinutesLow) != w[3] || float64(e.MinutesHigh) != w[4] || float64(e.Complexity) != w[5] {
				t.Errorf("%s entry %d: got %v, want %v", c.Name, i, e, w)
			}
		}
	}
}
