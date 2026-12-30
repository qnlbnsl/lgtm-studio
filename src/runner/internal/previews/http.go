package previews

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpguts"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Limits of the passing of HTTP, from the rules of "Previews" and the contract of sprint G.
const (
	// MaxRequestBody is the most bytes of a request's body.
	MaxRequestBody = 8 << 20
	// MaxResponseBody is the most bytes of a response's body.
	MaxResponseBody = 64 << 20
	// maxTarget is the most bytes of a request's target.
	maxTarget = 8 << 10
	// maxHeaders is the most headers of a request.
	maxHeaders = 100
	// maxHeaderBytes is the most bytes of one header, its name and its value.
	maxHeaderBytes = 8 << 10
	// maxHeadBytes bounds the headers of a response, so that its head fits the link's message of
	// 65,536 bytes.
	maxHeadBytes = 60 << 10
	// answerLimit bounds the wait for a response's head. The server gives up on a call after 20
	// seconds.
	answerLimit = 20 * time.Second
)

// The fixed sentences of the refusals of an exchange.
const (
	detailNotRunning  = "The preview is not running."
	detailBadRequest  = "The call is not valid."
	detailUnsupported = "The machine does not support this call."
	detailNoResponse  = "The preview did not answer."
	detailTooLarge    = "The response is larger than 64 MiB."
)

// hopHeaders are the headers that name a hop, which never pass a proxy (RFC 9110, section 7.6.1).
var hopHeaders = []string{
	"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// An endpoint and its connection pool belong to one run. A restarted
// preview must discover its own protocol and certificate, even on the same port.
type endpoint struct {
	stopped, exited <-chan struct{}
	origin          string
	transport       *http.Transport
}

// A plain web server may close or ignore an unexpected ClientHello without
// sending a single byte. Distinguish that from a failed TLS conversation.
type probeConn struct {
	net.Conn
	replied bool
}

func (c *probeConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.replied = true
	}
	return n, err
}

// probe sends only a fixed, credential-free HEAD to loopback. It never
// replays a caller's request or tries HTTP after a TLS response.
func probe(ctx context.Context, port uint32) *endpoint {
	return probeSite(ctx, net.IPv4(127, 0, 0, 1).String(), port, nil)
}

func probeSite(ctx context.Context, host string, port uint32, allowed func() bool) *endpoint {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	address := net.JoinHostPort(host, strconv.FormatUint(uint64(port), 10))
	tr := &http.Transport{
		Proxy:                  nil,
		MaxResponseHeaderBytes: maxHeadBytes,
		DialContext:            (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		DisableCompression:     true,
		ResponseHeaderTimeout:  answerLimit,
		TLSHandshakeTimeout:    5 * time.Second,
		MaxIdleConnsPerHost:    8,
		IdleConnTimeout:        30 * time.Second,
	}
	if allowed != nil {
		dial := tr.DialContext
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if !allowed() {
				return nil, errors.New("preview registration ended")
			}
			conn, err := dial(ctx, network, addr)
			if err == nil && !allowed() {
				conn.Close()
				return nil, errors.New("preview listener changed")
			}
			return conn, err
		}
	}
	scheme := "http"
	// Local development servers generate their own certificates. Discover
	// the leaf over this fixed loopback socket without sending any app data,
	// then require this exact certificate on every connection for the run.
	raw, err := tr.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil
	}
	socket := &probeConn{Conn: raw}
	conn := tls.Client(socket, &tls.Config{InsecureSkipVerify: true})
	hello, cancelHello := context.WithTimeout(ctx, time.Second)
	err = conn.HandshakeContext(hello)
	cancelHello()
	_ = raw.Close()
	if err == nil {
		leaf := conn.ConnectionState().PeerCertificates[0].Raw
		scheme = "https"
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 || !bytes.Equal(leaf, state.PeerCertificates[0].Raw) {
				return errors.New("preview certificate changed")
			}
			return nil
		}}
	} else if socket.replied {
		// Some HTTP servers answer malformed requests with a bare HTML
		// page. A non-nil Conn identifies a non-TLS first record.
		var h tls.RecordHeaderError
		if !errors.As(err, &h) || h.Conn == nil {
			return nil
		}
	}
	ep := &endpoint{origin: scheme + "://" + address, transport: tr}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, ep.origin+"/", nil)
	if err != nil {
		return nil
	}
	req.Close = true
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return nil
	}
	_ = resp.Body.Close()
	// A preview may serve only a subpath or reject HEAD on the root.
	// Some HTTPS listeners answer cleartext with a protocol error.
	if scheme == "http" && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUpgradeRequired || resp.StatusCode == 497) {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 500 {
		return nil
	}
	return ep
}

// Exchange passes one request to a preview that runs, on loopback at the preview's port, and
// returns the head of the response and its body. The caller closes the body. Headers that name a
// hop are removed both ways, and only an explicit WebSocket exchange can switch protocols.
func (r *Runner) Exchange(ctx context.Context, request *linkv1.HttpExchange, body []byte) (*linkv1.HttpResponseHead, io.ReadCloser, *linkv1.CallError) {
	ep, ok := r.endpoint(request.GetPreviewId())
	if !ok {
		return nil, nil, refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailNotRunning)
	}
	outgoing, refused := buildRequest(ctx, request, body, ep.origin)
	if refused != nil {
		return nil, nil, refused
	}
	response, err := ep.transport.RoundTrip(outgoing)
	if err != nil {
		return nil, nil, refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailNoResponse)
	}
	if request.Websocket && (response.StatusCode != http.StatusSwitchingProtocols || !strings.EqualFold(response.Header.Get("Upgrade"), "websocket")) || !request.Websocket && response.StatusCode == http.StatusSwitchingProtocols {
		response.Body.Close()
		return nil, nil, refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailNoResponse)
	}
	if response.ContentLength > MaxResponseBody {
		_ = response.Body.Close()
		return nil, nil, refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, detailTooLarge)
	}
	if request.Websocket {
		socket, ok := response.Body.(io.ReadWriteCloser)
		if !ok {
			response.Body.Close()
			return nil, nil, refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailNoResponse)
		}
		// The transport no longer owns an upgraded connection. Close it on
		// local withdrawal even if the server's end frame has not arrived.
		closed := make(chan struct{})
		site := &siteSocket{ReadWriter: socket, close: sync.OnceValue(func() error {
			close(closed)
			return socket.Close()
		})}
		go func() {
			select {
			case <-closed:
				return
			case <-ctx.Done():
			case <-ep.stopped:
			case <-ep.exited:
			case <-r.ctx.Done():
			}
			site.Close()
		}()
		return responseHead(response), site, nil
	}
	// A redirect back to this product must stay on the viewer's frame. Only the runner
	// knows the product's actual origin. Leave redirects to other sites alone.
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		if tail, ok := strings.CutPrefix(response.Header.Get("Location"), ep.origin+"/"); ok && !strings.HasPrefix(tail, "/") && !strings.HasPrefix(tail, "\\") {
			response.Header.Set("Location", "/"+tail)
		}
	}
	return responseHead(response), response.Body, nil
}

type siteSocket struct {
	io.ReadWriter
	close func() error
}

func (s *siteSocket) Close() error {
	return s.close()
}

// ErrorTooLarge is the refusal of a response whose body passed 64 MiB after its head was sent.
func ErrorTooLarge() *linkv1.CallError {
	return refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, detailTooLarge)
}

// buildRequest checks an exchange and makes the request to the preview. The target must be a path
// with its query; a request to another host is refused.
func buildRequest(ctx context.Context, request *linkv1.HttpExchange, body []byte, origin string) (*http.Request, *linkv1.CallError) {
	bad := refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadRequest)
	method, target := request.GetMethod(), request.GetTarget()
	if method == "" || len(method) > 32 || !validToken(method) || method == http.MethodConnect {
		return nil, bad
	}
	if target == "" || len(target) > maxTarget || target[0] != '/' || strings.HasPrefix(target, "//") || !validTarget(target) {
		return nil, bad
	}
	if len(request.GetHeaders()) > maxHeaders || len(body) > MaxRequestBody {
		return nil, bad
	}
	header := make(http.Header, len(request.GetHeaders()))
	for _, field := range request.GetHeaders() {
		name, value := field.GetName(), field.GetValue()
		if !validToken(name) || len(name)+len(value) > maxHeaderBytes || !httpguts.ValidHeaderFieldValue(value) {
			return nil, bad
		}
		header.Add(name, value)
	}
	if upgrade(header) {
		return nil, refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported)
	}
	removeHopHeaders(header)
	if request.Websocket {
		if method != "GET" || len(body) != 0 || request.GetDevelopmentSite() != nil || request.Capture != nil || request.CompareUi || header.Get("Sec-WebSocket-Version") != "13" || header.Get("Sec-WebSocket-Key") == "" {
			return nil, bad
		}
		header.Set("Connection", "Upgrade")
		header.Set("Upgrade", "websocket")
		header.Set("Origin", origin)
	}
	outgoing, err := http.NewRequestWithContext(ctx, method, origin+target, bytes.NewReader(body))
	if err != nil {
		return nil, bad
	}
	// A product's development server often accepts only the host that it listens on, so the
	// request names the preview's own address. The page's host travels as X-Forwarded-Host.
	if host := header.Get("Host"); host != "" {
		if header.Get("X-Forwarded-Host") == "" {
			header.Set("X-Forwarded-Host", host)
		}
		header.Del("Host")
	}
	outgoing.Header = header
	outgoing.ContentLength = int64(len(body))
	if len(body) == 0 {
		outgoing.Body = http.NoBody
	}
	return outgoing, nil
}

// responseHead copies a response's status and headers without the headers that name a hop. Headers
// beyond the room of one message are left out.
func responseHead(response *http.Response) *linkv1.HttpResponseHead {
	removeHopHeaders(response.Header)
	head := &linkv1.HttpResponseHead{Status: uint32(response.StatusCode)}
	room := maxHeadBytes
	for name, values := range response.Header {
		for _, value := range values {
			size := len(name) + len(value) + 8
			if size > room {
				continue
			}
			room -= size
			head.Headers = append(head.Headers, &linkv1.HttpHeader{Name: name, Value: value})
		}
	}
	return head
}

// upgrade says whether a request asks to switch protocols, as a WebSocket does.
func upgrade(header http.Header) bool {
	if header.Get("Upgrade") != "" {
		return true
	}
	for _, value := range header.Values("Connection") {
		for token := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

// removeHopHeaders removes the headers that name a hop, and those that Connection names.
func removeHopHeaders(header http.Header) {
	for _, value := range header.Values("Connection") {
		for token := range strings.SplitSeq(value, ",") {
			if token = strings.TrimSpace(token); token != "" {
				header.Del(token)
			}
		}
	}
	for _, name := range hopHeaders {
		header.Del(name)
	}
}

func validToken(text string) bool {
	if text == "" {
		return false
	}
	for i := 0; i < len(text); i++ {
		if !httpguts.IsTokenRune(rune(text[i])) {
			return false
		}
	}
	return true
}

// validTarget accepts the visible characters of a path and a query, without a fragment.
func validTarget(target string) bool {
	for i := 0; i < len(target); i++ {
		if c := target[i]; c <= ' ' || c >= 0x7f || c == '#' {
			return false
		}
	}
	return true
}

func refusal(kind linkv1.CallErrorKind, detail string) *linkv1.CallError {
	return &linkv1.CallError{Kind: kind, Detail: detail}
}
