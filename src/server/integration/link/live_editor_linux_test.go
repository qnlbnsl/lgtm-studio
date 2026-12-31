//go:build openpencil

package linktest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Use the website and editor distributions with the 400-screen file generated
// by room.test.mjs. The harnesses are scripted. Both use the real tool sockets.
func TestLiveEditorOverOneAddress(t *testing.T) {
	if os.Getenv("LGTM_TEST_WEBSITE_ROOT") == "" || os.Getenv("LGTM_TEST_EDITOR_ROOT") == "" || os.Getenv("LGTM_TEST_EDITOR_FIG") == "" {
		t.Skip("requires both distributions and the generated drawing")
	}
	liveDrawing(t, os.Getenv("LGTM_TEST_EDITOR_FIG"), "")
}

func TestLiveEditorWithoutEngine(t *testing.T) {
	if os.Getenv("LGTM_TEST_WEBSITE_ROOT") == "" || os.Getenv("LGTM_TEST_EDITOR_ROOT") == "" || os.Getenv("LGTM_TEST_EDITOR_FIG") == "" {
		t.Skip("requires both distributions and the generated drawing")
	}
	liveDrawing(t, os.Getenv("LGTM_TEST_EDITOR_FIG"), "no-engine")
}

func TestImportedLiveEditorOverOneAddress(t *testing.T) {
	check, source := os.Getenv("LGTM_TEST_IMPORT_CHECK"), os.Getenv("LGTM_TEST_IMPORT_FIG")
	if check == "" || source == "" || os.Getenv("LGTM_TEST_WEBSITE_ROOT") == "" || os.Getenv("LGTM_TEST_EDITOR_ROOT") == "" {
		t.Skip("requires both distributions, an imported drawing and the import checker in the OpenPencil workspace")
	}
	liveDrawing(t, source, check)
}

func TestOversizedLiveEditorOverOneAddress(t *testing.T) {
	source := os.Getenv("LGTM_TEST_ONE_PAGE")
	if source == "" || os.Getenv("LGTM_TEST_WEBSITE_ROOT") == "" || os.Getenv("LGTM_TEST_EDITOR_ROOT") == "" {
		t.Skip("requires both distributions and a private oversized drawing")
	}
	liveDrawing(t, source, "oversize")
}

func liveDrawing(t *testing.T, source, check string) {
	t.Setenv("LGTM_OPENPENCIL_URL", "http://127.0.0.1:1")
	f := drawingFixture(t, "")
	workers, err := filepath.Glob(filepath.Join(f.opts.StateDir, "openpencil", "*", "openpencil-worker.mjs"))
	if err != nil || len(workers) != 1 {
		t.Fatal("missing embedded helper", err)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.checkout, restHDesignFile)
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	seed := data
	if check == "oversize" {
		seed = restHDesignBytes(1)
	}
	restAWrite(t, f.checkout, restHDesignFile, seed)
	commit := sprintNineCommit(t, f.checkout, "Record the shared drawing")
	if check == "oversize" {
		restAWrite(t, f.checkout, restHDesignFile, data)
	}
	f.setPlan(func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		cfg := f.config(id)
		var steps []sprintSevenAction
		if n == 0 {
			steps = append(steps, restHCall("record_design", "design", "registered"))
		}
		for _, name := range []string{"inspect", "rename", "read", "offline"} {
			steps = append(steps, restHCall("openpencil", name, name+"-result"))
		}
		if n == 0 {
			steps = append(steps, restHCall("openpencil", "save", "save-result"))
		}
		cfg.Turns = [][]sprintSevenAction{steps}
		return cfg
	})
	first, a, _ := f.repositoryAgent(t, "Draw the cart")
	f.writeArguments(t, a, "design", map[string]any{"file": restHDesignFile, "commit": commit})
	f.work.succeeded(t, a, "registered")
	second, b := secondDesigner(t, f, first)
	names := []string{}
	for _, id := range []string{first, second} {
		agent := f.log.wait(t, sprintSixWait, "the designer's name", id, func(a *web.Agent) bool { return a.GetName() != "" })
		if id == second {
			if agent.Name != "Chat "+id {
				t.Fatal("the stored chat name changed")
			}
			names = append(names, "Chat")
		} else {
			names = append(names, agent.Name)
		}
	}

	server, _ := url.Parse(f.server.URL)
	proxy := httputil.NewSingleHostReverseProxy(server)
	var offline atomic.Bool
	front := httptest.NewTLSServer(http.StripPrefix("/studio", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/frames/") && strings.HasSuffix(r.URL.Path, "/files/app.fig") {
			r.Host = server.Host
			r.Header.Set("Origin", server.String())
			proxy.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/lgtm.v1.") {
			t.Errorf("unexpected non-service request %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		for _, cookie := range f.server.HTTPClient.Jar.Cookies(server) {
			r.AddCookie(cookie)
		}
		r.Host = server.Host
		r.Header.Set("Origin", server.String())
		proxy.ServeHTTP(w, r)
	})))
	defer front.Close()
	pin := sha256.Sum256(front.Certificate().Raw)
	var longCut time.Duration
	if check != "" && check != "oversize" && check != "no-engine" {
		longCut = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute+longCut)
	defer cancel()
	launcher := filepath.Join(f.opts.Getenv("PATH"), "node")
	cmd := exec.CommandContext(ctx, "node", "testdata/live-editor.mjs", front.URL+"/studio/", "sha256/"+base64.StdEncoding.EncodeToString(pin[:]), f.repositoryID, file, workers[0], launcher+".pids", source, check)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if t.Failed() {
			cancel()
		}
		err := cmd.Wait()
		if err != nil {
			t.Error(err)
		}
	}()
	enc, dec := json.NewEncoder(in), json.NewDecoder(out)
	step := func(action string, args ...any) []string {
		t.Helper()
		t.Log("Browser", action)
		if err := enc.Encode(append([]any{action}, args...)); err != nil {
			t.Fatal(action, err)
		}
		var reply []string
		if err := dec.Decode(&reply); err != nil {
			t.Fatal(action, err)
		}
		return reply
	}
	if check == "no-engine" {
		// A failed installation leaves the file service connected without DesignRoom.
		f.run.stop(t)
		opts := f.opts
		opts.Getenv = func(name string) string {
			if name == "LGTM_OPENPENCIL_WORKER" {
				return filepath.Join(opts.StateDir, "missing.mjs")
			}
			return f.opts.Getenv(name)
		}
		f.run = startRunner(t, opts)
		f.leg = f.nextWelcomed(t, "the runner without a drawing engine")
		f.waitService(t)
		if !opts.Stderr.(*diagnostics).has("design_session_unavailable", "") {
			t.Fatal("the runner still has a drawing engine")
		}
		step("open")
		if saved, err := os.ReadFile(file); err != nil || bytes.Equal(saved, data) {
			t.Fatal("file editing did not change the checkout", err)
		}
		f.run.stop(t)
		restAWrite(t, f.checkout, restHDesignFile, data)
		f.run = startRunner(t, f.opts)
		f.leg = f.nextWelcomed(t, "the runner with its drawing engine restored")
		f.waitService(t)
		step("stale")
		if after, err := os.ReadFile(file); err != nil || !bytes.Equal(after, data) {
			t.Fatal("the stale editor changed the checkout", err)
		}
		return
	}
	start := time.Now()
	ids := step("open")
	if check == "oversize" {
		// The room travels over the website's shared stream. Time the
		// runner's durable decision independently of rendering the file.
		files, err := filepath.Glob(filepath.Join(f.opts.StateDir, "design-rooms", "*", "oversize"))
		if err != nil || len(files) != 1 {
			t.Fatal("missing size decision", err)
		}
		digest, err := os.ReadFile(files[0])
		want := sha256.Sum256(data)
		if err != nil || !bytes.Equal(digest, want[:]) {
			t.Fatal("size decision for the wrong checkout", err)
		}
		info, err := os.Stat(files[0])
		if err != nil {
			t.Fatal(err)
		}
		elapsed := info.ModTime().Sub(start)
		pids, err := os.ReadFile(launcher + ".pids")
		t.Log("Size decision", elapsed, "room workers", len(bytes.Fields(pids)))
		if err != nil || len(bytes.Fields(pids)) != 1 || elapsed <= 0 || elapsed >= 30*time.Second {
			t.Fatal("expected one early size refusal", err)
		}
		return
	}
	if len(ids) != 2 && !(check != "" && len(ids) == 1) {
		t.Fatal(ids)
	}
	starts := []string{a, b}
	call := func(i int, step, tool string, args map[string]any, base any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(args)
		fields := map[string]any{"operation": "call", "tool": tool, "arguments_json": string(raw)}
		if base != nil {
			fields["base_sha256"] = base
		}
		f.writeArguments(t, starts[i], step, fields)
		return f.work.succeeded(t, starts[i], step+"-result")
	}
	bases := make([]any, 2)
	inspect := func(i int) {
		bases[i] = call(i, "inspect", "get_node", map[string]any{"id": ids[i], "depth": 0}, nil)["sha256"]
	}
	for i := range ids {
		inspect(i)
	}
	for i := range starts {
		if i == len(ids) {
			ids = step("next")
			if len(ids) != 2 {
				t.Fatal(ids)
			}
			inspect(i)
		}
		id := ids[i]
		name := []string{"Cart", "Delivery"}[i]
		begin := time.Now()
		got := call(i, "rename", "update_node", map[string]any{"id": id, "name": name}, bases[i])
		if got["saved"] != false {
			t.Fatal(got)
		}
		t.Logf("Agent %d tool returned in %s", i+1, time.Since(begin))
		step("visible", i, name)
		t.Logf("Agent %d to editor including paint %s", i+1, time.Since(begin))
	}
	step("layouts", names)
	begin := time.Now()
	step("person")
	for i := range ids {
		got := call(i, "read", "get_node", map[string]any{"id": ids[0], "depth": 0}, nil)
		if got["result"].(map[string]any)["width"] != float64(421) {
			t.Fatal(got)
		}
		bases[i] = got["sha256"]
		t.Logf("Person to agent %d %s", i+1, time.Since(begin))
	}

	offline.Store(true)
	front.CloseClientConnections()
	step("offline")
	cut := time.Now()
	for i, id := range ids {
		got := call(i, "offline", "update_node", map[string]any{"id": id, "name": []string{"Basket", "Shipping"}[i]}, bases[i])
		if got["saved"] != false {
			t.Fatal(got)
		}
	}
	if longCut > 0 {
		time.Sleep(time.Until(cut.Add(longCut)))
		t.Log("Pending offline edit", time.Since(cut))
	}
	offline.Store(false)
	step("rejoined")
	f.writeArguments(t, a, "save", map[string]any{"operation": "save"})
	if got := f.work.succeeded(t, a, "save-result"); got["saved"] != true {
		t.Fatal(got)
	}
	// Ensure a background save cannot mask a lost log. Only the next
	// exporter is unavailable. The room itself remains alive until stop.
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(launcher, launcher+".paused"); err != nil {
		t.Fatal(err)
	}
	step("pending")
	logs, err := filepath.Glob(filepath.Join(f.opts.StateDir, "design-rooms", "*", "current"))
	if err != nil || len(logs) != 1 {
		t.Fatal("missing journal", err)
	}
	info, err := os.Stat(logs[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Log("Journal bytes before restart", info.Size())
	offline.Store(true)
	front.CloseClientConnections()
	f.run.stop(t)
	if after, err := os.ReadFile(file); err != nil || !bytes.Equal(before, after) {
		t.Fatal("shutdown exported the edit", err)
	}
	if err = os.Rename(launcher+".paused", launcher); err != nil {
		t.Fatal(err)
	}
	f.run = startRunner(t, f.opts)
	f.leg = f.nextWelcomed(t, "the restarted drawing runner")
	f.waitService(t)
	step("disk")
	offline.Store(false)
	step("recovered")
	step("undo")
}
