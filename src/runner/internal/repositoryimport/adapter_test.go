package repositoryimport

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func anchored(path, token string, hints ...string) *link.ImportObservation {
	o := occurrence(path, "", hints...)
	if token != "" {
		o.Anchors = []string{"css:" + strings.Repeat(token, 64)}
	}
	return o
}

func TestAdapterGroundsStylesInCheckedDefinitions(t *testing.T) {
	root := master("save", button, anchored("0", "a"))
	run := func(obs *link.ImportObservation, others ...*link.ImportItem) *link.ImportPlan {
		t.Helper()
		items := append([]*link.ImportItem{screen("page", obs), root}, others...)
		p, err := Plan(&link.ImportInventory{Items: items})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	task := func(p *link.ImportPlan) *link.ImportTask {
		for _, task := range p.Tasks {
			if task.Key == "page" {
				return task
			}
		}
		t.Fatal("page not planned")
		return nil
	}
	page := anchored("0/2", "a")
	planned := task(run(page))
	if planned.Blocked || len(planned.Bindings) != 1 {
		t.Fatal(planned)
	}
	binding := planned.Bindings[0]
	if binding.Key != "save" || binding.Source != button || binding.Anchor != page.Anchors[0] || page.Source != "" {
		t.Fatal(binding, page)
	}
	hinted := task(run(anchored("0/2", "a", "save")))
	if !proto.Equal(planned, hinted) {
		t.Fatal(hinted)
	}
	for _, o := range []*link.ImportObservation{anchored("0/2", "b"), anchored("0/2", "")} {
		plan := run(o)
		if p := task(plan); !p.Blocked || len(p.Bindings) != 0 || len(plan.Questions) != 1 || plan.Questions[0].Reason != "unanchored" {
			t.Fatal(plan)
		}
	}
	if p := task(run(anchored("0/2", "a", "another"))); !p.Blocked || len(p.Bindings) != 0 {
		t.Fatal(p)
	}
	other := master("other", "src/Other.ts#Button", anchored("0", "a"))
	// An exact token set resolves shared styles without a selector.
	unique := anchored("0", "b").Anchors[0]
	root.Observations[0].Anchors = append(root.Observations[0].Anchors, unique)
	both := anchored("0/2", "a", "save")
	both.Anchors = append(both.Anchors, unique)
	if p := task(run(both, other)); p.Blocked || len(p.Bindings) != 1 || !strings.HasPrefix(p.Bindings[0].Anchor, "set:") {
		t.Fatal(p)
	}
	if p := task(run(page, other)); p.Blocked || len(p.Bindings) != 1 || p.Bindings[0].Key != "other" {
		t.Fatal(p)
	}
	if p := task(run(anchored("0/2", "a", "save"), other)); !p.Blocked || len(p.Bindings) != 0 {
		t.Fatal(p)
	}
}

func TestAdapterExactMappingNeedsCheckedShapeAndSource(t *testing.T) {
	for _, root := range []*link.ImportItem{master("save", button), master("save", "", anchored("0", "")), master("save", button, anchored("0", ""))} {
		o := anchored("0/1", "", "save")
		p, err := Plan(&link.ImportInventory{Items: []*link.ImportItem{root, screen("page", o)}})
		if err != nil {
			t.Fatal(err)
		}
		want := root.Source != "" && len(root.Observations) > 0
		for _, task := range p.Tasks {
			if task.Key == "page" && ((len(task.Bindings) == 1) != want || task.Blocked == want) {
				t.Fatal(root, task)
			}
		}
	}
}

func TestCaptureRequiresAnAnswerForTheButtonWithoutEvidence(t *testing.T) {
	req := &link.HttpExchange{ItemKey: "page", Capture: &link.UiPageScript{Route: "/"}, Inventory: []*link.ImportItem{
		master("save", button, anchored("0", "a")), screen("page"),
	}}
	plan, err := ResolveCapture(req, []byte(`{
		"spec":{"children":[{"occurrence":"0/0"},{"occurrence":"0/1"}]},
		"observations":[
			{"path":"0/0","tag":"button","shape":"same"},
			{"path":"0/1","tag":"button","shape":"same","source":"web/app.ts#Button@primary"}
		]
	}`))
	if err != nil || !plan.Blocked || len(plan.Questions) != 1 || plan.Questions[0].Reason != "unanchored" ||
		len(plan.Script.Instances) != 1 || plan.Script.Instances[0].Path != "0/1" || plan.Script.Instances[0].Key != "save" {
		t.Fatal(plan, err)
	}
}

func TestVariantMustOwnAllSharedAnchors(t *testing.T) {
	a := newAnchorIndex()
	tokens := func(letters ...string) *link.ImportObservation {
		o := anchored("0", "")
		for _, letter := range letters {
			o.Anchors = append(o.Anchors, anchored("0", letter).Anchors[0])
		}
		return o
	}
	a.add(master("save", button, tokens("a", "b")))
	a.add(master("cancel", "web/app.ts#Button@secondary", tokens("a", "c", "d")))
	a.add(master("extra", "web/app.ts#Button@extra", tokens("d")))
	for _, r := range []*link.ImportObservation{tokens("a", "b"), tokens("b", "a"), tokens("a", "b", "f")} {
		if source, anchor, problem := a.match(r, nil); source != button || !slices.Contains(r.Anchors, anchor) || problem != "" {
			t.Errorf("unique variant was lost: %q %q %q", source, anchor, problem)
		}
	}
	for _, r := range []*link.ImportObservation{tokens("a"), tokens("a", "b", "c"), tokens("b", "d"), tokens("d", "b"), tokens("a", "c"), tokens("b")} {
		if _, _, problem := a.match(r, nil); problem != "ambiguous-anchor" {
			t.Errorf("conflicting evidence: %v returned %q", r, problem)
		}
	}

	// A selector may explain missing evidence. Keep it for future captures.
	if _, anchor, problem := a.match(tokens("b"), []string{"save"}); anchor != "mapping" || problem != "" {
		t.Fatal("a missing base class requires a replayable selector", anchor, problem)
	}
}

func TestOnlyCheckedVariantNeedsDistinguishingClass(t *testing.T) {
	root := anchored("0", "a")
	variant := anchored("0", "b").Anchors[0]
	root.Anchors = append(root.Anchors, variant)
	checked := master("save", button, root)
	idx := newAnchorIndex()
	idx.add(checked)
	plain := anchored("0/1", "a")
	if _, _, problem := idx.match(plain, nil); problem != "ambiguous-anchor" {
		t.Errorf("missing variant evidence returned %q", problem)
	}
	if source, anchor, problem := idx.match(plain, []string{"save"}); source != button || anchor != "mapping" || problem != "" {
		t.Errorf("selector required for replay: %q %q %q", source, anchor, problem)
	}
	styled := proto.CloneOf(plain)
	styled.Anchors = append(styled.Anchors, variant, anchored("0", "c").Anchors[0])
	if source, _, problem := idx.match(styled, nil); source != button || problem != "" {
		t.Errorf("an additional style must remain an override: %q %q", source, problem)
	}
	plain.Source = button
	plan, err := Plan(&link.ImportInventory{Items: []*link.ImportItem{checked, screen("page", plain)}})
	if err != nil || len(plan.Questions) > 0 || len(plan.Tasks[1].Bindings) != 1 || plan.Tasks[1].Bindings[0].Key != "save" {
		t.Fatal("an exact source still binds after a style change", plan, err)
	}
}

func TestCaptureNonComponentRequiresCurrentEvidence(t *testing.T) {
	root := master("save", button, occurrence("0", button))
	req := &link.HttpExchange{ItemKey: "page", Capture: &link.UiPageScript{Route: "/"}, Inventory: []*link.ImportItem{root, screen("page")}}
	req.Inventory[1].Declaration = &link.UiItem{SourcePath: "src/Form.tsx", Route: "/", State: "input"}
	raw := []byte(`{"spec":{"children":[{"occurrence":"0/0"}]},"observations":[{"path":"0/0","tag":"button","shape":"same"}]}`)
	plan, err := ResolveCapture(req, raw)
	if err != nil || !plan.Blocked || len(plan.Questions) != 1 || !strings.Contains(plan.Explanation, plan.Questions[0].Id) || !strings.Contains(plan.Explanation, "0/0") {
		t.Fatal("unresolved match was hidden", plan, err)
	}
	decline := &link.UiNonComponent{Path: "0/0", Question: plan.Questions[0].Id, Reason: "This native button is declared directly in the form."}
	req.Capture.NonComponents = []*link.UiNonComponent{decline}
	plan, err = ResolveCapture(req, raw)
	if err != nil || plan.Blocked || len(plan.Questions) != 0 || len(plan.Script.Instances) != 0 || !proto.Equal(ReplayHints(plan.Script), req.Capture) {
		t.Fatal("the explicit answer was lost", plan, err)
	}
	page := screen("page", plan.Observations...)
	page.Script = plan.Script
	page.Declaration = req.Inventory[1].Declaration
	inv := &link.ImportInventory{Items: []*link.ImportItem{root, page}}
	data, err := proto.Marshal(inv)
	if err != nil || !bounded(data) {
		t.Fatal("planning rejected a saved answer", err)
	}
	if p, err := Plan(inv); err != nil || len(p.GetQuestions()) != 0 {
		t.Fatal("planning lost a saved answer", p, err)
	}
	req.Capture.Clicks = []string{"#another-state"}
	if plan, err = ResolveCapture(req, raw); err != nil || !plan.Blocked {
		t.Fatal("a different capture reused an answer", plan, err)
	}
	req.Capture.Clicks = nil
	req.Inventory = append(req.Inventory, master("second", "src/Other.ts#Button", occurrence("0", "")))
	if plan, err = ResolveCapture(req, raw); err != nil || plan.Blocked {
		t.Fatal("unrelated button invalidated a plain answer", plan, err)
	}
	changed := []byte(strings.Replace(string(raw), `"shape":"same"`, `"shape":"changed"`, 1))
	if plan, err = ResolveCapture(req, changed); err != nil || !plan.Blocked {
		t.Fatal("a changed shape reused the old answer", plan, err)
	}
	for _, q := range plan.Questions {
		if q.Reason == "unanchored" {
			req.Capture.NonComponents = append(req.Capture.NonComponents, &link.UiNonComponent{Path: "0/0", Question: q.Id, Reason: "Still native."})
		}
	}
	if plan, err = ResolveCapture(req, changed); err != nil || !plan.Blocked || len(plan.Questions) != 1 || plan.Questions[0].Reason != "stale-answer" {
		t.Fatal("the current answer hid guidance about a stale answer", plan, err)
	}
	req.Capture.NonComponents = req.Capture.NonComponents[:1]
	req.Inventory = req.Inventory[:2]
	if plan, err = ResolveCapture(req, []byte(strings.Replace(string(raw), `"shape":"same"`, `"shape":"same","source":"web/app.ts#Button@primary"`, 1))); err != nil || len(plan.Script.Instances) != 1 || !plan.Blocked || plan.Questions[0].Reason != "stale-answer" {
		t.Fatal("an answer hid positive evidence", plan, err)
	}
	decline.Reason = "  "
	if ValidScript(false, req.Capture) {
		t.Fatal("accepted a blank answer")
	}
}

func TestLateUnanchoredDefinitionRechecksLooseControls(t *testing.T) {
	definition := CapturePlan{Observations: []*link.ImportObservation{occurrence("0", button)}}
	page := CapturePlan{Observations: []*link.ImportObservation{occurrence("0/1", "")}}
	definition.indexOccurrences(true)
	page.indexOccurrences(false)
	if len(page.Watches) != 1 || !slices.Contains(definition.Defines, page.Watches[0]) {
		t.Fatal(definition.Defines, page.Watches)
	}
}

func TestMappedButtonCanChangeShapeWithSharedSource(t *testing.T) {
	index := newAnchorIndex()
	index.add(master("save", button, anchored("0", "a")))
	obs := anchored("0/1", "a")
	obs.Shape = "another icon"
	if src, anchor, problem := index.match(obs, []string{"save"}); src != button || anchor != "mapping" || problem != "" {
		t.Fatal(src, anchor, problem)
	}
	obs.Anchors = nil
	if _, _, problem := index.match(obs, []string{"save"}); problem != "incompatible-structure" {
		t.Fatal("unverified shape mismatch", problem)
	}
}

func TestNestedCheckedIconSwapKeepsButton(t *testing.T) {
	icon := func(path, source string) *link.ImportObservation {
		return &link.ImportObservation{Path: path, Tag: "svg", Shape: source, Source: source}
	}
	const a, b = "icons.ts#Square", "icons.ts#Triangle"
	page := screen("page", occurrence("0/0", button), icon("0/0/0", b))
	inv := &link.ImportInventory{Items: []*link.ImportItem{
		master("square", a, icon("0", a)), master("triangle", b, icon("0", b)),
		master("button", button, occurrence("0", button), icon("0/0", a)), page,
	}}
	if p, err := Plan(inv); err != nil || len(p.Questions) != 0 || len(p.Tasks[3].Bindings) != 2 || p.Tasks[3].Bindings[1].Key != "triangle" {
		t.Fatal(p, err)
	}
	page.Observations[1].Atomic, page.Observations[1].Clipped = true, true
	if p, err := Plan(inv); err != nil || len(p.Questions) != 0 || len(p.Tasks[3].Bindings) != 2 {
		t.Fatal("clipped icon must remain nested", p, err)
	}
	page.Observations[1].Path = "0/0/1"
	if p, err := Plan(inv); err != nil || len(p.Questions) == 0 || p.Questions[0].Reason != "nested-source" {
		t.Fatal("an icon moved to an unknown slot", p, err)
	}
}

func TestGroupedPlainControls(t *testing.T) {
	root := master("save", button, occurrence("0", button))
	page := screen("form")
	page.Script = &link.UiPageScript{Route: "/"}
	for i := range 4096 {
		page.Observations = append(page.Observations, occurrence(fmt.Sprintf("0/%d", i), ""))
	}
	inv := &link.ImportInventory{Items: []*link.ImportItem{root, page}}
	p, err := Plan(inv)
	if err != nil || len(p.GetQuestions()) != 1 || len(p.Questions[0].Occurrences) != 4096 {
		t.Fatal("missing grouped decision", len(p.GetQuestions()), err)
	}
	page.Script.NonComponents = []*link.UiNonComponent{{Path: "*", Question: p.Questions[0].Id, Reason: "The table emits native controls for all rows."}}
	p, err = Plan(inv)
	if err != nil || len(p.GetQuestions()) != 0 {
		t.Fatal("group answer lost", len(p.GetQuestions()), err)
	}
	page.Observations = page.Observations[1:]
	p, err = Plan(inv)
	if err != nil || len(p.GetQuestions()) == 0 {
		t.Fatal("a different set of controls accepted the old answer", err)
	}
}

func TestPlainControlInsideCheckedCard(t *testing.T) {
	const card = "src/Card.ts#Card"
	p, err := Plan(&link.ImportInventory{Items: []*link.ImportItem{
		master("save", button, occurrence("0", button)),
		master("card", card, &link.ImportObservation{Tag: "section", Path: "0", Shape: "card", Source: card}),
		screen("page", &link.ImportObservation{Tag: "section", Path: "0/1", Shape: "card", Source: card}, occurrence("0/1/0", "")),
	}})
	if err != nil || len(p.GetQuestions()) != 1 || !p.Tasks[1].Blocked || p.Questions[0].Reason != "unanchored" || p.Questions[0].Occurrences[0].Path != "0/1/0" {
		t.Fatal("the card hid a button without evidence", p, err)
	}
}

func TestUnlinkedIconCannotChangeInsideButton(t *testing.T) {
	catalog := CapturePlan{Observations: []*link.ImportObservation{
		occurrence("0", button), {Tag: "svg", Path: "0/0", Shape: "delete"},
	}}
	catalog.indexOccurrences(true)
	icon := &link.ImportObservation{Tag: "svg", Path: "0/0/0", Shape: "delete"}
	inv := &link.ImportInventory{Items: []*link.ImportItem{
		master("save", button, catalog.Catalog...), screen("page", occurrence("0/0", button), icon),
	}}
	p, err := Plan(inv)
	if err != nil || p.Tasks[1].Blocked {
		t.Fatal("unchanged icon failed", p, err)
	}
	icon.Atomic, icon.Clipped = true, true
	p, err = Plan(inv)
	if err != nil || p.Tasks[1].Blocked {
		t.Fatal("the enclosing control still measures the clipped icon", p, err)
	}
	icon.Shape = "edit"
	p, err = Plan(inv)
	if err != nil || !p.Tasks[1].Blocked {
		t.Fatal("a changed inline icon reused the wrong geometry", p, err)
	}
}
