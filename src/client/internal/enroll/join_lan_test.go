package enroll

import (
	"crypto/ed25519"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host the
// product. A token for a plain HTTP address of the network, here under the path prefix of a proxy,
// joins there, and the saved enrollment keeps the whole base address for the next start.
func TestJoinAtANetworkAddressUnderAPathPrefix(t *testing.T) {
	useFakeClock(t)
	var host string
	if addresses, err := net.InterfaceAddrs(); err == nil {
		for _, address := range addresses {
			if ip, ok := address.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() && !ip.IP.IsLinkLocalUnicast() {
				host = ip.IP.String()
				break
			}
		}
	}
	if host == "" {
		t.Skip("this machine has no IPv4 address outside loopback")
	}
	link := &fakeLink{join: answerGood}
	mux := http.NewServeMux()
	mux.Handle(linkv1connect.NewLinkServiceHandler(link))
	var path string
	l, err := net.Listen("tcp4", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("cannot listen on %s: %v", host, err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		http.StripPrefix("/lgtm", mux).ServeHTTP(w, r)
	}))
	_ = srv.Listener.Close()
	srv.Listener = l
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
