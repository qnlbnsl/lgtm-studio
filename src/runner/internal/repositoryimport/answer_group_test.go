package repositoryimport

import (
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A single reply maps one control and explains its identical native sibling.
func TestMapAndExplainSiblingsTogether(t *testing.T) {
	root := master("save", button, occurrence("0", button))
	req := &link.HttpExchange{ItemKey: "page", Capture: &link.UiPageScript{Route: "/"}, Inventory: []*link.ImportItem{root, screen("page")}}
	req.Inventory[1].Declaration = &link.UiItem{SourcePath: "src/Form.tsx", Route: "/", State: "input"}
	raw := `{"spec":{"children":[{"occurrence":"0/0"},{"occurrence":"0/1"}]},"observations":[{"path":"0/0","tag":"button","shape":"same"},{"path":"0/1","tag":"button","shape":"same"}]}`
	plan, err := ResolveCapture(req, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Blocked || len(plan.Questions) != 1 || len(plan.Questions[0].Occurrences) != 2 {
		t.Fatal("missing group", plan)
	}
	req.Capture.Instances = []*link.UiInstance{{Selector: "#save", Key: "save"}}
	req.Capture.NonComponents = []*link.UiNonComponent{{Path: "0/0", Question: plan.Questions[0].Id, Reason: "Native button declared in the form."}}
	hinted := `{"spec":{"children":[{"occurrence":"0/0"},{"occurrence":"0/1"}]},"matches":{"0/1":[0]},"observations":[{"path":"0/0","tag":"button","shape":"same"},{"path":"0/1","tag":"button","shape":"same","hints":["save"]}]}`
	plan, err = ResolveCapture(req, []byte(hinted))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Blocked || len(plan.Script.Instances) != 1 || plan.Script.Instances[0].Path != "0/1" {
		t.Fatal("both correct answers refused: ", plan.Explanation)
	}
}

func TestExplainAndAnswerUncertainMatches(t *testing.T) {
	for _, reason := range []string{"ambiguous-anchor", "incompatible-structure"} {
		t.Run(reason, func(t *testing.T) {
			first := master("first", button, anchored("0", "a"))
			req := &link.HttpExchange{ItemKey: "page", Capture: &link.UiPageScript{Route: "/"}, Inventory: []*link.ImportItem{first, screen("page")}}
			if reason == "ambiguous-anchor" {
				req.Inventory = append(req.Inventory, master("second", "src/Other.tsx#Button", anchored("0", "a")))
			} else {
				first.Observations[0].Shape = "different"
			}
			raw := []byte(`{"spec":{"children":[{"occurrence":"0/0"}]},"observations":[{"path":"0/0","tag":"button","shape":"same","anchors":["` + evidenceToken("css", "a") + `"]}]}`)
			plan, err := ResolveCapture(req, raw)
			if err != nil || !plan.Blocked || len(plan.Questions) != 1 || plan.Questions[0].Reason != reason || !strings.Contains(plan.Explanation, "Path 0/0") || !strings.Contains(plan.Explanation, plan.Questions[0].Id) {
				t.Fatal(err, plan)
			}
			req.Capture.NonComponents = []*link.UiNonComponent{{Path: "0/0", Question: plan.Questions[0].Id, Reason: "This form declares its own native control."}}
			plan, err = ResolveCapture(req, raw)
			if err != nil || plan.Blocked || len(plan.Script.Instances) != 0 {
				t.Fatal(err, plan)
			}
			req.Inventory = append(req.Inventory, master("third", "src/Third.tsx#Button", anchored("0", "a")))
			plan, err = ResolveCapture(req, raw)
			if err != nil || !plan.Blocked {
				t.Fatal("new evidence reused the prior answer", plan, err)
			}
		})
	}
}

func TestContainerMappingKeepsChildDecisionAcrossCatalogChanges(t *testing.T) {
	card := master("card", "src/card.ts#Card", observedElement("0", "div", definitionAnchor("src/card.ts#Card")))
	action := master("action", button, occurrence("0", button))
	outer := observedElement("0/1", "div", card.Observations[0].Anchors...)
	outer.Shape = "custom"
	inner := observedElement("0/1/0", "button")
	inner.Shape = "with-icon"
	page := screen("page", outer, inner)
	page.Script = &link.UiPageScript{Route: "/"}
	p, task := planPage(t, card, action, page)
	if !task.Blocked || len(p.Questions) != 2 {
		t.Fatal(p)
	}
	for _, q := range p.Questions {
		page.Script.NonComponents = append(page.Script.NonComponents, &link.UiNonComponent{Question: q.Id, Path: q.Occurrences[0].Path, Reason: "Declared here"})
	}
	toolbar := master("toolbar", "src/tools.ts#Toolbar", observedElement("0", "div", definitionAnchor("src/tools.ts#Toolbar")))
	if p, task = planPage(t, page, toolbar, card, action); task.Blocked {
		t.Fatal("unrelated div invalidated answers", p)
	}
	page.Script.NonComponents = slices.DeleteFunc(page.Script.NonComponents, func(a *link.UiNonComponent) bool { return a.Path == outer.Path })
	outer.Hints = []string{"card"}
	if p, task = planPage(t, action, card, page); task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Key != "card" {
		t.Fatal("mapping lost the inner answer", p)
	}
}

func TestNestedSourceAnswerPreservesIndependentChildren(t *testing.T) {
	const family = "src/card.ts#Card"
	for _, mapped := range []bool{true, false} {
		root := observedElement("0", "div", definitionAnchor(family))
		outer := observedElement("0/1", "div", definitionAnchor(family))
		if mapped {
			outer.Hints = []string{"card"}
			outer.Shape = "custom"
		}
		card := master("card", family, root)
		action := master("action", button, occurrence("0", button))
		page := screen("page", outer, occurrence("0/1/0", button))
		page.Script = &link.UiPageScript{Route: "/"}
		p, task := planPage(t, card, action, page)
		if !task.Blocked || len(p.Questions) != 1 || p.Questions[0].Reason != "nested-source" {
			t.Fatal(p)
		}
		page.Script.NonComponents = []*link.UiNonComponent{{Question: p.Questions[0].Id, Path: outer.Path, Reason: "Custom body"}}
		for range 2 {
			p, task = planPage(t, card, action, page)
			if task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Key != "action" || len(task.Requires) != 1 || task.Requires[0] != "action" {
				t.Fatal("lost independent child", mapped, p)
			}
			outer.Hints = nil
		}
		outer.Source = family
		if p, task = planPage(t, card, action, page); !task.Blocked {
			t.Fatal("explicit source silently suppressed", p)
		}
	}
}

func TestNamedWrapperCanOnlyAskAcrossTags(t *testing.T) {
	const family = "src/Button.tsx#Button"
	weak := declaredTokens(family)[1]
	owner := master("button", family, observedElement("0", "button", weak))
	for _, tag := range []string{"a", "button", "span"} {
		use := observedElement("0/1", tag, weak)
		p, task := planPage(t, owner, screen("page", use))
		if !task.Blocked || len(task.Bindings) != 0 || len(p.Questions) != 1 || p.Questions[0].Reason != "unanchored" {
			t.Fatal(tag, p)
		}
	}
}
