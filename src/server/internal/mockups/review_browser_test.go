package mockups

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"google.golang.org/protobuf/proto"
)

func TestBundlePreviewAssets(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"screens", "components"} {
		for _, tc := range []struct{ src, want string }{
			{"../assets/entry.js", "design/mockups/assets/entry.js"},
			{"../assets/chunks/app.mjs", "design/mockups/assets/chunks/app.mjs"},
			{"../assets/style.css", "design/mockups/assets/style.css"},
			{"../../../third_party/fonts/f.woff2", "third_party/fonts/f.woff2"},
			{"../../../third_party/private.js", ""}, {"../../other.js", ""}, {"../assets/.private/x.js", ""},
			{"../assets/x.html", ""}, {"../assets/x.js.map", ""}, {"../assets/%2E%2E/other.js", ""}, {"../../../.env", ""},
		} {
			var got string
			handler, suffix := mockPage("design/mockups/"+dir+"/login.html", func(_ context.Context, name string) ([]byte, error) { got = name; return []byte("ok"), nil })
			base, _ := url.Parse("http://example.invalid/key/" + suffix)
			req := httptest.NewRequest("GET", base.String(), nil)
			req.URL, _ = base.Parse(tc.src)
			req.Header.Set("Origin", "null")
			w := httptest.NewRecorder()
			http.StripPrefix("/key", handler).ServeHTTP(w, req)
			if got != tc.want || (got == "") != (w.Code == 404) {
				t.Errorf("%s: %d %q", tc.src, w.Code, got)
			}
			if got != "" && (w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Credentials") != "" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "form-action 'none'") || strings.Contains(w.Header().Get("Content-Security-Policy"), "allow-same-origin")) {
				t.Error("asset lost origin isolation")
			}
		}
	}
}

func TestPreviewSelection(t *testing.T) {
	t.Parallel()
	id := proto.String("login")
	for _, req := range []*linkv1.ReadDesignRecordRequest{
		{}, {ScreenId: id, ComponentId: id}, {ComponentId: id, State: id}, {ScreenId: id, Cursor: id}, {ScreenId: id, Viewport: id},
		{ScreenId: id, Clicks: []string{"a", "b", "c", "d"}}, {ScreenId: id, Clicks: []string{"a >> b"}},
	} {
		if _, err := previewSelection(req); err == nil {
			t.Error("accepted invalid preview", req)
		}
	}
	if _, err := previewSelection(&linkv1.ReadDesignRecordRequest{ComponentId: id, Clicks: []string{"button"}}); err != nil {
		t.Fatal(err)
	}
}

func reviewBrowserAddress(t *testing.T) string {
	t.Helper()
	address, requested := os.LookupEnv("LGTM_TEST_REVIEW_BROWSER")
	if !requested && os.Getenv("LGTM_UI_TEST_EDITOR") == "" {
		t.Skip("Run deploy/test/ui-import.sh.")
	}
	if address == "" {
		t.Fatal("The review browser address is missing.")
	}
	return address
}

func TestReviewBrowser(t *testing.T) {
	t.Parallel()
	address := reviewBrowserAddress(t)
	bind := os.Getenv("LGTM_TEST_REVIEW_BIND")
	if bind == "" {
		bind = "127.0.0.1"
	}
	listener := display.New(display.Options{Ports: []int{0}, BindHost: bind})
	defer listener.Close()
	service := New(Options{Display: listener, ReviewBrowserURL: address})
	page, suffix := mockPage("design/mockups/screens/login.html", func(_ context.Context, name string) ([]byte, error) {
		switch name {
		case "design/mockups/screens/login.html":
			return []byte(`<script type="module" crossorigin src="../assets/app.js"></script>`), nil
		case "design/mockups/assets/app.js":
			return []byte(`document.body.innerHTML='<button>Ready</button>';document.querySelector('button').onclick=e=>e.target.textContent='Clicked'`), nil
		}
		return nil, errNotFound
	})
	raw, err := service.inspectFrame(t.Context(), target{}, page, suffix, &linkv1.ReadDesignRecordRequest{Clicks: []string{"button"}})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Before, After struct{ Text string }
		Errors        []string
	}
	if json.Unmarshal(raw, &result) != nil || result.Before.Text != "Ready" || result.After.Text != "Clicked" || len(result.Errors) != 0 {
		t.Fatal(string(raw))
	}
	// Trace the real sandboxed module with the same service and ordinary
	// report limit. Startup reads one message and the click reads another.
	const name = "design/mockups/assets/home.messages.mjs"
	for _, clicks := range [][]string{nil, {"button"}} {
		inputs := &previewInputs{entry: "design/mockups/screens/home.html", commit: strings.Repeat("a", 40)}
		inputs.page, suffix = mockPage(inputs.entry, func(_ context.Context, file string) ([]byte, error) {
			var data []byte
			switch file {
			case inputs.entry:
				data = []byte(`<button></button><script type=module>import m from "../assets/home.messages.mjs";const b=document.querySelector("button");b.textContent=m("first");b.onclick=()=>b.textContent=m("second")</script>`)
			case name:
				data = []byte(exampleCatalog)
			default:
				return nil, errNotFound
			}
			inputs.add(file, data)
			return data, nil
		})
		report, err := service.inspectFrame(t.Context(), target{}, inputs, suffix, &linkv1.ReadDesignRecordRequest{Clicks: clicks})
		if err != nil || strings.Contains(string(report), "messageReads") {
			t.Fatal("internal trace in report", err, string(report))
		}
		var proof struct {
			Catalogs map[string]struct{ Indices []int }
		}
		if json.Unmarshal(inputs.snapshot(), &proof) != nil || !slices.Equal(proof.Catalogs[name].Indices, []int{0, 1}[:1+len(clicks)]) {
			t.Fatalf("wrong catalog evidence for %v: %s %s", clicks, inputs.snapshot(), report)
		}
	}
}

func TestReviewFrameIsTemporary(t *testing.T) {
	t.Parallel()
	listener := display.New(display.Options{Ports: []int{0}, BindHost: "127.0.0.1"})
	defer listener.Close()
	var frameURL string
	browser := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Port   int
			Path   string
			Clicks []string
		}
		if r.Method != "POST" || r.URL.Path != "/inspect" || json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload.Clicks) != 1 || !strings.HasSuffix(payload.Path, "/design/mockups/screens/") {
			t.Error("invalid browser request")
			http.Error(w, "invalid", 400)
			return
		}
		frameURL = fmt.Sprintf("http://127.0.0.1:%d%s", payload.Port, payload.Path)
		resp, err := http.Get(frameURL)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Error("missing page")
		}
		_, _ = w.Write([]byte(`{"completed":1}`))
	}))
	defer browser.Close()
	service := New(Options{Display: listener, ReviewBrowserURL: browser.URL})
	page, suffix := mockPage("design/mockups/screens/login.html", func(_ context.Context, name string) ([]byte, error) {
		if name != "design/mockups/screens/login.html" {
			t.Error(name)
		}
		return []byte("<button>Ready</button>"), nil
	})
	raw, err := service.inspectFrame(t.Context(), target{}, page, suffix, &linkv1.ReadDesignRecordRequest{Clicks: []string{"button"}})
	if err != nil || string(raw) != `{"completed":1}` {
		t.Fatal(string(raw), err)
	}
	if resp, err := http.Get(frameURL); err == nil {
		resp.Body.Close()
		t.Fatal("review frame still available")
	}
}

func TestLiveBrowserBoundary(t *testing.T) {
	t.Parallel()
	req := &linkv1.ReadDesignRecordRequest{PreviewId: proto.String("preview"), Kind: "preview"}
	for _, raw := range []string{"https://other.invalid/", "//external", "/%2fexternal", "/a/%2e%2e/b", "/\\other", "/bad%00"} {
		req.Route = &raw
		if _, err := liveRoute(req); err == nil {
			t.Fatalf("accepted route %q", raw)
		}
	}
	const path = "/preview/?mode=sample#/c/icon"
	req.Route = proto.String(path)
	if got, err := liveRoute(req); err != nil || got != path {
		t.Fatal(got, err)
	}
	req.ScreenId = proto.String("icon")
	if _, err := liveRoute(req); err == nil {
		t.Fatal("mixed saved and live preview")
	}
	if _, err := previewSelection(req); err == nil {
		t.Fatal("mixed live preview accepted as evidence")
	}
	raw, image, err := splitImage([]byte(`{"before":{"elements":1},"screenshot":"/9j/2Q=="}`), true)
	if err != nil || len(image) != 4 || strings.Contains(string(raw), "screenshot") {
		t.Fatal("image leaked into observation", err)
	}
}

func TestReviewBrowserLive(t *testing.T) {
	t.Parallel()
	address := reviewBrowserAddress(t)
	bind := os.Getenv("LGTM_TEST_REVIEW_BIND")
	if bind == "" {
		bind = "127.0.0.1"
	}
	listener := display.New(display.Options{Ports: []int{0}, BindHost: bind})
	defer listener.Close()
	service := New(Options{Display: listener, ReviewBrowserURL: address})
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/demo/?theme=dark":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<style>:root[data-theme=dark]{--control:32px}</style><button>Start</button><script type="module" src="/main.js"></script>`)
		case "/main.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `document.querySelector('button').onclick=e=>e.target.textContent=location.hash`)
		default:
			http.NotFound(w, r)
		}
	})
	req := &linkv1.ReadDesignRecordRequest{Clicks: []string{"button"}, Screenshot: true, Viewport: proto.String("phone"), StyleAttributes: map[string]string{"data-theme": "dark"}, StyleProperties: []string{"--control"}, ColorScheme: proto.String("dark")}
	raw, err := service.inspectBrowser(t.Context(), target{}, page, "demo/?theme=dark#/icon", req, map[string]any{"agent": strings.Repeat("1", 64), "session": strings.Repeat("2", 64)})
	if err != nil {
		t.Fatal(err)
	}
	report, jpeg, err := splitImage(raw, true)
	if err != nil || len(jpeg) == 0 {
		t.Fatal("missing image", err)
	}
	var result struct {
		Before, After struct {
			Text  string
			Width int
		}
		ComputedStyles map[string]string
		Errors         []string
	}
	if json.Unmarshal(report, &result) != nil || len(result.Errors) != 0 || result.Before.Width != 390 || result.After.Text != "#/icon" || result.ComputedStyles["--control"] != "32px" {
		t.Fatal(string(report))
	}
}

func TestStyleBoundary(t *testing.T) {
	t.Parallel()
	for _, req := range []*linkv1.ReadDesignRecordRequest{
		{StyleProperties: []string{"bad property"}},
		{StyleProperties: []string{"width", "width"}},
		{StyleProperties: strings.Fields(strings.Repeat("a ", 17))},
		{StyleProperties: []string{strings.Repeat("x", 101)}},
		{StyleSelector: proto.String(".unused")},
		{StyleSelector: proto.String("html >> div"), StyleProperties: []string{"color"}},
		{ColorScheme: proto.String("blue")},
		{StyleAttributes: map[string]string{"onclick": "activate"}},
		{StyleAttributes: map[string]string{"data-theme": "a b"}},
		{StyleAttributes: map[string]string{"data-a": "1", "data-b": "2", "data-c": "3", "data-d": "4", "data-e": "5"}},
	} {
		if validBrowserOptions(req) {
			t.Errorf("accepted %v", req)
		}
	}
	req := &linkv1.ReadDesignRecordRequest{StyleProperties: []string{"--space-1", "background-color"}, StyleAttributes: map[string]string{"data-theme": "dark"}, ColorScheme: proto.String("dark")}
	if !validBrowserOptions(req) {
		t.Fatal("valid style request refused")
	}
}

func TestBrowserRetriesLostReadsWithoutReplayingClicks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code   int
		clicks []string
		calls  int
	}{
		{502, nil, 2}, {503, []string{"button"}, 1}, {429, []string{"button"}, 2},
	} {
		var calls atomic.Int32
		browser := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				w.WriteHeader(tc.code)
				return
			}
			fmt.Fprint(w, "{}")
		}))
		listener := display.New(display.Options{Ports: []int{0}, BindHost: "127.0.0.1"})
		s := New(Options{Display: listener, ReviewBrowserURL: browser.URL})
		req := &linkv1.ReadDesignRecordRequest{Clicks: tc.clicks}
		if tc.code == 502 {
			req.Kind = "preview_review"
			req.Screenshot = true
		}
		_, err := s.inspectFrame(t.Context(), target{}, http.NotFoundHandler(), "demo", req)
		listener.Close()
		browser.Close()
		if (err == nil) != (tc.calls == 2) || int(calls.Load()) != tc.calls {
			t.Fatalf("%d got %d requests, %v", tc.code, calls.Load(), err)
		}
	}
}

// Run against the isolated review browser in the same fixture as TestReviewBrowser.
func TestSubmittedBrowserSweep(t *testing.T) {
	address := reviewBrowserAddress(t)
	bind := os.Getenv("LGTM_TEST_REVIEW_BIND")
	if bind == "" {
		bind = "127.0.0.1"
	}
	listener := display.New(display.Options{Ports: []int{0}, BindHost: bind})
	defer listener.Close()
	svc := New(Options{Display: listener, ReviewBrowserURL: address})
	const root = "design/mockups/screens/"
	inputs := &previewInputs{entry: root + "cart.html", commit: strings.Repeat("b", 40)}
	var suffix string
	inputs.page, suffix = mockPage(inputs.entry, func(_ context.Context, file string) ([]byte, error) {
		data := map[string]string{
			inputs.entry:           `<body data-state="open" data-state-how="controls"><script>setTimeout(()=>{document.body.innerHTML='<a href="shipping.html">Shipping</a> <a href="help.html">Help</a>';document.body.dataset.stateReady='true'},350)</script></body>`,
			root + "shipping.html": "<h1>Delivery address</h1>",
			root + "help.html":     "<h1>Help contents</h1>",
		}[file]
		if data == "" {
			return nil, errNotFound
		}
		inputs.add(file, []byte(data))
		return []byte(data), nil
	})
	raw, err := svc.inspectFrame(t.Context(), target{}, inputs, suffix, &linkv1.ReadDesignRecordRequest{Kind: "preview_review", Screenshot: true, Viewport: new("phone")})
	if err != nil {
		t.Fatal(err)
	}
	report, picture, err := splitImage(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sweepPicture(picture); err != nil {
		t.Fatal(err)
	}
	if got := sweepOutcome(report, true, previewOutcome(report, 0, "", true), ""); got != "viewed" || !strings.Contains(string(report), `"checked":2`) {
		t.Fatal(got, string(report))
	}
	var files map[string]string
	if json.Unmarshal(inputs.snapshot(), &files) != nil || files[inputs.entry] == "" || files[root+"shipping.html"] == "" || files[root+"help.html"] == "" {
		t.Fatal("sweep did not retain the inputs for every link", string(inputs.snapshot()))
	}
}
