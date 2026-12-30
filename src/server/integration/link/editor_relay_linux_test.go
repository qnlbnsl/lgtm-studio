package linktest

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Set LGTM_TEST_EDITOR_ROOT to the exported editor site and LGTM_TEST_EDITOR_FIG
// to a generated drawing with at least one top-level frame.
func TestEditorOverOneAddress(t *testing.T) {
	drawing := os.Getenv("LGTM_TEST_EDITOR_FIG")
	if drawing == "" || os.Getenv("LGTM_TEST_EDITOR_ROOT") == "" {
		t.Skip("requires the packaged editor and a generated drawing")
	}
	data, err := os.ReadFile(drawing)
	if err != nil {
		t.Fatal(err)
	}
	f, _, file := recordedEditorFile(t, restHDesignBytes(1))
	// The uncommitted version must reach the editor.
	restAWrite(t, f.checkout, restHDesignFile, data)
	server, _ := url.Parse(f.server.URL)
	proxy := httputil.NewSingleHostReverseProxy(server)
	front := httptest.NewTLSServer(http.StripPrefix("/studio", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/lgtm.v1.MockupService/OpenDesignEditor":
			// Use the same signed-in test session as the rest of the fixture.
			for _, cookie := range f.server.HTTPClient.Jar.Cookies(server) {
				r.AddCookie(cookie)
			}
		case strings.HasPrefix(r.URL.Path, "/frames/") && strings.HasSuffix(r.URL.Path, "/files/app.fig"):
			if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
				t.Error("Unexpected credentials on the file request.")
			}
		default:
			t.Errorf("Unexpected request to the proxy for %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPut && r.Header.Get("Origin") != "https://"+r.Host {
			t.Error("The upload lost its public origin.")
		}
		r.Host = server.Host
		r.Header.Set("Origin", server.String())
		proxy.ServeHTTP(w, r)
	})))
	defer front.Close()
	pin := sha256.Sum256(front.Certificate().Raw)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/editor-relay.mjs", front.URL+"/studio/",
		"sha256/"+base64.StdEncoding.EncodeToString(pin[:]), f.repositoryID, file, fmt.Sprintf("%x", sha256.Sum256(data)), t.TempDir())
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(file); err != nil || info.Size() != 64<<20 {
		t.Fatal("The full upload did not reach the checkout.", err)
	}
}
