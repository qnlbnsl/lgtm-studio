package mockups

import (
	"net/http/httptest"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestInspectSavedAssetsCannotSkipRead(t *testing.T) {
	t.Parallel()
	for _, n := range []int{40, 64} {
		machine := &fileMachine{reads: map[string]int{}}
		service := New(Options{Machines: machine})
		saved := mockRevision{place: place{machine: "one", checkout: "/checkout"}, reviewing: true, record: &link.RecordMocksRequest{Commit: strings.Repeat("a", n)}}
		for range 2 {
			page, _ := service.previewPage("site/login.html", saved, true)
			read := func(path string, expected int) {
				t.Helper()
				w := httptest.NewRecorder()
				req := httptest.NewRequest("GET", path, nil)
				req.Header.Set("If-None-Match", "*")
				page.ServeHTTP(w, req)
				if w.Code != expected || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%s: %d %q", path, w.Code, w.Header().Get("Cache-Control"))
				}
			}
			// A dynamic request is invisible to static import scanners.
			read("/click.js?opened=1", 200)
			read("/", 200)
			machine.gone = true
			read("/missing.js", 404)
			machine.gone = false
		}
		if machine.reads["asite/click.js"] != 1 {
			t.Fatal("expected a server cache hit")
		}
	}
}
