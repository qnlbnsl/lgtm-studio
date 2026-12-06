package transport

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// networkAddress returns an address of this machine that is not loopback, or skips the test.
func networkAddress(t *testing.T) string {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Skipf("the interface addresses cannot be read: %v", err)
	}
	for _, address := range addresses {
		ip, ok := address.(*net.IPNet)
		if ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() && !ip.IP.IsLinkLocalUnicast() {
			return ip.IP.String()
		}
	}
	t.Skip("this machine has no IPv4 address outside loopback")
	return ""
}

// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host the
// product. The plain client reaches a server at an address of the network over cleartext HTTP/2.
func TestPlainClientReachesANetworkAddress(t *testing.T) {
	p := &probe{}
	origin := startPlain(t, "tcp4", net.JoinHostPort(networkAddress(t), "0"), p)
	wantServed(t, origin, nil, p)
}

// testCA is a certificate authority that the test installs as the system's only root.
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
	folder := t.TempDir()
	file := filepath.Join(folder, "roots.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	// Go reads these once, at the first verification of the process. No other test of this package
	// verifies against the system's roots.
	t.Setenv("SSL_CERT_FILE", file)
	t.Setenv("SSL_CERT_DIR", folder)
	return ca, key
}

// An https address without a pin is the owner's proxy, whose certificate the system trusts. The client
// verifies the chain and the host in the standard way, and the proxy's path prefix stays in the address.
func TestHTTPSWithoutPinTrustsTheSystemRoots(t *testing.T) {
	ca, caKey := testCA(t)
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
