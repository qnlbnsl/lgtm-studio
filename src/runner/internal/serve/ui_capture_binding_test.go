package serve

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
