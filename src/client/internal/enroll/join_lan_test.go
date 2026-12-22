package enroll

import (
	"crypto/ed25519"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/testnet"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host the
// product. A token for a plain HTTP address of the network, here under the path prefix of a proxy,
// joins there, and the saved enrollment keeps the whole base address for the next start.
func TestJoinAtANetworkAddressUnderAPathPrefix(t *testing.T) {
	// Serial. This case changes the shared joinNow setting.
	joinUnderAPathPrefix(t, testnet.ListenLAN(t))
}

func TestJoinUnderAPathPrefixOnLoopback(t *testing.T) {
	// Serial. This case changes the shared joinNow setting.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	joinUnderAPathPrefix(t, listener)
}

func joinUnderAPathPrefix(t *testing.T, listener net.Listener) {
	t.Helper()
	useFakeClock(t)
	link := &fakeLink{join: answerGood}
	mux := http.NewServeMux()
	mux.Handle(linkv1connect.NewLinkServiceHandler(link))
	var path string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		http.StripPrefix("/lgtm", mux).ServeHTTP(w, r)
	}))
	_ = srv.Listener.Close()
	srv.Listener = listener
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.Start()
	t.Cleanup(srv.Close)

	base := srv.URL + "/lgtm"
	f := newFolder(t)
	got, err := join(t, f, base, goodSpec(base).text(t), "host.example.test", nil)
	if err != nil {
		t.Fatalf("Join at %s: %v", base, err)
	}
	if link.calls.Load() != 1 || path != "/lgtm"+linkv1connect.LinkServiceJoinProcedure {
		t.Fatalf("the server saw %d calls, the last at %q", link.calls.Load(), path)
	}
	if got.Address != base || len(got.CertificateKeySHA256) != 0 {
		t.Fatalf("Join returned the address %q and a pin of %d bytes, want %q and none", got.Address, len(got.CertificateKeySHA256), base)
	}
	if err := SaveServer(f, got); err != nil {
		t.Fatalf("SaveServer: %v", err)
	}
	if loaded, err := LoadServer(f); err != nil || loaded.Address != base {
		t.Fatalf("LoadServer gave %+v, %v", loaded, err)
	}
}

// An https enrollment without a pin is the owner's proxy, and it survives a save and a load.
func TestHTTPSEnrollmentWithoutPinIsKept(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	server := Server{
		Address: "https://proxy.example.test/lgtm", MachineID: fakeMachineID,
		ClientPublicKey: make([]byte, 32), PublicKey: serverKey.Public().(ed25519.PublicKey),
	}
	if err := SaveServer(f, server); err != nil {
		t.Fatalf("SaveServer: %v", err)
	}
	if loaded, err := LoadServer(f); err != nil || loaded.Address != server.Address || len(loaded.CertificateKeySHA256) != 0 {
		t.Fatalf("LoadServer gave %+v, %v", loaded, err)
	}
}
