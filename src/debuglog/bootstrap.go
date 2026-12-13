package debuglog

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

// Provision creates development-only material in a private directory beside the logs.
// Existing material is reused, so restarting the collector preserves its identity.
func Provision(dir, host string) (tls.Certificate, string, string, error) {
	if e := privateDirectory(dir); e != nil {
		return tls.Certificate{}, "", "", e
	}
	certPath, keyPath, tokenPath := filepath.Join(dir, "certificate.pem"), filepath.Join(dir, "key.pem"), filepath.Join(dir, "credential")
	if _, e := os.Lstat(certPath); os.IsNotExist(e) {
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return tls.Certificate{}, "", "", e
		}
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if e != nil {
			return tls.Certificate{}, "", "", e
		}
		template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "LGTM temporary debug collector"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(7 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = []net.IP{ip}
		} else {
			template.DNSNames = []string{host}
		}
		der, e := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		if e != nil {
			return tls.Certificate{}, "", "", e
		}
		keyDER, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			return tls.Certificate{}, "", "", e
		}
		if e = writePrivate(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})); e != nil {
			return tls.Certificate{}, "", "", e
		}
		if e = writePrivate(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); e != nil {
			return tls.Certificate{}, "", "", e
		}
	}
	for _, p := range []string{keyPath, certPath} {
		info, e := os.Lstat(p)
		if e != nil || !info.Mode().IsRegular() || !platform.PrivatePath(p, info) {
			return tls.Certificate{}, "", "", errors.New("unsafe certificate file")
		}
	}
	cert, e := tls.LoadX509KeyPair(certPath, keyPath)
	if e != nil {
		return cert, "", "", e
	}
	leaf, e := x509.ParseCertificate(cert.Certificate[0])
	if e != nil {
		return cert, "", "", e
	}
	if e = leaf.VerifyHostname(host); e != nil {
		return cert, "", "", errors.New("existing certificate has a different host")
	}
	if _, e := os.Lstat(tokenPath); os.IsNotExist(e) {
		if e = writePrivate(tokenPath, []byte(RandomID()+RandomID()+"\n")); e != nil {
			return cert, "", "", e
		}
	}
	token, e := ReadCredential(tokenPath)
	return cert, token, CertificatePin(leaf), e
}
func writePrivate(path string, data []byte) error {
	f, e := platform.Open(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	return ce
}
func ValidateListen(address string) error {
	host, _, e := net.SplitHostPort(address)
	if e != nil {
		return e
	}
	ip, e := netip.ParseAddr(host)
	if e != nil || !allowed(ip, false) {
		return errors.New("listen must name a literal loopback or private interface")
	}
	return nil
}

// LaunchCommand is a single pasteable shell command. The credential is input
// to the launcher, never a process argument. The launcher provisions a private file.
func LaunchCommand(address, pin, credential string) string {
	return "npm run start-debug -- --debug=" + shellQuote(address) + " --debug-session=" + shellQuote(RandomID()) + " --debug-pin=" + shellQuote(pin) + " --debug-credential-stdin <<'LGTM_DEBUG_CREDENTIAL'\n" + credential + "\nLGTM_DEBUG_CREDENTIAL"
}
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
