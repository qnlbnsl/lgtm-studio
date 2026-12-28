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
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Starting the runner and its stand-in agent can take more than 20 seconds on a loaded host.
func TestDesignFileReportsTheCheckoutFonts(t *testing.T) {
	// Serial. This case changes the process environment.
	initial := restHDesignBytes(1)
	edited := restHDesignBytes(2)
	ready := make(chan struct{})
	var inspections atomic.Int32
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
		if inspections.Add(1) == 1 {
			select {
			case <-ready:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				t.Error("the first message waited for the font check")
			}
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
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		stream, err := f.mockups.WatchDesignFile(ctx, connect.NewRequest(&webv1.WatchDesignFileRequest{RepositoryId: f.repositoryID, InspectFonts: true}))
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		if !stream.Receive() {
			t.Fatal(stream.Err())
		}
		files := stream.Msg().GetAll().GetFiles()
		if len(files) != 1 || !files[0].Exists || len(files[0].MissingFontFamilies) != 0 {
			t.Fatalf("expected file before font report: %v", files)
		}
		select {
		case <-ready:
		default:
			close(ready)
		}
		if !stream.Receive() {
			t.Fatal(stream.Err())
		}
		saved := stream.Msg().GetSaved()
		if saved.GetPath() != files[0].Path || saved.GetCommit() != files[0].Commit {
			t.Fatal("report lost the file")
		}
		return saved
	}
	if first := readFonts(); !slices.Equal(first.GetMissingFontFamilies(), []string{"Example Display", "Example Sans"}) {
		t.Fatalf("The Design file view reported %v.", first.GetMissingFontFamilies())
	}
	if again := readFonts(); len(again.MissingFontFamilies) != 2 || inspections.Load() != 1 {
		t.Fatal("repeated font inspection for unchanged file")
	}
	if ordinary := f.designFile(t); len(ordinary.GetMissingFontFamilies()) != 0 {
		t.Fatalf("The ordinary record included font families: %v.", ordinary.GetMissingFontFamilies())
	}
	restAWrite(t, f.checkout, restHDesignFile, edited)
	if next := readFonts(); !next.GetUncommitted() || len(next.GetMissingFontFamilies()) != 0 {
		t.Fatalf("The refreshed view returned %v for the edited checkout.", next)
	}
}
