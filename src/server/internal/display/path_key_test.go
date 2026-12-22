package display

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
)

// A mockup's sandbox gives its page no origin, so the browser sends no frame cookie with the page's
// relative images and styles. A frame with its key in its path still serves them, on a plain page
// of the network and on a plain page of loopback.
func TestASandboxedMockupLoadsItsRelativeAssetsWithoutACookie(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"mock/index.html":   `<link rel="stylesheet" href="style.css"><img src="img/logo.png">`,
		"mock/style.css":    "body { color: black }",
		"mock/img/logo.png": "\x89PNG the image",
		"secret.txt":        "outside the mockup",
	}
	read := func(_ context.Context, name string) ([]byte, error) {
		if data, ok := files[name]; ok {
			return []byte(data), nil
		}
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	for _, origin := range []string{"http://studio.example.test:8787", "http://127.0.0.1:8787"} {
		t.Run(origin, func(t *testing.T) {
			t.Parallel()
			l := New(Options{
				Ports: []int{0}, BindHost: "127.0.0.1", HTTPS: true, PlainPorts: []int{8830},
				Address:    func(context.Context) (string, error) { return "https://studio.example.net", nil },
				PageOrigin: func(context.Context) (string, bool) { return origin, true },
			})
			t.Cleanup(l.Close)
			frame, err := l.Open(t.Context(), Spec{Kind: KindPage, Owner: "mockup", Handler: CommitPage("mock/index.html", read), KeyInPath: true})
			if err != nil {
				t.Fatal(err)
			}
			page, err := url.Parse(frame.URL)
			if err != nil || page.RawQuery != "" || page.Scheme != "http" {
				t.Fatalf("The frame's address was %s.", frame.URL)
			}
			// at fetches an address as the sandboxed page does: at the display port, with no cookie.
			at := func(relative string) (int, string) {
				target := page.ResolveReference(&url.URL{Path: relative})
				target.Host = "127.0.0.1:" + strconv.Itoa(frame.Port)
				res, body := get(t, target.String(), nil)
				if relative == "" {
					policy := res.Header.Get("Content-Security-Policy")
					for _, directive := range []string{"default-src 'none'", "frame-src blob: data:", "connect-src 'none'", "sandbox allow-scripts allow-popups allow-forms"} {
						if !strings.Contains("; "+policy+";", "; "+directive+";") {
							t.Errorf("Saved page policy lost %q.", directive)
						}
					}
				}
				if len(res.Cookies()) != 0 {
					t.Errorf("The answer to %s set the cookies %v.", relative, res.Cookies())
				}
				return res.StatusCode, body
			}
			for relative, want := range map[string]string{"": files["mock/index.html"], "style.css": files["mock/style.css"], "img/logo.png": files["mock/img/logo.png"]} {
				if code, body := at(relative); code != http.StatusOK || body != want {
					t.Errorf("The asset %q answered %d with %q.", relative, code, body)
				}
			}
			for _, refused := range []string{"../secret.txt", "/img/logo.png", "/lgtm-frame/wrong-key/img/logo.png", "/lgtm-frame/"} {
				if code, _ := at(refused); code != http.StatusNotFound {
					t.Errorf("The address %q answered %d, want 404.", refused, code)
				}
			}
		})
	}
}
