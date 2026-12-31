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
	runner.Withdraw(false, false)
	if runner.Run(run, got.emit) != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("an immediate reshare was refused")
	}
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

func TestPreviewListenerFamilies(t *testing.T) {
	for _, tc := range []struct {
		network string
		host    net.IP
	}{
		{"tcp4", net.IPv4(127, 0, 0, 1)}, {"tcp4", net.IPv4zero}, {"tcp6", net.IPv6loopback}, {"tcp6", net.IPv6unspecified},
	} {
		t.Run(tc.host.String(), func(t *testing.T) {
			l, err := net.ListenTCP(tc.network, &net.TCPAddr{IP: tc.host})
			if err != nil {
				t.Fatal(err)
			}
			site := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				host, _, _ := net.SplitHostPort(req.RemoteAddr)
				if !net.ParseIP(host).IsLoopback() {
					t.Error("nonlocal request")
				}
				w.WriteHeader(http.StatusNoContent)
			})}
			go site.Serve(l)
			defer site.Close()
			port := uint32(l.Addr().(*net.TCPAddr).Port)
			dir := t.TempDir()
			if err := RegisterSite(dir, previewOne, port); err != nil {
				t.Fatal(err)
			}
			r := newRunner(t, dir)
			defer r.Shutdown()
			reports := newReports()
			if r.Run(&linkv1.RunPreview{PreviewId: previewOne, Port: port, UseRunningSite: true}, reports.emit) != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
				t.Fatal("attach failed")
			}
			head, body, refusal := r.Exchange(t.Context(), &linkv1.HttpExchange{PreviewId: previewOne, Method: "GET", Target: "/"}, nil)
			if refusal != nil {
				t.Fatal(refusal)
			}
			body.Close()
			if head.Status != http.StatusNoContent {
				t.Fatal(head.Status)
			}
		})
	}
}

// A dual-stack wildcard listener can still answer over IPv4 when the machine
// has no IPv6 loopback. Keep the fallback pinned to the owned socket.
func TestImportWildcardLoopback(t *testing.T) {
	t.Parallel()
	wildcard := listener{host: "::1", id: "ours", socket: "socket:[1]", wildcard6: true}
	ipv4 := listener{host: "127.0.0.1", id: "other", socket: "socket:[2]"}
	only6 := listener{host: "::1", id: "other", socket: "socket:[3]"}
	if !canDialImport([]listener{wildcard}, wildcard, ipv4.host) {
		t.Fatal("no IPv4 fallback for an IPv6 wildcard")
	}
	if canDialImport([]listener{only6}, only6, ipv4.host) ||
		canDialImport([]listener{wildcard, ipv4}, wildcard, ipv4.host) ||
		canDialImport([]listener{only6}, wildcard, ipv4.host) ||
		canDialImport([]listener{wildcard, {host: ipv4.host}}, wildcard, ipv4.host) {
		t.Fatal("allowed a different socket to answer the fallback")
	}
	if !canDialImport([]listener{wildcard, ipv4}, wildcard, wildcard.host) {
		t.Fatal("unrelated IPv4 listener blocked the native IPv6 address")
	}
}
