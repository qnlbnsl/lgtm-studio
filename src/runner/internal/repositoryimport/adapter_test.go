package repositoryimport

import (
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
		if p := task(plan); p.Blocked || len(p.Bindings) != 0 || len(plan.Questions) != 1 || plan.Questions[0].Reason != "unidentified" {
			t.Fatal(plan)
		}
	}
	if p := task(run(anchored("0/2", "a", "another"))); !p.Blocked || len(p.Bindings) != 0 {
		t.Fatal(p)
	}
	other := master("other", "src/Other.ts#Button", anchored("0", "a"))
	// When a selector was given for a shared definition, preserve it on replay.
	unique := anchored("0", "b").Anchors[0]
	root.Observations[0].Anchors = append(root.Observations[0].Anchors, unique)
	both := anchored("0/2", "a", "save")
	both.Anchors = append(both.Anchors, unique)
	if p := task(run(both, other)); p.Blocked || len(p.Bindings) != 1 || p.Bindings[0].Anchor != "mapping" {
		t.Fatal(p)
	}
	if p := task(run(page, other)); !p.Blocked || len(p.Bindings) != 0 {
		t.Fatal(p)
	}
	if p := task(run(anchored("0/2", "a", "save"), other)); p.Blocked || len(p.Bindings) != 1 {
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

func TestCaptureShapeIsAdvisory(t *testing.T) {
	req := &link.HttpExchange{ItemKey: "page", Capture: &link.UiPageScript{Route: "/"}, Inventory: []*link.ImportItem{
		master("save", button, occurrence("0", button)), screen("page"),
	}}
	plan, err := ResolveCapture(req, []byte(`{
		"spec":{"children":[{"occurrence":"0/0"},{"occurrence":"0/1"}]},
		"observations":[
			{"path":"0/0","tag":"button","shape":"same"},
			{"path":"0/1","tag":"button","shape":"same","source":"web/app.ts#Button@primary"}
		]
	}`))
	if err != nil || plan.Blocked || len(plan.Questions) != 1 || plan.Questions[0].Reason != "unidentified" ||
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
		if source, anchor, problem := a.match(r, nil); source != button || anchor != tokens("b").Anchors[0] || problem != "" {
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
