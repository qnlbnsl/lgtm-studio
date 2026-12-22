package transport

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/testnet"
)

// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host the
// product. The plain client reaches a server at an address of the network over cleartext HTTP/2.
func TestPlainClientReachesANetworkAddress(t *testing.T) {
	t.Parallel()
	p := &probe{}
	origin := servePlain(t, testnet.ListenLAN(t), p)
	wantServed(t, origin, nil, p)
}

// testCA returns the certificate authority for the fixture's default trust pool.
func testCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "transport test authority"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return ca, key
}

// An https address without a pin is the owner's proxy, whose certificate the system trusts. The client
// verifies the chain and the host in the standard way, and the proxy's path prefix stays in the address.
func TestHTTPSWithoutPinTrustsTheSystemRoots(t *testing.T) {
	t.Parallel()
	// Replacing the default trust pool affects the whole process, so give this test its own.
	const fixture = "LGTM_TEST_TRANSPORT_DEFAULT_ROOTS"
	if os.Getenv(fixture) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHTTPSWithoutPinTrustsTheSystemRoots$")
		cmd.Env = append(os.Environ(), fixture+"=1", "GODEBUG="+os.Getenv("GODEBUG")+",x509usefallbackroots=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the default trust pool test failed: %v\n%s", err, output)
		}
		return
	}

	ca, caKey := testCA(t)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	x509.SetFallbackRoots(roots)
	leafKey := newKey(t)
	spec := validSpec(leafKey)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(8), Subject: pkix.Name{CommonName: "proxy"},
		NotBefore: spec.notBefore, NotAfter: spec.notAfter, DNSNames: spec.dns, IPAddresses: spec.ips,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leaf, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	var path string
	trusted := &probe{}
	origin := startTLS(t, [][]byte{leaf}, leafKey, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		trusted.ServeHTTP(w, r)
	}))
	wantServed(t, origin+"/lgtm", nil, trusted)
	if path != "/lgtm/ping" {
		t.Errorf("the proxy saw the path %q, want /lgtm/ping", path)
	}

	// A certificate that no root of the system signed is refused before any request.
	stranger := newKey(t)
	untrusted := &probe{}
	other := startTLS(t, [][]byte{selfSigned(t, validSpec(stranger))}, stranger, untrusted)
	wantRefused(t, other, nil, untrusted)
}
