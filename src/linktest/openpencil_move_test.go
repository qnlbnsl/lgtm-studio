package linktest

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired check uses the real link, Git and checkout writer with a stand-in for the
// document runtime. The image build separately exercises the pinned native tools.
// The isolated server and runner can take more than 20 seconds to start on a loaded host.
func TestOpenPencilMoveImportsAndEditsRecordedDesign(t *testing.T) {
	// Serial. This case changes the process environment.
	initial := moveDesignArchive(t, "Initial canvas")
	edited := moveDesignArchive(t, "Edited canvas")
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		httpErr := func() { http.Error(w, "Unexpected tool request", http.StatusBadRequest) }
		if req.URL.Path != "/tool" || req.ParseMultipartForm(1<<20) != nil {
			httpErr()
			return
		}
		defer req.MultipartForm.RemoveAll()
		document, header, err := req.FormFile("document")
		if err != nil {
			httpErr()
			return
		}
		defer document.Close()
		data, err := io.ReadAll(document)
		if err != nil || header.Filename != "document.fig" || !bytes.Equal(data, initial) {
			httpErr()
			return
		}
		var call struct {
			Operation, Tool string
			CanSave         bool
		}
		if json.Unmarshal([]byte(req.FormValue("request")), &call) != nil || call.Operation != "call" {
			httpErr()
			return
		}
		form := multipart.NewWriter(w)
		w.Header().Set("Content-Type", form.FormDataContentType())
		switch {
		case call.Tool == "list_pages" && !call.CanSave:
			_ = form.WriteField("result", `{"pages":[{"id":"1","name":"Inbox"}]}`)
		case call.Tool == "create_page" && call.CanSave:
			_ = form.WriteField("result", `{"id":"2","name":"Draft"}`)
			part, _ := form.CreateFormFile("document", "document.fig")
			_, _ = part.Write(edited)
		default:
			httpErr()
			return
		}
		_ = form.Close()
	}))
	t.Cleanup(runtime.Close)
	t.Setenv("LGTM_OPENPENCIL_TOOLS_URL", runtime.URL)

	f := newRestHFixture(t)
	f.plan(map[linkv1.AgentToolSet][][]sprintSevenAction{
		linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY: {
			{sevenText("The repository is ready.")},
			{
				restHCall("record_design", "import", "imported"),
				restHCall("openpencil", "inspect", "inspected"),
				restHCall("openpencil", "edit", "edited"),
				restHCall("openpencil", "stale-args", "stale"),
				sevenText("The design is recorded and the edit is saved."),
			},
		},
	})
	agent, start, _ := f.repositoryAgent(t, "Review the repository")
	f.log.wait(t, sprintSixWait, "the repository agent to become idle", agent, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_IDLE
	})
	restHCopy(t, "screens", f.checkout, restHMockFolder)
	if err := os.MkdirAll(filepath.Join(f.checkout, "design"), 0o700); err != nil {
		t.Fatal(err)
	}
	restAWrite(t, f.checkout, restHDesignFile, initial)
	commit := sprintNineCommit(t, f.checkout, "Keep the existing design archive")
	restAChange(t, "import the existing design", f.mockups.CreateDesignFile,
		&webv1.CreateDesignFileRequest{RepositoryId: f.repositoryID, ImportExisting: true})
	f.work.waitPrompt(t, start, "the request to import the existing design", "Import the repository's existing design file with record_design.")
	f.writeArguments(t, start, "import", map[string]any{
		"commit": commit, "file": restHDesignFile,
		"flows":  []any{map[string]any{"screen": "Inbox", "state": "Empty", "path": "mock/home-empty.html"}},
		"values": []any{map[string]any{"group": "palette", "name": "accent", "design_value": "#123456", "website_value": "#654321"}},
	})
	f.work.succeeded(t, start, "imported")
	file := f.designFile(t)
	if file.GetPath() != restHDesignFile || file.GetCommit() != commit ||
		len(file.GetFlows()) != 1 || len(file.GetValues()) != 1 {
		t.Fatalf("The imported file did not publish its path, commit, flow and token: %v", file)
	}
	flow := file.GetFlows()[0]
	frame := restARPC(t, "open the imported flow", f.mockups.OpenDesignFlowFrame, &webv1.OpenDesignFlowFrameRequest{
		RepositoryId: f.repositoryID, Commit: commit, Screen: flow.GetScreen(), State: flow.GetState(), Path: flow.GetPath(),
	}).GetFrame()
	if frame.GetUrl() == "" {
		t.Fatal("The recorded flow did not open a frame.")
	}
	f.writeArguments(t, start, "inspect", map[string]any{"operation": "call", "tool": "list_pages"})
	read := f.work.succeeded(t, start, "inspected")
	base := sha256.Sum256(initial)
	if read["sha256"] != hex.EncodeToString(base[:]) || read["saved"] != false {
		t.Fatalf("The inspection returned %v.", read)
	}
	edit := map[string]any{"operation": "call", "tool": "create_page", "base_sha256": read["sha256"], "arguments_json": `{"name":"Draft"}`}
	f.writeArguments(t, start, "edit", edit)
	saved := f.work.succeeded(t, start, "edited")
	sum := sha256.Sum256(edited)
	if saved["saved"] != true || saved["sha256"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("The guarded edit returned %v.", saved)
	}
	f.writeArguments(t, start, "stale-args", edit)
	stale := f.work.called(t, start, "stale")
	if !stale.refused() || !strings.Contains(stale.text(), "changed since you read it") {
		t.Fatalf("The stale edit was not refused: %v.", stale)
	}
	got, err := os.ReadFile(filepath.Join(f.checkout, restHDesignFile))
	if err != nil || !bytes.Equal(got, edited) {
		t.Fatalf("The checkout does not contain the acknowledged edit: %v.", err)
	}
}

func moveDesignArchive(t *testing.T, canvas string) []byte {
	t.Helper()
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for _, entry := range []struct{ name, content string }{
		{"canvas.fig", canvas}, {"thumbnail.png", "Preview"}, {"meta.json", `{"name":"Design"}`},
	} {
		file, err := archive.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, entry.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}
