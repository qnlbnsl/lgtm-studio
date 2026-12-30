package linktest

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Starting a machine and waiting for the stand-in agent to record a design can take
// more than 20 seconds on a loaded host.
func TestOpenPencilSaveUpdatesTheCheckoutAndRefusesAnExternalEdit(t *testing.T) {
	original := restHDesignBytes(1)
	f, agent, file := recordedEditorFile(t, original)

	frame := restARPC(t, "open the design editor", f.mockups.OpenDesignEditor,
		&webv1.OpenDesignEditorRequest{RepositoryId: f.repositoryID}).GetFrame().GetUrl()
	entry, err := url.Parse(frame)
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(entry.Query().Get("file"))
	if err != nil || address.Host != entry.Host || address.Query().Get("lgtm_frame") == "" ||
		address.Query().Get("lgtm_frame") != entry.Query().Get("lgtm_frame") {
		t.Fatalf("The design file did not carry its frame's key and origin.")
	}

	// The browser's first file fetch and later writes omit credentials.
	client := &http.Client{Transport: f.frames.Transport, Timeout: f.frames.Timeout}
	request := func(method, tag, key string, body []byte) (int, http.Header, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, address.String(), bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if method == http.MethodPut {
			req.Header.Set("Origin", address.Scheme+"://"+address.Host)
			req.Header.Set("If-Match", tag)
			req.Header.Set("Lgtm-Request-Key", key)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header, data
	}
	status, headers, read := request(http.MethodGet, "", "", nil)
	base := headers.Get("ETag")
	if status != http.StatusOK || headers.Get("Lgtm-Design-File") != "1" || base == "" || !bytes.Equal(read, original) {
		t.Fatalf("The credential-free read returned status %d and %d bytes.", status, len(read))
	}

	key, first := newPairedID(), restHDesignBytes(2)
	status, headers, _ = request(http.MethodPut, base, key, first)
	updated := headers.Get("ETag")
	if status != http.StatusNoContent || updated == "" || updated == base {
		t.Fatalf("The first save returned status %d and tag %q.", status, updated)
	}
	f.work.noticeWith(t, agent, agent, "the editor's save notice", "The owner changed "+restHDesignFile+".")
	status, headers, _ = request(http.MethodPut, base, key, first)
	if status != http.StatusNoContent || headers.Get("ETag") != updated {
		t.Fatalf("Replaying the acknowledged save returned status %d and tag %q.", status, headers.Get("ETag"))
	}
	second := restHDesignBytes(3)
	status, headers, _ = request(http.MethodPut, updated, newPairedID(), second)
	if status != http.StatusNoContent || headers.Get("ETag") == "" || headers.Get("ETag") == updated {
		t.Fatalf("The second save returned status %d and tag %q.", status, headers.Get("ETag"))
	}
	if data, err := os.ReadFile(file); err != nil || !bytes.Equal(data, second) {
		t.Fatalf("The checkout did not receive the second save: %v.", err)
	}
	external := restHDesignBytes(4)
	restAWrite(t, f.checkout, restHDesignFile, external)
	status, _, _ = request(http.MethodPut, headers.Get("ETag"), newPairedID(), restHDesignBytes(5))
	if data, err := os.ReadFile(file); status != http.StatusPreconditionFailed || err != nil || !bytes.Equal(data, external) {
		t.Fatalf("The stale save returned status %d and the checkout read returned %v.", status, err)
	}
}

func recordedEditorFile(t *testing.T, original []byte) (*restHFixture, string, string) {
	t.Helper()
	// Serial. This case changes the process environment.
	t.Setenv("LGTM_OPENPENCIL_URL", "http://127.0.0.1:1")
	f := newRestHFixture(t)
	f.plan(map[linkv1.AgentToolSet][][]sprintSevenAction{
		linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY: {{restHCall("record_design", "design", "designed")}},
	})
	// The repository agent works in the main checkout, so the commit comes before its start: a head
	// that moves while the agent starts ends the start with "folder changed".
	file := filepath.Join(f.checkout, filepath.FromSlash(restHDesignFile))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	restAWrite(t, f.checkout, restHDesignFile, original)
	commit := sprintNineCommit(t, f.checkout, "Record the design")
	agent, start, _ := f.repositoryAgent(t, "Record a design")
	f.writeArguments(t, start, "design", map[string]any{"commit": commit, "file": restHDesignFile})
	f.work.succeeded(t, start, "designed")
	return f, agent, file
}
