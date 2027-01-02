package repositoryimport

import (
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func evidenceToken(kind, letter string) string { return kind + ":" + strings.Repeat(letter, 64) }

func observedElement(path, tag string, tokens ...string) *link.ImportObservation {
	return &link.ImportObservation{Path: path, Tag: tag, Shape: "leaf", Anchors: tokens}
}

func planPage(t *testing.T, items ...*link.ImportItem) (*link.ImportPlan, *link.ImportTask) {
	t.Helper()
	p, err := Plan(&link.ImportInventory{Items: items})
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range p.Tasks {
		if task.Key == "page" {
			return p, task
		}
	}
	t.Fatal("no page")
	return nil, nil
}

// .btn, .btn.primary, .btn.sm: an element with exactly the evidence of one checked variant.
func TestCheckedComponentExactVariantNeedsNoAnswer(t *testing.T) {
	btn, primary, sm := evidenceToken("css", "a"), evidenceToken("css", "b"), evidenceToken("css", "c")
	items := []*link.ImportItem{
		master("default", "src/ui.ts#Button", observedElement("0", "button", btn)),
		master("primary", "src/ui.ts#Button@primary", observedElement("0", "button", btn, primary)),
		master("sm", "src/ui.ts#Button@sm", observedElement("0", "button", btn, sm)),
		master("primary-sm", "src/ui.ts#Button@primary-sm", observedElement("0", "button", btn, primary, sm)),
		screen("page", observedElement("0/0", "button", btn), observedElement("0/1", "button", btn, primary), observedElement("0/2", "button", btn, sm), observedElement("0/3", "button", btn, primary, sm)),
	}
	p, task := planPage(t, items...)
	if task.Blocked || len(task.Bindings) != 4 {
		t.Fatalf("blocked=%v linked=%d of 4, questions %v", task.Blocked, len(task.Bindings), p.Questions)
	}
	for i, binding := range task.Bindings {
		if binding.Key != items[i].Key {
			t.Fatal("wrong variant", binding)
		}
	}
}

// svg.icon is one rule for every glyph. The glyph itself decides which icon master it is.
func TestCheckedComponentIconShapeSelectsIconMaster(t *testing.T) {
	icon := func(path, glyph string) *link.ImportObservation {
		o := observedElement(path, "svg", evidenceToken("css", "a"))
		o.Shape = glyph
		return o
	}
	if _, task := planPage(t, master("plus", "src/lib.ts#Icon@plus", icon("0", "plus")), master("bell", "src/lib.ts#Icon@bell", icon("0", "bell")),
		screen("page", icon("0/0", "bell"))); task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Key != "bell" {
		t.Fatal("an exact icon was not linked to its own glyph", task)
	}
	if _, task := planPage(t, master("plus", "src/lib.ts#Icon@plus", icon("0", "plus")), screen("page", icon("0/0", "unlisted"))); task.Blocked {
		t.Fatal("one icon master blocks every screen with another icon", task)
	}
}

// SaveButton returns <Button>. React names Button as the owner of the host, so a plain Button is not a SaveButton.
func TestCheckedComponentWrapperDoesNotOwnItsInnerComponent(t *testing.T) {
	inner := []string{definitionAnchor("src/button.tsx#Button"), evidenceToken("component", "a"), evidenceToken("css", "b")}
	p, task := planPage(t, master("save", "src/save.tsx#SaveButton", observedElement("0", "button", inner...)), screen("page", observedElement("0/0", "button", inner...)))
	if len(task.Bindings) != 0 || !task.Blocked {
		t.Fatal("a Button was linked to SaveButton", task, p.Questions)
	}
	_, task = planPage(t, master("save", "src/save.tsx#SaveButton", observedElement("0", "button", inner...)),
		master("button", "src/button.tsx#Button", observedElement("0", "button", inner...)), screen("page", observedElement("0/0", "button", inner...)))
	if task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Key != "button" {
		t.Fatal("the real Button must win", task)
	}
}

// The true definition arrives later. The screen must be checked again.
func TestCheckedComponentWrongLinkIsRecheckedWhenDefinitionArrives(t *testing.T) {
	inner := []string{definitionAnchor("src/button.tsx#Button"), evidenceToken("component", "a")}
	o := observedElement("0/0", "button", inner...)
	page := CapturePlan{Observations: []*link.ImportObservation{o}, Script: &link.UiPageScript{Route: "/", Instances: []*link.UiInstance{{Path: "0/0", Key: "save"}}}}
	page.indexOccurrences(false)
	definition := CapturePlan{Observations: []*link.ImportObservation{observedElement("0", "button", inner...)}}
	definition.indexOccurrences(true)
	if !slices.ContainsFunc(definition.Defines, func(k string) bool { return slices.Contains(page.Watches, k) }) {
		t.Fatal("the linked screen does not watch its own evidence", definition.Defines, page.Watches)
	}
}

// A React control without evidence (server component, asChild, changed chunk) has the shape of a master that has evidence.
func TestCheckedComponentMissingReactEvidenceIsNotSilent(t *testing.T) {
	button := master("button", "src/button.tsx#Button", observedElement("0", "button", definitionAnchor("src/button.tsx#Button")))
	if p, task := planPage(t, button, screen("page", observedElement("0/0", "button"))); !task.Blocked {
		t.Fatal("a possible Button stays loose without an answer", p.Questions)
	}
	use := observedElement("0/0", "button", evidenceToken("component", "a"))
	use.Shape = "button with a label and icon"
	if p, task := planPage(t, button, screen("page", use)); !task.Blocked || len(task.Bindings) != 0 {
		t.Fatal("changed content hid the missing identity", p.Questions)
	}
}

// A card has other content on every screen.
func TestCheckedComponentContainerWithOtherContent(t *testing.T) {
	card, use := observedElement("0", "div", definitionAnchor("src/card.tsx#Card")), observedElement("0/0", "div", definitionAnchor("src/card.tsx#Card"))
	use.Shape, use.Hints = "two children", []string{"card"}
	if p, task := planPage(t, master("card", "src/card.tsx#Card", card), screen("page", use)); task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Anchor != "mapping" {
		t.Fatal("a mapped Card with other content blocks the screen", p.Questions)
	}
}

func TestGroupedRouteIdentity(t *testing.T) {
	const family = "apps/web/app/(shop)/[...slug]/Button.tsx#Button"
	owner := &link.ImportItem{Key: "button", Component: true, Declaration: &link.UiItem{
		SourcePath: "apps/web/app/(shop)/[...slug]/Button.tsx", Name: "Button",
	}, Observations: []*link.ImportObservation{observedElement("0", "button", definitionAnchor(family))}}
	use := observedElement("0/0", "button", definitionAnchor(family))
	if _, task := planPage(t, owner, screen("page", use)); task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Source != family {
		t.Fatal(task)
	}
	use.Anchors = []string{evidenceToken("component", "b")}
	if p, task := planPage(t, owner, screen("page", use)); !task.Blocked || len(task.Bindings) != 0 || p.Questions[0].Reason != "unanchored" {
		t.Fatal("unknown component evidence must require a decision", task)
	}
	for _, s := range []string{"/" + family, "../" + family, "app/../" + family, "./" + family} {
		if sourcePattern.MatchString(s) {
			t.Fatal(s)
		}
	}
}
