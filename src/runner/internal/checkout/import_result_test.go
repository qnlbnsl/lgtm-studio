package checkout

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

func TestImportResultAfterDelivery(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"merge", "squash"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			ctx := t.Context()
			guides := []string{"design/README.md", "design/flows.md"}
			for _, p := range append(slices.Clone(guides), "design/DESIGN.md", "tokens.css") {
				write(t, filepath.Join(f.main, p), "original")
			}
			commitAll(t, f.main, "Describe the design")
			run(t, f.worktree, "merge", "--ff-only", "main")
			for name, data := range map[string]string{
				guideFile: "A guide", "design/app.fig": "Drawing",
				"design/home.html": `<script type="module" src="js/app.js?v=2"></script><a href="missing.html">Link</a>`,
				"design/js/app.js": `import "./other.js";`, "design/js/other.js": `export {a} from './app.js'; import('../data.js')`,
				"design/data.js":   "export const a=1",
				"design/shop.html": `<link rel="stylesheet" href="shop.css"><img srcset="hero.png 1x, hero2.png 2x">`,
				"design/shop.css":  `@import 'css/base.css';`, "design/css/base.css": `@font-face{src:url("../my%20font.woff2#font")}`,
				"design/my font.woff2": "font", "design/hero.png": "small", "design/hero2.png": "large",
				"design/menu.html": `<style>body{background:url(icon.svg)}</style>`, "design/icon.svg": "<svg/>",
			} {
				write(t, filepath.Join(f.worktree, name), data)
			}
			head := commitAll(t, f.worktree, "Draw the interface")
			lead := f.open(t, f.worktree)
			screens := []string{"design/home.html", "design/shop.html"}
			req := &link.CommitSetup{Head: head, Summary: "Shop", ImportBranch: "lead", RequireGuide: true, Design: "design/app.fig", Screens: screens,
				AssetPaths: append(slices.Clone(guides), "design/DESIGN.md", "tokens.css", "design/app.fig", "design/home.html", "design/shop.html", "design/menu.html"),
				AssetIndex: []byte(`{"version":1,"design":{"file":"design/app.fig","source_paths":["design/README.md","design/flows.md","design/DESIGN.md","tokens.css"]},"mockups":{"screens":[{"id":"home","kind":1,"name":"Home","path":"design/home.html"},{"id":"shop","kind":1,"name":"Shop","path":"design/shop.html"}],"components":[{"id":"menu","name":"Menu","demo_path":"design/menu.html"}]}}`)}
			if _, err := lead.CommitSetup(ctx, req); err != nil {
				t.Fatal(err)
			}
			for _, p := range guides {
				write(t, filepath.Join(f.main, p), "New instructions")
			}
			commitAll(t, f.main, "Update the guides during the import")
			if method == "merge" {
				run(t, f.main, "merge", "--no-ff", "-m", "Merge", "lead")
			} else {
				run(t, f.main, "merge", "--squash", "lead")
				commitAll(t, f.main, "Deliver the import")
			}
			clone := filepath.Join(f.workspace, "restored")
			run(t, f.workspace, "clone", "--no-local", "--single-branch", f.main, clone)
			c := f.open(t, clone)
			check := func(want []string, outdated bool, demos int) {
				t.Helper()
				inv, err := c.SetupInventory(ctx)
				var index portableAssets
				stale := len(want) < 2 || outdated || demos == 0
				if err != nil || inv.Invalid || inv.RepositoryGuide != "A guide" || inv.Design != req.Design ||
					!slices.Equal(inv.Screens, want) || json.Unmarshal(inv.AssetIndex, &index) != nil ||
					index.Outdated != outdated || len(index.Mockups.GetComponents()) != demos ||
					(inv.StaleAssets != "") != stale || slices.Contains(inv.OutstandingParts, "interface") != stale {
					t.Fatalf("restore failed %v %+v", err, inv)
				}
			}
			check(screens, false, 1)
			write(t, filepath.Join(clone, "design/my font.woff2"), "changed")
			commitAll(t, clone, "Change a nested font")
			check(screens[:1], false, 1)
			run(t, clone, "rm", "design/data.js", "design/icon.svg")
			commitAll(t, clone, "Remove script and icon")
			check(nil, false, 0)
			write(t, filepath.Join(clone, "tokens.css"), "changed")
			commitAll(t, clone, "Edit a drawing input")
			check(nil, true, 0)
		})
	}
}

func TestPreviewFingerprintFollowsOnlyItsOwnDependencies(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	write(t, filepath.Join(f.worktree, "shop.html"), `<link rel="stylesheet" href="style.css">`)
	write(t, filepath.Join(f.worktree, "style.css"), `body{background:url(shop.png)}`)
	write(t, filepath.Join(f.worktree, "shop.png"), "before")
	write(t, filepath.Join(f.worktree, "other.html"), "<p>Other</p>")
	paths := []string{"shop.html", "other.html"}
	read := func(head string, dependencies bool) []string {
		t.Helper()
		got, err := c.ResolveObjects(t.Context(), &link.ResolveObjects{Paths: paths, Commit: head, PreviewDependencies: dependencies})
		if err != nil || len(got.GetObjects()) != len(paths) {
			t.Fatal(got, err)
		}
		return got.Objects
	}
	before := commitAll(t, f.worktree, "Save the previews")
	write(t, filepath.Join(f.worktree, "shop.png"), "after")
	after := commitAll(t, f.worktree, "Change only the background")
	old, current := read(before, true), read(after, true)
	if old[0] == current[0] || old[1] != current[1] || !slices.Equal(read(before, false), read(after, false)) {
		t.Fatalf("unexpected preview revisions %v and %v", old, current)
	}
}

func TestMissingPreviewDependencyBlocksImport(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	write(t, filepath.Join(f.worktree, guideFile), "Guide")
	write(t, filepath.Join(f.worktree, "page.html"), `<script src="app.js"></script>`)
	write(t, filepath.Join(f.worktree, "app.js"), `import './missing.js'`)
	head := commitAll(t, f.worktree, "Record a broken page")
	write(t, filepath.Join(f.worktree, "missing.js"), "untracked")
	paths := []string{"page.html"}
	_, err := c.ResolveObjects(t.Context(), &link.ResolveObjects{Paths: paths, Commit: head, PreviewDependencies: true})
	if err == nil || AsCallError(err).GetPreviewPath() != "missing.js" {
		t.Errorf("the recording missed the missing module: %v", err)
	}
	if err := os.Remove(filepath.Join(f.worktree, "missing.js")); err != nil {
		t.Fatal(err)
	}
	_, err = c.CommitSetup(t.Context(), &link.CommitSetup{Head: head, Summary: "A page", ImportBranch: "lead", RequireGuide: true, Screens: paths, AssetPaths: paths})
	if err == nil || AsCallError(err).GetPreviewPath() != "missing.js" || run(t, f.worktree, "rev-parse", "HEAD") != head {
		t.Fatalf("delivery of a broken page: %v", err)
	}
}

func TestReadVerifiedImportWithoutSwitchingBranches(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	write(t, filepath.Join(f.worktree, "app.html"), "<p>Shop</p>")
	write(t, filepath.Join(f.worktree, guideFile), "The guide")
	head := commitAll(t, f.worktree, "Save a page")
	saved, err := f.open(t, f.worktree).CommitSetup(ctx, &link.CommitSetup{Head: head, Summary: "Shop", RequireGuide: true, Screens: []string{"app.html"}, ImportBranch: "lead"})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.worktree, "app.html"), "later")
	commitAll(t, f.worktree, "Advance the branch")
	write(t, filepath.Join(f.main, "README.md"), "My edits")
	run(t, f.main, "add", "README.md")
	before := run(t, f.main, "status", "-sb")
	main := f.open(t, f.main)
	if _, err := main.SetupAt(ctx, strings.Repeat("0", len(saved.Commit))); err == nil || AsCallError(err).Kind != link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Fatal("missing commit did not end the lookup", err)
	}
	git := main.git
	main.git = filepath.Join(f.workspace, "unavailable")
	if inv, err := main.SetupAt(ctx, saved.Commit); err != nil || inv.GetSetupRead() != web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE {
		t.Fatal("failed Git read looked like a missing commit", inv, err)
	}
	main.git = git
	inv, err := main.SetupAt(ctx, saved.Commit)
	if err != nil || inv.Head != saved.Commit || inv.Summary != "Shop" || len(inv.Screens) != 1 || inv.RepositoryGuide != "The guide" || run(t, f.main, "status", "-sb") != before || run(t, f.main, "show", ":README.md") != "My edits" {
		t.Fatal(inv, err)
	}
	if _, err := main.SetupAt(ctx, "lead"); err == nil {
		t.Fatal("accepted a mutable branch")
	}
}

func TestPreviewReferences(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		source string
		want   []string
	}{
		"page.html": {`<script>import("./module.js")</script><style>@import url('style.css')</style><img srcset="a.png 1x, b.png 2x"><source src="movie.mp4"><video poster="cover.png"></video><a href="other.html">link</a><img src="data:image/png;base64,bw=="><img src="//example.test/foo"><img src="https://example.test/foo">`, []string{"a.png", "b.png", "cover.png", "module.js", "movie.mp4", "style.css"}},
		"module.js": {`import "./next.js"; export * from "./more.js"; const img=new URL("icon.svg",import.meta.url); // import './ignored.js'`, []string{"icon.svg", "more.js", "next.js"}},
		"style.css": {`/*url(missing)*/ @import "a.css"; x{background:url(images/a%20b.jpg?v=1#x)}`, []string{"a.css", "images/a b.jpg"}},
	} {
		got, err := previewReferences(importpaths.FrameFor(name), name, []byte(tc.source))
		if err != nil || !slices.EqualFunc(got, tc.want, func(ref previewRef, want string) bool { return ref.name == want }) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

func TestPreviewDependencyResolution(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	for p, data := range map[string]string{
		"start.html": `<iframe src="./"></iframe>`, "index.html": `<p>Index</p>`,
		"web/app.html": `<script src="/app.js"></script><link rel="stylesheet" href="sub/theme.css"><iframe src="nested/"></iframe>`,
		"web/app.js":   "", "web/sub/theme.css": `body {background:url(/tile.png)}`, "web/tile.png": "tile",
		"web/nested/index.html": `<img src="logo.png">`, "web/nested/logo.png": "logo",
		"web/template.html": `<style>@import "tailwindcss";</style><script src="modern.js"></script><img src="{{x}}"><img src="10%.png"><iframe src="other/"></iframe><img src="assets">`,
		"web/modern.js":     "const unsupported: number = 3", "web/assets/file.png": "", "web/other/file.txt": "",
		"web/bad.html": `<script src="../outside.js"></script>`, "outside.js": "",
		"design/screens/shop/page.html": `<link rel="stylesheet" href="../theme.css">`,
		"design/screens/theme.css":      `body{background:url(icon.png)}`, "design/screens/icon.png": "",
		"design/mockups/screens/home.html": `<script src="../assets/demo.js"></script><link rel="stylesheet" href="/design/mockups/theme.css">`,
		"design/mockups/assets/demo.js":    "", "design/mockups/theme.css": `@font-face{src:url(../../third_party/font.woff2)}`, "third_party/font.woff2": "",
		"design/mockups/screens/bad.html": `<script src="../assets/bad.html"></script>`, "design/mockups/assets/bad.html": "",
	} {
		write(t, filepath.Join(f.worktree, p), data)
	}
	head := commitAll(t, f.worktree, "Add preview inputs")
	for _, tc := range []struct {
		root, missing string
		want          []string
	}{
		{"start.html", "", []string{"index.html"}},
		{"web/app.html", "", []string{"web/app.js", "web/tile.png", "web/nested/index.html", "web/nested/logo.png"}},
		{"web/template.html", "", []string{"web/modern.js"}},
		{"web/bad.html", "outside.js", nil},
		{"design/screens/shop/page.html", "design/screens/icon.png", nil},
		{"design/mockups/screens/home.html", "", []string{"design/mockups/assets/demo.js", "third_party/font.woff2"}},
		{"design/mockups/screens/bad.html", "design/mockups/assets/bad.html", nil},
	} {
		objects := map[string]string{}
		files, err := c.previewFiles(t.Context(), head, []string{tc.root}, objects)
		if tc.missing != "" {
			if err == nil || AsCallError(err).GetPreviewPath() != tc.missing {
				t.Errorf("%s should refuse %s, got %v", tc.root, tc.missing, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.root, err)
			continue
		}
		for _, p := range tc.want {
			stale := map[string]bool{p: true}
			files.invalidate(stale)
			if objects[p] == "" || !stale[tc.root] {
				t.Errorf("%s lost %s: %v", tc.root, p, files)
			}
		}
	}
}

func TestPreviewStylesheetSpecifiers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	for p, data := range map[string]string{
		"web/shop.html":              `<link rel="stylesheet" href="css/shop.css"><img src="{x}.png">`,
		"web/css/shop.css":           `@import "tailwindcss/theme.css"; @import "@fontsource/x/400.css"; @import url("package/extra.css"); @import "local/theme.css"; @import "package"; body{background:url({icon}.png)}`,
		"web/css/local/theme.css":    `x{background:url(pic.png)}`,
		"web/css/package/index.html": `<script src="unused.js"></script>`,
		"web/css/local/pic.png":      "picture",
		"web/broken.html":            `<style>@import "./missing.css";</style>`,
		"web/explicit.html":          `<style>@import "missing.css";</style><link rel="stylesheet" href="missing.css">`,
		"web/other.html":             `<script src="../shared.js"></script>`, "shared.js": "",
		"web/escape.html": `<img src="../../outside.png">`,
	} {
		write(t, filepath.Join(f.worktree, p), data)
	}
	head := commitAll(t, f.worktree, "Describe stylesheet imports")
	objects, ok := c.importObjects(t.Context(), head, []string{"web/css/package"})
	if !ok || objects["web/css/package"] == "" {
		t.Fatal("missing source directory")
	}
	files, err := c.previewFiles(t.Context(), head, []string{"web/shop.html"}, objects)
	if err != nil {
		t.Errorf("package or template blocked the preview: %v", AsCallError(err))
	} else {
		stale := map[string]bool{"web/css/local/pic.png": true}
		files.invalidate(stale)
		if !stale["web/shop.html"] || len(objects) != 5 || !slices.Equal(files["web/css/shop.css"], []string{"web/css/local/theme.css"}) {
			t.Errorf("wrong local dependencies: %v, %v", files, objects)
		}
	}
	for page, ref := range map[string]string{"broken": "web/missing.css", "explicit": "web/missing.css", "other": "shared.js", "escape": "../../outside.png"} {
		kind := link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND
		if page == "other" || page == "escape" {
			kind = link.CallErrorKind_CALL_ERROR_KIND_OUTSIDE
		}
		_, err := c.previewFiles(t.Context(), head, []string{"web/" + page + ".html"}, map[string]string{})
		if got := AsCallError(err); err == nil || got.Kind != kind || got.PreviewPath != ref {
			t.Errorf("%s: %v", page, got)
		}
	}
}
