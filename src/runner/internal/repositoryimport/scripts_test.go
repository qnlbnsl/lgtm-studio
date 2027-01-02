package repositoryimport

import (
	"crypto/sha256"
	"slices"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestAutomaticScripts(t *testing.T) {
	page := screen("home", occurrence("0/2", button), occurrence("0/1", button))
	page.Observations[1].Clipped = true
	page.Declaration = &link.UiItem{Key: "home", Route: "/home", State: "default"}
	buy := master("buy", "")
	buy.Declaration = &link.UiItem{Key: "buy", SourcePath: "web/app.ts", Name: "Button", State: "Primary"}
	inv := &link.ImportInventory{Items: []*link.ImportItem{page, buy}}
	copy := proto.CloneOf(inv)
	plan, err := Plan(inv)
	if err != nil || len(plan.GetTasks()) != 2 || plan.Tasks[0].Key != "buy" || len(plan.Questions) != 0 {
		t.Fatal(plan, err)
	}
	script := plan.Tasks[0].Script
	if script.GetSelector() != `body > :nth-child(3)[data-lgtm-source="web/app.ts#Button@primary"]` || script.GetRoute() != "/home" || !ValidScript(true, script) {
		t.Fatal(script)
	}
	if !proto.Equal(inv, copy) {
		t.Fatal("planning modified the caller's inventory")
	}
	slices.Reverse(inv.Items)
	slices.Reverse(page.Observations)
	if again, err := Plan(inv); err != nil || !proto.Equal(plan, again) {
		t.Fatal(again, err)
	}
	page.Script = &link.UiPageScript{Route: "/start", Clicks: []string{"#home"}, Instances: []*link.UiInstance{{Selector: "button", Path: "0/2", Key: "buy", Shape: "same", Source: button, Anchor: "mapping", Overrides: []*link.UiText{{Property: "Title", Value: "Save"}}}}}
	buy.Script = script
	raw, err := proto.Marshal(inv)
	if err != nil || !bounded(raw) {
		t.Fatal(err)
	}
	replay, err := Plan(inv)
	if err != nil {
		t.Fatal(err)
	}
	input := replay.Tasks[1].Script
	if input.GetRoute() != "/start" || !slices.Equal(input.Clicks, page.Script.Clicks) || len(input.Instances) != 1 || input.Instances[0].Path != "" || input.Instances[0].Selector != "button" || len(input.Instances[0].Overrides) != 1 || !ValidScript(false, input) {
		t.Fatal(input)
	}
}

func TestAutomaticQuestionGroupsAcrossChunks(t *testing.T) {
	var id string
	for _, key := range []string{"a", "b"} {
		inv := &link.ImportInventory{Chunk: true, Items: []*link.ImportItem{screen(key, anchored("0/1", "a"))}}
		p, err := Plan(inv)
		if err != nil || len(p.GetQuestions()) != 1 || p.Questions[0].Occurrences[0].Item != key || p.Tasks[0].Blocked {
			t.Fatal(p, err)
		}
		if id != "" && p.Questions[0].Id != id {
			t.Fatal("a chunk changed the question id")
		}
		id = p.Questions[0].Id
	}
	whole := &link.ImportInventory{Items: []*link.ImportItem{screen("a", anchored("0/1", "a")), screen("b", anchored("0/2", "a")), screen("c", anchored("0/2", "b"))}}
	p, err := Plan(whole)
	if err != nil || len(p.GetQuestions()) != 1 || p.Questions[0].Id != id || len(p.Questions[0].Occurrences) != 2 || !p.Tasks[0].Blocked || p.Tasks[2].Blocked {
		t.Fatal(p, err)
	}
}

func TestAutomaticCaptureOrdersUnseenDependencies(t *testing.T) {
	const panel = "web/app.ts#Panel"
	page := screen("screen", occurrence("0/2", panel), occurrence("0/2/0", button))
	page.Script = &link.UiPageScript{Route: "/home"}
	plan, err := Plan(&link.ImportInventory{Items: []*link.ImportItem{page, master("a-panel", panel), master("z-button", button)}})
	if err != nil || len(plan.GetTasks()) != 3 || plan.Tasks[0].Key != "z-button" || plan.Tasks[1].Key != "a-panel" || !slices.Equal(plan.Tasks[1].Requires, []string{"z-button"}) || plan.Tasks[0].Script == nil || plan.Tasks[1].Script == nil {
		t.Fatal(plan, err)
	}
}

func TestAutomaticRepeatNotCountedInsideInstances(t *testing.T) {
	const panel = "src/Panel.tsx#Panel"
	page := screen("screen", occurrence("0/1", panel), occurrence("0/1/0", ""), occurrence("0/2", panel), occurrence("0/2/0", ""))
	top := occurrence("0", panel)
	top.Tag = "aside"
	p, err := Plan(&link.ImportInventory{Items: []*link.ImportItem{page, master("panel", panel, top, occurrence("0/0", ""))}})
	if err != nil || len(p.GetQuestions()) != 0 || len(p.Tasks[1].Bindings) != 2 {
		t.Fatal(p, err)
	}
}

func TestAutomaticScriptsOnCommittedSources(t *testing.T) {
	repo, setup, _ := candidateRepo(t)
	component := master("button", "")
	component.Declaration = &link.UiItem{Key: "button", Name: "sample", SourcePath: "test.go"}
	page := screen("checkout", occurrence("0/1", "test.go#sample"))
	page.Script = &link.UiPageScript{Route: "/checkout", Clicks: []string{".nav"}}
	inv := &link.ImportInventory{Items: []*link.ImportItem{component, page}, Chunk: true}
	run := func() *link.ImportPlan {
		t.Helper()
		data, err := proto.Marshal(inv)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		op := &link.ImportOperation{Version: 1, ProjectId: "project", RunnerId: "runner", OperationId: "compose", CheckoutGeneration: 1, LeaseGeneration: 1, AttemptId: "attempt", AssignmentId: "grant", ScopeRevision: "scope", SourceCommit: setup.Head, InventorySize: uint64(len(data)), InventorySha256: sum[:], ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli()}
		_, raw, err := Exchange(t.Context(), repo, op, data)
		if err != nil {
			t.Fatal(err)
		}
		p := new(link.ImportPlan)
		if err := proto.Unmarshal(raw, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	plan := run()
	if len(plan.Questions) != 0 || plan.Tasks[0].Key != "button" || plan.Tasks[0].Script.GetRootAnchor() != "source" || !slices.Equal(plan.Tasks[0].Script.GetClicks(), []string{".nav"}) {
		t.Fatal(plan)
	}
	component.Declaration.Name = "NotInThisSource"
	page.Observations[0].Source = "test.go#NotInThisSource"
	withheld := run()
	if len(withheld.Questions) != 1 || !withheld.Tasks[1].Blocked || len(withheld.Tasks[1].Bindings) > 0 {
		t.Fatal("a display label authorized a binding", withheld)
	}
}

func TestAutomaticScriptsLocalOverrides(t *testing.T) {
	s := &link.UiPageScript{Route: "/home"}
	for _, p := range []string{"0/1", "0/2"} {
		s.Instances = append(s.Instances, &link.UiInstance{Key: "btn", Selector: ".btn", Path: p, Anchor: "mapping", Shape: "same", Source: button})
	}
	s.Instances[0].Overrides = []*link.UiText{{Property: "Title", Value: "Save"}}
	hints := navigation(&link.ImportItem{Script: s}).GetInstances()
	if len(hints) != 2 || hints[0].Selector == hints[1].Selector || hints[0].Selector != occurrenceSelector("", "0/1") || len(hints[1].Overrides) > 0 {
		t.Fatal(hints)
	}
}

func TestAutomaticScriptsResolveVariants(t *testing.T) {
	const bare = "web/app.ts#Button"
	page := screen("home", occurrence("0/1", bare))
	page.Declaration = &link.UiItem{Key: "home", Route: "/home", State: "default"}
	btn := master("btn", "")
	btn.Declaration = &link.UiItem{Key: "btn", SourcePath: "web/app.ts", Name: "Button", State: "default"}
	inv := &link.ImportInventory{Items: []*link.ImportItem{page, btn}}
	p, err := Plan(inv)
	if err != nil || len(p.Questions) != 0 || p.Tasks[0].GetScript().GetSelector() != `body > :nth-child(2)[data-lgtm-source="web/app.ts#Button"]` {
		t.Error(p, err)
	}
	btn.Observations = []*link.ImportObservation{occurrence("0", bare)}
	inv.Items = append(inv.Items, master("second", bare, occurrence("0", bare)))
	for _, src := range []string{bare, ""} {
		page.Observations[0] = occurrence("0/1", src, "second")
		p, err = Plan(inv)
		if err != nil || len(p.Questions) != 0 {
			t.Fatal(p, err)
		}
		for _, task := range p.Tasks {
			if task.Key == "home" && (len(task.Bindings) != 1 || task.Bindings[0].Key != "second" || task.Bindings[0].Anchor != "mapping") {
				t.Fatal(task)
			}
		}
		page.Observations[0].Shape = "different"
		if p, err = Plan(inv); err != nil || len(p.Questions) == 0 {
			t.Fatal("unverified selection", p, err)
		}
	}
}

func TestImportCatalogOmitsUnlinkedSourceAnnotations(t *testing.T) {
	plan := &CapturePlan{Observations: []*link.ImportObservation{occurrence("0", button), occurrence("0/0", "web/app.ts#Icon"), occurrence("0/2", "web/app.ts#Label")}, Script: &link.UiPageScript{Instances: []*link.UiInstance{{Path: "0/0", Key: "icon"}}}}
	plan.indexOccurrences(true)
	if len(plan.Catalog) != 2 || plan.Catalog[1].Path != "0/0" || len(plan.Watches) != 2 || len(plan.Observations) != 3 {
		t.Fatal(plan)
	}
}
