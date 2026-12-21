package mockups

import (
	"context"
	"crypto/sha256"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

func TestInspectFontsReadsTheWorkingDesignAndValidatesTheReport(t *testing.T) {
	t.Parallel()
	source := []byte("Working design")
	sum := sha256.Sum256(source)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.ParseMultipartForm(1024) != nil {
			t.Error("The editor did not get a multipart document.")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer req.MultipartForm.RemoveAll()
		file, header, err := req.FormFile("document")
		if err != nil || header.Filename != "document.pen" {
			t.Errorf("The editor did not get the Pencil document: %v.", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		body, err := io.ReadAll(file)
		if err != nil || string(body) != string(source) {
			t.Errorf("The editor read %q, want %q: %v.", body, source, err)
		}
		form := multipart.NewWriter(w)
		w.Header().Set("Content-Type", form.FormDataContentType())
		_ = form.WriteField("result", `["Example Sans","Example Display","Example Sans","","invalid\u0000name"]`)
		_ = form.Close()
	}))
	defer runtime.Close()
	machine := designMachineFunc(func(machine string, request machinecalls.Request) machinecalls.Result {
		read := request.Call.GetReadFile()
		if machine != "writer" || request.Call.GetCheckoutPath() != "working" || read.GetPath() != "design.pen" || read.Commit != nil {
			t.Fatalf("The font check tried to read %v from %q.", request.Call, machine)
		}
		return machinecalls.Result{Data: source, Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{
			ReadFile: &linkv1.FileInfo{Size: uint64(len(source)), Sha256: sum[:]},
		}}}
	})
	service := New(Options{EditorToolsURL: runtime.URL, Machines: machine})
	file := editorFile{name: "design.pen", commit: "recorded-commit",
		writer: place{machine: "writer", checkout: "working"}, read: place{machine: "recorder", checkout: "recorded"}}
	if got := service.inspectFonts(context.Background(), file); !slices.Equal(got, []string{"Example Display", "Example Sans"}) {
		t.Fatalf("The font report was %q.", got)
	}
}
