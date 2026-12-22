package enroll

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

// TestJoinOverPinnedHTTPS covers the two cases of an encrypted join that issue 1657 recorded as
// moved out of wave 1: a join over https to a server that presents a self-signed certificate whose
// key the token pins, and the refusal of a wrong pin before the token leaves the machine.
func TestJoinOverPinnedHTTPS(t *testing.T) {
	// Serial. This case changes the shared joinNow setting.
	useFakeClock(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "join over https"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pinOf := func(k *ecdsa.PrivateKey) []byte {
		spki, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(spki)
		return sum[:]
	}

	link := &fakeLink{join: answerGood}
	mux := http.NewServeMux()
	mux.Handle(linkv1connect.NewLinkServiceHandler(link))
	srv := httptest.NewUnstartedServer(mux)
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	url := srv.URL

	t.Run("a wrong pin sends nothing", func(t *testing.T) {
		// Serial. The parent changes shared process state.
		spec := goodSpec(url)
		spec.CertSHA = pinOf(other)
		token := spec.text(t)
		_, err := join(t, newFolder(t), url, token, "host.example.test", nil)
		wantCode(t, err, "certificate_key_mismatch")
		wantNoLeak(t, err, secretsOf(token)...)
		if n := link.calls.Load(); n != 0 {
			t.Fatalf("the server received %d join requests through a certificate that the token does not pin", n)
		}
	})

	t.Run("a pinned self-signed certificate joins", func(t *testing.T) {
		// Serial. The parent changes shared process state.
		f := newFolder(t)
		spec := goodSpec(url)
		spec.CertSHA = pinOf(key)
		got, err := join(t, f, url, spec.text(t), "host.example.test", nil)
		if err != nil {
			t.Fatalf("Join over https with the right pin: %v", err)
		}
		if n := link.calls.Load(); n != 1 {
			t.Fatalf("the server received %d join requests, want 1", n)
		}
		if got.Address != url || got.MachineID != fakeMachineID || !bytes.Equal(got.CertificateKeySHA256, spec.CertSHA) {
			t.Fatalf("Join returned the address %q, the machine %q and the pin %x, want %q, %q and %x",
				got.Address, got.MachineID, got.CertificateKeySHA256, url, fakeMachineID, spec.CertSHA)
		}
		if err := SaveServer(f, got); err != nil {
			t.Fatalf("SaveServer: %v", err)
		}
		if loaded, err := LoadServer(f); err != nil || !bytes.Equal(loaded.CertificateKeySHA256, spec.CertSHA) {
			t.Fatalf("LoadServer after an https join gave the pin %x and %v", loaded.CertificateKeySHA256, err)
		}
	})
}
