package linktest

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/net/websocket"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	api "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func sharedEcho(t *testing.T) (*restGFixture, string, *pgxpool.Config) {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/ws", websocket.Handler(func(ws *websocket.Conn) { io.Copy(ws, ws) }))
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "page") })
	return sharedSite(t, mux)
}

func sharedSite(t *testing.T, mux http.Handler) (*restGFixture, string, *pgxpool.Config) {
	t.Helper()
	var config *pgxpool.Config
	a := newRestAWithOptions(t, false, servertest.Options{EphemeralDisplayPorts: true, ConfigurePostgres: func(c *pgxpool.Config) { config = c.Copy() }})
	restAChange(t, "enable sharing", a.page.SetRunnerRoles, &web.SetRunnerRolesRequest{Id: a.id, RunsAgents: true, RunsPreviews: true})
	streams := copyProjectHTTPClient(a.server.HTTPClient)
	streams.Timeout = 0
	f := &restGFixture{restAFixture: a, previews: api.NewPreviewServiceClient(a.server.HTTPClient, a.server.URL), streams: streams}
	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)
	port := site.Listener.Addr().(*net.TCPAddr).Port
	p := f.save(t, &web.SavePreviewRequest{RepositoryId: f.repositoryID, Name: "Echo", RunnerId: f.id, UseRunningSite: true, Port: uint32(port)})
	cmd := exec.CommandContext(t.Context(), buildSprintFiveOutputHelper(t), "share-preview", p.Id, strconv.Itoa(port))
	cmd.Env = []string{"LGTM_RUNNER_STATE_DIR=" + f.opts.StateDir}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	watch := f.watchPreviews(t, &web.WatchPreviewsRequest{RepositoryId: f.repositoryID})
	restAChange(t, "share site", f.previews.StartPreview, &web.StartPreviewRequest{Id: p.Id})
	watch.state(t, 15*time.Second, p.Id, web.PreviewState_PREVIEW_STATE_RUNNING)
	return f, p.Id, config
}

type echoFrame struct {
	page   *http.Client
	origin string
	socket *websocket.Config
	url    string
}

func newEchoFrame(t *testing.T, frame string) echoFrame {
	t.Helper()
	e, status := readEchoFrame(t, frame)
	if status != 200 {
		t.Fatal("frame page", status)
	}
	return e
}

// readEchoFrame opens the page of a frame. Only a page with the status 200 has a frame.
func readEchoFrame(t *testing.T, frame string) (echoFrame, int) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	page := restGBrowser(jar)
	if status, _, body := restGGet(t, page, frame, nil); status != 200 {
		return echoFrame{}, status
	} else if body != "page" {
		t.Fatal("frame page", body)
	}
	origin := strings.TrimSuffix(restGAt(t, frame, "/"), "/")
	cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(origin, "http")+"/ws", origin)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Header.Set("Cookie", restGCookieName(t, frame)+"="+restGFrameCookie(t, jar, frame))
	return echoFrame{page, origin, cfg, frame}, 200
}

func (e echoFrame) open(t *testing.T) *websocket.Conn {
	t.Helper()
	ws, err := e.socket.DialContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	return ws
}

func echoMessage(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	ws.SetDeadline(time.Now().Add(5 * time.Second))
	var answer string
	if websocket.Message.Send(ws, "update") != nil || websocket.Message.Receive(ws, &answer) != nil || answer != "update" {
		t.Fatal("existing socket stopped")
	}
}

func (e echoFrame) refused(t *testing.T, limit string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.origin+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header = http.Header{
		"Origin": {e.origin}, "Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="},
	}
	res, err := e.page.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("expected a %s limit, got %d", limit, res.StatusCode)
		return
	}
	body, err := io.ReadAll(res.Body)
	if err != nil || !strings.Contains(string(body), limit) {
		t.Errorf("missing %s refusal", limit)
	}
}

func TestPreviewSocketCapacity(t *testing.T) {
	t.Parallel()
	f, id, _ := sharedEcho(t)
	var first *websocket.Conn
	for frame := range 4 {
		e := newEchoFrame(t, f.open(t, id).Url)
		for n := range 4 {
			ws := e.open(t)
			if first == nil {
				first = ws
			}
			if n == 3 && frame == 0 {
				e.refused(t, "frame")
			}
		}
	}
	e := newEchoFrame(t, f.open(t, id).Url)
	e.refused(t, "machine")
	if _, err := f.files.ListFolder(t.Context(), connect.NewRequest(&web.ListFolderRequest{Checkout: f.main})); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := restGGet(t, e.page, e.origin+"/", nil); status != 200 {
		t.Fatalf("ordinary page returned %d", status)
	}
	echoMessage(t, first)
	first.Close()
	waitFor(t, 5*time.Second, "socket capacity to return", func() bool {
		ws, err := e.socket.DialContext(t.Context())
		if err != nil {
			return false
		}
		ws.Close()
		return true
	})
}

// expiringViewer opens the frame and a socket in a session that ends soon, and returns how long the socket
// can stay open. The end of a session is fixed when it is issued, so a slow machine can need longer than the
// session has to open them. A new session then gets twice the time.
func expiringViewer(t *testing.T, f *restGFixture, id string) (echoFrame, *websocket.Conn, time.Duration) {
	t.Helper()
	for left := 4 * time.Second; ; left *= 2 {
		end := time.Now().Add(left)
		token := installSession(t, f, end)
		client := copyProjectHTTPClient(f.server.HTTPClient)
		client.Jar, _ = cookiejar.New(nil)
		address, _ := url.Parse(f.server.URL)
		client.Jar.SetCookies(address, []*http.Cookie{{Name: restGSession, Value: token, Path: "/"}})
		reply, err := api.NewPreviewServiceClient(client, f.server.URL).OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: id}))
		if err == nil {
			var ws *websocket.Conn
			frame, status := readEchoFrame(t, reply.Msg.Frame.Url)
			if status != 200 {
				err = fmt.Errorf("the page returned %d", status)
			} else if ws, err = frame.socket.DialContext(t.Context()); err == nil {
				t.Cleanup(func() { ws.Close() })
				return frame, ws, time.Until(end) + 2*time.Second
			}
		}
		if time.Now().Before(end) || left > time.Minute {
			t.Fatalf("The session that lasts %v did not open the frame: %v", left, err)
		}
	}
}

// installSession issues a real session against an earlier database clock, preserving its binding. Only its
// remaining lifetime is short.
func installSession(t *testing.T, f *restGFixture, end time.Time) string {
	t.Helper()
	clock, obs, _ := authtest.ClockStore(t, end.Add(-auth.SessionMaxAgeSeconds*time.Second), auth.Migrations())
	pw, _ := auth.NewPassword(fixturePassword)
	token, err := auth.NewSessions(clock, pw).Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var verifier, salt, binding []byte
	var created time.Time
	if err := obs.QueryRow(t.Context(), "SELECT verifier,created_at,password_salt,password_binding FROM web_sessions").Scan(&verifier, &created, &salt, &binding); err != nil {
		t.Fatal(err)
	}
	if _, err := openObserver(t, f.server).Exec(t.Context(), "INSERT INTO web_sessions(verifier,created_at,password_salt,password_binding) VALUES($1,$2,$3,$4)", verifier, created, salt, binding); err != nil {
		t.Fatal("could not install expiring session")
	}
	return token
}

func (e echoFrame) ended(t *testing.T, ws *websocket.Conn, within time.Duration) {
	t.Helper()
	ws.SetReadDeadline(time.Now().Add(within))
	var msg string
	if err := websocket.Message.Receive(ws, &msg); err == nil {
		t.Error("socket still active")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Error("socket remained open")
	}
	if next, err := e.socket.DialContext(t.Context()); err == nil {
		next.Close()
		t.Error("new socket accepted")
	}
	for _, address := range []string{e.origin + "/", e.url} {
		if res, err := e.page.Get(address); err == nil {
			res.Body.Close()
			if res.StatusCode != 404 {
				t.Errorf("page returned %d", res.StatusCode)
			}
		}
	}
}

func TestPreviewFrameSessionEnds(t *testing.T) {
	t.Parallel()
	f, id, cfg := sharedEcho(t)
	opened := f.open(t, id)
	renew := func() (*connect.Response[web.OpenPreviewResponse], error) {
		return f.previews.OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: id, FrameId: opened.Id}))
	}
	if reply, err := renew(); err != nil || reply.Msg.Frame.Id != opened.Id || reply.Msg.Frame.Url != opened.Url || !reply.Msg.Frame.ExpiresAt.AsTime().After(opened.ExpiresAt.AsTime()) {
		t.Error("renewal did not extend the same frame")
	}
	original := newEchoFrame(t, opened.Url)
	live := original.open(t)
	expiring, expiringSocket, left := expiringViewer(t, f, id)
	t.Run("expiry", func(t *testing.T) { expiring.ended(t, expiringSocket, left) })
	echoMessage(t, live)
	f.server.Clients(t)
	if _, err := renew(); connect.CodeOf(err) != connect.CodeNotFound {
		t.Error("another session could renew the frame")
	}
	departing := newEchoFrame(t, f.open(t, id).Url)
	socket := departing.open(t)
	if _, err := api.NewSessionServiceClient(f.server.HTTPClient, f.server.URL).SignOut(t.Context(), connect.NewRequest(&web.SignOutRequest{})); err != nil {
		t.Fatal(err)
	}
	t.Run("sign out", func(t *testing.T) { departing.ended(t, socket, time.Second) })
	echoMessage(t, live)
	db, err := store.Open(t.Context(), cfg, store.ConnectionPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	changed, _ := auth.NewPassword(fixturePassword + "-changed")
	if err := auth.Reconcile(t.Context(), db, &changed); err != nil {
		t.Fatal(err)
	}
	t.Run("password", func(t *testing.T) { original.ended(t, live, 3*time.Second) })
}
