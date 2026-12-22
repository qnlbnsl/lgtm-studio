package mockups

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestRecordPageDoesNotMixRevisions(t *testing.T) {
	t.Parallel()
	record := &linkv1.RecordMocksRequest{Screens: []*linkv1.MockScreenRecord{{Id: "home", Name: strings.Repeat("é☀", 4100)}}}
	req := &linkv1.ReadDesignRecordRequest{Kind: "mockups"}
	var full strings.Builder
	for {
		page, err := recordPage(req, 4, record)
		if err != nil || !utf8.ValidString(page.Fragment) || page.Revision != 4 || len(page.Fragment) > recordPageBytes {
			t.Fatal("invalid page", err)
		}
		full.WriteString(page.Fragment)
		if page.NextCursor == nil {
			break
		}
		req.Cursor = page.NextCursor
		if _, err := recordPage(req, 5, record); err == nil {
			t.Fatal("mixed revisions")
		}
		if _, err := recordPage(req, 4, nil); err == nil {
			t.Fatal("missing record reused cursor")
		}
		if _, err := recordPage(req, 4, &linkv1.RecordMocksRequest{}); err == nil {
			t.Fatal("changed data reused cursor")
		}
	}
	var got linkv1.RecordMocksRequest
	if full.Len() < 2*recordPageBytes || protojson.Unmarshal([]byte(full.String()), &got) != nil || !proto.Equal(&got, record) {
		t.Fatal("lost mockups across pages")
	}
}

func TestVerifyDesignUsesCommittedFileAndRejectsMissingSource(t *testing.T) {
	t.Parallel()
	const file = "design/drawing.fig"
	commit := strings.Repeat("1", 40)
	saved := designRevision{place: place{machine: "client", checkout: "main"}, number: 2, record: &linkv1.RecordDesignRequest{Commit: commit, File: file, SourcePaths: []string{"design/briefs"}}}
	data := []byte("committed design")
	opened := false
	editor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var op openPencilInput
		if err := req.ParseMultipartForm(4096); err != nil {
			t.Error(err)
			return
		}
		defer req.MultipartForm.RemoveAll()
		if err := json.Unmarshal([]byte(req.FormValue("request")), &op); err != nil || op.Operation != "call" || op.Tool != "list_pages" || op.CanSave {
			t.Error("unexpected editor request", op)
		}
		out := multipart.NewWriter(w)
		w.Header().Set("Content-Type", out.FormDataContentType())
		_ = out.WriteField("result", `{"pages":[{},{}]}`)
		_ = out.Close()
	}))
	defer editor.Close()
	missing := false
	client := designMachineFunc(func(machine string, req machinecalls.Request) machinecalls.Result {
		if machine != "client" || req.Call.CheckoutPath != "main" {
			t.Fatal("wrong scope")
		}
		if check := req.Call.GetResolveObjects(); check != nil {
			if check.Commit != commit || len(check.Paths) != 2 || check.Paths[0] != file {
				t.Fatalf("unexpected paths %v", check)
			}
			objects := []string{commit, commit}
			if missing || slices.Equal(check.Paths, []string{file, file + "/missing-source"}) {
				objects[1] = ""
			} else if check.Paths[1] != "design/briefs" {
				t.Fatal("skipped supporting file")
			}
			return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ResolveObjects{ResolveObjects: &linkv1.ResolvedObjects{Objects: objects}}}}
		}
		if req.Call.GetReadFile().GetCommit() != commit || req.Call.GetReadFile().GetPath() != file {
			t.Fatalf("unexpected machine call %v", req.Call)
		}
		opened = true
		return machinecalls.Result{Data: data, Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{ReadFile: &linkv1.FileInfo{Size: uint64(len(data))}}}}
	})
	svc := New(Options{EditorToolsURL: editor.URL, Machines: client})
	proof := svc.verifyDesign(t.Context(), saved)
	if !proof.MissingRejected || !proof.PathsVerified || !opened || proof.Pages != 2 || proof.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatal(proof)
	}
	svc = New(Options{Machines: client})
	if got := svc.verifyDesign(t.Context(), saved); got.Editor != "unavailable" || got.Pages != 0 {
		t.Fatal(got)
	}
	opened = false
	missing = true
	if got := svc.verifyDesign(t.Context(), saved); got.PathsVerified || opened || got.Pages != 0 {
		t.Fatal(got)
	}
}
