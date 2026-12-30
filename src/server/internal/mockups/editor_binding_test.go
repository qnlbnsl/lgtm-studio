package mockups

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

type committedEditorReader struct{ t *testing.T }

func (r committedEditorReader) Call(_ context.Context, _ string, req machinecalls.Request) (machinecalls.Result, error) {
	read := req.Call.GetReadFile()
	if read.GetPath() != "design/example.fig" || read.GetCommit() != "recorded-commit" {
		r.t.Fatalf("The read request was %v.", req.Call)
	}
	bytes := []byte("Recorded design")
	return machinecalls.Result{
		Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{ReadFile: &linkv1.FileInfo{Size: uint64(len(bytes))}}},
		Data:  bytes,
	}, nil
}

func TestEditorReadIdentifiesItsCommittedDesignAndVersion(t *testing.T) {
	t.Parallel()
	s := New(Options{Machines: committedEditorReader{t}})
	handler := s.editorFile(target{repositoryID: "repository"}, editorFile{
		name: "design/example.fig", commit: "recorded-commit", read: place{machine: "machine", checkout: "checkout"},
	})
	reply := httptest.NewRecorder()
	handler.ServeHTTP(reply, httptest.NewRequest(http.MethodGet, "/files/example.fig", nil))
	if reply.Code != http.StatusOK || reply.Body.String() != "Recorded design" ||
		reply.Header().Get("Lgtm-Design-File") != "1" || reply.Header().Get("Lgtm-Design-Read-Only") != "1" || reply.Header().Get("ETag") == "" {
		t.Fatalf("The editor read returned %d with headers %v.", reply.Code, reply.Header())
	}
	reply = httptest.NewRecorder()
	handler.ServeHTTP(reply, httptest.NewRequest(http.MethodPut, "/files/example.fig", nil))
	if reply.Code != http.StatusMethodNotAllowed || reply.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("The committed revision accepted a write or advertised an invalid method: %d, %v", reply.Code, reply.Header())
	}
}
