package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

func TestOpenPencilArgumentsStayInsideTheToolEnvelope(t *testing.T) {
	t.Parallel()
	for _, request := range []*linkv1.OpenPencilRequest{
		{Operation: "call", Tool: "openpencil/tool"},
		{Operation: "call", Tool: "list_pages", ArgumentsJson: "[]"},
		{Operation: "call", Tool: "list_pages", BaseSha256: "15"},
		{Operation: "list", ArgumentsJson: "{}"},
		{Operation: "describe"},
	} {
		if _, err := pencilInput(request); !errors.Is(err, errInvalid) {
			t.Errorf("The invalid tool request %v returned %v.", request, err)
		}
	}
	got, err := pencilInput(&linkv1.OpenPencilRequest{Operation: "call", Tool: "list_pages"})
	if err != nil || string(got.Arguments) != "{}" || got.CanSave {
		t.Fatalf("The read call became %v with %v.", got, err)
	}
	for _, level := range []webv1.PermissionLevel{
		webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
		webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE,
	} {
		if agents.CanSaveDrawing(level) {
			t.Errorf("The %s permission level can write through OpenPencil.", level)
		}
	}
}

func TestOpenPencilAdapterExchangesOnlyOneDocument(t *testing.T) {
	t.Parallel()
	original := []byte{0xff, 0x00, 0x11}
	after := []byte{0x02, 0x00, 0x11}
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/tool" {
			t.Error("The tool endpoint did not receive the request.")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		form, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		metadata, err := readPencilPart(form, "request", 1024)
		if err != nil || string(metadata) != `{"operation":"call","tool":"create_page","arguments":{"name":"Draft"},"canSave":true}` {
			t.Errorf("The runtime got metadata %s with %v.", metadata, err)
		}
		document, err := readPencilPart(form, "document", 1024)
		if err != nil || !slices.Equal(document, original) {
			t.Errorf("The runtime got a different document: %v with %v.", document, err)
		}
		reply := multipart.NewWriter(w)
		w.Header().Set("Content-Type", reply.FormDataContentType())
		_ = reply.WriteField("result", `{"id":"2"}`)
		part, _ := reply.CreateFormFile("document", "document.fig")
		_, _ = part.Write(after)
		_ = reply.Close()
	}))
	t.Cleanup(runtime.Close)
	service := New(Options{EditorToolsURL: runtime.URL})
	result, next, err := service.runOpenPencil(t.Context(),
		openPencilInput{Operation: "call", Tool: "create_page", Arguments: []byte(`{"name":"Draft"}`), CanSave: true}, ".fig", original)
	if err != nil || string(result) != `{"id":"2"}` || !slices.Equal(next, after) {
		t.Fatalf("The tool returned %s with document %v and error %v.", result, next, err)
	}
}

type guardedDesignMachine struct {
	t    *testing.T
	data []byte
}

func (m *guardedDesignMachine) Call(_ context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
	m.t.Helper()
	write := req.Call.GetWriteFile()
	if machine != "machine" || req.Call.GetCheckoutPath() != "/checkout" || write.GetPath() != "design/archive.fig" ||
		!req.Call.GetChanges() || !write.GetDesignFile() || uint64(len(req.Upload)) != write.GetSize() {
		m.t.Errorf("The guarded write became %v.", req.Call)
	}
	base := sha256.Sum256(m.data)
	result := machinecalls.Result{Reply: new(linkv1.CallReply)}
	if !bytes.Equal(base[:], write.GetBaseSha256()) {
		result.Reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED}}
		return result, nil
	}
	m.data = slices.Clone(req.Upload)
	digest := sha256.Sum256(m.data)
	result.Reply.Result = &linkv1.CallReply_WriteFile{WriteFile: &linkv1.WriteFileReply{Sha256: digest[:]}}
	return result, nil
}

func TestEditorAndOpenPencilShareTheGuardedCheckoutWrite(t *testing.T) {
	t.Parallel()
	machine := &guardedDesignMachine{t: t, data: []byte("original")}
	service := New(Options{Machines: machine})
	checkout := place{machine: "machine", checkout: "/checkout"}
	base := sha256.Sum256(machine.data)
	next := []byte("saved by the first caller")
	want := sha256.Sum256(next)
	got, status := service.writeDesignBytes(t.Context(), checkout, "first", "design/archive.fig", base[:], next)
	if status != http.StatusNoContent || !bytes.Equal(got, want[:]) {
		t.Fatalf("The first save returned %d and %x.", status, got)
	}
	_, status = service.writeDesignBytes(t.Context(), checkout, "other", "design/archive.fig", base[:], []byte("stale"))
	if status != http.StatusPreconditionFailed || !bytes.Equal(machine.data, next) {
		t.Fatalf("The stale save returned %d and left %q.", status, machine.data)
	}
}
