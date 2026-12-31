package mockups

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestInspectSavedAssetsCannotSkipRead(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{40: "02c0ca780f590ac72f287561087a9b05913d1093", 64: "8e4f78b35f1b7af80df74eaab8236b981e1655969e77783d4fa0587a7a6ab60d"} {
		machine := &fileMachine{reads: map[string]int{}}
		service := New(Options{Machines: machine})
		saved := mockRevision{place: place{machine: "one", checkout: "/checkout"}, reviewing: true, record: &link.RecordMocksRequest{Commit: strings.Repeat("a", n)}}
		for range 2 {
			inputs := new(previewInputs)
			page, _ := service.previewPage("site/login.html", saved, inputs)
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
			if inputs.snapshot() != nil {
				t.Fatal("missing entry authorized reuse")
			}
			read("/", 200)
			var files map[string]string
			if json.Unmarshal(inputs.snapshot(), &files) != nil || len(files) != 2 || files["site/login.html"] != want || files["site/click.js"] != want {
				t.Fatal(files)
			}
			machine.gone = true
			read("/missing.js", 404)
			if inputs.snapshot() != nil {
				t.Fatal("failed callback authorized reuse")
			}
			machine.gone = false
		}
		if machine.reads["asite/click.js"] != 1 {
			t.Fatal("expected a server cache hit")
		}
	}
}

func TestIncompletePreviewInputs(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"busy", "conflict", "count", "size"} {
		p := previewInputs{commit: strings.Repeat("a", 40), entry: "index.html"}
		p.add(p.entry, nil)
		if p.snapshot() == nil {
			t.Fatal("missing entry")
		}
		switch name {
		case "busy":
			p.active++
		case "conflict":
			p.add(p.entry, []byte("other"))
		case "count":
			for i := range 256 {
				p.add(strconv.Itoa(i), nil)
			}
		case "size":
			for i := range 20 {
				p.add(strings.Repeat("p", 3500)+strconv.Itoa(i), nil)
			}
		}
		if p.snapshot() != nil {
			t.Errorf("%s authorized reuse", name)
		}
	}
}
