package mockups

import (
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestPortableInteractiveImport(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("d", 40)
	original := &link.RecordMocksRequest{Commit: head, Note: "private", Screens: []*link.MockScreenRecord{{Id: "one", Name: "Phone", Kind: link.ScreenKind_SCREEN_KIND_PHONE, Path: "design/main.html", States: []*link.MockStateRecord{{Name: "Open", Path: "design/open.html"}}}}, Components: []*link.MockComponentRecord{{Id: "button", Name: "Button", Real: true, DemoPath: "design/button.html", SourcePath: "src/button.tsx", ScreenIds: []string{"one"}}}}
	data, err := portableIndex(nil, original)
	if err != nil || strings.Contains(string(data), "private") || original.Note != "private" {
		t.Fatal("notes lost or included", err)
	}
	saved, err := readPortable(data, head, "", []string{"design/main.html"})
	if err != nil || saved.Mockups.Components[0].SourcePath != "src/button.tsx" || saved.Mockups.Screens[0].Kind != link.ScreenKind_SCREEN_KIND_PHONE || len(saved.Mockups.Screens[0].States) != 1 {
		t.Fatal(err)
	}
	if _, err = readPortable(data, head, "", []string{"other.html"}); err == nil {
		t.Fatal("accepted mismatched inventory")
	}
}
