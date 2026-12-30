package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

type designMachineFunc func(string, machinecalls.Request) machinecalls.Result

func (f designMachineFunc) Call(_ context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
	return f(machine, req), nil
}

func TestEditorReadsTheCheckoutAndUsesItsEntityTag(t *testing.T) {
	t.Parallel()
	working := place{machine: "writer", checkout: "working-checkout"}
	content := []byte("Latest design")
	digest := sha256.Sum256(content)
	s := New(Options{Machines: designMachineFunc(func(machine string, req machinecalls.Request) machinecalls.Result {
		read := req.Call.GetReadFile()
		if machine != working.machine || req.Call.GetCheckoutPath() != working.checkout || read.GetPath() != "report.pen" || read.Commit != nil {
			t.Fatalf("The editor sent %v to %q.", req.Call, machine)
		}
		return machinecalls.Result{Data: content, Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{
			ReadFile: &linkv1.FileInfo{Size: uint64(len(content)), Sha256: digest[:]},
		}}}
	})})
	handler := s.editorFile(target{repositoryID: "repository"}, editorFile{
		name: "report.pen", commit: "recorded-commit", read: place{machine: "recorder", checkout: "recorded-checkout"}, writer: working,
	})
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, httptest.NewRequest(method, "/files/report.pen", nil))
		want := content
		if method == http.MethodHead {
			want = nil
		}
		if reply.Code != http.StatusOK || !bytes.Equal(reply.Body.Bytes(), want) || reply.Header().Get("Lgtm-Design-Read-Only") != "" || reply.Header().Get("ETag") != designETag(digest[:]) {
			t.Fatalf("The %s returned status %d, headers %v and body %q.", method, reply.Code, reply.Header(), reply.Body.Bytes())
		}
	}
}

func TestParseDesignETagRequiresAQuotedDigest(t *testing.T) {
	t.Parallel()
	digest := sha256.Sum256([]byte("Design"))
	tag := designETag(digest[:])
	if got := parseDesignETag(tag); !bytes.Equal(got, digest[:]) {
		t.Fatalf("The entity tag decoded to %x.", got)
	}
	for _, bad := range []string{"", "*", "W/" + tag, tag[1 : len(tag)-1], strings.ToUpper(tag), tag + ", " + tag} {
		if parseDesignETag(bad) != nil {
			t.Errorf("Accepted the invalid save tag %q.", bad)
		}
	}
}

func TestDesignFileComparesWorkingAndRecordedDigests(t *testing.T) {
	t.Parallel()
	original := sha256.Sum256([]byte("Original"))
	edited := sha256.Sum256([]byte("Edited"))
	modified := timestamppb.New(time.Unix(1_700_000_000, 0))
	for _, tc := range []struct {
		name        string
		current     []byte
		failure     linkv1.CallErrorKind
		uncommitted bool
	}{
		{name: "same bytes", current: original[:]},
		{name: "edited bytes", current: edited[:], uncommitted: true},
		{name: "removed file", failure: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, uncommitted: true},
		{name: "unavailable file", failure: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := New(Options{Machines: designMachineFunc(func(machine string, req machinecalls.Request) machinecalls.Result {
				stat := req.Call.GetStatFile()
				if stat.GetPath() != "report.pen" {
					t.Fatalf("The design stat sent %v.", req.Call)
				}
				info := &linkv1.FileInfo{Sha256: original[:]}
				switch {
				case machine == "writer" && stat.Commit == nil && req.Call.GetCheckoutPath() == "working":
					if tc.failure != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSPECIFIED {
						return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{
							Error: &linkv1.CallError{Kind: tc.failure},
						}}}
					}
					info.Sha256, info.ModifiedAt = tc.current, modified
				case machine == "recorder" && stat.GetCommit() == "recorded-commit" && req.Call.GetCheckoutPath() == "recorded":
				default:
					t.Fatalf("The design stat sent %v to %q.", req.Call, machine)
				}
				return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_StatFile{StatFile: info}}}
			})})
			file := s.withFileStat(t.Context(), designSnapshot{
				file:     &webv1.DesignFile{Exists: true, Path: "report.pen", Commit: "recorded-commit"},
				main:     place{machine: "writer", checkout: "working"},
				recorded: place{machine: "recorder", checkout: "recorded"},
			})
			if file.GetUncommitted() != tc.uncommitted || file.GetCommit() != "recorded-commit" ||
				(tc.current != nil && !file.GetModifiedAt().AsTime().Equal(modified.AsTime())) {
				t.Fatalf("The Design file returned %v.", file)
			}
		})
	}
}
