package testruns

import (
	"slices"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestSelectedSuites(t *testing.T) {
	t.Parallel()
	e := &web.ImportExtras{Cells: []*web.ImportExtraChoice{
		{Component: "apps/web", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_NOW},
		{Component: "services/api", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
		{Component: "services/api", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_NOW},
	}}
	d, err := ParseDefinition(`{"suites":[
      {"key":"frontend","kind":"go","paths":["services/api/**"],"go":{"packages":["./apps/web/...","./apps/web/cmd"]}},
      {"key":"service","kind":"go","paths":["apps/web/**"],"go":{"packages":["./services/api/..."]}},
      {"key":"global","kind":"go","paths":["apps/web/**"],"go":{"packages":["./..."]}},
      {"key":"default","kind":"go","paths":["apps/web/**"]},
      {"key":"mixed","kind":"go","go":{"packages":["./apps/web","./services/api"]}},
      {"key":"whole","kind":"command","paths":["apps/web/**"],"command":{"whole":"make test"}},
      {"key":"browser","kind":"playwright","paths":["apps/web/**"]}
    ]}`)
	if err != nil {
		t.Fatal(err)
	}
	e.Suites = SelectedSuites(d.Suites, e.Cells)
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
	if !matchingBaseline(string(raw), []string{"frontend"}) || matchingBaseline("{}", nil) || matchingBaseline("", nil) {
		t.Fatal("filter mismatch")
	}
}

func TestSelectedPackageBoundaries(t *testing.T) {
	t.Parallel()
	paths := map[string]bool{"apps": true, "apps/web": true, "apps/web/admin": false, "Root": true}
	for _, pattern := range []string{"./...", "./apps/...", "./apps/excluded", "./apps/web/...", "./apps/web/admin", "./apps/web-admin/...", "apps/web", "./apps/web/../../api", "./apps/web/.../x", "./apps/web/..", "./apps/web/../other", "./apps/web/./other"} {
		if selectedPackage(pattern, paths) {
			t.Error("unbounded package", pattern)
		}
	}
	for _, pattern := range []string{".", "./apps/web", "./apps/web/cmd/..."} {
		if !selectedPackage(pattern, paths) {
			t.Error("bounded package", pattern)
		}
	}
}
