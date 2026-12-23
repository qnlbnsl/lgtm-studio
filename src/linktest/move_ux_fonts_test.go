package linktest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Starting the runner and its stand-in agent can take more than 20 seconds on a loaded host.
func TestDesignFileReportsTheCheckoutFonts(t *testing.T) {
	// Serial. This case changes the process environment.
	initial := restHDesignBytes(1)
	edited := restHDesignBytes(2)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool" || r.ParseMultipartForm(1<<20) != nil {
			http.Error(w, "Expected a document request.", http.StatusBadRequest)
			return
		}
		defer r.MultipartForm.RemoveAll()
		doc, header, err := r.FormFile("document")
		var request struct {
			Operation string
			CanSave   bool
		}
		if err != nil || header.Filename != "document.fig" ||
			json.Unmarshal([]byte(r.FormValue("request")), &request) != nil ||
			request.Operation != "inspect_fonts" || request.CanSave {
			http.Error(w, "Expected a read-only font inspection.", http.StatusBadRequest)
			return
		}
		defer doc.Close()
		data, err := io.ReadAll(doc)
		if err != nil {
			http.Error(w, "Could not read the document.", http.StatusBadRequest)
			return
		}
		var names string
		switch {
		case bytes.Equal(data, initial):
			names = `["Example Sans", "Example Display", "Example Sans"]`
		case bytes.Equal(data, edited):
			names = `[]`
		default:
			http.Error(w, "Unexpected document bytes.", http.StatusBadRequest)
			return
		}
		form := multipart.NewWriter(w)
		w.Header().Set("Content-Type", form.FormDataContentType())
		_ = form.WriteField("result", names)
		_ = form.Close()
	}))
	t.Cleanup(runtime.Close)
	t.Setenv("LGTM_OPENPENCIL_TOOLS_URL", runtime.URL)

	f := newRestHFixture(t)
	f.plan(map[linkv1.AgentToolSet][][]sprintSevenAction{
		linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY: {{restHCall("record_design", "design", "designed")}},
	})
	if err := os.MkdirAll(filepath.Dir(filepath.Join(f.checkout, restHDesignFile)), 0o700); err != nil {
		t.Fatal(err)
	}
	restAWrite(t, f.checkout, restHDesignFile, initial)
	commit := sprintNineCommit(t, f.checkout, "Record a design with missing fonts")
	_, start, _ := f.repositoryAgent(t, "Record the design")
	f.writeArguments(t, start, "design", map[string]any{"commit": commit, "file": restHDesignFile})
	f.work.succeeded(t, start, "designed")

	readFonts := func() *webv1.DesignFile {
		t.Helper()
		view := partThreeASnapshot(t, "the design file font report", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchDesignFileResponse], error) {
			return f.mockups.WatchDesignFile(ctx, connect.NewRequest(&webv1.WatchDesignFileRequest{RepositoryId: f.repositoryID, InspectFonts: true}))
		})
		return view.GetAll().GetFiles()[0]
	}
	if first := readFonts(); !slices.Equal(first.GetMissingFontFamilies(), []string{"Example Display", "Example Sans"}) {
		t.Fatalf("The Design file view reported %v.", first.GetMissingFontFamilies())
	}
	if ordinary := f.designFile(t); len(ordinary.GetMissingFontFamilies()) != 0 {
		t.Fatalf("The ordinary record included font families: %v.", ordinary.GetMissingFontFamilies())
	}
	restAWrite(t, f.checkout, restHDesignFile, edited)
	if next := readFonts(); !next.GetUncommitted() || len(next.GetMissingFontFamilies()) != 0 {
		t.Fatalf("The refreshed view returned %v for the edited checkout.", next)
	}
}
