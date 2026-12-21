package testruns

import (
	"slices"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestSelectedSuites(t *testing.T) {
	e := &web.ImportExtras{Path: web.ImportExtras_PATH_CHOOSE_NOW, Cells: []*web.ImportExtraChoice{
		{Component: "apps/web", Part: web.ImportPart_IMPORT_PART_TESTS, Selected: true},
		{Component: "services/api", Part: web.ImportPart_IMPORT_PART_TESTS},
		{Component: "services/api", Part: web.ImportPart_IMPORT_PART_INTERFACE, Selected: true},
	}}
	e.Suites = SelectedSuites([]Suite{
		{Key: "frontend", Paths: []string{"apps/web/**"}},
		{Key: "service", Paths: []string{"services/api/**"}},
		{Key: "other", Paths: []string{"apps/web-admin/**"}},
		{Key: "both", Paths: []string{"apps/web/**", "services/api/**"}},
		{Key: "unmapped"},
		{Key: "global", Paths: []string{"**/*.go"}},
	}, e.Cells)
	if !slices.Equal(e.Suites, []string{"frontend"}) {
		t.Fatal(e.Suites)
	}
	raw, err := protojson.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{nil, {"service"}, {"frontend", "service"}, {"frontend", "frontend"}} {
		if matchingBaseline(string(raw), bad) {
			t.Fatal("scope expanded", bad)
		}
	}
	if !matchingBaseline(string(raw), []string{"frontend"}) || matchingBaseline("{}", nil) {
		t.Fatal("filter mismatch")
	}
}
