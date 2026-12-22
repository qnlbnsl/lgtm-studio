package linktest

import (
	"bytes"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Starting the client and the stand-in agent can take more than 20 seconds on a loaded host.
func TestOpenPencilReopensTheSavedCheckoutFile(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Setenv("LGTM_OPENPENCIL_URL", "http://127.0.0.1:1")
	f := newRestHFixture(t)
	f.plan(map[linkv1.AgentToolSet][][]sprintSevenAction{
		linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY: {{restHCall("record_design", "design", "designed")}},
	})
	file := filepath.Join(f.checkout, filepath.FromSlash(restHDesignFile))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	original := restHDesignBytes(1)
	restAWrite(t, f.checkout, restHDesignFile, original)
	commit := sprintNineCommit(t, f.checkout, "Record the design")
	_, start, _ := f.repositoryAgent(t, "Record a design")
	f.writeArguments(t, start, "design", map[string]any{"commit": commit, "file": restHDesignFile})
	f.work.succeeded(t, start, "designed")
	if f.designFile(t).GetUncommitted() {
		t.Fatal("The recorded file already shows an uncommitted change.")
	}

	open := func(want []byte) (frameID, address, origin, tag string) {
		t.Helper()
		frame := restARPC(t, "open the design editor", f.mockups.OpenDesignEditor,
			&webv1.OpenDesignEditorRequest{RepositoryId: f.repositoryID}).GetFrame()
		entry, err := url.Parse(frame.GetUrl())
		if err != nil {
			t.Fatal(err)
		}
		address = entry.Query().Get("file")
		origin, err = frameOrigin(frame.GetUrl())
		if err != nil {
			t.Fatal(err)
		}
		status, body, headers := f.fetch(t, address)
		tag = headers.Get("ETag")
		if status != http.StatusOK || tag == "" || body != string(want) {
			t.Fatalf("The editor did not open the expected design. It returned status %d and tag %q.", status, tag)
		}
		return frame.GetId(), address, origin, tag
	}
	save := func(address, origin, tag string, want []byte) {
		t.Helper()
		if status := f.saveDesign(t, address, origin, tag, want); status != http.StatusNoContent {
			t.Fatalf("The editor save returned status %d, want 204.", status)
		}
		if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("The checkout did not receive the saved bytes: %v.", err)
		}
	}
	frame, address, origin, tag := open(original)
	first := restHDesignBytes(2)
	save(address, origin, tag, first)
	restARPC(t, "close the design editor", f.mockups.ReleaseMockFrame, &webv1.ReleaseMockFrameRequest{Id: frame})
	_, reopened, reopenedOrigin, current := open(first)
	if current == tag {
		t.Fatal("The reopened editor returned the original entity tag.")
	}
	if design := f.designFile(t); !design.GetUncommitted() || design.GetCommit() != commit {
		t.Fatalf("The Design file view did not show the uncommitted change beside the recorded commit: %v.", design)
	}
	save(reopened, reopenedOrigin, current, restHDesignBytes(3))
}
