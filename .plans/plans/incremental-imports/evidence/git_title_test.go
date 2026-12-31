package mockups

import (
	"encoding/json"
	"os"
	"testing"
)

// The harness supplies fresh captures and the layer index from the first drawing.
func TestStudioGitRedrawProof(t *testing.T) {
	var trial struct {
		Pages []struct {
			Page          string
			Before, After uiCapture
		}
		Wrapped uiCapture
		Layers  map[string][]string
		Heading uiRedraw
	}
	data, err := os.ReadFile(os.Getenv("STUDIO_GIT_TITLE_TRIAL"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &trial); err != nil {
		t.Fatal(err)
	}
	if len(trial.Pages) != 11 || trial.Heading.Layer == "" {
		t.Fatal("missing Git states or heading layer")
	}
	unchanged, redrawn := 0, 0
	for _, state := range trial.Pages {
		const dialog = "shared-git-merge-review-dialog"
		if state.Page == dialog {
			state.Before.indexLayers(trial.Layers)
		}
		// Use the same escaped representation that the server reads from storage.
		data, err := json.Marshal(state.Before)
		if err != nil {
			t.Fatal(err)
		}
		var prior uiCapture
		if err := json.Unmarshal(data, &prior); err != nil {
			t.Fatal(err)
		}
		edit := screenRedraw(prior, state.After)
		if state.Page != dialog {
			if edit == nil || edit.Layer != "" {
				t.Fatalf("%s did not qualify for reuse", state.Page)
			}
			unchanged++
			continue
		}
		want := trial.Heading
		if edit == nil || edit.Layer != want.Layer || edit.Text != want.Text || edit.Before != want.Before || edit.Name != want.Name || edit.Width != want.Width || edit.Room != want.Room {
			t.Fatal("the server did not select the title edit verified by the editor")
		}
		if screenRedraw(prior, trial.Wrapped) != nil {
			t.Fatal("the wrapping title bypassed the full layout check")
		}
		redrawn++
	}
	if unchanged != 10 || redrawn != 1 {
		t.Fatal("unexpected classification", unchanged, redrawn)
	}
	t.Log("Ten states qualify for reuse. One title qualifies for redraw. Wrapping requires a full check.")
}
