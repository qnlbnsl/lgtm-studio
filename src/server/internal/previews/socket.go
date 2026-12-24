package previews

import (
	"context"
	"crypto/sha1" // RFC 6455 handshake, not a credential.
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"golang.org/x/net/http/httpguts"
)

type socketHub interface {
	Open(context.Context, string, *linkv1.MachineCall) (*machinecalls.Long, *linkv1.CallReply, error)
}

// socket runs only after the display listener has checked the frame cookie
// and origin. The runner resolves the preview ID. Neither peer can redirect
// the connection, set cookies during the handshake or change the protocol.
func (s *Service) socket(w http.ResponseWriter, r *http.Request, rec record, target string) {
	key := r.Header.Get("Sec-WebSocket-Key")
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 16 || len(r.Header.Values("Sec-WebSocket-Key")) != 1 ||
		r.Method != http.MethodGet || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.ProtoMajor != 1 ||
		r.Header.Get("Sec-WebSocket-Version") != "13" || !httpguts.HeaderValuesContainsToken(r.Header.Values("Connection"), "upgrade") {
		plain(w, http.StatusBadRequest, sentenceBadAnswer)
		return
	}
	header := r.Header.Clone()
	removeHopHeaders(header)
	header.Del("Sec-WebSocket-Extensions")
	header.Del("Authorization")
	headers, ok := linkHeaders(header)
	if !ok {
		plain(w, http.StatusRequestHeaderFieldsTooLarge, sentenceHeadersTooMany)
		return
	}
	hub, ok := s.machines.(socketHub)
	if !ok {
		plain(w, http.StatusBadGateway, sentenceUnreachable)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	call, reply, err := hub.Open(ctx, rec.machineID, &linkv1.MachineCall{Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: &linkv1.HttpExchange{
		PreviewId: rec.id, Method: r.Method, Target: target, Headers: headers, Websocket: true,
	}}})
	if errors.Is(err, machinecalls.ErrSocketLimit) || reply.GetError().GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY {
		plain(w, http.StatusTooManyRequests, machinecalls.ErrSocketLimit.Error())
		return
	}
	if err != nil || call == nil {
		plain(w, http.StatusBadGateway, sentenceUnreachable)
		return
	}
	defer call.Close()
	head := reply.GetHttpExchange()
	accept := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	expected := base64.StdEncoding.EncodeToString(accept[:])
	response := make(http.Header)
	if head.GetStatus() != 101 || len(head.Headers) > maxHeaders {
		plain(w, http.StatusBadGateway, sentenceBadAnswer)
		return
	}
	for _, h := range head.Headers {
		if len(h.Name)+len(h.Value) > maxHeaderBytes || !validHeader(h.Name, h.Value) {
			plain(w, http.StatusBadGateway, sentenceBadAnswer)
			return
		}
		response.Add(h.Name, h.Value)
	}
	protocol := response.Get("Sec-WebSocket-Protocol")
	if response.Get("Sec-WebSocket-Accept") != expected || response.Get("Sec-WebSocket-Extensions") != "" ||
		display.ForbiddenSetCookie(response) || protocol != "" && !offered(header, protocol) {
		plain(w, http.StatusBadGateway, sentenceBadAnswer)
		return
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
	rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: " + expected + "\r\n")
	if protocol != "" {
		rw.WriteString("Sec-WebSocket-Protocol: " + protocol + "\r\n")
	}
	rw.WriteString("\r\n")
	if rw.Flush() != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		buf := make([]byte, machinecalls.ChunkBytes)
		for remaining := maxRequestBody; remaining > 0; {
			n, err := rw.Reader.Read(buf[:min(len(buf), remaining)])
			if n > 0 && call.Write(ctx, buf[:n]) != nil {
				return
			}
			remaining -= n
			if err != nil {
				return
			}
		}
	}()
	defer func() { cancel(); conn.Close(); <-done }()
	var offset uint64
	for {
		piece, err := call.Next(ctx)
		if err != nil || piece.End || piece.Offset != offset || offset+uint64(len(piece.Data)) > maxResponseBody {
			return
		}
		conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
		if _, err = conn.Write(piece.Data); err != nil {
			return
		}
		offset += uint64(len(piece.Data))
	}
}

func offered(header http.Header, selected string) bool {
	for _, line := range header.Values("Sec-WebSocket-Protocol") {
		for protocol := range strings.SplitSeq(line, ",") {
			if selected == strings.TrimSpace(protocol) {
				return true
			}
		}
	}
	return false
}
