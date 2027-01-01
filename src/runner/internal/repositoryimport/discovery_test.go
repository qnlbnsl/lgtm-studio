package repositoryimport

import (
	"slices"
	"strings"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestPlannedDeterministicDiscovery(t *testing.T) {
	inv := &web.RepositoryInventory{Head: strings.Repeat("a", 40), Components: []*web.ArchitectureComponent{
		{Name: "api", Files: 4, Tests: 1, Examples: []string{"api/main.go"}},
		{Name: "web", Files: 2, Screens: 1, Examples: []string{"web/view.tsx"}},
	}, Discovery: &web.ImportDiscovery{Facts: []*web.ImportFact{
		{Component: "web", Kind: "lockfile", Source: "web/pnpm-lock.yaml"},
		{Component: "web", Kind: "entry", Source: "web/view.tsx"},
		{Component: "api", Kind: "test", Source: "api/main_test.go"},
	}}}
	first := Discover(inv, nil, nil)
	if len(first.Questions) != 0 || !strings.Contains(first.Guide, "web/view.tsx") || !strings.Contains(first.Guide, "api/main_test.go") {
		t.Fatal(first)
	}
	slices.Reverse(inv.Components)
	slices.Reverse(inv.Discovery.Facts)
	if again := Discover(inv, nil, nil); !proto.Equal(first, again) {
		t.Fatal("order changed discovery", again)
	}
	inv.Discovery.Facts = append(inv.Discovery.Facts, &web.ImportFact{Component: "web", Kind: "lockfile", Source: "web/yarn.lock"}, &web.ImportFact{Component: "web", Kind: "lockfile", Source: "web/package-lock.json"})
	conflict := Discover(inv, nil, nil)
	if len(conflict.Questions) != 1 || !strings.Contains(conflict.Questions[0], "web") {
		t.Fatal(conflict)
	}
	for _, f := range conflict.Facts {
		if f.Kind == "install" {
			t.Fatal("chose a package manager in a conflict", f)
		}
	}
}

func TestDiscoveryCarriesOnlyBoundSuiteChoices(t *testing.T) {
	definition := `{"suites":[
 {"key":"sub","kind":"go","go":{"packages":["./apps/web/admin"]},"index":[]},
 {"key":"web","kind":"go","go":{"packages":["./apps/web/..."]}},
 {"key":"all","kind":"go","go":{"packages":["./..."]}},
 {"key":"mixed","kind":"go","go":{"packages":["./apps/web","./tools/other"]}}]}`
	inv := &web.RepositoryInventory{TestDefinition: &definition, Components: []*web.ArchitectureComponent{
		{Name: "apps/web", Tests: 2, Subpaths: []*web.ImportSubpath{{Name: "apps/web/admin", Tests: 1}}},
	}}
	d := Discover(inv, nil, nil)
	if len(d.Questions) > 0 || len(d.Suites) != 0 || len(d.TestDefinitionSha256) != 64 || len(d.SuiteScopes) != 2 {
		t.Fatal(d)
	}
	if got := d.SuiteScopes[0].Packages[0].Owners; !slices.Equal(got, []string{"apps/web/admin", "apps/web"}) {
		t.Fatal(got)
	}
	if got := d.SuiteScopes[1].Packages[0].Below; !slices.Equal(got, []string{"apps/web/admin"}) {
		t.Fatal(got)
	}
	e := &web.ImportExtras{TestDefinitionSha256: d.TestDefinitionSha256, Suites: []string{"sub", "web"}, Cells: []*web.ImportExtraChoice{{Component: "apps/web", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_NOW}}}
	next := Discover(inv, e, nil)
	if len(next.Questions) != 0 || !slices.Equal(next.Suites, e.Suites) || !slices.Equal(next.MissingTools, []string{"go"}) {
		t.Fatal(next)
	}
	e.Cells = append(e.Cells, &web.ImportExtraChoice{Component: "apps/web/admin", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_SKIP})
	stale := Discover(inv, e, nil)
	if len(stale.Questions) != 1 || len(stale.Suites) != 0 {
		t.Fatal(stale)
	}
}
