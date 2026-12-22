package linktest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	restHEditorPage    = "<!doctype html><title>Stand-in editor</title><p>OpenPencil stand-in</p>"
	restHCreateMessage = "Create the repository's design file with OpenPencil, commit it, and record it with record_design."
)

// restHEditor stands in for the stack's OpenPencil service: a static page that records what each
// request carried.
type restHEditor struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (e *restHEditor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	e.requests = append(e.requests, r.Clone(r.Context()))
	e.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, restHEditorPage)
}

func (e *restHEditor) seen() []*http.Request {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.requests)
}

// H4 and H5: the repository agent records the repository's mockups and its design file, the owner
// reads them and asks for the file, and the owner opens and saves the file in the stack's editor.
// The server reads the editor's address at its start, so the check sets it before the fixture
// starts the server and runs no case beside it in its process. A real client, two agents and three
// records take more than 20 seconds on a loaded host.
func TestStageTwoRestHRepositoryDesign(t *testing.T) {
	// Serial. This case changes the process environment.
	editor := new(restHEditor)
	editorServer := httptest.NewServer(editor)
	t.Cleanup(editorServer.Close)
	t.Setenv("LGTM_OPENPENCIL_URL", editorServer.URL)

	f := newRestHFixture(t)
	f.plan(map[linkv1.AgentToolSet][][]sprintSevenAction{
		linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD: {{
			restHCall("record_mocks", "mocks-1", "recorded-1"),
			sevenText("The project's mockups are recorded."),
		}},
		linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY: {{
			restHCall("record_mocks", "repo-mocks", "repo-recorded"),
			restHCall("record_design", "design", "designed"),
			restHCall("read_design_record", "verify-design", "verified-design"),
			sevenText("The repository's design is recorded."),
		}},
	})
	// The repository agent starts first, because a lead's start holds the main checkout that the
	// repository agent's start claims. The lead's worktree starts from the main checkout before the
	// design is committed there.
	repoAgent, repoStart, _ := f.repositoryAgent(t, "Keep the repository's design")
	_, leadStart, project, worktree := f.designerLead(t, "Change the screens of the repository")
	design := restHDesignBytes(1)
	var mainCommit string

	t.Run("H4", func(t *testing.T) {
		// Serial. The parent changes the process environment.
		restHCopy(t, "screens", f.checkout, restHMockFolder)
		if err := os.MkdirAll(filepath.Join(f.checkout, "design"), 0o700); err != nil {
			t.Fatal(err)
		}
		restAWrite(t, f.checkout, restHDesignFile, design)
		mainCommit = sprintNineCommit(t, f.checkout, "Draw the repository's design")
		f.writeArguments(t, repoStart, "repo-mocks", restHMocks(mainCommit))
		f.work.succeeded(t, repoStart, "repo-recorded")
		f.writeArguments(t, repoStart, "design", map[string]any{
			"commit": mainCommit, "file": restHDesignFile,
			"flows": []any{map[string]any{"screen": "Home", "state": "Empty", "path": "mock/home-empty.html"}},
			"components": []any{map[string]any{"name": "Button", "group": "Actions", "rows": []any{"Primary", "Secondary"},
				"columns": []any{"Default", "Hover"}, "property": "state", "demo_path": "mock/button.html"}},
			"values": []any{
				map[string]any{"group": "palette", "name": "accent", "design_value": "#3366ff", "website_value": "#3366ff"},
				map[string]any{"group": "type", "name": "body", "design_value": "15px", "website_value": "14px"},
			},
		})
		if designed := f.work.succeeded(t, repoStart, "designed"); designed["revision"] == nil {
			t.Errorf("record_design returned no revision: %v", designed)
		}

		f.writeArguments(t, repoStart, "verify-design", map[string]any{"kind": "verify_design"})
		read := f.work.succeeded(t, repoStart, "verified-design")
		var proof struct {
			Commit   string
			Paths    bool   `json:"paths_verified"`
			Rejected bool   `json:"missing_source_rejected"`
			Digest   string `json:"drawing_sha256"`
		}
		fragment, _ := read["fragment"].(string)
		if json.Unmarshal([]byte(fragment), &proof) != nil || !proof.Paths || !proof.Rejected || proof.Commit != mainCommit || len(proof.Digest) != 64 {
			t.Fatalf("missing committed file evidence: %v", read)
		}

		// The project changes Home and Settings, which it has not had approved.
		restHCopy(t, "screens", worktree, restHMockFolder)
		restHCopy(t, "revised", worktree, restHMockFolder)
		f.writeArguments(t, leadStart, "mocks-1", restHMocks(sprintNineCommit(t, worktree, "Change Home")))
		f.work.succeeded(t, leadStart, "recorded-1")
		repository := &webv1.WatchMockupsRequest{RepositoryId: f.repositoryID}
		state := f.waitMocks(t, repository, "the uses of the repository's screens", func(state *webv1.MockupState) bool {
			return len(state.GetUses()) == 2 && !slices.ContainsFunc(state.GetUses(), func(use *webv1.ScreenUse) bool {
				return len(use.GetProjectIds()) == 0
			})
		})
		if state.GetCommit() != mainCommit || len(state.GetScreens()) != 2 {
			t.Errorf("The repository's design shows %d screens at %q, want 2 at %q.", len(state.GetScreens()), state.GetCommit(), mainCommit)
		}
		for _, use := range state.GetUses() {
			if !slices.Equal(use.GetProjectIds(), []string{project}) {
				t.Errorf("The screen %s lists the projects %v, want %s.", use.GetScreenId(), use.GetProjectIds(), project)
			}
		}

		file := f.designFile(t)
		if !file.GetExists() || file.GetPath() != restHDesignFile || file.GetCommit() != mainCommit || file.ModifiedAt == nil {
			t.Errorf("The design file shows %v, want %s at %s with its last change.", file, restHDesignFile, mainCommit)
		}
		if len(file.GetFlows()) != 1 || file.GetFlows()[0].GetPath() != "mock/home-empty.html" ||
			len(file.GetComponents()) != 1 || !slices.Equal(file.GetComponents()[0].GetRows(), []string{"Primary", "Secondary"}) ||
			len(file.GetValues()) != 2 || file.GetValues()[1].GetGroup() != webv1.DesignGroup_DESIGN_GROUP_TYPE ||
			file.GetValues()[1].GetDesignValue() != "15px" || file.GetValues()[1].GetWebsiteValue() != "14px" {
			t.Errorf("The design file lists %v, %v and %v, want the recorded flow, component and values.",
				file.GetFlows(), file.GetComponents(), file.GetValues())
		}

		restAChange(t, "ask for the design file", f.mockups.CreateDesignFile, &webv1.CreateDesignFileRequest{RepositoryId: f.repositoryID})
		f.work.waitPrompt(t, repoStart, "the request for the design file in the repository agent's session", restHCreateMessage)
		f.waitThread(t, repoAgent, "the request for the design file from LGTM Studio", func(items []*webv1.ThreadItem) bool {
			return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
				return item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO && strings.Contains(item.GetText(), restHCreateMessage)
			})
		})
	})
	if mainCommit == "" {
		t.Fatal("H4 recorded no design file, so H5 cannot open it.")
	}

	t.Run("H5", func(t *testing.T) {
		// Serial. The parent changes the process environment.
		frame := restARPC(t, "open the design editor", f.mockups.OpenDesignEditor,
			&webv1.OpenDesignEditorRequest{RepositoryId: f.repositoryID}).GetFrame().GetUrl()
		address, err := url.Parse(frame)
		if err != nil || address.Query().Get("file") == "" {
			t.Fatalf("The editor's frame %q names no design file.", frame)
		}
		status, body, _ := f.fetch(t, frame)
		if status != http.StatusOK || body != restHEditorPage {
			t.Errorf("The editor's frame answered %d: %.200s", status, body)
		}
		for _, request := range editor.seen() {
			if request.Header.Get("Cookie") != "" || request.URL.Query().Has("file") || request.URL.Query().Has("lgtm_frame") {
				t.Errorf("The editor received %s with the cookie %q.", request.URL, request.Header.Get("Cookie"))
			}
		}

		fileAddress := address.Query().Get("file")
		origin, err := frameOrigin(frame)
		if err != nil || !strings.HasPrefix(fileAddress, origin+"/files/") {
			t.Fatalf("The design file %q is not served by the frame %q.", fileAddress, frame)
		}
		status, body, header := f.fetch(t, fileAddress)
		if status != http.StatusOK || body != string(design) || header.Get("ETag") == "" {
			t.Fatalf("The editor read the design file with %d, %d bytes and the tag %q.", status, len(body), header.Get("ETag"))
		}

		saved := restHDesignBytes(2)
		if status := f.saveDesign(t, fileAddress, origin, header.Get("ETag"), saved); status != http.StatusNoContent {
			t.Errorf("The editor's save answered %d, want 204.", status)
		}
		if data, err := os.ReadFile(filepath.Join(f.checkout, filepath.FromSlash(restHDesignFile))); err != nil || !bytes.Equal(data, saved) {
			t.Errorf("The repository agent's checkout holds %d bytes of the design file after the save (%v).", len(data), err)
		}
		f.work.noticeWith(t, repoAgent, repoAgent, "the repository agent's notice of the save", "The owner changed "+restHDesignFile+".")
		if status := f.saveDesign(t, fileAddress, origin, header.Get("ETag"), restHDesignBytes(3)); status != http.StatusPreconditionFailed {
			t.Errorf("A save on the version before the last save answered %d, want 412.", status)
		}
	})
}

// designFile returns the repository's design file as a new watch shows it first.
func (f *restHFixture) designFile(t *testing.T) *webv1.DesignFile {
	t.Helper()
	snapshot := partThreeASnapshot(t, "the design file", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchDesignFileResponse], error) {
		return f.mockups.WatchDesignFile(ctx, connect.NewRequest(&webv1.WatchDesignFileRequest{RepositoryId: f.repositoryID}))
	})
	files := snapshot.GetAll().GetFiles()
	if len(files) != 1 {
		t.Fatalf("WatchDesignFile sent %d files, want 1.", len(files))
	}
	return files[0]
}

// saveDesign puts the editor's bytes to the frame's file address, as the editor's save does.
func (f *restHFixture) saveDesign(t *testing.T, address, origin, tag string, content []byte) int {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPut, address, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("If-Match", tag)
	request.Header.Set("Lgtm-Request-Key", newPairedID())
	request.Header.Set("Origin", origin)
	request.Header.Set("Content-Type", "application/octet-stream")
	response, err := f.frames.Do(request)
	if err != nil {
		t.Fatalf("The editor's save failed: %v", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return response.StatusCode
}
