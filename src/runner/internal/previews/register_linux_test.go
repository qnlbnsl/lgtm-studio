package previews

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestPreviewGrantEndsWithListener(t *testing.T) {
	t.Parallel()
	site := httptest.NewServer(http.NotFoundHandler())
	defer site.Close()
	addr := site.Listener.Addr().(*net.TCPAddr)
	port := uint32(addr.Port)
	dir := t.TempDir()
	runner := newRunner(t, dir)
	defer runner.Shutdown()
	got := newReports()
	if err := RegisterSite(dir, previewOne, port); err != nil {
		t.Fatal(err)
	}
	run := &linkv1.RunPreview{PreviewId: previewOne, Port: port, UseRunningSite: true}
	if runner.Run(run, got.emit) != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("could not attach")
	}
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	if runner.Managed(previewOne) {
		t.Fatal("external site authorized managed capture")
	}
	site.Close()
	replacement, err := net.ListenTCP("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	if _, body, refused := runner.Exchange(t.Context(), &linkv1.HttpExchange{PreviewId: previewOne, Method: "GET", Target: "/"}, nil); refused == nil {
		body.Close()
		t.Fatal("reused the grant on the replacement")
	}
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
	if runner.Run(run, got.emit) != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatal("reattached to a different listener")
	}
}
