package serve

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
	"google.golang.org/protobuf/proto"
)

type captureResult struct {
	Script       *link.UiPageScript
	Observations []*link.ImportObservation
	Catalog      []*link.ImportObservation
	Questions    []*link.ImportQuestion
	Blocked      bool
	Explanation  string
	Landed       string
	Spec         struct {
		Children []struct {
			Children []struct {
				T, Of, Locator string
				Look           struct{ Ground string }
				Text           map[string]string
			}
		}
	}
}

func TestUICaptureComponentBinding(t *testing.T) {
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires sandboxed Chromium")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	const style = `<!doctype html><style>.order-button{display:block;background:#aabbcc}</style>`
	fake := &fakePreviews{}
	run := func(html string, req *link.HttpExchange) captureResult {
		t.Helper()
		fake.response = []byte(style + html)
		req.PreviewId = "0190a1b2-c3d4-7e5f-8a9b-000000000001"
		_, reader, err := (uiExchange{fake}).Exchange(t.Context(), req, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		var result captureResult
		if err := json.NewDecoder(reader).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	master := &link.ImportItem{Key: "save", Component: true, Declaration: &link.UiItem{Key: "save", Name: "Button", SourcePath: "ui/Button.tsx", State: "Primary"}}
	captured := run(`<button class="order-button">Save</button>`, &link.HttpExchange{ComponentCapture: true, ItemKey: "save", Inventory: []*link.ImportItem{master}, Capture: &link.UiPageScript{Route: "/demo", Selector: "button"}})
	if captured.Blocked || len(captured.Observations) != 1 || captured.Observations[0].Source != "ui/Button.tsx#Button@primary" {
		t.Fatalf("master: %+v", captured)
	}
	master.Observations = captured.Observations
	req := &link.HttpExchange{ItemKey: "screen", Inventory: []*link.ImportItem{master, {Key: "screen"}}, Capture: &link.UiPageScript{Route: "/demo"}}
	const dom = `<button onclick="location.hash='landed'" class="order-button" style="background:#dd2222">Save</button>`
	automatic := run(dom, req)
	if automatic.Blocked || len(automatic.Script.GetInstances()) != 1 || automatic.Script.Instances[0].Path != "0/0" || automatic.Script.Instances[0].Key != "save" {
		t.Fatalf("automatic: %+v", automatic)
	}
	first := automatic.Spec.Children[0].Children[0]
	if first.T != "instance" || first.Of != "save" || first.Look.Ground != "#dd2222" {
		t.Fatal(first)
	}
	req.Capture.Instances = []*link.UiInstance{{Selector: "button", Key: "save"}}
	manual := run(dom, req)
	if !proto.Equal(automatic.Script, manual.Script) {
		t.Fatal(automatic.Script, manual.Script)
	}
	check := &link.HttpExchange{Capture: automatic.Script, LinkClick: first.Locator}
	if got := run(dom, check); got.Landed != "/demo#landed" {
		t.Fatalf("link: %+v", got)
	}
	req.Capture.Instances = nil
	duplicate := proto.Clone(master).(*link.ImportItem)
	duplicate.Key = "copy"
	duplicate.Declaration = &link.UiItem{Key: "copy", Name: "Copy", SourcePath: "ui/Copy.tsx"}
	duplicate.Observations[0].Source = ""
	req.Inventory = append(req.Inventory, duplicate)
	ambiguous := run(dom, req)
	if !ambiguous.Blocked || len(ambiguous.Questions) != 1 || ambiguous.Explanation == "" || len(ambiguous.Script.Instances) != 0 {
		t.Fatalf("conflict: %+v", ambiguous)
	}
	req.Capture.Instances = []*link.UiInstance{{Selector: "button", Key: "save"}}
	resolved := run(dom, req)
	if resolved.Blocked || len(resolved.Script.GetInstances()) != 1 || resolved.Script.Instances[0].Anchor != "mapping" {
		t.Fatalf("mapping: %+v", resolved)
	}
	if got := run(dom, &link.HttpExchange{Capture: resolved.Script}); got.Spec.Children[0].Children[0].Of != "save" {
		t.Fatalf("replay: %+v", got)
	}

	// With no stylesheet or framework identity, the same screen can
	// contain a real placement and an unrelated native button.
	const plain = `<button id="submit">Save</button><button>Plain</button>`
	master.Observations = run(plain, &link.HttpExchange{ComponentCapture: true, ItemKey: "save", Inventory: []*link.ImportItem{master}, Capture: &link.UiPageScript{Route: "/demo", Selector: "#submit"}}).Catalog
	req.Inventory = req.Inventory[:2]
	req.Capture.Instances = []*link.UiInstance{{Selector: "#submit", Key: "save"}}
	unresolved := run(plain, req)
	if !unresolved.Blocked || len(unresolved.Questions) != 1 || unresolved.Questions[0].Reason != "unanchored" {
		t.Fatalf("no question for plain control: %+v", unresolved)
	}
	req.Capture.NonComponents = []*link.UiNonComponent{{Path: "0/1", Question: unresolved.Questions[0].Id, Reason: "A native button in this form."}}
	answered := run(plain, req)
	if answered.Blocked || len(answered.Script.GetInstances()) != 1 || len(answered.Script.GetNonComponents()) != 1 {
		t.Fatalf("the answer changed the placement: %+v", answered)
	}
	req.Capture = answered.Script
	if replay := run(plain, req); replay.Blocked || !proto.Equal(replay.Script, answered.Script) {
		t.Fatalf("the decision was lost on replay: %+v", replay)
	}
	// The two containers share shape and style. Only the first has
	// the master's children. The second keeps a separate linked child.
	const cards = `<style>.card{display:block}</style><div class="card" onclick="location.hash='first'"><span>A</span></div><div class="card"><span data-lgtm-source="ui/Item.ts#Item">B</span></div>`
	card := &link.ImportItem{Key: "card", Component: true, Source: "ui/Card.ts#Card"}
	child := &link.ImportItem{Key: "item", Component: true, Source: "ui/Item.ts#Item"}
	for _, part := range []*link.ImportItem{card, child} {
		selector := ".card >> nth=0"
		if part == child {
			selector = "[data-lgtm-source]"
		}
		got := run(cards, &link.HttpExchange{ComponentCapture: true, ItemKey: part.Key, Inventory: []*link.ImportItem{part}, Capture: &link.UiPageScript{Route: "/demo", Selector: selector}})
		if got.Blocked || len(got.Catalog) == 0 {
			t.Fatal(part.Key, got.Explanation)
		}
		part.Observations = got.Catalog
	}
	req.Inventory = []*link.ImportItem{card, child, {Key: "screen"}}
	req.Capture = &link.UiPageScript{Route: "/demo"}
	mismatch := run(cards, req)
	if !mismatch.Blocked || len(mismatch.Questions) != 1 || mismatch.Questions[0].Reason != "nested-source" {
		t.Fatal(mismatch.Questions, mismatch.Explanation)
	}
	q := mismatch.Questions[0]
	req.Capture.NonComponents = []*link.UiNonComponent{{Question: q.Id, Path: q.Occurrences[0].Path, Reason: "Separate container with its own link."}}
	for range 2 {
		resolved := run(cards, req)
		links := resolved.Script.GetInstances()
		if resolved.Blocked || len(links) != 2 || links[0].Key != "card" || links[1].Key != "item" {
			t.Fatal(links, resolved.Explanation)
		}
		req.Capture = resolved.Script
	}
	if linkCheck := run(cards, &link.HttpExchange{Capture: req.Capture, LinkClick: "0/0 >> nth=0"}); linkCheck.Landed != "/demo#first" {
		t.Fatal("the separate container blocked the linked sibling's interaction", linkCheck.Landed)
	}
}

// Send the same observations a future call receives through the checked inventory.
// The hierarchy is inferred from actual scoped style definitions, without annotations.
func TestUICaptureNestedAutomatic(t *testing.T) {
	t.Run("nested", func(t *testing.T) {
		checkCaptureHierarchy(t, `<svg class="sales-icon" width="16" height="16"><path d="M1 1H9V9Z"/></svg>`, []string{"svg", "button", "aside", ""})
	})
	t.Run("leaf", func(t *testing.T) { checkCaptureHierarchy(t, `<span>Save</span>`, []string{"button", "aside", ""}) })
}

func checkCaptureHierarchy(t *testing.T, content string, selectors []string) {
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires sandboxed Chromium")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	html := `<!doctype html><style>body{margin:0}.sales-panel{width:180px;height:70px;background:#eee}.sales-button{display:block;padding:0;border:1px solid #235678;color:#234567;width:80px;height:32px;background:#1266ee}.sales-icon{display:block;fill:#456789}</style>
 <aside class="sales-panel"><button class="sales-button">` + content + `</button></aside>`
	fake := &fakePreviews{}
	var inventory []*link.ImportItem
	masters := map[string]json.RawMessage{}
	var page json.RawMessage
	for i, selector := range selectors {
		key := string(rune('A' + i))
		component := selector != ""
		item := &link.ImportItem{Key: key, Component: component}
		if component {
			item.Declaration = &link.UiItem{Key: key, Name: key, SourcePath: "web/view.tsx"}
		}
		inventory = append(inventory, item)
		req := &link.HttpExchange{PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", ItemKey: key, Inventory: inventory, ComponentCapture: component, Capture: &link.UiPageScript{Selector: selector, Route: "/demo"}}
		fake.response = []byte(html)
		if selector == "svg" {
			fake.response = bytes.Replace(fake.response, []byte("#456789"), []byte("#895612"), 1)
		}
		if selector == "button" {
			fake.response = bytes.Replace(fake.response, []byte("#234567"), []byte("#765432"), 1)
			fake.response = bytes.Replace(fake.response, []byte("#235678"), []byte("#875632"), 1)
			fake.response = bytes.Replace(fake.response, []byte("#1266ee"), []byte("#112233"), 1)
		}
		take := func() json.RawMessage {
			t.Helper()
			_, reader, failure := (uiExchange{fake}).Exchange(t.Context(), req, nil)
			if failure != nil {
				t.Fatal(key, failure)
			}
			data, err := io.ReadAll(reader)
			reader.Close()
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		raw := take()
		var c captureResult
		if err := json.Unmarshal(raw, &c); err != nil || c.Blocked || len(c.Script.GetInstances()) != i {
			t.Fatalf("%s %v %+v", key, err, c)
		}
		item.Observations = c.Catalog
		if component {
			masters[key] = raw
		} else {
			page = raw
		}
		if i == 0 || !component {
			req.Capture = c.Script
			replayed := take()
			var a, b struct{ Spec json.RawMessage }
			if json.Unmarshal(raw, &a) != nil || json.Unmarshal(replayed, &b) != nil || !bytes.Equal(a.Spec, b.Spec) {
				t.Errorf("capture and replay differ for %s", key)
			}
			if !component {
				// A saved screen with a missing link must produce a different
				// plan on recheck even when its pixels are unchanged.
				req.Capture = proto.CloneOf(c.Script)
				req.Capture.Instances = req.Capture.Instances[:1]
				var repaired captureResult
				if json.Unmarshal(take(), &repaired) != nil || repaired.Blocked || !proto.Equal(repaired.Script, c.Script) {
					t.Fatal("replay trusted incomplete placements", repaired.Script)
				}
			}
		}
	}
	if dir := os.Getenv("IMPORT_WORKER"); dir != "" {
		checkRunnerDrawings(t, dir, masters, page)
	}
	if os.Getenv("LGTM_UI_EDITOR_IMAGE") != "" {
		// Use the existing isolated, network-disabled replay container.
		input, err := json.Marshal([]any{map[string]any{"component": "screen", "state": "default", "capture": page, "masters": masters}})
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "capture.json")
		if err = os.WriteFile(file, input, 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "node", "../../../../tools/ui-capture/replay.mjs", file, "--jobs", "1")
		out, err := cmd.CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("1 of 1 states pass")) {
			t.Fatalf("replay: %v %.800s", err, out)
		}
	}
}

// The source component is discovered in a screen before its first
// individual capture. No user selector or HTML annotation is required.
func TestUICaptureFromObservedScript(t *testing.T) {
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires sandboxed Chromium")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	const html = `<!doctype html><section><button>Buy</button></section><script>
 const button=document.querySelector("button");
 button.__vueParentComponent={subTree:{el:button},type:{name:"Buy",__file:"src/Buy.vue"}};
 </script>`
	fake := &fakePreviews{response: []byte(html)}
	preview := uiExchange{fake}
	master := &link.ImportItem{Key: "button", Component: true, Declaration: &link.UiItem{Key: "button", Name: "Buy", SourcePath: "src/Buy.vue"}}
	page := &link.ImportItem{Key: "checkout", Declaration: &link.UiItem{Key: "checkout", Route: "/checkout", State: "default"}}
	inventory := &link.ImportInventory{Items: []*link.ImportItem{page, master}}
	capture := func(script *link.UiPageScript, item *link.ImportItem, fail bool) captureResult {
		t.Helper()
		req := &link.HttpExchange{PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", Capture: script, ComponentCapture: script.Selector != ""}
		if item != nil {
			req.ItemKey = item.Key
			req.Inventory = inventory.Items
		}
		_, r, e := preview.Exchange(t.Context(), req, nil)
		if e != nil {
			if !fail {
				t.Fatal(e)
			}
			return captureResult{}
		}
		defer r.Close()
		var c captureResult
		if err := json.NewDecoder(r).Decode(&c); err != nil {
			t.Fatal(err)
		}
		if fail && !c.Blocked {
			t.Fatal("stale root accepted", c.Script)
		}
		return c
	}
	observed := capture(&link.UiPageScript{Route: "/checkout", Observe: true}, nil, false)
	page.Observations = observed.Observations
	plan, err := repositoryimport.Plan(inventory)
	if err != nil || len(plan.GetTasks()) != 2 || plan.Tasks[0].Key != "button" || plan.Tasks[0].Script.GetRootAnchor() == "" {
		t.Fatal(plan, err)
	}
	script := plan.Tasks[0].Script
	made := capture(script, master, false)
	if made.Blocked || len(made.Observations) != 1 {
		t.Fatal(made)
	}
	master.Observations = made.Observations
	replay := capture(plan.Tasks[1].Script, page, false)
	if replay.Blocked || len(replay.Script.GetInstances()) != 1 || replay.Script.Instances[0].Key != master.Key {
		t.Fatal(replay)
	}
	fake.response = bytes.ReplaceAll([]byte(html), []byte("Buy.vue"), []byte("Other.vue"))
	capture(script, nil, true)
	capture(script, master, true)
}

type captureCheckout struct {
	*fakePreviews
	dir string
}

func (f captureCheckout) ManagedCheckout(id string) (string, string) { return f.dir, "apps/web" }

func TestUICaptureAcrossCheckouts(t *testing.T) {
	type observedCapture struct {
		Script                *link.UiPageScript
		Observations, Catalog []*link.ImportObservation
		Blocked               bool
		Explanation           string
	}
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires sandboxed Chromium")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	capture := func(dir, source, selector string, inventory ...*link.ImportItem) observedCapture {
		t.Helper()
		html := strings.ReplaceAll(`<!doctype html><meta charset="utf-8"><style data-vite-dev-id="ROOT/src/Chip.css">.chip{padding:2px;color:blue}</style>
        <style data-vite-dev-id="/@fsROOT/src/Card.css">.card{color:purple}</style><section class="card">Card</section>
        <main class="chip"><ul class="chip"><li class="chip">First</li></ul><h2 class="chip">Title</h2><p class="chip">Text</p>
        <table><tr class="chip"><td class="chip">Cell</td></tr></table></main>
        <button>Save</button><button>Cancel</button><button>Modern</button>
        <script>
        const [save,cancel,modern] = document.querySelectorAll('button');
        const component = {type:{name:'Modern'}};
        modern.__reactFiber$ = {_debugOwner:component,return:component,_debugStack:{stack:"Error\n    at Modern (https://studio.invalid/src/Modern.tsx:8:5)"}};
        save.__vueParentComponent = {subTree:{el:save}, type:{__file:'ROOT/src/Save.vue', __name:'Save'}};
        const owner = {type:{name:'Cancel'}};
        cancel.__reactFiber$ = {_debugOwner:owner, return:owner, _debugSource:{fileName:'ROOT/src/Cancel.tsx',lineNumber:1,columnNumber:5}};
        </script>`, "ROOT", source)
		p := uiExchange{captureCheckout{&fakePreviews{response: []byte(html)}, dir}}
		req := &link.HttpExchange{PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", ItemKey: inventory[len(inventory)-1].Key,
			ComponentCapture: selector != "", Capture: &link.UiPageScript{Route: "/demo", Selector: selector}, Inventory: inventory}
		_, reader, failure := p.Exchange(t.Context(), req, nil)
		if failure != nil {
			t.Fatal(failure)
		}
		defer reader.Close()
		var c observedCapture
		if err := json.NewDecoder(reader).Decode(&c); err != nil || c.Blocked {
			t.Fatal(err, c.Explanation)
		}
		return c
	}
	master := &link.ImportItem{Key: "chip", Component: true, Source: "src/Chip.ts#Chip"}
	master.Observations = capture("/test/first", "/test/first", "li", master).Catalog
	page := &link.ImportItem{Key: "page"}
	first := capture("/test/first", "/test/first", "", master, page)
	const otherCheckout = "/test/other/\U00020000second"
	next := capture(otherCheckout, otherCheckout, "", master, page)
	for _, c := range []observedCapture{first, next} {
		if len(c.Script.Instances) != 1 || c.Script.Instances[0].Key != "chip" {
			t.Errorf("missing list item binding: %v", c.Observations)
		}
		tags := map[string]bool{}
		for _, o := range c.Observations {
			if len(o.Anchors) > 0 {
				tags[o.Tag] = true
			}
		}
		for _, tag := range []string{"main", "ul", "li", "h2", "p", "tr", "td"} {
			if !tags[tag] {
				t.Errorf("missing %s", tag)
			}
		}
	}
	if !proto.Equal(&link.ImportItem{Observations: first.Observations}, &link.ImportItem{Observations: next.Observations}) {
		t.Errorf("different checkout changed the observations: %v %v", first.Observations, next.Observations)
	}
	vite := fmt.Sprintf("css:%x", sha256.Sum256([]byte("css:apps/web:src/Card.css#.card")))
	if !slices.ContainsFunc(next.Observations, func(o *link.ImportObservation) bool { return slices.Contains(o.Anchors, vite) }) {
		t.Errorf("Vite's file URL did not match the repository stylesheet")
	}
	for _, family := range []string{"src/Save.vue#Save", "src/Cancel.tsx#Cancel", "apps/web/src/Modern.tsx#Modern"} {
		token := fmt.Sprintf("component:%x", sha256.Sum256([]byte("component:source:"+family)))
		if !slices.ContainsFunc(next.Observations, func(o *link.ImportObservation) bool { return slices.Contains(o.Anchors, token) }) {
			t.Errorf("no declaration for %s", family)
		}
	}
	outside := capture(otherCheckout, otherCheckout+"-other", "", master, page)
	if len(outside.Script.Instances) != 0 {
		t.Fatal("matched a different checkout by suffix")
	}
}

func TestUICaptureDeepDeclaredSource(t *testing.T) {
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires sandboxed Chromium")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	// The checked source is outside twenty nearer definitions. Its
	// presence must survive both the placement pass and a saved replay.
	const html = `<!doctype html><button>Save</button><script>
    let child = document.querySelector('button').__reactFiber$test = {};
    for (let i = 0; i <= 20; i++) {
      const parent = {type: {name: i === 20 ? 'SaveButton' : 'Wrapper' + i}};
      child.return = child._debugOwner = parent;
      child._debugSource = {fileName: 'src/controls.jsx', lineNumber: i + 1};
      child = parent;
    }
    </script>`
	p := uiExchange{&fakePreviews{response: []byte(html)}}
	run := func(req *link.HttpExchange) captureResult {
		t.Helper()
		req.PreviewId = "0190a1b2-c3d4-7e5f-8a9b-000000000001"
		_, reader, problem := p.Exchange(t.Context(), req, nil)
		if problem != nil {
			t.Fatal(problem)
		}
		defer reader.Close()
		var c captureResult
		if err := json.NewDecoder(reader).Decode(&c); err != nil || c.Blocked {
			t.Fatal(err, c.Explanation)
		}
		return c
	}
	item := &link.ImportItem{Key: "save", Component: true, Declaration: &link.UiItem{Key: "save", SourcePath: "src/controls.jsx", Name: "SaveButton", State: "default"}}
	master := run(&link.HttpExchange{ComponentCapture: true, ItemKey: item.Key, Inventory: []*link.ImportItem{item}, Capture: &link.UiPageScript{Route: "/", Selector: "button"}})
	token := fmt.Sprintf("component:%x", sha256.Sum256([]byte("component:source:src/controls.jsx#SaveButton")))
	if len(master.Catalog) != 1 || len(master.Catalog[0].Anchors) != 16 || !slices.Contains(master.Catalog[0].Anchors, token) {
		t.Fatal("missing declared source", master.Catalog)
	}
	item.Observations = master.Catalog
	page := run(&link.HttpExchange{ItemKey: "page", Inventory: []*link.ImportItem{item, {Key: "page"}}, Capture: &link.UiPageScript{Route: "/"}})
	if links := page.Script.GetInstances(); len(links) != 1 || links[0].Key != "save" {
		t.Fatal("missing placement", links)
	}
	run(&link.HttpExchange{Capture: page.Script})
}

func TestUICaptureReactHostElements(t *testing.T) {
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires sandboxed Chromium")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	// React records a source location on every host element. Only the list
	// roots an actual component. Its children must fit without raising limits.
	const html = `<!doctype html><style>li{display:inline-block;width:2px;height:2px}</style><ul></ul><button>Save</button>
    <dl><dt>Term</dt><dd>Description</dd></dl><button>One</button><button>Two</button>
    <script>
    const list=document.querySelector('ul'), owner={type:{name:'List'}};
    const debug={_debugOwner:owner,_debugSource:{fileName:'src/List.tsx',lineNumber:1}};
    list.__reactFiber$={...debug,return:owner};
    document.querySelector('button').__reactFiber$={...debug,return:{}};
    // Fragment hosts share their owner and may have the same source location.
    for (const pair of [document.querySelectorAll('dl > *'),document.querySelectorAll('dl ~ button')]) {
        const fragment={type:{name:'Item'}};
        const [first,last]=Array.from(pair,el=>el.__reactFiber$={...debug,_debugOwner:fragment,return:fragment});
        fragment.child=first;
        first.sibling=last;
    }
    for (let i=0;i<4100;i++) {
        const li=document.createElement('li');
        li.__reactFiber$={...debug,return:list.__reactFiber$};
        list.appendChild(li);
    }
    </script>`
	p := uiExchange{&fakePreviews{response: []byte(html)}}
	req := &link.HttpExchange{PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", Capture: &link.UiPageScript{Route: "/demo", Observe: true}}
	_, reader, problem := p.Exchange(t.Context(), req, nil)
	if problem != nil {
		t.Fatal(problem)
	}
	defer reader.Close()
	var c struct{ Observations []*link.ImportObservation }
	if err := json.NewDecoder(reader).Decode(&c); err != nil || len(c.Observations) != 4 || c.Observations[0].Tag != "ul" || len(c.Observations[0].Anchors) == 0 ||
		c.Observations[1].Tag != "button" || len(c.Observations[1].Anchors) != 1 {
		t.Fatal("expected the React root and three controls", c.Observations, err)
	}
	for _, o := range c.Observations[2:] {
		if o.Tag != "button" || len(o.Anchors) > 0 {
			t.Errorf("fragment child claimed an entire component: %v", o)
		}
	}
}

func TestUICaptureVariantReplay(t *testing.T) {
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires sandboxed Chromium")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	const style = "<!doctype html><style>.btn{padding:2px}.btn.primary{color:blue}.btn.sm{margin:1px}</style>"
	fake := &fakePreviews{response: []byte(style + `<button class="btn">Save</button><button class="btn sm">Small</button><button class="btn primary">Go</button><button class="btn primary sm">Send</button>`)}
	run := func(req *link.HttpExchange, wantFailure bool) captureResult {
		t.Helper()
		req.PreviewId = "0190a1b2-c3d4-7e5f-8a9b-000000000001"
		_, reader, err := (uiExchange{fake}).Exchange(t.Context(), req, nil)
		if err != nil {
			if wantFailure {
				return captureResult{}
			}
			t.Fatal(err)
		}
		defer reader.Close()
		var result captureResult
		if err := json.NewDecoder(reader).Decode(&result); err != nil || result.Blocked || wantFailure {
			t.Fatal("unexpected replay", err, result.Explanation, result.Script)
		}
		return result
	}
	initial := run(&link.HttpExchange{Capture: &link.UiPageScript{Route: "/", Observe: true}}, false)
	if len(initial.Observations) != 4 {
		t.Fatal(initial.Observations)
	}
	var inventory []*link.ImportItem
	for i, key := range []string{"base", "small", "primary", "primary-small"} {
		root := proto.CloneOf(initial.Observations[i])
		root.Path = "0"
		inventory = append(inventory, &link.ImportItem{Key: key, Component: true, Source: "src/Controls.tsx#Button@" + key, Observations: []*link.ImportObservation{root}})
	}
	page := run(&link.HttpExchange{Capture: &link.UiPageScript{Route: "/"}, ItemKey: "page", Inventory: append(inventory, &link.ImportItem{Key: "page"})}, false)
	if len(page.Script.Instances) != 4 {
		t.Fatal(page.Script)
	}
	for i, binding := range page.Script.Instances {
		if binding.Key != inventory[i].Key {
			t.Fatal(binding)
		}
	}
	run(&link.HttpExchange{Capture: page.Script}, false)
	// Leave every original token on the base button, adding one class.
	// An old plan must not draw that new variant as the base button.
	fake.response = bytes.Replace(fake.response, []byte("btn\""), []byte("btn primary\""), 1)
	run(&link.HttpExchange{Capture: page.Script}, true)
}
