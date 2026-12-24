package debuglog

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// PrivateAddress reports whether diagnostics may travel to ip. Public addresses need public.
func PrivateAddress(ip netip.Addr, public bool) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || public && ip.IsGlobalUnicast()
}

// Destination resolves before dialing. Each dial repeats the policy and verifies the connected peer.
func Destination(ctx context.Context, dest string, public bool) ([]netip.Addr, error) {
	host, port, e := net.SplitHostPort(dest)
	if e != nil || host == "" || strings.ContainsAny(host, "@/?#%\\ \t\r\n") {
		return nil, errors.New("invalid destination host")
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		return nil, errors.New("invalid destination port")
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil || len(ips) == 0 {
		return nil, errors.New("destination resolution failed")
	}
	for _, ip := range ips {
		if !PrivateAddress(ip, public) {
			return nil, errors.New("destination policy rejected address")
		}
	}
	return ips, nil
}
func CertificatePin(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return "sha256/" + base64.StdEncoding.EncodeToString(sum[:])
}

// PinnedClient returns an HTTP client that accepts only the pinned certificate.
func PinnedClient(dest, pin string, public bool) (*http.Client, error) {
	raw, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(pin, "sha256/"))
	if e != nil || len(raw) != 32 || !strings.HasPrefix(pin, "sha256/") {
		return nil, errors.New("invalid certificate pin")
	}
	host, port, e := net.SplitHostPort(dest)
	if e != nil {
		return nil, e
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxConnsPerHost: 1, ResponseHeaderTimeout: 5 * time.Second, TLSHandshakeTimeout: 2 * time.Second, MaxResponseHeaderBytes: 8192,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host,
			// Only this transport replaces the chain verifier with an exact leaf pin,
			// validity dates, and hostname verification. Global verification is unchanged.
			InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return errors.New("missing collector certificate")
				}
				cert := cs.PeerCertificates[0]
				sum := sha256.Sum256(cert.Raw)
				if subtle.ConstantTimeCompare(sum[:], raw) != 1 {
					return errors.New("certificate pin mismatch")
				}
				now := time.Now()
				if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
					return errors.New("collector certificate expired")
				}
				return cert.VerifyHostname(host)
			}},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			ips, e := Destination(ctx, dest, public)
			if e != nil {
				return nil, e
			}
			var last error
			for _, ip := range ips {
				conn, e := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
				if e != nil {
					last = e
					continue
				}
				actual, ok := conn.RemoteAddr().(*net.TCPAddr)
				if !ok {
					conn.Close()
					return nil, errors.New("invalid connected address")
				}
				actualIP, ok := netip.AddrFromSlice(actual.IP)
				if !ok || !PrivateAddress(actualIP, public) || actualIP.Unmap() != ip.Unmap() {
					conn.Close()
					return nil, errors.New("connected address rejected")
				}
				return conn, nil
			}
			return nil, last
		},
	}
	return &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("collector redirect rejected") }}, nil
}
