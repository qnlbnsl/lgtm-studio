package runnerinstall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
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
	script, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "deploy", "install-runner.sh"))
	if err != nil {
		t.Fatalf("read deploy/install-runner.sh: %v", err)
	}
	if err := os.WriteFile(filepath.Join(folder, ScriptSource), script, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range allNames() {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("stand-in "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

func allNames() []string {
	return append(append(append([]string(nil), Programs...), ActRunners...), Templates...)
}

func get(t *testing.T, handler http.Handler, method, path string) *http.Response {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
	return recorder.Result()
}

func TestRoutesServeTheScriptAndTheProgramsItChecks(t *testing.T) {
	t.Parallel()
	folder := fillFolder(t)
	installer, err := Load(folder, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Cleanup(func() { _ = installer.Close() })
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
	if len(carried) != len(allNames()) {
		t.Errorf("script carries %d checksums, want %d", len(carried), len(allNames()))
	}

	for _, name := range allNames() {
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

	for _, unknown := range []string{"lgtm-runner-windows-amd64", "lgtm-runner-darwin-amd64", ScriptSource, "", "lgtm-server"} {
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
	t.Parallel()
	for _, missing := range []string{Programs[1], Templates[0], ScriptSource} {
		folder := fillFolder(t)
		if err := os.Remove(filepath.Join(folder, missing)); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(folder, nil); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("without %s: Load returned %v", missing, err)
		}
	}
	folder := fillFolder(t)
	if err := os.WriteFile(filepath.Join(folder, ScriptSource), []byte("#!/usr/bin/env bash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(folder, nil); err == nil {
		t.Errorf("an installer without its checksum line was accepted")
	}
}

func TestInstallerVersionPinsTheFilledScript(t *testing.T) {
	t.Parallel()
	folder := fillFolder(t)
	load := func() *Installer {
		t.Helper()
		installer, err := Load(folder, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = installer.Close() })
		return installer
	}
	first := load()
	body, err := io.ReadAll(get(t, first, http.MethodGet, Prefix+ScriptName).Body)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if first.Digest() != hex.EncodeToString(sum[:]) {
		t.Fatalf("digest %q does not match the filled script", first.Digest())
	}
	path := Prefix + first.Digest() + "/" + ScriptName
	response := get(t, first, http.MethodGet, path)
	versioned, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || !bytes.Equal(versioned, body) {
		t.Fatal("the versioned path must serve the exact filled script")
	}
	if get(t, first, http.MethodHead, path).StatusCode != http.StatusOK ||
		get(t, first, http.MethodPost, path).StatusCode != http.StatusMethodNotAllowed {
		t.Fatal("the versioned path must support GET and HEAD only")
	}
	for _, invalid := range []string{Prefix + "/" + ScriptName, Prefix + first.Digest() + "/" + Programs[0], path + "/", strings.Replace(path, "/lgtm", "%2flgtm", 1)} {
		if get(t, first, http.MethodGet, invalid).StatusCode != http.StatusNotFound {
			t.Errorf("unexpected download at %s", invalid)
		}
	}
	// Replacing just a program changes the version. An old command cannot run the new installer.
	replacement := filepath.Join(folder, "new")
	if err := os.WriteFile(replacement, []byte("a new program"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, filepath.Join(folder, Programs[0])); err != nil {
		t.Fatal(err)
	}
	second := load()
	if second.Digest() == first.Digest() || get(t, second, http.MethodGet, path).StatusCode != http.StatusNotFound {
		t.Fatal("a command from before the upgrade can fetch a different installer")
	}
}

// The server serves the bytes it checked at start, and never a file that a link names (review
// round 1 of issue 1661).
func TestRoutesServeTheFilesOpenedAtStart(t *testing.T) {
	t.Parallel()
	folder := fillFolder(t)
	elsewhere := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(elsewhere, []byte("not for download\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linked := ActRunners[0]
	if err := os.Remove(filepath.Join(folder, linked)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(folder, linked)); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	installer, err := Load(folder, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatalf("Load with a link: %v", err)
	}
	t.Cleanup(func() { _ = installer.Close() })
	if lines := strings.Count(log.String(), "\n"); lines != 1 || !strings.Contains(log.String(), linked) {
		t.Errorf("the start logged %q, want one line that names %s", log.String(), linked)
	}
	if response := get(t, installer, http.MethodGet, Prefix+linked); response.StatusCode != http.StatusNotFound {
		t.Errorf("a linked file: status %d, want 404", response.StatusCode)
	}
	// An installer without a required file would fail on the machine, so none is served.
	if installer.Digest() != "" || (*Installer)(nil).Digest() != "" {
		t.Error("an unavailable installer must have no digest")
	}
	if response := get(t, installer, http.MethodGet, Prefix+ScriptName); response.StatusCode != http.StatusNotFound {
		t.Errorf("the installer with a skipped file: status %d, want 404", response.StatusCode)
	}

	// A replacement after the start, by a new file or by a link, changes nothing that is served.
	program := filepath.Join(folder, Programs[1])
	original, _ := os.ReadFile(program)
	sum, _ := installer.Sum(Programs[1])
	replacement := program + ".new"
	if err := os.WriteFile(replacement, []byte("replaced\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, program); err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(get(t, installer, http.MethodGet, Prefix+Programs[1]).Body)
	if string(content) != string(original) {
		t.Errorf("a file replaced after the start served %q", content)
	}
	if err := os.Remove(program); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, program); err != nil {
		t.Fatal(err)
	}
	content, _ = io.ReadAll(get(t, installer, http.MethodGet, Prefix+Programs[1]).Body)
	if got := sha256.Sum256(content); hex.EncodeToString(got[:]) != sum {
		t.Errorf("a file replaced by a link after the start served %q", content)
	}
}
