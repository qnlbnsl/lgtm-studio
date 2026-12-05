package clientinstall

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fillFolder writes the folder that the server's image fills: the checkout's installer, stand-in
// programs and stand-in templates.
func fillFolder(t *testing.T) string {
	t.Helper()
	folder := t.TempDir()
	script, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "deploy", "install-client.sh"))
	if err != nil {
		t.Fatalf("read deploy/install-client.sh: %v", err)
	}
	if err := os.WriteFile(filepath.Join(folder, ScriptSource), script, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(append([]string(nil), Programs...), Templates...) {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("stand-in "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

func get(t *testing.T, handler http.Handler, method, path string) *http.Response {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
	return recorder.Result()
}

func TestRoutesServeTheScriptAndTheProgramsItChecks(t *testing.T) {
	folder := fillFolder(t)
	installer, err := Load(folder)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	passed := 0
	handler := installer.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		passed++
		w.WriteHeader(http.StatusTeapot)
	}))

	response := get(t, handler, http.MethodGet, Prefix+ScriptName)
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("script: status %d", response.StatusCode)
	}
	if response.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("script: a website on another origin cannot read the answer")
	}
	script := string(body)
	if !strings.HasPrefix(script, "#!/usr/bin/env bash\n") || strings.Contains(script, marker) {
		t.Fatalf("script: the checksum line was not filled in")
	}
	line := regexp.MustCompile(`(?m)^served_sha256='([^']*)'$`).FindStringSubmatch(script)
	if line == nil {
		t.Fatalf("script: no checksum line")
	}
	carried := map[string]string{}
	for _, pair := range strings.Fields(line[1]) {
		name, sum, _ := strings.Cut(pair, "=")
		carried[name] = sum
	}
	if len(carried) != len(Programs)+len(Templates) {
		t.Errorf("script carries %d checksums, want %d", len(carried), len(Programs)+len(Templates))
	}

	for _, name := range append(append([]string(nil), Programs...), Templates...) {
		response := get(t, handler, http.MethodGet, Prefix+name)
		content, _ := io.ReadAll(response.Body)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", name, response.StatusCode)
		}
		want, _ := os.ReadFile(filepath.Join(folder, name))
		if string(content) != string(want) {
			t.Errorf("%s: served other bytes than the folder holds", name)
		}
		sum := sha256.Sum256(content)
		if carried[name] != hex.EncodeToString(sum[:]) {
			t.Errorf("%s: the script carries %q, the served file has %x", name, carried[name], sum)
		}
	}

	for _, unknown := range []string{"lgtm-client-windows-amd64", "lgtm-client-darwin-amd64", ScriptSource, "", "lgtm-server"} {
		if response := get(t, handler, http.MethodGet, Prefix+unknown); response.StatusCode != http.StatusNotFound {
			t.Errorf("%q: status %d, want 404", unknown, response.StatusCode)
		}
	}
	if response := get(t, handler, http.MethodHead, Prefix+Programs[0]); response.StatusCode != http.StatusOK {
		t.Errorf("HEAD of a program: status %d", response.StatusCode)
	}
	if response := get(t, handler, http.MethodPost, Prefix+ScriptName); response.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST of the script: status %d, want 405", response.StatusCode)
	}
	if response := get(t, handler, http.MethodGet, "/healthz"); response.StatusCode != http.StatusTeapot || passed != 1 {
		t.Errorf("a path outside %s was not passed on", Prefix)
	}
}

func TestLoadRefusesAnIncompleteFolder(t *testing.T) {
	for _, missing := range []string{Programs[1], Templates[0], ScriptSource} {
		folder := fillFolder(t)
		if err := os.Remove(filepath.Join(folder, missing)); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(folder); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("without %s: Load returned %v", missing, err)
		}
	}
	folder := fillFolder(t)
	if err := os.WriteFile(filepath.Join(folder, ScriptSource), []byte("#!/usr/bin/env bash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(folder); err == nil {
		t.Errorf("an installer without its checksum line was accepted")
	}
}
