package linktest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks of sprint G of stage 2, part 9 (docs/specs/2026-12-02-rest-of-the-website-design.md):
// previews that a machine runs and the server shows in frames on display ports, and the codebase
// map that an agent builds. They run the real server and the real runner of sprint A's fixture,
// with the stand-in product of testdata/product as the product of a preview.
//
// The display ports of the fixture's server are the default range, 8790 to 8809. A frame takes
// the first port of the range that it can open, so checks that run side by side take different
// ports of the same range.

// The texts of the stand-in product, which testdata/product/main.go serves. A package main cannot
// be imported, so the check repeats them.
const (
	restGScript      = "document.getElementById('product').dataset.loaded = 'yes';\n"
	restGStyle       = "#product { color: rebeccapurple; }\n"
	restGFailureLine = "The stand-in product could not open its database."
	restGSession     = "lgtm_session"
	restGPlanted     = "planted-by-the-product"
)

type restGFixture struct {
	*restAFixture
	previews lgtmv1connect.PreviewServiceClient
	// streams has no time limit, so that a watch outlives the 35 seconds of a call.
	streams *http.Client
}

func newRestGFixture(t *testing.T, withAgents bool) *restGFixture {
	t.Helper()
	a := newRestAFixture(t, withAgents)
	restAChange(t, "enable previews", a.page.SetRunnerRoles, &webv1.SetRunnerRolesRequest{Id: a.id, RunsAgents: true, RunsPreviews: true})
	calls := copyProjectHTTPClient(a.server.HTTPClient)
	streams := copyProjectHTTPClient(a.server.HTTPClient)
	streams.Timeout = 0
	return &restGFixture{
		restAFixture: a,
		previews:     lgtmv1connect.NewPreviewServiceClient(calls, a.server.URL),
		streams:      streams,
	}
}

// restGProduct is the stand-in product, built once for a check.
type restGProduct struct {
	binary string
}

func buildRestGProduct(t *testing.T) restGProduct {
	t.Helper()
	path := filepath.Join(t.TempDir(), "product")
	ctx, cancel := fixtureContext(t, 2*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", path, "./testdata/product")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("Could not build the stand-in product: %v. %s", err, output)
	}
	return restGProduct{binary: path}
}

// command returns the preview's command, which records into a new folder, and that folder.
func (p restGProduct) command(t *testing.T, extra ...string) (string, string) {
	t.Helper()
	record := t.TempDir()
	parts := []string{restGQuote(p.binary), "-record", restGQuote(record)}
	parts = append(parts, extra...)
	t.Cleanup(func() { restGKillRecorded(record) })
	return strings.Join(parts, " "), record
}

// failing returns a command whose product prints a failure and exits.
func (p restGProduct) failing() string { return restGQuote(p.binary) + " -fail" }

func restGQuote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// restGProcesses mirrors processes.json of the stand-in product.
type restGProcesses struct {
	PID    int    `json:"pid"`
	Child  int    `json:"child"`
	Group  int    `json:"group"`
	Folder string `json:"folder"`
	Port   string `json:"port"`
}

func restGReadProcesses(t *testing.T, record string) restGProcesses {
	t.Helper()
	var processes restGProcesses
	waitFor(t, 15*time.Second, "the stand-in product's record of its processes", func() bool {
		data, err := os.ReadFile(filepath.Join(record, "processes.json"))
		return err == nil && json.Unmarshal(data, &processes) == nil && processes.PID > 0
	})
	return processes
}

// restGKillRecorded ends a product that a failed check left behind.
func restGKillRecorded(record string) {
	data, err := os.ReadFile(filepath.Join(record, "processes.json"))
	if err != nil {
		return
	}
	var processes restGProcesses
	if json.Unmarshal(data, &processes) != nil {
		return
	}
	if processes.Group > 1 {
		_ = syscall.Kill(-processes.Group, syscall.SIGKILL)
	}
	for _, pid := range []int{processes.PID, processes.Child} {
		if pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// restGGone reports whether a process has ended. A process that ended but was not yet reaped
// counts as ended.
func restGGone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	// The state follows the command's closing parenthesis.
	_, rest, ok := strings.Cut(string(data), ") ")
	return ok && strings.HasPrefix(rest, "Z")
}

func restGFreePort(t *testing.T) uint32 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return uint32(port)
}

// save adds or changes a preview of the fixture's repository with a request key.
func (f *restGFixture) save(t *testing.T, request *webv1.SavePreviewRequest) *webv1.Preview {
	t.Helper()
	return restAChange(t, "save the preview "+request.GetName(), f.previews.SavePreview, request).GetPreview()
}

// restGWatch follows the previews of one place.
type restGWatch struct {
	mu       sync.Mutex
	received bool
	latest   []*webv1.Preview
	seen     map[string][]webv1.PreviewState
	ended    error
	update   chan struct{}
}

func (f *restGFixture) watchPreviews(t *testing.T, request *webv1.WatchPreviewsRequest) *restGWatch {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	client := lgtmv1connect.NewPreviewServiceClient(f.streams, f.server.URL)
	stream, err := client.WatchPreviews(ctx, connect.NewRequest(request))
	if err != nil {
		cancel()
		t.Fatalf("Could not watch the previews: %v.", err)
	}
	w := &restGWatch{seen: make(map[string][]webv1.PreviewState), update: make(chan struct{}, 1)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for stream.Receive() {
			w.mu.Lock()
			switch change := stream.Msg().GetChange().(type) {
			case *webv1.WatchPreviewsResponse_All:
				w.received = true
				w.latest = change.All.GetPreviews()
			case *webv1.WatchPreviewsResponse_Saved:
				next := slices.Clone(w.latest)
				at := slices.IndexFunc(next, func(p *webv1.Preview) bool { return p.GetId() == change.Saved.GetId() })
				if at < 0 {
					next = append(next, change.Saved)
				} else {
					next[at] = change.Saved
				}
				w.latest = next
			case *webv1.WatchPreviewsResponse_RemovedId:
				w.latest = slices.DeleteFunc(slices.Clone(w.latest), func(p *webv1.Preview) bool { return p.GetId() == change.RemovedId })
			}
			for _, preview := range w.latest {
				states := w.seen[preview.GetId()]
				if len(states) == 0 || states[len(states)-1] != preview.GetState() {
					w.seen[preview.GetId()] = append(states, preview.GetState())
				}
			}
			w.mu.Unlock()
			select {
			case w.update <- struct{}{}:
			default:
			}
		}
		w.mu.Lock()
		w.ended = stream.Err()
		w.mu.Unlock()
	}()
	t.Cleanup(func() {
		cancel()
		_ = stream.Close()
		<-done
	})
	return w
}

// until waits for a list of previews that meets the condition, and returns it.
func (w *restGWatch) until(t *testing.T, within time.Duration, what string, condition func([]*webv1.Preview) bool) []*webv1.Preview {
	t.Helper()
	deadline := time.After(fixtureWait(t, within))
	for {
		w.mu.Lock()
		received, latest, ended := w.received, w.latest, w.ended
		w.mu.Unlock()
		if received && condition(latest) {
			return latest
		}
		if ended != nil {
			t.Fatalf("The watch of previews ended with %v while waiting for %s.", ended, what)
		}
		select {
		case <-w.update:
		case <-time.After(100 * time.Millisecond):
		case <-deadline:
			t.Fatalf("Timed out waiting for %s; the previews are %v.", what, latest)
		}
	}
}

// state waits until one preview has a state, and returns the preview.
func (w *restGWatch) state(t *testing.T, within time.Duration, id string, state webv1.PreviewState) *webv1.Preview {
	t.Helper()
	var found *webv1.Preview
	w.until(t, within, "the preview "+id+" to be "+state.String(), func(list []*webv1.Preview) bool {
		found = restGFind(list, id)
		return found != nil && found.GetState() == state
	})
	return found
}

// states returns the states that a preview has shown, in order.
func (w *restGWatch) states(id string) []webv1.PreviewState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]webv1.PreviewState(nil), w.seen[id]...)
}

func restGFind(list []*webv1.Preview, id string) *webv1.Preview {
	for _, preview := range list {
		if preview.GetId() == id {
			return preview
		}
	}
	return nil
}

// restGBrowser is a page's view of a frame: an HTTP/1.1 runner with a cookie jar, as a browser
// tab is. It speaks to a display port, never to the website.
func restGBrowser(jar http.CookieJar) *http.Client {
	return &http.Client{
		Jar:     jar,
		Timeout: 20 * time.Second,
		// A frame never redirects, and a redirect must not hide what the port answered.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
	}
}

// restGGet sends one request and returns its status, its headers and its body.
func restGGet(t *testing.T, client *http.Client, address string, header http.Header) (int, http.Header, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range header {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	response, err := client.Do(request)
	if err != nil {
		t.Errorf("GET %s failed: %v.", address, err)
		return 0, nil, ""
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Errorf("GET %s did not return its whole body: %v.", address, err)
	}
	return response.StatusCode, response.Header, string(body)
}

// restGAt returns the address of a path on a frame's port, without the key.
func restGAt(t *testing.T, frame, path string) string {
	t.Helper()
	parsed, err := url.Parse(frame)
	if err != nil {
		t.Fatal(err)
	}
	parsed.RawQuery = ""
	parsed.Path = path
	return parsed.String()
}

// restGFrameCookie returns the value of a frame's own cookie in a jar.
func restGFrameCookie(t *testing.T, jar http.CookieJar, frame string) string {
	t.Helper()
	parsed, err := url.Parse(frame)
	if err != nil {
		t.Fatal(err)
	}
	name := "lgtm_frame_" + parsed.Port()
	for _, cookie := range jar.Cookies(parsed) {
		if cookie.Name == name {
			return cookie.Value
		}
	}
	t.Errorf("The jar holds no cookie %s after the frame's first request.", name)
	return ""
}

// restGSessionCookie returns the website's session cookie from the fixture's jar.
func (f *restGFixture) sessionCookie(t *testing.T) string {
	t.Helper()
	website, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range f.server.HTTPClient.Jar.Cookies(website) {
		if cookie.Name == restGSession {
			return cookie.Value
		}
	}
	t.Fatal("The fixture's jar holds no session cookie of the website.")
	return ""
}

// restGPlace names the project or the repository of a preview.
type restGPlace struct{ projectID, repositoryID string }

// runningPreview saves a preview of a place that runs the stand-in product, starts it and waits
// until it runs. It returns the preview, the product's record folder and the watch. The fixture
// must have agents: only a runner with its agent supervisor of agents takes the commands of a preview.
func (f *restGFixture) runningPreview(t *testing.T, product restGProduct, where restGPlace, name string) (*webv1.Preview, string, *restGWatch) {
	t.Helper()
	watch := f.watchPreviews(t, &webv1.WatchPreviewsRequest{ProjectId: where.projectID, RepositoryId: where.repositoryID})
	command, record := product.command(t, "-delay", "1s")
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		// A failed check names what the runner said about previews, and what the product recorded.
		if logs, ok := f.opts.Stderr.(*diagnostics); ok {
			logs.mu.Lock()
			for _, entry := range logs.entries {
				if strings.Contains(entry.Message, "preview") || strings.Contains(entry.Code, "preview") {
					t.Logf("Runner diagnostic: %s %s %s", entry.Message, entry.Code, entry.Remedy)
				}
			}
			logs.mu.Unlock()
		}
		if entries, err := os.ReadDir(record); err == nil {
			for _, entry := range entries {
				t.Logf("The product recorded %s.", entry.Name())
			}
		}
	})
	preview := f.save(t, &webv1.SavePreviewRequest{ProjectId: where.projectID, RepositoryId: where.repositoryID,
		Name: name, Command: command, Port: restGFreePort(t), RunnerId: f.id})
	restAChange(t, "start the preview", f.previews.StartPreview, &webv1.StartPreviewRequest{Id: preview.GetId()})
	running := watch.state(t, 30*time.Second, preview.GetId(), webv1.PreviewState_PREVIEW_STATE_RUNNING)
	return running, record, watch
}

// open opens a frame of a running preview.
func (f *restGFixture) open(t *testing.T, id string) *webv1.PreviewFrame {
	t.Helper()
	frame := restARPC(t, "open the preview's frame", f.previews.OpenPreview, &webv1.OpenPreviewRequest{Id: id}).GetFrame()
	if frame.GetUrl() == "" {
		t.Fatal("The preview's frame has no address.")
	}
	return frame
}

// restGFrameAddress checks the shape of a frame's address: the display host, a display port of
// its own and a key of 32 bytes in base 32.
func restGFrameAddress(t *testing.T, frame, website string) {
	t.Helper()
	parsed, err := url.Parse(frame)
	if err != nil {
		t.Fatalf("The frame's address %q is not an address.", frame)
	}
	server, err := url.Parse(website)
	if err != nil {
		t.Fatal(err)
	}
	key := parsed.Query().Get("lgtm_frame")
	if parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == server.Port() ||
		parsed.Path != "/" || len(key) != 52 {
		t.Errorf("The frame's address is %q, want http://127.0.0.1:<a display port>/?lgtm_frame=<52 characters>.", frame)
	}
	if port, err := strconv.Atoi(parsed.Port()); err != nil || port < 8790 || port > 8809 {
		t.Errorf("The frame's port is %s, want a port of the default display range 8790 to 8809.", parsed.Port())
	}
}
