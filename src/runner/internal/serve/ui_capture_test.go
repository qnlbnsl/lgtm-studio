package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestUIExchangeScope(t *testing.T) {
	fake := &fakePreviews{response: []byte("page")}
	p := uiExchange{fake}
	const id = "0190a1b2-c3d4-7e5f-8a9b-000000000001"
	for _, m := range []uiPacket{{Method: "POST", Target: "/"}, {Method: "GET", Target: "//outside"}, {Method: "GET", Target: "https://outside"}} {
		if p.resource(t.Context(), id, m).Status != 0 || fake.request != nil {
			t.Fatal("forwarded unsafe request")
		}
	}
	res := p.resource(t.Context(), id, uiPacket{Method: "GET", Target: "/sample", Headers: map[string]string{"authorization": "no", "accept": "text/html"}})
	if res.Status != 200 || string(res.Body) != "page" || fake.request.PreviewId != id || len(fake.request.Headers) != 1 || fake.request.Headers[0].Name != "accept" {
		t.Fatal("wrong preview exchange", res, fake.request)
	}
	for _, req := range []*link.HttpExchange{
		{Capture: &link.UiPageScript{}},
		{Capture: &link.UiPageScript{}, PreviewId: id, CompareUi: true},
		{Capture: &link.UiPageScript{}, PreviewId: id, DevelopmentSite: &link.BrowserDevelopmentSite{}},
	} {
		if _, _, refused := p.Exchange(t.Context(), req, nil); refused == nil {
			t.Fatal("accepted mixed sources")
		}
	}
}

func TestUIRuntimeMissing(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node is unavailable")
	}
	t.Setenv("LGTM_UI_NODE_MODULES", t.TempDir())
	if CheckUIRuntime(t.Context()) != errUIPackage {
		t.Fatal("missing dependencies accepted")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(deps, "@playwright", "test")); err != nil {
		t.Skip("Playwright is unavailable")
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", t.TempDir())
	if CheckUIRuntime(t.Context()) != errUIBrowser {
		t.Fatal("missing browser accepted")
	}
}

func TestUIRuntimeDiagnostics(t *testing.T) {
	t.Run("no node", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		t.Setenv("LGTM_UI_NODE_MODULES", t.TempDir())
		if err := CheckUIRuntime(t.Context()); err != errUINode {
			t.Fatal(err)
		}
	})
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node is unavailable")
	}
	root := t.TempDir()
	t.Setenv("LGTM_UI_NODE_MODULES", root)
	dir := filepath.Join(root, "@playwright", "test")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"version":"1.64.1"}`)
	for _, tc := range []struct{ failure, want string }{
		{"error while loading shared libraries: libgbm.so.1: cannot open shared object file", "libgbm.so.1"},
		{"No usable sandbox!", "sandbox"},
		{"launch failed", "could not launch"},
		{"", ""},
	} {
		write("index.js", `exports.chromium = {executablePath:()=>process.execPath,launch:async options=>{
			if(!options.chromiumSandbox) throw Error("unsafe");
			const failure="`+tc.failure+`";
			if(failure) throw Error(failure);
			return {close:async()=>{}};
		}};`)
		err := CheckUIRuntime(t.Context())
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatal(tc, err)
		}
	}
	// A browser that does not answer in time says nothing about the installation.
	write("index.js", `exports.chromium = {executablePath:()=>process.execPath,launch:()=>{require("fs").writeFileSync(__dirname+"/launched","");return new Promise(()=>setTimeout(()=>{},60000))}};`)
	if uiProbeTimeout != 5*time.Second {
		t.Fatalf("Default browser probe timeout = %v", uiProbeTimeout)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 750*time.Millisecond)
	defer cancel()
	if err := CheckUIRuntime(ctx); err != ErrUIBusy {
		t.Fatalf("a check that ran out of time returned %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "launched")); err != nil {
		t.Fatal("The simulated browser never launched", err)
	}
	// Exercise the document size check without opening a real browser.
	write("index.js", `
		global.innerWidth=1280;global.innerHeight=800;
		global.window={scrollTo(){},uiCapture:{freeze(){}}};
		global.document={images:[],querySelectorAll:()=>[],fonts:{ready:true},documentElement:{scrollWidth:1280,scrollHeight:7000}};
		const page={on(){},mainFrame:()=>({childFrames:()=>[]}),setDefaultTimeout(){},clock:{setFixedTime(){}},goto:()=>({ok:()=>true}),
			addStyleTag(){},locator:()=>({waitFor(){},evaluate:()=>[]}),evaluate:fn=>fn()};
		const context={routeWebSocket(){},route(){},addInitScript(){},newPage:()=>page};
		exports.chromium={executablePath:()=>process.execPath,launch:()=>({close(){},newContext:()=>context})};`)
	_, _, failure := (uiExchange{}).Exchange(t.Context(), &link.HttpExchange{PreviewId: "test", Capture: &link.UiPageScript{Route: "/"}}, nil)
	if failure.GetDetail() != errUISize.Error() {
		t.Fatal(failure)
	}
}

func TestUICompareRunner(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node is unavailable")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(deps, "@playwright", "test")); err != nil {
		t.Skip("Playwright is unavailable")
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	shot := func(changed bool) []byte {
		im := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := range 64 {
			for x := range 64 {
				c := color.White
				if changed && x >= 16 && x < 48 && y >= 16 && y < 48 {
					c = color.Black
				}
				im.Set(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, im); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	for _, changed := range []bool{false, true} {
		job, _ := json.Marshal(map[string]any{"browser": shot(false), "design": shot(changed), "kind": "screen", "spec": map[string]any{"name": "Button", "w": 64, "h": 64}})
		_, reader, problem := (uiExchange{}).Exchange(t.Context(), &link.HttpExchange{CompareUi: true}, job)
		if problem != nil {
			t.Fatal(problem)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		var regions []struct {
			Element         string
			Browser, Design []byte
			Scores          map[string]float64
		}
		if err != nil || json.Unmarshal(data, &regions) != nil || changed != (len(regions) > 0) {
			t.Fatalf("bad regions %.300s: %v", data, err)
		}
		if changed {
			r := regions[0]
			if r.Element != "Button" || len(r.Browser) == 0 || len(r.Design) == 0 || len(r.Scores) != 4 {
				t.Fatalf("missing evidence %.300s", data)
			}
			for _, key := range []string{"tolerant", "pixelmatch", "ssim", "local"} {
				if r.Scores[key] <= 0 {
					t.Errorf("missing %s score: %v", key, r.Scores)
				}
			}
		}
	}
}

// Run on a host with the pinned Chromium installation and browser sandbox.
// The fixture only answers through Previews.Exchange, with no listening port.
func TestUICaptureBrowser(t *testing.T) {
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires the Chromium browser sandbox")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	fake := &fakePreviews{response: []byte(`<!doctype html><button onclick="this.textContent='Saved'">Save</button><div style="height:1200px"></div><footer>Below the fold</footer>`)}
	p := uiExchange{fake}
	for _, selector := range []string{"button", ""} {
		script := &link.UiPageScript{Route: "/demo", Selector: selector, Clicks: []string{"button"}}
		if selector != "" {
			script.Defaults = []*link.UiText{{Property: "Label", Value: "Saved"}}
		} else {
			script.Instances = []*link.UiInstance{{Key: "save", Selector: "button", Overrides: []*link.UiText{{Property: "Label", Value: ""}}}}
		}
		req := &link.HttpExchange{PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", Capture: script, ComponentCapture: selector != ""}
		head, reader, refusal := p.Exchange(t.Context(), req, nil)
		if refusal != nil {
			t.Fatal(refusal)
		}
		if len(head.Headers) != 1 || head.Headers[0].Name != "X-Studio-Comparator" || len(head.Headers[0].Value) != 64 {
			t.Fatal("capture did not identify the installed comparator", head)
		}
		var out struct {
			Spec    json.RawMessage
			Browser []byte
			Landed  string
			State   json.RawMessage
		}
		err := json.NewDecoder(reader).Decode(&out)
		reader.Close()
		if err != nil || out.Landed != "/demo" || len(out.Browser) == 0 || len(out.State) == 0 {
			t.Fatalf("invalid capture %v, landed %q", err, out.Landed)
		}
		want := []byte(`"text":"Saved"`)
		if selector == "" {
			want = []byte(`"Label":""`)
			cfg, err := png.DecodeConfig(bytes.NewReader(out.Browser))
			var frame struct{ H int }
			if err != nil || json.Unmarshal(out.Spec, &frame) != nil || cfg.Height < 1200 || frame.H != cfg.Height || !bytes.Contains(out.Spec, []byte("Below the fold")) {
				t.Fatal("clipped screen", cfg.Height, frame.H, err)
			}
			if !bytes.Contains(out.Spec, []byte(`"locator":"button >> nth=0"`)) {
				t.Fatal("missing click target")
			}
		}
		if !bytes.Contains(out.Spec, want) {
			t.Fatalf("missing %s in %.600s", want, out.Spec)
		}
	}
	fake.response = []byte(`<!doctype html><div style="height:7000px">Long page</div>`)
	_, _, failure := p.Exchange(t.Context(), &link.HttpExchange{PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", Capture: &link.UiPageScript{Route: "/demo"}}, nil)
	if failure.GetDetail() != errUISize.Error() {
		t.Fatal("missing page size refusal", failure)
	}
}

func TestUIComparisonBatch(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node is unavailable")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	job, _ := json.Marshal(map[string]any{"browser": buf.Bytes(), "design": buf.Bytes(), "kind": "screen", "spec": map[string]any{"w": 64, "h": 64}})
	for i := range 6 {
		if i == 2 {
			if _, _, failure := (uiExchange{}).Exchange(t.Context(), &link.HttpExchange{CompareUi: true}, []byte("{}")); failure == nil {
				t.Fatal("missing comparison failure")
			}
		}
		head, reader, failure := (uiExchange{}).Exchange(t.Context(), &link.HttpExchange{CompareUi: true}, job)
		if failure != nil {
			t.Fatal(failure)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || string(data) != "[]" || len(head.Headers) != 1 || len(head.Headers[0].Value) != 64 {
			t.Fatalf("comparison %d: %s %v %v", i, data, err, head)
		}
	}
}
