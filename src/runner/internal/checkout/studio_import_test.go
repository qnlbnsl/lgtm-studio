package checkout

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"google.golang.org/protobuf/proto"
)

func TestStudioImportRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	run(t, f.main, "config", "user.name", "Studio")
	run(t, f.main, "config", "user.email", "studio@example.test")
	write(t, filepath.Join(f.main, "src", "api", "index.ts"), "import {read} from '../data/read.js'\n")
	write(t, filepath.Join(f.main, "src", "data", "read.ts"), "export const read = 1\n")
	write(t, filepath.Join(f.main, "screens", "home.html"), "<p>Demo</p>")
	run(t, f.main, "add", "src", "screens")
	run(t, f.main, "commit", "-m", "Add source")
	c := f.open(t, f.main)
	ctx := t.Context()
	inv, err := c.RepositoryScan(ctx)
	if err != nil || inv.Head == "" || len(inv.Mockups) == 0 || !strings.Contains(inv.String(), "dependencies:\"src/data\"") {
		t.Fatalf("scan %v %v", inv, err)
	}
	write(t, filepath.Join(f.main, "unrelated.txt"), "private")
	run(t, f.main, "add", "unrelated.txt")
	req := &link.CommitSetup{Head: inv.Head, Summary: "The API reads data.", Screens: inv.Mockups}
	saved, err := c.CommitSetup(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !c.SetupCommit(ctx, saved.Commit, inv.Head) || c.SetupCommit(ctx, saved.Commit, saved.Commit) {
		t.Fatal("incorrect publication guard")
	}
	if run(t, f.main, "diff", "--cached", "--name-only") != "unrelated.txt" {
		t.Fatal("staged work changed")
	}
	if _, err := c.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted stale head")
	}
	run(t, f.workspace, "clone", "--no-local", f.main, "imported")
	other := f.open(t, filepath.Join(f.workspace, "imported"))
	entry, err := other.SetupInventory(ctx)
	if err != nil || entry.Summary != req.Summary || entry.Head != saved.Commit || entry.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID || entry.Files != 0 || len(entry.Components)+len(entry.Settings)+len(entry.Mockups) != 0 || entry.TestDefinition != nil {
		t.Fatalf("setup-only scan: %v %v", entry, err)
	}
	got, err := other.RepositoryScan(ctx)
	if err != nil || got.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID || got.Invalid || got.Summary != req.Summary || got.Source != inv.Head || len(got.Screens) != len(req.Screens) {
		t.Fatalf("restore %v %v", got, err)
	}
}

func TestStudioImportScreenLimit(t *testing.T) {
	t.Parallel()
	d := setupDocument{Version: 1, Source: strings.Repeat("b", 40), Summary: "Sample screens"}
	for i := range importlimits.Screens {
		d.Screens = append(d.Screens, fmt.Sprintf("mockups/%d.html", i))
	}
	if !validSetup(d) {
		t.Fatal("valid recorded screens cannot round trip")
	}
	d.Screens = append(d.Screens, "overflow.html")
	if validSetup(d) {
		t.Fatal("accepted more screens than a combined record supports")
	}
}

func TestSetupForImportWorktree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	main, work := f.open(t, f.main), f.open(t, f.worktree)
	head := run(t, f.worktree, "rev-parse", "HEAD")
	req := &link.CommitSetup{Head: head, Summary: "Verified setup.", ImportBranch: "main"}
	if _, err := main.CommitSetup(ctx, req); err == nil {
		t.Fatal("automatic setup touched main")
	}
	if _, err := work.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted wrong branch")
	}
	req.ImportBranch = "lead"
	write(t, filepath.Join(f.worktree, "scratch.txt"), "draft")
	if _, err := work.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted dirty branch")
	}
	run(t, f.worktree, "add", "scratch.txt")
	run(t, f.worktree, "commit", "-m", "Work")
	if _, err := work.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted stale head")
	}
	req.Head = run(t, f.worktree, "rev-parse", "HEAD")
	saved, err := work.CommitSetup(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !work.SetupCommit(ctx, saved.Commit, req.Head) || run(t, f.main, "rev-parse", "HEAD") != head || run(t, f.main, "status", "--porcelain") != "" {
		t.Fatal("expected only a setup commit on the import branch")
	}
}

func TestImportUsesCommittedTestDefinition(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := filepath.Join(f.main, ".lgtm", "tests.json")
	write(t, path, "committed")
	run(t, f.main, "add", ".lgtm/tests.json")
	run(t, f.main, "commit", "-m", "Configure tests")
	write(t, path, "uncommitted")
	c := f.open(t, f.main)
	inv, err := c.RepositoryScan(t.Context())
	if err != nil || !strings.Contains(inv.String(), ".lgtm/tests.json") {
		t.Fatal(inv, err)
	}
	if got := c.ImportTestDefinition(t.Context(), inv.Head); got == nil || *got != "committed" {
		t.Fatalf("wrong test settings %v", got)
	}
}

func TestCommittedSetupIgnoresIndex(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	file := filepath.Join(f.main, setupPath)
	write(t, filepath.Join(f.main, ".lgtm", "tests.json"), "{}")
	run(t, f.main, "add", ".lgtm")
	run(t, f.main, "commit", "-m", "Test settings alone")
	write(t, file, `{"version":2,"future":true}`)
	run(t, f.main, "add", setupPath)
	inv, err := c.RepositoryScan(t.Context())
	if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING || inv.Invalid || !inv.Changed {
		t.Fatalf("staged addition changed the setup read: %v %v", inv, err)
	}
	run(t, f.main, "commit", "-m", "Future version")
	run(t, f.main, "rm", "--cached", setupPath)
	inv, err = c.RepositoryScan(t.Context())
	if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNSUPPORTED || !inv.Invalid || !inv.Changed {
		t.Fatalf("staged deletion hid an unsupported version: %v %v", inv, err)
	}
}

func TestUnreadableCommittedSetup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.main)
	write(t, filepath.Join(f.main, setupPath), `{"version":1,"summary":"Saved","source":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	run(t, f.main, "add", setupPath)
	run(t, f.main, "commit", "-m", "Save setup")
	oid := run(t, f.main, "rev-parse", "HEAD:"+setupPath)
	if err := os.Rename(filepath.Join(f.main, ".git", "objects", oid[:2], oid[2:]), filepath.Join(f.workspace, "unavailable")); err != nil {
		t.Fatal(err)
	}
	inv, err := c.RepositoryScan(t.Context())
	if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE || !inv.Invalid || inv.Summary != "" {
		t.Fatalf("missing object looked like a missing setup: %v %v", inv, err)
	}
}

func TestSetupReadRejectsInvalidFiles(t *testing.T) {
	t.Parallel()
	for name, contents := range map[string]string{
		"malformed": "{", "oversized": strings.Repeat(" ", 32769),
		"unknown field": `{"version":1,"summary":"Saved","source":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","command":"no"}`,
		"trailing":      `{"version":2} {}`, "link": "", "linked folder": "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			path := filepath.Join(f.main, setupPath)
			if contents != "" {
				write(t, path, contents)
			} else {
				if name == "linked folder" {
					path = filepath.Dir(path)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("README.md", path); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			run(t, f.main, "add", ".lgtm")
			run(t, f.main, "commit", "-m", "Invalid setup")
			inv, err := f.open(t, f.main).RepositoryScan(t.Context())
			if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_INVALID || !inv.Invalid || inv.Summary != "" {
				t.Fatalf("expected invalid setup: %v %v", inv, err)
			}
		})
	}
}

func TestUnbornSetup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	run(t, f.main, "switch", "--orphan", "empty")
	inv, err := f.open(t, f.main).RepositoryScan(t.Context())
	if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_NO_COMMIT || !inv.Invalid {
		t.Fatalf("expected no commit: %v %v", inv, err)
	}
}

func TestPortableImportGuideAndMutation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	work := f.open(t, f.worktree)
	write(t, filepath.Join(f.worktree, guideFile), "# Small web application\nRun the fixture offline.")
	write(t, filepath.Join(f.worktree, "design/demo.html"), "<button>Save</button>")
	run(t, f.worktree, "add", guideFile, "design")
	run(t, f.worktree, "commit", "-m", "Record a guide and an interactive page")
	head := run(t, f.worktree, "rev-parse", "HEAD")
	req := &link.CommitSetup{Head: head, Summary: "Fixture", ImportBranch: "lead", RequireGuide: true, Screens: []string{"design/demo.html"}, AssetPaths: []string{"design/demo.html"}, AssetIndex: []byte(`{"version":1}`)}
	if _, err := work.CommitSetup(ctx, req); err != nil {
		t.Fatal(err)
	}
	inv, err := work.SetupInventory(ctx)
	if err != nil || !strings.Contains(inv.RepositoryGuide, "fixture") || len(inv.AssetIndex) == 0 || len(inv.OutstandingParts) != 0 {
		t.Fatal(inv, err)
	}
	write(t, filepath.Join(f.worktree, "design/demo.html"), "<button>Broken</button>")
	run(t, f.worktree, "commit", "-am", "Change the demo")
	inv, err = work.SetupInventory(ctx)
	if err != nil || len(inv.Screens) != 0 || len(inv.AssetIndex) != 0 || inv.RepositoryGuide == "" || len(inv.OutstandingParts) != 1 || inv.OutstandingParts[0] != "interface" {
		t.Fatal(inv, err)
	}
}

func TestPortableImportKeepsFreshAssets(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"design/first.html", "design/state.html", "design/component.ts", "design/model.fig", "design/source.md"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			c := f.open(t, f.worktree)
			files := []string{"design/first.html", "design/second.html", "design/state.html", "design/component.ts", "design/model.fig", "design/source.md", "design/button.html", "design/button.tsx"}
			for _, p := range files {
				write(t, filepath.Join(f.worktree, p), "original")
			}
			write(t, filepath.Join(f.worktree, guideFile), "Verified guide")
			run(t, f.worktree, "add", guideFile, "design")
			run(t, f.worktree, "commit", "-m", "Record design and previews")
			head := run(t, f.worktree, "rev-parse", "HEAD")
			assets := []byte(`{"version":1,"design":{"file":"design/model.fig","source_paths":["design/source.md"]},"mockups":{
				"screens":[{"id":"first","name":"First","kind":1,"path":"design/first.html","states":[{"name":"Open","path":"design/state.html"}]},{"id":"second","name":"Second","kind":1,"path":"design/second.html"}],
				"components":[{"id":"form","name":"Form","screen_ids":["first"],"source_path":"design/component.ts"},
					{"id":"button","name":"Button","screen_ids":["first","second"],"source_path":"design/button.tsx","demo_path":"design/button.html"}],
				"fields":[{"entity":"item","name":"title","screen_ids":["first","second"],"match":1}]
			}}`)
			_, err := c.CommitSetup(t.Context(), &link.CommitSetup{Head: head, Summary: "Imported", ImportBranch: "lead", RequireGuide: true, Design: "design/model.fig", Screens: files[:2], AssetPaths: files, AssetIndex: assets})
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(f.worktree, path), "changed")
			run(t, f.worktree, "commit", "-am", "Change one asset")
			inv, err := c.SetupInventory(t.Context())
			if err != nil || !slices.Equal(inv.OutstandingParts, []string{"interface"}) || inv.RepositoryGuide != "Verified guide" {
				t.Fatal(inv, err)
			}
			var index portableAssets
			if err := json.Unmarshal(inv.AssetIndex, &index); err != nil {
				t.Fatal(err)
			}
			if path == "design/source.md" {
				if inv.Design != "design/model.fig" || !index.Outdated || !slices.Equal(inv.Screens, files[:2]) {
					t.Fatal(inv)
				}
				return
			}
			if path == "design/model.fig" {
				if inv.Design != "" || index.Design != nil || !slices.Equal(inv.Screens, files[:2]) || len(index.Mockups.GetScreens()) != 2 {
					t.Fatalf("changed design hid unchanged screens: %v", inv)
				}
				return
			}
			if inv.Design != "design/model.fig" || index.Design.GetFile() != inv.Design || !slices.Equal(inv.Screens, files[1:2]) || len(index.Mockups.GetScreens()) != 1 || index.Mockups.Screens[0].Id != "second" || len(index.Mockups.Fields) != 1 || !slices.Equal(index.Mockups.Fields[0].ScreenIds, []string{"second"}) {
				t.Fatalf("stale preview or lost design: %v", inv)
			}
			components := index.Mockups.Components
			if len(components) != 1 || components[0].Id != "button" || !slices.Equal(components[0].ScreenIds, []string{"second"}) {
				t.Fatalf("expected only Button on Second, got %v", components)
			}
		})
	}
}

func TestPortableImportKeepsStandaloneDemos(t *testing.T) {
	t.Parallel()
	button := &link.MockComponentRecord{Id: "button", Name: "Button", DemoPath: "button.html", SourcePath: "button.tsx"}
	input := &link.MockComponentRecord{Id: "input", Name: "Input", DemoPath: "input.html", SourcePath: "input.tsx"}
	for _, tc := range []struct {
		name    string
		changed []string
		linked  bool
		want    []*link.MockComponentRecord
	}{
		{"changed demo", []string{"button.html"}, false, []*link.MockComponentRecord{input}},
		{"changed source", []string{"input.tsx"}, false, []*link.MockComponentRecord{button}},
		{"changed drawing", []string{"kit.fig"}, false, []*link.MockComponentRecord{button, input}},
		{"last screen", []string{"home.html"}, true, []*link.MockComponentRecord{button, input}},
		{"only surviving demo", []string{"home.html", "input.tsx"}, true, []*link.MockComponentRecord{button}},
		{"changed linked demo", []string{"button.html"}, true, []*link.MockComponentRecord{input}},
		{"changed linked source", []string{"button.tsx"}, true, []*link.MockComponentRecord{input}},
		{"all stale", []string{"button.html", "input.tsx"}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			work := f.open(t, f.worktree)
			req := &link.CommitSetup{Summary: "Library", ImportBranch: "lead", RequireGuide: true,
				AssetPaths: []string{"button.html", "button.tsx", "input.html", "input.tsx"}}
			site := &link.MockPreviewSite{Command: "node serve.mjs", Port: 4311}
			mock := &link.RecordMocksRequest{Components: []*link.MockComponentRecord{button, input}, PreviewSite: site}
			index := portableAssets{Version: 1, Mockups: mock}
			if slices.Contains(tc.changed, "kit.fig") {
				req.Design, mock.DesignFile = "kit.fig", "kit.fig"
				index.Design = &link.RecordDesignRequest{File: req.Design}
				req.AssetPaths = append(req.AssetPaths, req.Design)
			}
			if tc.linked {
				req.Screens = []string{"home.html"}
				req.AssetPaths = append(req.AssetPaths, req.Screens...)
				mock.Screens = []*link.MockScreenRecord{{Id: "home", Name: "Home", Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "home.html"}}
				mock.Components[0] = proto.CloneOf(button)
				mock.Components[0].ScreenIds = []string{"home"}
				mock.Components = append(mock.Components, &link.MockComponentRecord{Id: "menu", Name: "Menu", ScreenIds: []string{"home"}})
				mock.Fields = []*link.MockFieldRecord{{Entity: "item", Name: "title", Match: link.FieldMatch_FIELD_MATCH_MATCHES, ScreenIds: []string{"home"}}}
			}
			for _, file := range append(slices.Clone(req.AssetPaths), guideFile) {
				write(t, filepath.Join(f.worktree, file), "original")
			}
			run(t, f.worktree, "add", ".")
			run(t, f.worktree, "commit", "-m", "Record a library")
			req.Head = run(t, f.worktree, "rev-parse", "HEAD")
			var err error
			if req.AssetIndex, err = json.Marshal(index); err != nil {
				t.Fatal(err)
			}
			if _, err := work.CommitSetup(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			for _, file := range tc.changed {
				write(t, filepath.Join(f.worktree, file), "changed")
			}
			run(t, f.worktree, "commit", "-am", "Change the library")
			run(t, f.workspace, "clone", "--no-local", f.worktree, "imported")
			inv, err := f.open(t, filepath.Join(f.workspace, "imported")).SetupInventory(t.Context())
			if err != nil || !slices.Equal(inv.OutstandingParts, []string{"interface"}) || inv.Design != "" || len(inv.Screens) != 0 {
				t.Fatal(inv, err)
			}
			if len(tc.want) == 0 {
				if len(inv.AssetIndex) != 0 {
					t.Fatalf("empty inventory survived: %s", inv.AssetIndex)
				}
				return
			}
			var saved portableAssets
			if err := json.Unmarshal(inv.AssetIndex, &saved); err != nil {
				t.Fatal(err)
			}
			if saved.Version != 1 || saved.Design != nil || !proto.Equal(saved.Mockups, &link.RecordMocksRequest{Components: tc.want, PreviewSite: site}) {
				t.Fatalf("wanted only %v, got %s", tc.want, inv.AssetIndex)
			}
		})
	}
}

func TestRepositoryScanCountsTestsAndScreens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	run(t, f.main, "config", "user.name", "Studio")
	run(t, f.main, "config", "user.email", "studio@example.test")
	write(t, filepath.Join(f.main, "src", "api", "a_test.go"), "package a\nfunc TestOne(t *testing.T) {}\nfunc TestTwo(t *testing.T) {}\nfunc helper() {}\n")
	write(t, filepath.Join(f.main, "src", "web", "tests.ts"), "import { test } from 'vitest'\ntest('one', () => {})\n")
	write(t, filepath.Join(f.main, "docs", "draft.proto"), "message Sample {}")
	write(t, filepath.Join(f.main, "docs", "specs", "mockups", "kit.js"), "export const kit = {}")
	write(t, filepath.Join(f.main, "src", "docs", "spec", "render.go"), "package spec")
	write(t, filepath.Join(f.main, "src", "web", "test.js"), "Deno.test('one', () => {})\nQUnit.test('two', () => {})")
	write(t, filepath.Join(f.main, "src", "web", "docs", "specs", "view.test.ts"), "it('renders', () => {})")
	write(t, filepath.Join(f.main, "src", "web", "a.test.ts"), "test.describe('x', () => {\n  test.use({})\n  test.beforeAll(() => {})\n  test.setTimeout(5)\n  it('a', () => {})\n  test.skip('b', () => {})\n})\n")
	write(t, filepath.Join(f.main, "src", "web", "app", "settings", "page.tsx"), "export default function Settings() { return <div /> }\n")
	write(t, filepath.Join(f.main, "src", "web", "pages", "components", "Card.tsx"), "export function Card() { return <div /> }\n")
	write(t, filepath.Join(f.main, "src", "core", "lib.rs"), "#[test]\nfn test_a() {}\n#[tokio::test]\nasync fn b() {}\n")
	run(t, f.main, "add", "src", "docs")
	run(t, f.main, "commit", "-m", "Add source")
	inv, err := f.open(t, f.main).RepositoryScan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]uint32{}
	for _, c := range inv.Components {
		got[c.Name] = [2]uint32{c.Tests, c.Screens}
		if c.TestsPartial || c.ScreensPartial {
			t.Errorf("%s is partial", c.Name)
		}
	}
	if _, ok := got["src/docs"]; !ok {
		t.Error("the product component below src/docs is missing")
	}
	if _, ok := got["docs"]; ok {
		t.Error("a specification was counted as a source component")
	}
	if got["src/api"] != [2]uint32{2, 0} || got["src/web"] != [2]uint32{6, 1} || got["src/core"] != [2]uint32{2, 0} || inv.Tests != 10 || inv.ScreenFiles != 1 {
		t.Fatalf("counts %v tests %d screens %d", got, inv.Tests, inv.ScreenFiles)
	}
}

// A file above the size limit stands for every file that a scan does not read.
func TestUnreadFilesSayNothingAboutOtherParts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	long := strings.Repeat("// filler\n", scanFileBytes/10+1)
	for name, text := range map[string]string{
		"src/server/plain.go":             "package server\n" + long,
		"src/server/a_test.go":            "package server\nfunc TestOne(t *testing.T) {}\n",
		"src/tested/a_test.go":            "package tested\n" + long,
		"src/web/lib/Big.tsx":             long,
		"src/web/a.test.ts":               "it('one', () => {})\n",
		"src/script/test.ts":              long,
		"tools/out/render.jsx":            "<Frame name={\"Sign in\"}>\n<Text>{\"export\"}</Text>\n</Frame>\n",
		"packages/kit/Card.jsx":           "export default () => <div />\n",
		"shop/Orders.jsx":                 "if (location.pathname === '/') document.body.append(Button())\n",
		"packages/view/Page.vue":          "<template><div /></template>\n",
		"apps/shop/testdata/Checkout.tsx": "export function Checkout() { return <div /> }\n",
	} {
		write(t, filepath.Join(f.main, name), text)
	}
	run(t, f.main, "add", "src", "tools", "packages", "apps", "shop")
	run(t, f.main, "commit", "-m", "Add source")
	c := f.open(t, f.main)
	for _, scan := range []func(context.Context) (*web.RepositoryInventory, error){c.RepositoryScan, c.ImportSnapshot} {
		inv, err := scan(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		type facts struct{ tests, screens, view bool }
		got := map[string]facts{}
		for _, c := range inv.Components {
			got[c.Name] = facts{c.TestsPartial, c.ScreensPartial, c.HasInterfaceComponents}
			for _, sub := range c.Subpaths {
				got[sub.Name] = facts{sub.TestsPartial, sub.ScreensPartial, sub.HasInterfaceComponents}
			}
		}
		for name, want := range map[string]facts{
			"src/server": {}, "src/tested": {tests: true}, "src/web": {screens: true, view: true}, "src/web/lib": {screens: true, view: true},
			"src/script": {tests: true, screens: true}, "tools": {}, "tools/out": {}, "packages/kit": {view: true}, "shop": {view: true}, "packages/view": {view: true}, "apps/shop": {},
		} {
			if got[name] != want {
				t.Errorf("%s is %+v, want %+v", name, got[name], want)
			}
		}
	}
}

func TestImportSnapshotIgnoresLaterFilesAndFindsWidgets(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	run(t, f.main, "config", "user.name", "Studio")
	run(t, f.main, "config", "user.email", "studio@example.test")
	for _, name := range []string{"a.ts", "b.ts", "c.ts", "d.ts"} {
		write(t, filepath.Join(f.main, "packages/widgets", name), "export const n = 1;")
	}
	write(t, filepath.Join(f.main, "clients/web/src/a_test.go"), "func TestWeb() {}")
	write(t, filepath.Join(f.main, "clients/mobile/a_test.go"), "func TestMobile() {}\nfunc TestMore() {}")
	write(t, filepath.Join(f.main, "clients/web/src/Card.tsx"), "export function Card(){return <div/>}")
	write(t, filepath.Join(f.main, "packages/widgets/widget.tsx"), "export function Widget() {return <div/>}")
	// Keep the view after the four examples in Git's lexical order.
	run(t, f.main, "add", "packages", "clients")
	run(t, f.main, "commit", "-m", "Add widgets and clients")
	write(t, filepath.Join(f.main, "packages/widgets/widget.tsx"), "test('only on disk', () => {})")
	write(t, filepath.Join(f.main, "clients/web/src/a_test.go"), "func TestLater() {}\nfunc TestNew() {}")
	write(t, filepath.Join(f.main, "apps/new/page.tsx"), "export default function Page(){return <div/>}")
	run(t, f.main, "add", "apps", "packages")
	inv, err := f.open(t, f.main).ImportSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	folders := map[string]*web.ImportSubpath{}
	for _, c := range inv.Components {
		if c.Name == "clients" {
			if c.Tests != 3 {
				t.Fatal("parent counts changed", c)
			}
			for _, sub := range c.Subpaths {
				folders[sub.Name] = sub
			}
		}
	}
	if folders["clients/web"].GetTests() != 1 || folders["clients/web/src"].GetTests() != 1 ||
		!folders["clients/web"].GetHasInterfaceComponents() || folders["clients/mobile"].GetTests() != 2 || folders["clients/mobile"].GetHasInterfaceComponents() {
		t.Fatal("the pinned folders shared counts or included later edits", folders)
	}
	for _, c := range inv.Components {
		if c.Name == "apps/new" {
			t.Fatal("included a staged application")
		}
		if c.Name == "packages/widgets" {
			if len(c.Examples) != 4 || !c.HasInterfaceComponents || c.Screens != 0 || c.Tests != 0 || c.TestsPartial || c.ScreensPartial {
				t.Fatal(c)
			}
			for _, example := range c.Examples {
				if strings.HasSuffix(example, ".tsx") {
					t.Fatal("fixture sampled the component")
				}
			}
			return
		}
	}
	t.Fatal("missing component library")
}
