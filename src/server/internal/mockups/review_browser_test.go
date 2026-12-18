package mockups

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"google.golang.org/protobuf/proto"
)

func TestBundlePreviewAssets(t *testing.T) {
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
			if got != "" && (w.Header().Get("Access-Control-Allow-Origin") != "null" || w.Header().Get("Access-Control-Allow-Credentials") != "" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "form-action 'none'") || strings.Contains(w.Header().Get("Content-Security-Policy"), "allow-same-origin")) {
				t.Error("asset lost origin isolation")
			}
		}
	}
}

func TestPreviewSelection(t *testing.T) {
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

// Set LGTM_TEST_REVIEW_BROWSER to exercise a real browser on the same host.
func TestReviewBrowser(t *testing.T) {
	address := os.Getenv("LGTM_TEST_REVIEW_BROWSER")
	if address == "" {
		t.Skip("no review browser")
	}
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
}

func TestReviewFrameIsTemporary(t *testing.T) {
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
