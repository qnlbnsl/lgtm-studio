// Package transport validates server origins and authenticates the client connection.
package transport

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ErrCertificateKeyMismatch reports that the server's leaf key differs from the pin.
var ErrCertificateKeyMismatch = errors.New("transport: certificate key mismatch")

var errInvalidOrigin = errors.New("transport: invalid server origin")

// ParseOrigin returns the canonical base address allowed by the client transport: a scheme, a host,
// an optional port and an optional path prefix under which a proxy serves the server, such as
// "https://proxy.example.test/lgtm". The owner decided on 2026-12-06 that plain HTTP on the local
// network is a normal way to host the product, so an http address may name any host.
func ParseOrigin(raw string) (string, error) {
	origin, err := parseOrigin(raw)
	if err != nil {
		return "", err
	}
	return origin.String(), nil
}

func parseOrigin(raw string) (*url.URL, error) {
	if strings.ContainsAny(raw, "?#%\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return nil, errInvalidOrigin
	}
	origin, err := url.Parse(raw)
	if err != nil || origin.Host == "" || origin.User != nil || origin.Opaque != "" ||
		strings.HasSuffix(origin.Host, ":") || !validPathPrefix(origin.Path) {
		return nil, errInvalidOrigin
	}
	origin.Path = strings.TrimSuffix(origin.Path, "/")
	origin.RawPath = ""

	var defaultPort uint64
	switch origin.Scheme {
	case "http":
		defaultPort = 80
	case "https":
		defaultPort = 443
	default:
		return nil, errInvalidOrigin
	}

	host := origin.Hostname()
	ip, ipErr := netip.ParseAddr(host)
	if strings.HasPrefix(origin.Host, "[") {
		if ipErr != nil || !ip.Is6() {
			return nil, errInvalidOrigin
		}
		host = ip.String()
	} else if ipErr == nil && ip.Is4() {
		host = ip.String()
	} else if !validHostName(host) {
		return nil, errInvalidOrigin
	} else {
		// A trailing dot names the same host, so the canonical form drops it (issue 1649).
		host = strings.ToLower(strings.TrimSuffix(host, "."))
	}
	if ipErr == nil && ip.IsUnspecified() {
		return nil, errInvalidOrigin
	}

	if port := origin.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return nil, errInvalidOrigin
		}
		if number != defaultPort {
			origin.Host = net.JoinHostPort(host, strconv.FormatUint(number, 10))
			return origin, nil
		}
	}
	origin.Host = host
	if ip.Is6() {
		origin.Host = "[" + host + "]"
	}
	return origin, nil
}

// validPathPrefix accepts no path, a root slash, or segments of letters, digits and the characters
// . _ ~ - with an optional trailing slash.
func validPathPrefix(path string) bool {
	path = strings.TrimSuffix(path, "/")
	if path == "" {
		return true
	}
	if !strings.HasPrefix(path, "/") {
		return false
	}
	for _, segment := range strings.Split(path, "/")[1:] {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsFunc(segment, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._~-", r))
		}) {
			return false
		}
	}
	return true
}

// validHostName accepts a DNS name of at most 253 bytes with labels of letters, digits and inner
// hyphens of at most 63 bytes each. A last label of digits only or one that starts with 0x is
// refused, because a resolver may read such a name as a numeric address (issue 1649).
func validHostName(host string) bool {
	name := strings.TrimSuffix(host, ".")
	if name == "" || len(name) > 253 {
		return false
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-':
			default:
				return false
			}
		}
	}
	last := strings.ToLower(labels[len(labels)-1])
	return strings.Trim(last, "0123456789") != "" && !strings.HasPrefix(last, "0x")
}

// NewHTTPClient returns a client for the given base address. An http address is reached over
// cleartext HTTP/2. An https address with a pin trusts only the pinned leaf key, as for the stack's
// own proxy; one without a pin verifies the certificate against the system's roots, as for the
// owner's proxy. The caller closes its idle connections when it finishes with the client.
func NewHTTPClient(origin string, certificateKeySHA256 []byte) (*http.Client, error) {
	return newHTTPClient(origin, certificateKeySHA256, nil)
}

// NewStreamHTTPClient binds a single connection to the stream's request context.
// After canceling the request, the caller must retire the connection.
func NewStreamHTTPClient(origin string, certificateKeySHA256 []byte) (*http.Client, func(), error) {
	stream := new(streamConnection)
	client, err := newHTTPClient(origin, certificateKeySHA256, stream)
	if err != nil {
		return nil, nil, err
	}
	return client, stream.retire, nil
}

func newHTTPClient(origin string, certificateKeySHA256 []byte, stream *streamConnection) (*http.Client, error) {
	parsed, err := parseOrigin(origin)
	if err != nil {
		return nil, err
	}

	dialer := &net.Dialer{Timeout: 30 * time.Second}
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		Protocols:           new(http.Protocols),
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
	}
	if parsed.Scheme == "http" {
		if len(certificateKeySHA256) != 0 {
			return nil, errors.New("transport: plain HTTP requires an empty certificate pin")
		}
		transport.Protocols.SetUnencryptedHTTP2(true)
		transport.DialContext = plainDialer(dialer)
	} else if len(certificateKeySHA256) == 0 {
		transport.Protocols.SetHTTP2(true)
		transport.TLSClientConfig = &tls.Config{ServerName: parsed.Hostname(), MinVersion: tls.VersionTLS12}
	} else {
		if len(certificateKeySHA256) != sha256.Size {
			return nil, errors.New("transport: HTTPS requires no pin or a 32-byte certificate key pin")
		}
		transport.Protocols.SetHTTP2(true)
		host, pin := parsed.Hostname(), [sha256.Size]byte(certificateKeySHA256)
		transport.TLSClientConfig = &tls.Config{
			ServerName: host,
			// The pinned leaf key is the trust anchor. The callback checks it and the host.
			InsecureSkipVerify: true,
			VerifyConnection: func(connection tls.ConnectionState) error {
				return verifyLeaf(connection, host, pin)
			},
		}
	}
	// The requests' addresses carry the path prefix; the transport compares their scheme and host.
	return &http.Client{
		Transport: &originTransport{transport: transport, origin: parsed.Scheme + "://" + parsed.Host, stream: stream},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

type originTransport struct {
	transport *http.Transport
	origin    string
	stream    *streamConnection
}

func (t *originTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL != nil && req.URL.Opaque == "" && req.URL.User == nil &&
		t.matches(req.URL.Scheme, req.URL.Host) &&
		(req.Host == "" || req.Host == req.URL.Host || t.matches(req.URL.Scheme, req.Host)) {
		if t.stream != nil {
			return t.roundTripStream(req)
		}
		return t.transport.RoundTrip(req)
	}
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return nil, errors.New("transport: request must use the client's server origin")
}

func (t *originTransport) roundTripStream(req *http.Request) (_ *http.Response, err error) {
	defer func() {
		if err != nil && req.Body != nil {
			_ = req.Body.Close()
		}
	}()

	conn, err := t.stream.dial(t.transport, req)
	if err != nil {
		return nil, err
	}
	return conn.RoundTrip(req)
}

type streamConnection struct {
	mu       sync.Mutex
	dialDone chan struct{}
	retired  bool
	conn     *http.ClientConn
}

func (s *streamConnection) dial(t *http.Transport, req *http.Request) (*http.ClientConn, error) {
	s.mu.Lock()
	if s.retired || s.dialDone != nil {
		s.mu.Unlock()
		return nil, errors.New("transport: stream connection already used")
	}
	done := make(chan struct{})
	s.dialDone = done
	s.mu.Unlock()
	// Signal retirement only after the TCP dial and TLS handshake have returned.
	defer close(done)
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	address := net.JoinHostPort(req.URL.Hostname(), req.URL.Port())
	conn, err := t.NewClientConn(req.Context(), req.URL.Scheme, address)
	s.conn = conn
	return conn, err
}

func (s *streamConnection) retire() {
	s.mu.Lock()
	s.retired = true
	done := s.dialDone
	s.mu.Unlock()
	if done == nil {
		return
	}
	<-done
	if s.conn != nil {
		_ = s.conn.Close()
	}
}

func (t *originTransport) matches(scheme, host string) bool {
	origin, err := parseOrigin(scheme + "://" + host)
	return err == nil && origin.Path == "" && origin.String() == t.origin
}

func (t *originTransport) CloseIdleConnections() {
	t.transport.CloseIdleConnections()
}

// plainDialer dials the address of a plain HTTP server. localhost goes to the loopback addresses
// themselves, so that no resolver changes the destination; every other host is dialed as named.
func plainDialer(dialer *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(host, "localhost") {
			// Try both numeric addresses so the resolver cannot change the destination.
			conn, firstErr := dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
			if firstErr == nil {
				return conn, nil
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort("::1", port))
			if err == nil {
				return conn, nil
			}
			return nil, errors.Join(firstErr, err)
		}
		return dialer.DialContext(ctx, network, address)
	}
}

func verifyLeaf(connection tls.ConnectionState, host string, pin [sha256.Size]byte) error {
	if len(connection.PeerCertificates) == 0 {
		return errors.New("transport: server did not present a certificate")
	}
	leaf := connection.PeerCertificates[0]
	key := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	if subtle.ConstantTimeCompare(key[:], pin[:]) != 1 {
		return ErrCertificateKeyMismatch
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return errors.New("transport: server certificate is outside its validity period")
	}
	if err := leaf.VerifyHostname(host); err != nil {
		return err
	}
	if connection.NegotiatedProtocol != "h2" {
		return errors.New("transport: server did not negotiate HTTP/2")
	}
	return nil
}
