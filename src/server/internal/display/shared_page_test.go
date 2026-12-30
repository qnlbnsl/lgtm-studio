package display

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

// The frames of one session, folder and commit have one address, so that the browser keeps their
// files. The address ends with the last of them and returns with the next one.
func TestFramesOfOneFolderShareTheirAddress(t *testing.T) {
	t.Parallel()
	now := time.Now()
	l, server := pageServer(t, Options{Now: func() time.Time { return now }})
	spec, files := pageSpec(t)
	open := func(share string, session byte) Frame {
		t.Helper()
		spec.Share = share
		f, err := l.open(t.Context(), spec, auth.Verifier{session})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	status := func(f Frame) int {
		t.Helper()
		res, _ := send(t, server, http.MethodGet, f.URL+"index.html", nil)
		return res.StatusCode
	}
	first, second := open("folder", 1), open("folder", 1)
	if first.URL != second.URL || first.ID == second.ID {
		t.Fatalf("Two frames of a folder are %+v and %+v.", first, second)
	}
	for name, other := range map[string]Frame{"commit": open("other", 1), "session": open("folder", 2), "own": open("", 1), "own again": open("", 1)} {
		if other.URL == first.URL {
			t.Fatalf("A frame with another %s has the address of the first.", name)
		}
	}
	if res, body := send(t, server, http.MethodGet, first.URL+"index.html", nil); res.StatusCode != 200 || !strings.HasPrefix(body, files["mock/index.html"]) {
		t.Fatalf("The page below its name answered %d with %q.", res.StatusCode, body)
	}
	l.Release(first.ID)
	if got := status(second); got != http.StatusOK {
		t.Fatalf("The release of one frame closed the other with %d.", got)
	}
	l.Release(second.ID)
	if got := status(second); got != http.StatusNotFound {
		t.Fatalf("The address answered %d after the last release.", got)
	}
	third := open("folder", 1)
	if third.URL != first.URL || status(third) != http.StatusOK {
		t.Fatalf("The next frame of the folder is %+v.", third)
	}
	l.EndSession(auth.Verifier{1})
	if got := status(third); got != http.StatusNotFound {
		t.Fatalf("The address answered %d after the end of its session.", got)
	}
	now = now.Add(defaultPageLife)
	if got := status(open("folder", 1)); got != http.StatusOK {
		t.Fatalf("An expired frame hides the open one with %d.", got)
	}
	now = now.Add(defaultPageLife)
	if got := status(third); got != http.StatusNotFound {
		t.Fatalf("The address answered %d after its time.", got)
	}
}

// A person opens the next state while the page of the last one still loads.
func TestAReleaseKeepsTheRequestsOfTheOtherFrameOfItsFolder(t *testing.T) {
	t.Parallel()
	l, server := pageServer(t, Options{})
	started, finish := make(chan struct{}, 1), make(chan struct{}, 1)
	spec := Spec{Kind: KindPage, Owner: "mockup", KeyInPath: true, Share: "folder", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-finish:
		case <-r.Context().Done():
			w.WriteHeader(http.StatusBadGateway)
		}
	})}
	var frames []Frame
	for range 2 {
		f, err := l.Open(t.Context(), spec)
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, f)
	}
	request := func() chan int {
		code := make(chan int, 1)
		go func() {
			w := httptest.NewRecorder()
			server.Config.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, frames[0].URL, nil))
			code <- w.Code
		}()
		<-started
		return code
	}
	code := request()
	l.Release(frames[0].ID)
	time.Sleep(50 * time.Millisecond)
	finish <- struct{}{}
	if got := <-code; got != http.StatusOK {
		t.Fatalf("The release of one frame stopped the other's request with %d.", got)
	}
	code = request()
	l.Release(frames[1].ID)
	select {
	case got := <-code:
		if got != http.StatusBadGateway {
			t.Fatalf("The request ended with %d.", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("The last release left a request running.")
	}
}

// The browser keeps the files beside a page, and asks for the page itself each time.
func TestPageFilesAreCompressedAndKept(t *testing.T) {
	t.Parallel()
	script := strings.Repeat("export const text = 'the same words again';\n", 2000)
	files := map[string]string{"site/page.html": "<h1>" + strings.Repeat("page ", 500) + "</h1>", "site/app.js": script, "site/small.css": "a{}", "site/logo.png": strings.Repeat("\x89PNG", 2000)}
	handler := CommitPage("site/page.html", func(_ context.Context, name string) ([]byte, error) {
		if data, ok := files[name]; ok {
			return []byte(data), nil
		}
		return nil, connect.NewError(connect.CodeNotFound, nil)
	})
	get := func(name, accept string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/"+name, nil)
		if accept != "" {
			r.Header.Set("Accept-Encoding", accept)
		}
		handler.ServeHTTP(w, r)
		if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) && w.Code == http.StatusOK {
			t.Errorf("%s has the length %s for %d bytes.", name, w.Header().Get("Content-Length"), w.Body.Len())
		}
		return w
	}
	for name, compressed := range map[string]bool{"page.html": true, "app.js": true, "small.css": false, "logo.png": false} {
		w := get(name, "br, gzip, deflate")
		body := w.Body.Bytes()
		if got := w.Header().Get("Content-Encoding") == "gzip"; got != compressed {
			t.Errorf("%s is compressed: %v.", name, got)
		}
		if compressed {
			if len(body)*3 > len(files["site/"+name]) {
				t.Errorf("%s has %d bytes.", name, len(body))
			}
			r, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			body, _ = io.ReadAll(r)
			if w.Header().Get("Vary") != "Accept-Encoding" {
				t.Errorf("%s does not vary by encoding.", name)
			}
		}
		if string(body) != files["site/"+name] {
			t.Errorf("%s arrived changed.", name)
		}
	}
	for _, accept := range []string{"", "br", "gzip;q=0", "identity"} {
		if w := get("app.js", accept); w.Header().Get("Content-Encoding") != "" || w.Body.String() != script {
			t.Errorf("A client that accepts %q got %q.", accept, w.Header().Get("Content-Encoding"))
		}
	}
	for name, want := range map[string]string{"app.js": "private, max-age=3600, immutable", "logo.png": "private, max-age=3600, immutable", "page.html": "no-store", "": "no-store", "missing.js": ""} {
		if got := get(name, "").Header().Get("Cache-Control"); got != want {
			t.Errorf("%q answers with the cache rule %q.", name, got)
		}
	}
}

// A content policy inside a page counts for the scripts after it, so the script that reports the
// first drawing stands before it. Text that only looks like a policy moves nothing.
func TestThePaintedScriptStandsBeforeThePagesOwnPolicy(t *testing.T) {
	t.Parallel()
	const policy = `<META content="script-src 'self'" HTTP-EQUIV="Content-Security-Policy">`
	for page, want := range map[string]string{
		"<!doctype html><head><title>a</title>" + policy + "<p>b": "<!doctype html><head><title>a</title>" + paintedScript + policy + "<p>b",
		"<p>plain": "<p>plain" + paintedScript,
		"<!-- " + policy + " --><script>x='" + policy + "'</script><body>": "<!-- " + policy + " --><script>x='" + policy + "'</script><body>" + paintedScript,
	} {
		if got := string(withPaintedScript([]byte(page))); got != want {
			t.Errorf("The page became %q, want %q.", got, want)
		}
	}
}
