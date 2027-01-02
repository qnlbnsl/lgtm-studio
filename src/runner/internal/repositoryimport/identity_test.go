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

func TestDeclaredSourceOwnsItsRootAcrossWrappers(t *testing.T) {
	const plain, save, other = "ui.ts#Button", "ui.ts#SaveButton", "ui.ts#DeleteButton"
	b, s, d := definitionAnchor(plain), definitionAnchor(save), definitionAnchor(other)
	css := evidenceToken("css", "b")
	for _, tt := range []struct {
		name                   string
		buttonRoot, occurrence []string
		hint, want             string
	}{
		{"unrelated wrapper", []string{b, css}, []string{d, b, css}, "", "button"},
		{"captured through other wrapper", []string{d, b, css}, []string{b}, "", "button"},
		{"exact wrapper", []string{b, css}, []string{s, b, css}, "", "save"},
		{"two possible sources", []string{b, css}, []string{s, b, d, css}, "", ""},
		{"explicit outer", []string{b, css}, []string{s, b, d, css}, "save", "save"},
		{"explicit inner", []string{b, css}, []string{s, b, css}, "button", "button"},
		{"shared style without declared source", []string{b, css}, []string{d, css}, "button", ""},
		{"inner does not prove outer", []string{b, css}, []string{b, d, css}, "save", ""},
		{"indistinguishable roots", []string{s, b, css}, []string{b, s, css}, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			use := observedElement("0/1", "button", tt.occurrence...)
			if tt.hint != "" {
				use.Hints = []string{tt.hint}
			}
			p, task := planPage(t, master("button", plain, observedElement("0", "button", tt.buttonRoot...)), master("save", save, observedElement("0", "button", s, b, css)), screen("page", use))
			if tt.want == "" {
				if !task.Blocked || len(task.Bindings) != 0 {
					t.Fatal("unsafe placement", task)
				}
			} else if task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Key != tt.want || tt.hint != "" && task.Bindings[0].Anchor != "mapping" {
				t.Fatal(task, p.Questions)
			}
		})
	}
}

func TestWrapperDoesNotDecideBetweenButtonVariants(t *testing.T) {
	const family = "ui.ts#Button"
	b, s, d := definitionAnchor(family), definitionAnchor("ui.ts#SaveButton"), definitionAnchor("ui.ts#DeleteButton")
	blue, red := evidenceToken("css", "a"), evidenceToken("css", "b")
	index := newAnchorIndex()
	index.add(master("blue", family+"@blue", observedElement("0", "button", s, b, blue)))
	index.add(master("red", family+"@red", observedElement("0", "button", b, red)))
	if source, _, problem := index.match(observedElement("0/1", "button", b, d, blue), nil); problem != "" || source != family+"@blue" {
		t.Fatal(source, problem)
	}
	if source, _, problem := index.match(observedElement("0/1", "button", b, s), nil); problem == "" || source != "" {
		t.Fatal("wrapper chose a state", source)
	}
	if source, _, problem := index.match(observedElement("0/1", "button", b, s, red), []string{"blue"}); problem == "" || source != "" {
		t.Fatal("selector contradicted the checked state", source)
	}
}

func TestExactCompositionCannotChooseBetweenIdenticalVariants(t *testing.T) {
	const family = "ui.ts#Button"
	const wrapper = "ui.ts#Wrapper"
	b, w := definitionAnchor(family), definitionAnchor(wrapper)
	index := newAnchorIndex()
	index.add(master("plain", family, observedElement("0", "button", b)))
	index.add(master("active", family+"@active", observedElement("0", "button", b, w)))
	index.add(master("wrapper", wrapper, observedElement("0", "button", w)))
	if source, _, problem := index.match(observedElement("0/1", "button", b, w), nil); source != "" || problem != "ambiguous-anchor" {
		t.Fatal("the wrapper alone chose a button state", source, problem)
	}
}

func TestExactShellCarriesOnlyItsOwnPlainControls(t *testing.T) {
	const family = "ui.ts#Header"
	h, n := definitionAnchor(family), definitionAnchor("ui.ts#NavLink")
	owner := observedElement("0", "header", h)
	owner.Source = family
	catalog := CapturePlan{Observations: []*link.ImportObservation{owner, observedElement("0/0", "a")}, Script: &link.UiPageScript{Route: "/", Selector: "header"}}
	catalog.indexOccurrences(true)
	if len(catalog.Catalog) != 2 {
		t.Fatal("lost the reviewed link", catalog.Catalog)
	}
	for _, tt := range []struct {
		name string
		edit func(parent, child *link.ImportObservation)
	}{
		{"unchanged", nil},
		{"moved", func(_, child *link.ImportObservation) { child.Path = "0/1/2" }},
		{"new shape", func(_, child *link.ImportObservation) { child.Shape = "icon" }},
		{"changed evidence", func(_, child *link.ImportObservation) { child.Anchors = []string{evidenceToken("owner", "a")} }},
		{"mapped", func(parent, _ *link.ImportObservation) { parent.Shape = "changed"; parent.Hints = []string{"header"} }},
		{"new source", func(_, child *link.ImportObservation) { child.Anchors = []string{n} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent, child := observedElement("0/1", "header", h), observedElement("0/1/0", "a")
			if tt.edit != nil {
				tt.edit(parent, child)
			}
			got, err := plan(&link.ImportInventory{Items: []*link.ImportItem{
				master("header", family, catalog.Catalog...), master("nav", "ui.ts#NavLink", observedElement("0", "a", n)),
				{Key: "page", Script: &link.UiPageScript{Route: "/"}, Observations: []*link.ImportObservation{parent, child}},
			}}, true)
			if err != nil {
				t.Fatal(err)
			}
			if (len(got.Questions) > 0) != (tt.edit != nil) {
				t.Fatal(got)
			}
		})
	}
}

func TestSingleCheckedVariantRequiresItsStylesWhenObserved(t *testing.T) {
	const family = "ui.ts#Button"
	b := definitionAnchor(family)
	base, primary, danger, wide := evidenceToken("css", "a"), evidenceToken("css", "b"), evidenceToken("css", "c"), evidenceToken("css", "d")
	checked := master("primary", family+"@primary", observedElement("0", "button", b, base, primary))
	for _, tt := range []struct {
		name    string
		tokens  []string
		blocked bool
	}{
		{"replaced style", []string{b, base, danger}, true},
		{"missing style", []string{b, base}, true},
		{"extra local style", []string{b, base, primary, wide}, false},
		{"no style evidence", []string{b}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p, task := planPage(t, checked, screen("page", observedElement("0/0", "button", tt.tokens...)))
			if tt.blocked {
				if !task.Blocked || len(task.Bindings) != 0 || len(p.Questions) != 1 || p.Questions[0].Reason != "ambiguous-anchor" {
					t.Fatal(task, p.Questions)
				}
			} else if task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Key != "primary" {
				t.Fatal(task, p.Questions)
			}
		})
	}
}

func TestCardAnswerChangesOnlyForRelevantDefinitions(t *testing.T) {
	const card, stat = "ui.ts#Card", "ui.ts#StatCard"
	c, s, css := definitionAnchor(card), definitionAnchor(stat), evidenceToken("css", "a")
	checked := master("card", card, observedElement("0", "div", c, css))
	wrapper := master("stat", stat, observedElement("0", "div", s, c, css))
	use := observedElement("0/0", "div", c, css)
	use.Shape = "custom"
	page := screen("page", use)
	page.Script = &link.UiPageScript{Route: "/"}
	p, task := planPage(t, checked, page)
	if !task.Blocked || len(p.Questions) != 1 || p.Questions[0].Reason != "incompatible-structure" {
		t.Fatal(task, p.Questions)
	}
	page.Script.NonComponents = []*link.UiNonComponent{{Path: use.Path, Question: p.Questions[0].Id, Reason: "The card has a custom body."}}
	if p, task := planPage(t, checked, page); task.Blocked {
		t.Fatal(p.Questions)
	}
	if p, task := planPage(t, checked, wrapper, page); task.Blocked {
		t.Error("a wrapper invalidated the answer", p.Questions)
	}
	other := master("compact", card+"@compact", observedElement("0", "div", c))
	if p, task := planPage(t, checked, other, page); !task.Blocked || !slices.ContainsFunc(p.Questions, func(q *link.ImportQuestion) bool { return q.Reason == "stale-answer" }) {
		t.Fatal("a new state reused the answer", p.Questions)
	}
}
