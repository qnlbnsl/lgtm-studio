package serve

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"io"
	"regexp"
	"strings"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const nextRequestID = "[a-zA-Z0-9_-]{21}|[a-f0-9]{40}|[a-f0-9-]{36}"

var nextBootstrap = regexp.MustCompile(`self\.__next_r="(` + nextRequestID + `)"`)
var validNextID = regexp.MustCompile("^(" + nextRequestID + ")$")

// Next dev sends React's initial owner information on its update socket.
// Only read the request identified in the managed preview's HTML. Neither
// the page nor the capture process can send frames or specify a destination.
func (p uiExchange) nextDebug(ctx context.Context, id, request string) [][]byte {
	if id == "" || !validNextID.MatchString(request) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var nonce [16]byte
	rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	head, stream, problem := p.Previews.Exchange(ctx, &link.HttpExchange{
		PreviewId: id, Method: "GET", Target: "/_next/webpack-hmr?id=" + request, Websocket: true,
		Headers: []*link.HttpHeader{{Name: "Sec-WebSocket-Version", Value: "13"}, {Name: "Sec-WebSocket-Key", Value: key}},
	}, nil)
	if problem != nil {
		return nil
	}
	defer stream.Close()
	// RFC 6455 requires this exact digest in the server handshake.
	digest := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	for _, field := range head.Headers {
		if head.Status == 101 && strings.EqualFold(field.Name, "Sec-WebSocket-Accept") && field.Value == base64.StdEncoding.EncodeToString(digest[:]) {
			return readNextDebug(stream, request)
		}
	}
	return nil
}

// Next emits uncompressed, unfragmented binary messages. Type zero with
// just the request identifier ends the stream. Never relay a partial stream,
// an update, an error from another route, or a message for a different page.
func readNextDebug(stream io.Reader, request string) [][]byte {
	prefix := append([]byte{0, byte(len(request))}, request...)
	r := &io.LimitedReader{R: stream, N: 4 << 20}
	var chunks [][]byte
	for range 256 {
		var h [2]byte
		if _, err := io.ReadFull(r, h[:]); err != nil || (h[0] != 0x81 && h[0] != 0x82) || h[1]&0x80 != 0 {
			return nil
		}
		binaryFrame := h[0] == 0x82
		size := uint64(h[1])
		switch size {
		case 126:
			if _, err := io.ReadFull(r, h[:]); err != nil {
				return nil
			}
			size = uint64(binary.BigEndian.Uint16(h[:]))
		case 127:
			if binary.Read(r, binary.BigEndian, &size) != nil {
				return nil
			}
		}
		if size > uint64(r.N) {
			return nil
		}
		frame := make([]byte, size)
		if _, err := io.ReadFull(r, frame); err != nil {
			return nil
		}
		if binaryFrame && bytes.HasPrefix(frame, prefix) {
			chunks = append(chunks, frame)
			if len(frame) == len(prefix) {
				return chunks
			}
		}
	}
	return nil
}
