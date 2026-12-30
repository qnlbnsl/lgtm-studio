package linktest

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The paired checks of sprint H of the rest of the website (docs/specs/2026-12-02-rest-of-the-website-design.md,
// "Paired checks", H1 to H5): mockups and the design file. They run the real server and the real
// runner against a real PostgreSQL, with the stand-in for the harness and a real Git. They build on
// the fixture of sprint A, because its relay passes the service stream, which the server uses to
// check the paths of a record at its commit and to read the pages that a frame serves.
//
// The checks choose these readings of the design:
//   - "A designer or a lead records mockups." The agents have no designer role, so the project's
//     lead is the designer of its screens, as item s2-rest-H-2 recorded.
//   - The test writes and commits the pages in the agent's checkout, because the stand-in has no
//     action that commits, and then hands the agent's waiting call the commit through its arguments
//     file.
//   - The arguments of a tool are the fields of its request in tools.proto by their names, and an
//     enumeration is its lowercase word, as the runner's schemas of sprint H define them.
//   - "Thumbnails are frames drawn small." A thumbnail is shown when a frame of the screen opens
//     and serves the screen's page.

const (
	restHMockFolder = "mock"
	restHDesignFile = "design/app.fig"
	restHFeedback   = "Make the start button larger."
	restHReply      = "The start button is larger in revision 1."
)

// restHFixture is the fixture of sprint A with a runner of MockupService and a runner for frames.
type restHFixture struct {
	*restAFixture
	mockups lgtmv1connect.MockupServiceClient
	frames  *http.Client
}

func newRestHFixture(t *testing.T, configure ...func(*runnertest.Options)) *restHFixture {
	t.Helper()
	a := newRestAWithOptions(t, true, servertest.Options{}, configure...)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal("The fixture could not create the cookie jar of its frames.")
	}
	return &restHFixture{
		restAFixture: a,
		mockups:      lgtmv1connect.NewMockupServiceClient(copyProjectHTTPClient(a.server.HTTPClient), a.server.URL),
		frames:       &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}},
	}
}

// plan installs the turns of every later start, by the tool set of the start.
func (f *restHFixture) plan(turns map[linkv1.AgentToolSet][][]sprintSevenAction) {
	f.setPlan(func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if f.starts(start.GetAgentId()) == 1 {
			config.Turns = turns[start.GetToolSet()]
		}
		return config
	})
}

// starts counts the starts of an agent that the runner received, this one included.
func (f *restHFixture) starts(agentID string) int {
	f.sprintSixFixture.planMu.Lock()
	ids := slices.Clone(f.sprintSixFixture.starts)
	f.sprintSixFixture.planMu.Unlock()
	f.planMu.Lock()
	defer f.planMu.Unlock()
	count := 0
	for _, id := range ids {
		if f.startCommands[id].GetAgentId() == agentID {
			count++
		}
	}
	return count
}

// designerLead creates a project whose lead runs the turns of a lead, and returns the lead, its
// start, the project and the lead's worktree. The lead is working while it waits for its first
// call's arguments, so the worktree comes from the watch of agents.
func (f *restHFixture) designerLead(t *testing.T, goal string) (lead, start, project, worktree string) {
	t.Helper()
	lead, start, project = f.createLead(t, goal)
	agent := f.log.wait(t, sprintSixWait, "the lead's worktree", lead, func(agent *webv1.Agent) bool {
		return agent.GetWorktreePath() != ""
	})
	return lead, start, project, agent.GetWorktreePath()
}

// repositoryAgent creates the repository's agent in the main checkout, and returns it, its start and
// its project.
func (f *restHFixture) repositoryAgent(t *testing.T, goal string) (agent, start, project string) {
	t.Helper()
	f.waitChoice(t)
	waitFor(t, sprintSixWait, "the machine to accept the repository agent", func() bool {
		reply, err := f.projects.CreateProject(t.Context(), s1RepoKeyed(&webv1.CreateProjectRequest{
			RunnerId: f.id, RepositoryId: f.repositoryID, Goal: goal, Harness: "claude",
			Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
		}))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused the repository agent (%s: %v).", connect.CodeOf(err), err)
		}
		agent, project = reply.Msg.GetLeadAgentId(), reply.Msg.GetProjectId()
		return true
	})
	start, command := f.startAgentOf(t, agent)
	if command.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY {
		t.Fatal("The repository agent did not start with the repository's tools.")
	}
	return agent, start, project
}

// restHCopy copies the files of a folder of testdata/mockups into a folder of a checkout.
func restHCopy(t *testing.T, from, checkout, to string) {
	t.Helper()
	source := filepath.Join("testdata", "mockups", from)
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(checkout, filepath.FromSlash(to))
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(source, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, entry.Name()), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// restHDesignBytes is an OpenPencil file as the check sees it: bytes that are not text.
func restHDesignBytes(seed byte) []byte {
	data := make([]byte, 4096)
	for i := range data {
		data[i] = byte(i*31) ^ seed
	}
	data[0], data[1] = 0xff, 0x00
	return data
}

// restHMocks returns the arguments of record_mocks for the fixture's pages at a commit: Home on a
// phone with its state Empty, Settings on a desktop, the component Button, and one data field.
func restHMocks(commit string, extra ...map[string]any) map[string]any {
	screens := []any{
		map[string]any{"id": "home", "name": "Home", "kind": "phone", "path": "mock/home.html", "note": "The first screen.",
			"states": []any{map[string]any{"name": "Empty", "path": "mock/home-empty.html"}}},
		map[string]any{"id": "settings", "name": "Settings", "kind": "desktop", "path": "mock/settings.html"},
	}
	for _, screen := range extra {
		screens = append(screens, screen)
	}
	return map[string]any{
		"commit":  commit,
		"screens": screens,
		"components": []any{map[string]any{"id": "button", "name": "Button", "real": true,
			"demo_path": "mock/button.html", "screen_ids": []any{"home", "settings"}, "note": "The primary button."}},
		"fields": []any{map[string]any{"entity": "Project", "name": "goal", "sample": "Ship the website",
			"match": "differs", "note": "The schema calls it objective.", "screen_ids": []any{"home"}}},
		"note": "The first screens.",
	}
}

// restHCall is a call of the stand-in whose arguments the check writes later.
func restHCall(tool, arguments, result string) sprintSevenAction {
	return sevenCall(sprintSevenCall{Tool: tool, ArgumentsFile: arguments, Result: result})
}

// mockState returns the mockups of a project or a repository as a new watch shows them first, or
// nil when none are recorded.
func (f *restHFixture) mockState(t *testing.T, request *webv1.WatchMockupsRequest) *webv1.MockupState {
	t.Helper()
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	watch, err := f.mockups.WatchMockups(ctx, connect.NewRequest(request))
	if err != nil {
		t.Fatalf("WatchMockups failed: %v", err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("WatchMockups sent nothing: %v", watch.Err())
	}
	states := watch.Msg().GetAll().GetStates()
	if len(states) == 0 {
		return nil
	}
	return states[0]
}

// waitMocks waits until the watch of mockups shows a state that holds.
func (f *restHFixture) waitMocks(t *testing.T, request *webv1.WatchMockupsRequest, what string, ready func(*webv1.MockupState) bool) *webv1.MockupState {
	t.Helper()
	var state *webv1.MockupState
	waitFor(t, sprintSixWait, what, func() bool {
		state = f.mockState(t, request)
		return state != nil && ready(state)
	})
	return state
}

func restHProject(project string) *webv1.WatchMockupsRequest {
	return &webv1.WatchMockupsRequest{ProjectId: project}
}

func restHScreen(state *webv1.MockupState, id string) *webv1.MockScreen {
	if index := slices.IndexFunc(state.GetScreens(), func(screen *webv1.MockScreen) bool { return screen.GetId() == id }); index >= 0 {
		return state.GetScreens()[index]
	}
	return nil
}

// openFrame opens a mockup frame and returns its address at the server that answers the calls.
func (f *restHFixture) openFrame(t *testing.T, request *webv1.OpenMockFrameRequest) string {
	t.Helper()
	reply := restARPC(t, "open a mockup frame", f.mockups.OpenMockFrame, request)
	if !strings.HasPrefix(reply.GetFrame().GetUrl(), "/frames/") {
		t.Fatalf("OpenMockFrame returned the address %q for %v.", reply.GetFrame().GetUrl(), request)
	}
	return f.server.URL + reply.GetFrame().GetUrl()
}

// fetch reads an address of a frame with the cookies of earlier requests to it.
func (f *restHFixture) fetch(t *testing.T, address string) (int, string, http.Header) {
	t.Helper()
	response, err := f.frames.Get(address)
	if err != nil {
		t.Fatalf("Could not read the frame: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("Could not read the frame's body: %v", err)
	}
	return response.StatusCode, string(body), response.Header
}

// requirePage opens a frame and requires that its page holds a text.
func (f *restHFixture) requirePage(t *testing.T, what string, request *webv1.OpenMockFrameRequest, text string) string {
	t.Helper()
	address := f.openFrame(t, request)
	status, body, _ := f.fetch(t, address)
	if status != http.StatusOK || !strings.Contains(body, text) {
		t.Errorf("The frame of %s answered %d without %q: %.200s", what, status, text, body)
	}
	return address
}

// frameAsset reads a relative path of a frame that is already open, as its page does: against the
// frame's address, which carries a mockup's key in its path.
func (f *restHFixture) frameAsset(t *testing.T, frame, name string) (int, string) {
	t.Helper()
	address, err := url.Parse(frame)
	if err != nil {
		t.Fatal(err)
	}
	status, body, _ := f.fetch(t, address.ResolveReference(&url.URL{Path: name}).String())
	return status, body
}

func frameOrigin(frame string) (string, error) {
	scheme, rest, ok := strings.Cut(frame, "://")
	if !ok {
		return "", fmt.Errorf("the frame address %q has no scheme", frame)
	}
	host, _, _ := strings.Cut(rest, "/")
	return scheme + "://" + host, nil
}
