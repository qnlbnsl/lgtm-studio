package testruns

import (
	"slices"
	"strings"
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
	e.Suites = ConsentedSuites([]*web.ImportTestSuite{
		{Key: "frontend", Components: []string{"apps/web"}},
		{Key: "service", Components: []string{"services/api"}},
		{Key: "global"},
		{Key: "mixed", Components: []string{"apps/web", "services/api"}},
	}, e.Cells)
	if !slices.Equal(e.Suites, []string{"frontend"}) {
		t.Fatal(e.Suites)
	}
	const definition = "the confirmed definition"
	e.TestDefinitionSha256 = DefinitionDigest(definition)
	raw, err := protojson.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{nil, {"service"}, {"frontend", "service"}, {"frontend", "frontend"}} {
		if matchingBaseline(string(raw), bad, definition) {
			t.Fatal("scope expanded", bad)
		}
	}
	if !matchingBaseline(string(raw), []string{"frontend"}, definition) || matchingBaseline("{}", nil, definition) || matchingBaseline("", nil, definition) {
		t.Fatal("filter mismatch")
	}
	if matchingBaseline(string(raw), []string{"frontend"}, definition+" ") || matchingBaseline(string(raw), []string{"frontend"}, "") {
		t.Fatal("another definition kept the confirmation")
	}
}

func TestSelectedPackageBoundaries(t *testing.T) {
	t.Parallel()
	paths := map[string]bool{"apps": true, "apps/web": true, "apps/web/admin": false, "Root": true}
	for _, pattern := range []string{"./...", "./apps/...", "./apps/excluded", "./apps/web/...", "./apps/web/admin", "./apps/web-admin/...", "apps/web", "./apps/web/../../api", "./apps/web/.../x", "./apps/web/..", "./apps/web/../other", "./apps/web/./other"} {
		if selectedPackages([]string{pattern}, paths) {
			t.Error("unbounded package", pattern)
		}
	}
	for _, pattern := range []string{".", "./apps/web", "./apps/web/cmd/..."} {
		if !selectedPackages([]string{pattern}, paths) {
			t.Error("bounded package", pattern)
		}
	}
}

func TestImportSuitesShowWhatRuns(t *testing.T) {
	t.Parallel()
	const definition = `{"suites":[
      {"key":"api","kind":"go","os":["linux","macos"],"needs":{"tools":["go>=1.26","git"],"memory_gigabytes":4,"processors":2,"arch":["arm64"]},
       "services":{"postgres":{"variable":"DATABASE"}},"prepare":["go mod download","make fixtures"],"env":{"MODE":"test","A":"b"},"network":"loopback",
       "go":{"packages":["./services/api/...","./apps/web"],"race":true,"tags":["one","two"],"flags":["-test.timeout=5m","-test.run=O'Brien x"]}},
      {"key":"all","kind":"go"},
      {"key":"whole","kind":"command","command":{"whole":"make test"}},
      {"key":"listed","kind":"command","command":{"list":"make list","run":"make one ITEM={item}"}},
      {"key":"browser","kind":"playwright"},
      {"key":"python","kind":"pytest"}
    ]}`
	discovery := &web.ImportDiscovery{TestDefinitionSha256: DefinitionDigest(definition), SuiteScopes: []*web.ImportSuiteScope{
		{Key: "api", Packages: []*web.ImportPackageScope{{Owners: []string{"services/api"}, Below: []string{"services/api/admin"}}, {Owners: []string{"apps/web"}}}},
	}}
	suites, digest, err := ImportSuites(definition, []string{"apps/web", "services/api", "services/api/admin"}, discovery)
	if err != nil || len(suites) != 6 || digest != DefinitionDigest(definition) || len(digest) != 64 {
		t.Fatal(suites, digest, err)
	}
	api := suites[0]
	for name, pair := range map[string][2][]string{
		"components":  {api.Components, {"apps/web", "services/api", "services/api/admin"}},
		"prepare":     {api.Prepare, {"go mod download", "make fixtures"}},
		"commands":    {api.Commands, {`go test -race -tags=one,two ./services/api/... ./apps/web -test.timeout=5m '-test.run=O'\''Brien x'`}},
		"needs":       {api.Needs, {"go>=1.26", "git", "PostgreSQL (DATABASE)", "4 GB", "2 CPU", "arm64"}},
		"environment": {api.Environment, {"A=b", "MODE=test"}},
		"platforms":   {api.Platforms, {"linux", "macos"}},
		"all":         {suites[1].Commands, {"go test ./..."}},
		"whole":       {suites[2].Commands, {"make test"}},
		"listed":      {suites[3].Commands, {"make list", "make one ITEM={item}"}},
		"browser":     {suites[4].Commands, {"playwright test"}},
		"python":      {suites[5].Commands, {"pytest"}},
	} {
		if !slices.Equal(pair[0], pair[1]) {
			t.Errorf("%s: %q, want %q", name, pair[0], pair[1])
		}
	}
	if !api.Loopback || suites[1].Loopback || !strings.Contains(api.Settings, `"-test.timeout=5m"`) {
		t.Error("lost a setting", api)
	}
	for _, suite := range suites[1:] {
		if len(suite.Components) != 0 {
			t.Error("an unlimited suite belongs to components", suite)
		}
	}
	if suites, digest, err := ImportSuites("", nil, nil); err != nil || suites != nil || digest != "" {
		t.Error("shown without a definition", suites, digest, err)
	}
}

// The page draws from the components of a suite what Finish then selects.
func TestImportSuiteComponentsMatchTheSelection(t *testing.T) {
	t.Parallel()
	const definition = `{"suites":[
      {"key":"src","kind":"go","go":{"packages":["./src"]}},
      {"key":"tree","kind":"go","go":{"packages":["./apps/web/..."]}},
      {"key":"both","kind":"go","go":{"packages":["./apps/web/cmd","."]}},
      {"key":"foreign","kind":"go","go":{"packages":["./src","./elsewhere"]}},
      {"key":"module","kind":"go","go":{"packages":["./..."]}}
    ]}`
	discovery := &web.ImportDiscovery{TestDefinitionSha256: DefinitionDigest(definition), SuiteScopes: []*web.ImportSuiteScope{
		{Key: "src", Packages: []*web.ImportPackageScope{{Owners: []string{"src"}}}},
		{Key: "tree", Packages: []*web.ImportPackageScope{{Owners: []string{"apps/web"}, Below: []string{"apps/web/admin"}}}},
		{Key: "both", Packages: []*web.ImportPackageScope{{Owners: []string{"apps/web/cmd", "apps/web"}}, {Owners: []string{"Root"}}}},
		{Key: "foreign", Packages: []*web.ImportPackageScope{{Owners: []string{"src"}}, {Owners: []string{"elsewhere"}}}},
	}}
	components := []string{"Root", "src", "apps/web", "apps/web/admin"}
	suites, _, err := ImportSuites(definition, components, discovery)
	if err != nil {
		t.Fatal(err)
	}
	for mask := range 1 << len(components) {
		var cells []*web.ImportExtraChoice
		now := map[string]bool{}
		for i, component := range components {
			timing := web.ImportExtraChoice_TIMING_SKIP
			if mask&(1<<i) != 0 {
				timing = web.ImportExtraChoice_TIMING_NOW
				now[component] = true
			}
			cells = append(cells, &web.ImportExtraChoice{Component: component, Part: web.ImportPart_IMPORT_PART_TESTS, Timing: timing})
		}
		var shown []string
		for _, suite := range suites {
			if len(suite.Components) > 0 && !slices.ContainsFunc(suite.Components, func(c string) bool { return !now[c] }) {
				shown = append(shown, suite.Key)
			}
		}
		if selected := ConsentedSuites(suites, cells); !slices.Equal(shown, selected) {
			t.Errorf("with %v the page shows %v and Finish selects %v", now, shown, selected)
		}
	}
}
