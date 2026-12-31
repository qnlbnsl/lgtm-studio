package checkout

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSetupKeepsOnlyIndependentComponentsFromSharedSource(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	src := `export function Composer({name}: {name:string}) { return <label>{name}</label> }
function compose() { return <Composer name="Label"/> }
export const Thread = () => <section>{compose()}</section>
export function Avatar() { return <p title="Composer">Thread</p> }`
	screens := []string{"composer.html", "thread.html", "avatar.html"}
	for _, name := range screens {
		write(t, filepath.Join(f.worktree, name), "<p>Preview</p>")
	}
	write(t, filepath.Join(f.worktree, "avatar.html"), `<link rel="stylesheet" href="theme.css">`)
	write(t, filepath.Join(f.worktree, "theme.css"), "body{color:blue}")
	write(t, filepath.Join(f.worktree, guideFile), "Guide")
	write(t, filepath.Join(f.worktree, "ui.tsx"), src)
	base := commitAll(t, f.worktree, "Record shared components")
	_, err := c.CommitSetup(t.Context(), &link.CommitSetup{
		Head: base, Summary: "Components", ImportBranch: "lead", RequireGuide: true,
		Screens: screens, AssetPaths: []string{"ui.tsx"},
		AssetIndex: []byte(`{"version":1,"mockups":{
          "screens":[{"id":"composer","path":"composer.html"},{"id":"thread","path":"thread.html"},{"id":"avatar","path":"avatar.html"}],
          "components":[{"id":"composer","source_path":"ui.tsx","name":"Composer","screen_ids":["composer"]},{"id":"thread","source_path":"ui.tsx","name":"Thread","screen_ids":["thread"]},{"id":"avatar","source_path":"ui.tsx","name":"Avatar","screen_ids":["avatar"]}]
        }}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := c.SetupInventory(t.Context())
	if err != nil || !slices.Equal(before.GetScreens(), screens) {
		t.Fatal(err, before)
	}
	write(t, filepath.Join(f.worktree, "ui.tsx"), strings.ReplaceAll(src, "label", "strong"))
	commitAll(t, f.worktree, "Change only Composer")
	write(t, filepath.Join(f.worktree, "ui.tsx"), "uncommitted")
	got, err := c.SetupInventory(t.Context())
	var index portableAssets
	if err != nil || got.Invalid || !slices.Equal(got.Screens, screens[2:]) ||
		json.Unmarshal(got.AssetIndex, &index) != nil || len(index.Mockups.GetComponents()) != 1 ||
		index.Mockups.Components[0].GetName() != "Avatar" || !slices.Contains(got.OutstandingParts, "interface") {
		t.Fatalf("expected only the independent avatar to survive, got %v %v", got, err)
	}
	write(t, filepath.Join(f.worktree, "ui.tsx"), strings.ReplaceAll(src, "label", "strong"))
	first := got.StaleAssets
	write(t, filepath.Join(f.worktree, "ui.tsx"), strings.Replace(src, "title=", "class=", 1))
	commitAll(t, f.worktree, "Change only Avatar")
	got, err = c.SetupInventory(t.Context())
	if err != nil || got.Invalid || !slices.Equal(got.Screens, screens[:2]) || first == got.StaleAssets {
		t.Fatalf("a different edit was treated as the previous stale setup: %v %v", got, err)
	}
	write(t, filepath.Join(f.worktree, "ui.tsx"), strings.ReplaceAll(src, "label", "strong"))
	write(t, filepath.Join(f.worktree, "theme.css"), "body{color:red}")
	commitAll(t, f.worktree, "Change an independent screen dependency")
	got, err = c.SetupInventory(t.Context())
	if err != nil || got.Invalid || len(got.Screens) != 0 {
		t.Fatalf("a stale stylesheet survived the source comparison: %v %v", got, err)
	}
}

func TestSetupRejectsIndirectComponentCycle(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	write(t, filepath.Join(f.worktree, "toolbar.tsx"), `import {Composer} from "./ui"; export function Toolbar(){return <Composer/>}`)
	write(t, filepath.Join(f.worktree, guideFile), "Guide")
	write(t, filepath.Join(f.worktree, "avatar.html"), "Avatar")
	src := `import {Toolbar} from "./toolbar"; export function Composer(){return "old"} export function Avatar(){return <Toolbar/>}`
	write(t, filepath.Join(f.worktree, "ui.tsx"), src)
	base := commitAll(t, f.worktree, "A shared module")
	_, err := c.CommitSetup(t.Context(), &link.CommitSetup{Head: base, Summary: "Components", ImportBranch: "lead", RequireGuide: true, Screens: []string{"avatar.html"}, AssetPaths: []string{"ui.tsx"},
		AssetIndex: []byte(`{"version":1,"mockups":{"screens":[{"id":"avatar","path":"avatar.html"}],"components":[{"id":"composer","source_path":"ui.tsx","name":"Composer"},{"id":"avatar","source_path":"ui.tsx","name":"Avatar","screen_ids":["avatar"]}]}}`)})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.worktree, "ui.tsx"), strings.Replace(src, "old", "new", 1))
	head := commitAll(t, f.worktree, "Change Composer")
	got, err := c.SetupAt(t.Context(), head)
	if err != nil || got.Invalid || len(got.Screens) != 0 {
		t.Fatalf("indirect cycle kept Avatar: %v %v", got, err)
	}
}
