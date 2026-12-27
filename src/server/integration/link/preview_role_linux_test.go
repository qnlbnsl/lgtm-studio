package linktest

import (
	"context"
	"errors"
	"net"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"golang.org/x/net/websocket"
)

// Use the website's installed Vite. A real file edit must arrive over the
// same display port and cookie as the page. No agent or checkout on the host.
func TestPreviewOnlyViteReload(t *testing.T) {
	t.Parallel()
	vite, err := filepath.Abs("../../../client/ui/node_modules/vite/bin/vite.js")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(vite); err != nil {
		t.Skip("Install the website dependencies to exercise Vite")
	}
	f := newRestGFixture(t, false)
	opts := newClient(t, new(diagnostics))
	id := join(t, f.page, opts, f.server.URL)
	approved, err := f.page.ApproveRunner(t.Context(), connect.NewRequest(&web.ApproveRunnerRequest{Id: id, Name: "Preview host", RunsPreviews: true}))
	if err != nil || !approved.Msg.Runner.RunsPreviews || approved.Msg.Runner.RunsAgents || approved.Msg.Runner.RunsTests {
		t.Fatal("preview approval", err)
	}
	startRunner(t, opts)
	waitForClient(t, f.page, id, web.RunnerState_RUNNER_STATE_ONLINE)
	port := restGFreePort(t)
	number := strconv.Itoa(int(port))
	req := &web.SavePreviewRequest{RepositoryId: f.repositoryID, Name: "Vite", RunnerId: id, Port: port, Command: "pnpm dev"}
	if _, err = f.previews.SavePreview(t.Context(), s1RepoKeyed(req)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("command on preview host: %v", err)
	}
	req.Command, req.UseRunningSite = "", true
	preview := f.save(t, req)
	if !preview.UseRunningSite {
		t.Fatal("lost the site type")
	}
	dir := t.TempDir()
	page := filepath.Join(dir, "index.html")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(page, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("<body>before</body>")
	cmd := exec.CommandContext(t.Context(), "node", vite, "--port", number, "--strictPort")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	address := net.JoinHostPort("localhost", number)
	listening := func() bool {
		conn, err := net.DialTimeout("tcp", address, time.Second)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}
	waitFor(t, 15*time.Second, "Vite", listening)
	watch := f.watchPreviews(t, &web.WatchPreviewsRequest{RepositoryId: f.repositoryID})
	start := func() {
		restAChange(t, "share site", f.previews.StartPreview, &web.StartPreviewRequest{Id: preview.Id})
	}
	start()
	// The command settlement and the runner's detailed report travel independently.
	watch.until(t, 15*time.Second, "local registration refusal", func(list []*web.Preview) bool {
		failed := restGFind(list, preview.Id)
		return failed != nil && failed.State == web.PreviewState_PREVIEW_STATE_FAILED && strings.Contains(failed.Error, "registration")
	})
	helper := buildSprintFiveOutputHelper(t)
	empty := exec.CommandContext(t.Context(), helper, "share-preview", preview.Id, strconv.Itoa(int(restGFreePort(t))))
	empty.Env = []string{"LGTM_RUNNER_STATE_DIR=" + opts.StateDir}
	if output, err := empty.CombinedOutput(); err == nil || !strings.Contains(string(output), "No application is listening") {
		t.Fatal("the command did not explain the missing listener")
	}
	local := func(args ...string) {
		t.Helper()
		command := exec.CommandContext(t.Context(), helper, args...)
		command.Env = []string{"LGTM_RUNNER_STATE_DIR=" + opts.StateDir}
		if err := command.Run(); err != nil {
			t.Fatal("local registration change failed", err)
		}
	}
	local("share-preview", preview.Id, number)
	start()
	watch.state(t, 15*time.Second, preview.Id, web.PreviewState_PREVIEW_STATE_RUNNING)
	ownTab := false
	open := func() (*web.PreviewFrame, *websocket.Conn) {
		t.Helper()
		opened, err := f.previews.OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: preview.Id, OwnTab: ownTab}))
		if err != nil {
			t.Fatal(err)
		}
		frame := opened.Msg.Frame
		jar, _ := cookiejar.New(nil)
		tab := restGBrowser(jar)
		if status, _, body := restGGet(t, tab, frame.Url, nil); status != 200 || !strings.Contains(body, "/@vite/client") {
			t.Fatalf("unexpected Vite page, status %d", status)
		}
		_, _, client := restGGet(t, tab, restGAt(t, frame.Url, "/@vite/client"), nil)
		match := regexp.MustCompile(`wsToken\s*=\s*"([^"]+)"`).FindStringSubmatch(client)
		if match == nil {
			t.Fatal("no Vite client token")
		}
		origin := strings.TrimSuffix(restGAt(t, frame.Url, "/"), "/")
		cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(origin, "http")+"/?token="+url.QueryEscape(match[1]), origin)
		if err != nil {
			t.Fatal("socket config")
		}
		cfg.Protocol = []string{"vite-hmr"}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if bad, err := cfg.DialContext(ctx); err == nil {
			bad.Close()
			t.Fatal("socket without cookie")
		}
		cfg.Header.Set("Cookie", restGCookieName(t, frame.Url)+"="+restGFrameCookie(t, jar, frame.Url))
		valid := cfg.Origin
		cfg.Origin, _ = url.Parse(f.server.URL)
		if bad, err := cfg.DialContext(ctx); err == nil {
			bad.Close()
			t.Fatal("cross-origin socket")
		}
		cfg.Origin = valid
		ws, err := cfg.DialContext(ctx)
		if err != nil {
			t.Fatal("Vite handshake failed")
		}
		t.Cleanup(func() { ws.Close() })
		ws.SetDeadline(time.Now().Add(10 * time.Second))
		var msg string
		if err = websocket.Message.Receive(ws, &msg); err != nil || !strings.Contains(msg, "connected") {
			t.Fatal("no Vite greeting", err)
		}
		return frame, ws
	}
	closed := func(ws *websocket.Conn) {
		t.Helper()
		ws.SetDeadline(time.Now().Add(4 * time.Second))
		var msg string
		var timeout net.Error
		if err := websocket.Message.Receive(ws, &msg); err == nil || errors.As(err, &timeout) && timeout.Timeout() {
			t.Fatalf("socket outlived its grant: %v", err)
		}
	}
	frame, ws := open()
	if err := websocket.Message.Send(ws, `{"type":"ping"}`); err != nil {
		t.Fatal(err)
	}
	write("<body>after</body>")
	var update string
	if err := websocket.Message.Receive(ws, &update); err != nil || !strings.Contains(update, "full-reload") {
		t.Fatal("no hot reload on edit", err)
	}
	restAChange(t, "release frame", f.previews.ReleasePreview, &web.ReleasePreviewRequest{Id: frame.Id})
	closed(ws)
	_, ws = open()
	local("unshare-preview", preview.Id)
	closed(ws)
	watch.state(t, 10*time.Second, preview.Id, web.PreviewState_PREVIEW_STATE_STOPPED)
	local("share-preview", preview.Id, number)
	start()
	watch.state(t, 15*time.Second, preview.Id, web.PreviewState_PREVIEW_STATE_RUNNING)
	// A page in a tab of its own ends with the role as well.
	ownTab = true
	_, ws = open()
	restAChange(t, "revoke preview", f.page.SetRunnerRoles, &web.SetRunnerRolesRequest{Id: id, RunsTests: true})
	closed(ws)
	watch.state(t, 10*time.Second, preview.Id, web.PreviewState_PREVIEW_STATE_STOPPED)
	if !listening() {
		t.Fatal("withdrawing Preview killed the independent server")
	}
	if _, err = f.previews.StartPreview(t.Context(), s1RepoKeyed(&web.StartPreviewRequest{Id: preview.Id})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("restart without Preview: %v", err)
	}
	restAChange(t, "restore preview", f.page.SetRunnerRoles, &web.SetRunnerRolesRequest{Id: id, RunsPreviews: true})
	start()
	watch.state(t, 15*time.Second, preview.Id, web.PreviewState_PREVIEW_STATE_RUNNING)
	_, ws = open()
	ws.Close()
}
