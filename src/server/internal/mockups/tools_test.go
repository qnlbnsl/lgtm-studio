package mockups

import (
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

func TestRecordPathsIncludeStatesAndComponents(t *testing.T) {
	t.Parallel()
	request := &linkv1.RecordMocksRequest{
		Commit: "0123456789abcdef0123456789abcdef01234567",
		Screens: []*linkv1.MockScreenRecord{{
			Id: "home", Name: "Home", Kind: linkv1.ScreenKind_SCREEN_KIND_PHONE, Path: "mock/home.html",
			States: []*linkv1.MockStateRecord{{Name: "Empty", Path: "mock/empty.html"}},
		}},
		Components: []*linkv1.MockComponentRecord{{
			Id: "button", Name: "Button", DemoPath: "mock/button.html", SourcePath: "src/button.ts",
		}},
	}
	paths, err := mockPaths(request)
	want := []string{"mock/home.html", "mock/empty.html", "mock/button.html", "src/button.ts"}
	if err != nil || !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, error = %v, want %v", paths, err, want)
	}
	request.Screens[0].States[0].Path = "mock/../outside.html"
	if _, err := mockPaths(request); err == nil {
		t.Fatal("a noncanonical state path was accepted")
	}
}

func TestScreenRevisionPreservesApprovalUntilChange(t *testing.T) {
	t.Parallel()
	approved := webv1.MockStatus_MOCK_STATUS_APPROVED
	old := &screenState{rev: 3, status: approved}
	rev, status := nextScreen(old, false)
	if rev != 3 || status != approved {
		t.Fatalf("unchanged screen = %d, %v", rev, status)
	}
	rev, status = nextScreen(old, true)
	if rev != 4 || status != webv1.MockStatus_MOCK_STATUS_CHANGED {
		t.Fatalf("changed screen = %d, %v", rev, status)
	}
	rev, status = nextScreen(nil, false)
	if rev != 1 || status != webv1.MockStatus_MOCK_STATUS_DRAFT {
		t.Fatalf("new screen = %d, %v", rev, status)
	}
}

func TestPreviewDependencyRefusalNamesTheFile(t *testing.T) {
	t.Parallel()
	const missing = "Commit the missing local preview file \"web/part.js\" or correct its reference."
	s := New(Options{Machines: designMachineFunc(func(_ string, req machinecalls.Request) machinecalls.Result {
		if !req.Call.GetResolveObjects().GetPreviewDependencies() {
			t.Error("no dependency check")
		}
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, PreviewPath: "web/part.js"}}}}
	})})
	_, err := s.resolveObjects(t.Context(), place{checkout: "/repo"}, strings.Repeat("a", 40), []string{"web/page.html"})
	if got := connect.CodeOf(publicError(err)); got != connect.CodeFailedPrecondition {
		t.Errorf("the restore would retry a missing dependency: %v", got)
	}
	reply, e := toolRefusal(err)
	if e != nil || reply.GetRefusal().GetSentence() != missing {
		t.Fatal(reply, e)
	}
}

func TestOutsidePreviewReference(t *testing.T) {
	t.Parallel()
	for ref, reason := range map[string]string{"public/other.js": "outside the folders", "../../outside.js": "leaves the repository"} {
		problem := previewFailure(&linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE, PreviewPath: ref})
		if problem == nil {
			t.Fatal("lost reference", ref)
		}
		reply, err := toolRefusal(problem)
		got := reply.GetRefusal().GetSentence()
		if err != nil || reply.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST || !strings.Contains(got, ref) || !strings.Contains(got, reason) || strings.Contains(got, "missing") {
			t.Errorf("%s: %q, %v", ref, got, err)
		}
	}
}
