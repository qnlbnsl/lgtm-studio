package linktest

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The message from LGTM Studio that asks an agent for the map, from the design's rule "Draw" and
// "Update".
const restGBuildMessage = "Build the codebase map with Floorplan in your checkout, or bring it up to date."

// The stand-in's map: Floorplan's page and its graph with 12 files, 3,456 lines, 3 parts and 2 links.
const (
	restGMapPage  = "<!doctype html><html><head><title>Codebase map</title></head><body><main id=\"floorplan\">The map of the code.</main></body></html>\n"
	restGMapGraph = `{"meta":{"generatedAt":"2026-12-02T10:11:12Z","counts":{"files":12,"loc":3456}},` +
		`"nodes":[{"id":"server"},{"id":"client"},{"id":"website"}],` +
		`"links":[{"source":"website","target":"server"},{"source":"client","target":"server"}]}`
)

// G4: "Draw" sends the lead the message, and the map shows "being built". The stand-in writes
// floorplan/index.html and graph.json and ends its turn. The map shows with its build time and
// counts, in a frame. A symbolic link in place of the page is refused.
//
// The check builds the client and the stand-in and starts a project lead, which can pass 20
// seconds on a loaded host.
func TestStageTwoRestG4Map(t *testing.T) {
	t.Parallel()
	f := newRestGFixture(t, true)
	nine := &sprintNineFixture{sprintSevenFixture: f.sprintSevenFixture, starts: make(map[string]int)}
	nine.plan9 = func(id string, start *linkv1.StartAgent, _ bool) sprintNineConfig {
		config := nine.base(id, start)
		config.Turns = [][]sprintNineAction{
			{nineText("The project is ready.")},
			{nineMark("building"), nineWait("draw"),
				nineWriteFile("floorplan/index.html", restGMapPage), nineWriteFile("floorplan/graph.json", restGMapGraph),
				nineText("The map is built.")},
		}
		return config
	}
	f.lifecycleFixture.mu.Lock()
	f.lifecycleFixture.scenario = nine.scenario
	f.lifecycleFixture.mu.Unlock()
	lead, start, project := f.createLead(t, "Draw the map of the code.")
	worktree := f.idle(t, lead).GetWorktreePath()
	if worktree == "" {
		t.Fatal("The project lead has no worktree.")
	}

	watch := f.watchMap(t, &webv1.WatchMapRequest{ProjectId: project})
	first := watch.until(t, 15*time.Second, "the first state of the map", func(*webv1.CodebaseMap) bool { return true })
	if first.GetState() != webv1.MapState_MAP_STATE_NONE || first.GetBuilding() || first.GetProjectId() != project {
		t.Errorf("The map before a build is %v, want no map that is not being built.", first)
	}
	_, err := f.maps.OpenMap(t.Context(), connect.NewRequest(&webv1.OpenMapRequest{ProjectId: project}))
	restARequireError(t, err, connect.CodeFailedPrecondition, "The map has not been built.")

	restAChange(t, "draw the map", f.maps.BuildMap, &webv1.BuildMapRequest{ProjectId: project})
	f.waitMarker(t, start, "building")
	watch.until(t, 15*time.Second, "the map to show that it is being built", func(m *webv1.CodebaseMap) bool {
		return m.GetBuilding()
	})
	if !slices.ContainsFunc(f.thread(t, lead), func(item *webv1.ThreadItem) bool { return item.GetText() == restGBuildMessage }) {
		t.Errorf("The lead's thread does not hold the message %q.", restGBuildMessage)
	}

	f.release(t, start, "draw")
	built := watch.until(t, 30*time.Second, "the built map", func(m *webv1.CodebaseMap) bool {
		return m.GetState() == webv1.MapState_MAP_STATE_READY && !m.GetBuilding()
	})
	facts := built.GetFacts()
	if built.GetSizeBytes() != uint64(len(restGMapPage)) || built.GetModifiedAt() == nil ||
		facts.GetGeneratedAt().AsTime() != time.Date(2026, 12, 2, 10, 11, 12, 0, time.UTC) ||
		facts.GetFiles() != 12 || facts.GetLines() != 3456 || facts.GetParts() != 3 || facts.GetLinks() != 2 {
		t.Errorf("The built map is %v, want the page's size and time, the build time 2026-12-02T10:11:12Z, "+
			"12 files, 3456 lines, 3 parts and 2 links.", built)
	}

	frame := restARPC(t, "open the map", f.maps.OpenMap, &webv1.OpenMapRequest{ProjectId: project}).GetFrame()
	restGFrameAddress(t, frame.GetUrl(), f.server.URL)
	tab := restGBrowser(newRestGJar(t))
	status, header, page := restGGet(t, tab, frame.GetUrl(), nil)
	if status != http.StatusOK || page != restGMapPage || !strings.Contains(header.Get("Content-Security-Policy"), "connect-src 'none'") {
		t.Errorf("The map's frame answered %d with %q and the policy %q, want the page with connect-src 'none'.",
			status, page, header.Get("Content-Security-Policy"))
	}
	if status, _, _ := restGGet(t, tab, restGAt(t, frame.GetUrl(), "/graph.json"), nil); status != http.StatusNotFound {
		t.Errorf("Another file of the map's folder answered %d, want 404.", status)
	}

	pagePath := filepath.Join(worktree, "floorplan", "index.html")
	elsewhere := filepath.Join(worktree, "floorplan", "elsewhere.html")
	if err := os.Rename(pagePath, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere.html", pagePath); err != nil {
		t.Fatal(err)
	}
	_, err = f.maps.OpenMap(t.Context(), connect.NewRequest(&webv1.OpenMapRequest{ProjectId: project}))
	restARequireError(t, err, connect.CodeFailedPrecondition, "The map's page is not a regular file.")
	if status, _, body := restGGet(t, tab, restGAt(t, frame.GetUrl(), "/"), nil); status != http.StatusNotFound || body == restGMapPage {
		t.Errorf("The open frame answered %d after the page became a symbolic link, want 404.", status)
	}
}

func newRestGJar(t *testing.T) http.CookieJar {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return jar
}

// restGMapWatch follows one map.
type restGMapWatch struct {
	mu     sync.Mutex
	latest *webv1.CodebaseMap
	ended  error
	update chan struct{}
}

func (f *restGFixture) watchMap(t *testing.T, request *webv1.WatchMapRequest) *restGMapWatch {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	client := lgtmv1connect.NewMapServiceClient(f.streams, f.server.URL)
	stream, err := client.WatchMap(ctx, connect.NewRequest(request))
	if err != nil {
		cancel()
		t.Fatalf("Could not watch the map: %v.", err)
	}
	w := &restGMapWatch{update: make(chan struct{}, 1)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for stream.Receive() {
			w.mu.Lock()
			w.latest = stream.Msg().GetMap()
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

// until waits for a state of the map that meets the condition, and returns it.
func (w *restGMapWatch) until(t *testing.T, within time.Duration, what string, condition func(*webv1.CodebaseMap) bool) *webv1.CodebaseMap {
	t.Helper()
	deadline := time.After(fixtureWait(t, within))
	for {
		w.mu.Lock()
		latest, ended := w.latest, w.ended
		w.mu.Unlock()
		if latest != nil && condition(latest) {
			return latest
		}
		if ended != nil {
			t.Fatalf("The watch of the map ended with %v while waiting for %s.", ended, what)
		}
		select {
		case <-w.update:
		case <-time.After(100 * time.Millisecond):
		case <-deadline:
			t.Fatalf("Timed out waiting for %s; the map is %v.", what, latest)
		}
	}
}
