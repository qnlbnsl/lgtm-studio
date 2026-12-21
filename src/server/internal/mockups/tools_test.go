package mockups

import (
	"reflect"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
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
