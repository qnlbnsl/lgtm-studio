package architecture

import (
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"slices"
	"testing"
)

func TestImportRefreshImpact(t *testing.T) {
	cart := &link.ImportComponent{SourcePath: "web/kit.tsx", Name: "Cart"}
	login := &link.ImportComponent{SourcePath: "web/kit.tsx", Name: "Login"}
	probe := &link.ArchitectureProbeReply{Revision: "new", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{"web/kit.tsx"}}},
		IndependentSources: []string{"web/app.tsx", "web/button.tsx"}, ChangedComponents: []*link.ImportComponent{cart}, UnchangedComponents: []*link.ImportComponent{login}, AnalyzedPaths: []string{"web/kit.tsx"}}

	in := &link.ImportRefresh{
		Request: &link.ArchitectureProbe{ImportSince: "base", ImportComponents: []*link.ImportComponent{cart, login, {SourcePath: "web/button.tsx", Name: "Button"}}, ImportDependencySources: []string{"web/app.tsx", "web/button.tsx", "web/kit.tsx", "web/lazy.tsx"}},
		Selection: &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{
			{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_NOW},
			{Component: "web/skip", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_SKIP},
			{Component: "web/later", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_AS_YOU_GO},
		}},
		CoveredPaths: []string{"api/main.go"},
		Mocks: &link.RecordMocksRequest{
			Screens:    []*link.MockScreenRecord{{Id: "cart"}, {Id: "home"}, {Id: "login"}},
			Components: []*link.MockComponentRecord{{SourcePath: "web/kit.tsx", Name: "Cart", ScreenIds: []string{"cart"}}, {SourcePath: "web/kit.tsx", Name: "Login", ScreenIds: []string{"login"}}},
		},
		Items: []*link.ImportRefreshItem{
			{Key: "cart-open", SourcePath: "web/kit.tsx", Name: "Cart"},
			{Key: "cart-closed", SourcePath: "web/kit.tsx", Name: "Cart"},
			{Key: "login", SourcePath: "web/kit.tsx", Name: "Login"},
			{Key: "button", SourcePath: "web/button.tsx", Name: "Button"},
			{Key: "cart-page", SourcePath: "web/app.tsx", Route: "/cart", ScreenIds: []string{"cart"}},
			{Key: "home-page", SourcePath: "web/app.tsx", Route: "/home", ScreenIds: []string{"home"}, Instances: []string{"cart-open"}},
			{Key: "login-page", SourcePath: "web/app.tsx", Route: "/login", ScreenIds: []string{"login"}, Instances: []string{"login"}},
			{Key: "unknown-page", SourcePath: "web/app.tsx", Route: "/unknown"},
			{Key: "bad-page", SourcePath: "web/app.tsx", Route: "/bad", ScreenIds: []string{"login"}},
			{Key: "ambiguous-page", SourcePath: "web/lazy.tsx", Route: "/lazy", ScreenIds: []string{"login"}},
			{Key: "flow-page", SourcePath: "web/app.tsx", Route: "/flow", ScreenIds: []string{"login"}, Destinations: []string{"cart-page"}},
		},
	}
	for _, item := range in.Items {
		item.Cell = "web"
		item.SourceCommit = "base"
		item.Captured = item.Key != "bad-page"
	}
	for _, tc := range []struct {
		name string
		edit func(*link.ArchitectureProbeReply)
		want []string
	}{
		{"outside shared style", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = []string{"shared/theme.css"}
			p.AnalyzedPaths = nil
			p.UnchangedComponents = nil
			p.ChangedComponents = nil
		}, nil},
		{"complete", func(*link.ArchitectureProbeReply) {}, []string{"button", "login", "login-page"}},
		{"markdown may be rendered by an unrelated route", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "README.md")
		}, nil},
		{"backend beside component", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "api/main.go")
		}, []string{"button", "login", "login-page"}},
		{"backend inside selected cell", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/server.go")
		}, nil},
		{"readme inside selected cell", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/README.md")
		}, nil},
		{"backend inside skipped nested cell", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/skip/server.go")
		}, []string{"button", "login", "login-page"}},
		{"style beside component", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "shared/theme.css")
		}, nil},
		{"unknown dependencies", func(p *link.ArchitectureProbeReply) { p.IndependentSources = nil }, []string{"login"}},
		{"non-functional change", func(p *link.ArchitectureProbeReply) {
			p.IndependentSources = nil
			p.UnchangedComponents = append(p.UnchangedComponents, cart)
			p.ChangedComponents = nil
		}, []string{"ambiguous-page", "button", "cart-closed", "cart-open", "cart-page", "flow-page", "home-page", "login", "login-page"}},
		{"truncated", func(p *link.ArchitectureProbeReply) { p.ImportCommitsTruncated = true }, nil},
		{"missing", func(p *link.ArchitectureProbeReply) { p.ChangedComponents = nil }, nil},
		{"conflicting", func(p *link.ArchitectureProbeReply) { p.UnchangedComponents = append(p.UnchangedComponents, cart) }, nil},
		{"unreported", func(p *link.ArchitectureProbeReply) { p.AnalyzedPaths = nil }, nil},
		{"multiple edited modules", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/button.tsx")
			p.AnalyzedPaths = append(p.AnalyzedPaths, "web/button.tsx")
			p.ChangedComponents = append(p.ChangedComponents, &link.ImportComponent{SourcePath: "web/button.tsx", Name: "Button"})
			p.IndependentSources = nil
		}, nil},
		{"additional path", func(p *link.ArchitectureProbeReply) {
			for i := 0; i < 20; i++ {
				p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/kit-"+string(rune('a'+i))+".tsx")
			}
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/app.tsx")
		}, nil},
	} {
		next := proto.Clone(probe).(*link.ArchitectureProbeReply)
		tc.edit(next)

		in.Comparison = next
		got := refreshImpact(in)
		if !slices.Equal(got.UnaffectedUiKeys, tc.want) || len(got.Cells) != 1 || got.Cells[0].Component != "web" {
			t.Errorf("%s got %v, want %v", tc.name, got, tc.want)
		}
	}
	in.Comparison = probe
	// A change inside a nested component reaches its parent and all of its
	// screens even when only the instance evidence records the dependency.
	in.Items[2].Instances = []string{"button"}
	in.Items[3].Instances = []string{"cart-open"}
	if got := refreshImpact(in); len(got.UnaffectedUiKeys) > 0 {
		t.Fatal("a nested dependency escaped impact", got)
	}
	in.Items[2].Instances = nil
	in.Items[3].Instances = nil
	for _, file := range []string{"shared/brand.otf", "shared/mascot.gif", "shared/strings.yaml", "shared/labels.yml", "shared/theme.pcss", "shared/unknown.texture"} {
		in.Comparison = &link.ArchitectureProbeReply{Revision: "asset", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{file}}}}
		if got := refreshImpact(in); len(got.Cells) != 1 || len(got.UnaffectedUiKeys) != 0 {
			t.Error(file, got)
		}
	}
	in.Comparison = &link.ArchitectureProbeReply{Revision: "map", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{"go.sum", "api/main.go"}}}}
	if got := refreshImpact(in); !got.Architecture || len(got.Cells) != 0 || len(got.UnaffectedCells) != 1 || !slices.Equal(got.ChangedPaths, []string{"api/main.go"}) {
		t.Fatal(got)
	}
	in.Incomplete = true
	if got := refreshImpact(in); !got.Architecture || len(got.Cells) != 1 || len(got.UnaffectedCells) != 0 {
		t.Fatal(got)
	}
}

func TestImportRefreshRestoresFrameOverflow(t *testing.T) {
	in := &link.ImportRefresh{
		Request:    &link.ArchitectureProbe{ImportSince: "base"},
		Comparison: &link.ArchitectureProbeReply{Revision: "next", ImportCompared: true},
		Items: []*link.ImportRefreshItem{
			{Key: "button", Name: "Button", SourcePath: "src/ui.tsx"},
			{Key: "hover", Name: "Button", SourcePath: "src/ui.tsx"},
			{Key: "link", Name: "Link", SourcePath: "src/ui.tsx"},
			{Key: "home", Route: "/home", SourcePath: "src/app.tsx"},
		},
	}
	full := refreshSources(in)
	if len(full.Request.ImportComponents) != 2 || !slices.Equal(full.Request.ImportDependencySources, []string{"src/app.tsx", "src/ui.tsx"}) || len(in.Request.ImportComponents) != 0 {
		t.Fatal(full)
	}
}

func TestImportRefreshSharedViewOutsideCell(t *testing.T) {
	const file = "internal/views/page.go"
	req := &link.ImportRefresh{
		Request:    &link.ArchitectureProbe{ImportSince: "old", ImportDependencySources: []string{file}},
		Selection:  &webv1.ImportExtras{Cells: []*webv1.ImportExtraChoice{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_NOW}}},
		Items:      []*link.ImportRefreshItem{{Key: "page", SourcePath: file, Cell: "web", Route: "/home", SourceCommit: "old", Captured: true}},
		Comparison: &link.ArchitectureProbeReply{Revision: "new", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{file}}}},
	}
	if left := refreshImpact(req); len(left.Cells) != 1 || len(left.UnaffectedCells) > 0 || len(left.UnaffectedUiKeys) > 0 {
		t.Fatal(left)
	}
}
