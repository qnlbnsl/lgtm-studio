package terminal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestCurrentStudioViewLifecycle(t *testing.T) {
	t.Parallel()
	m := newTestManager(t, t.TempDir())
	const id = "view-1"
	closeAll(t, m, id)
	a, err := m.Open(t.Context(), id, t.TempDir(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	rec, err := m.find(id)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(rec.Socket), viewFile)
	if _, ok := ReadView(path); ok {
		t.Fatal("empty shell reported a page")
	}
	response, err := m.SaveView(id, &web.StudioView{Page: "design", Subpage: "data", ProjectId: "test-id", Width: 960})
	if err != nil || !response.GetToolReady() {
		t.Fatal("missing tool", err)
	}
	if text, ok := ReadView(path); !ok || !strings.Contains(text, `"subpage":"data"`) {
		t.Fatal(text)
	}
	if _, err := m.SaveView(id, &web.StudioView{Page: "design?private"}); err == nil {
		t.Fatal("allowed a query")
	}
	if _, err := m.SaveView(id, &web.StudioView{Page: "board"}); err != nil {
		t.Fatal(err)
	}
	if text, ok := ReadView(path); !ok || strings.Contains(text, "design") || !strings.Contains(text, "board") {
		t.Fatal(text)
	}
	if _, err := m.SaveView(id, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadView(path); ok {
		t.Fatal("cleared view still available")
	}
	stale, _ := json.Marshal(pageSnapshot{Page: "design", Updated: time.Now().Add(-time.Minute)})
	if err := os.WriteFile(path, stale, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadView(path); ok {
		t.Fatal("expired view still available")
	}
}
