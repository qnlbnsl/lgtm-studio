package previews

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The limits of a passed request, from the design of part 9.
const (
	// maxRequestBody is the most bytes of a request's body.
	maxRequestBody = 8 << 20
	// maxResponseBody is the most bytes of a response's body.
	maxResponseBody = 64 << 20
	// maxTargetBytes is the longest request target.
	maxTargetBytes = 8 << 10
	// maxHeaders is the most headers of a request or a response, and maxHeaderBytes the longest
	// name and value of one.
	maxHeaders     = 100
	maxHeaderBytes = 8 << 10
)

// The fixed sentences of a frame's answer when its request cannot reach the product.
const (
	sentenceBodyTooLarge   = "The request body is larger than 8 MiB."
	sentenceTargetTooLong  = "The request address is longer than 8 KiB."
	sentenceHeadersTooMany = "The request has too many or too long headers."
	sentenceUnreachable    = "The preview did not answer."
	sentenceBadAnswer      = "The preview's answer could not be passed on."
)

// hopHeaders are the headers that name one connection, which are never passed on.
var hopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// removeHopHeaders removes the hop headers and every header that Connection names.
func removeHopHeaders(header http.Header) {
	for _, line := range header.Values("Connection") {
		for name := range strings.SplitSeq(line, ",") {
			if name = strings.TrimSpace(name); name != "" {
				header.Del(name)
			}
		}
	}
	for _, name := range hopHeaders {
		header.Del(name)
	}
}

// plain answers a frame's request with a status and a sentence.
func plain(w http.ResponseWriter, status int, sentence string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, sentence+"\n")
}

// proxy passes each request of a preview's frame to the preview's machine as HttpExchange. The
// display listener has checked the frame's key and removed the website's cookies.
func (s *Service) proxy(id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rec record
		err := s.options.Store.Read(r.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			rec, err = readRecord(ctx, tx, id, false)
			return err
		})
		if err != nil || rec.state != stateRunning || s.machines == nil {
			plain(w, http.StatusBadGateway, errNotRunning.Error())
			return
		}
		target := r.URL.RequestURI()
		if len(target) > maxTargetBytes {
			plain(w, http.StatusRequestURITooLong, sentenceTargetTooLong)
			return
		}
		header := r.Header.Clone()
		removeHopHeaders(header)
		headers, ok := linkHeaders(header)
		if !ok {
			plain(w, http.StatusRequestHeaderFieldsTooLarge, sentenceHeadersTooMany)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				plain(w, http.StatusRequestEntityTooLarge, sentenceBodyTooLarge)
				return
			}
			plain(w, http.StatusBadRequest, sentenceBadAnswer)
			return
		}
		// The body always follows as bytes and an end, also when it is empty, so the machine knows
		// where the request ends.
		if body == nil {
			body = []byte{}
		}
		result, err := s.machines.Call(r.Context(), rec.machineID, machinecalls.Request{
			Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: &linkv1.HttpExchange{
				PreviewId: id, Method: r.Method, Target: target, Headers: headers,
			}}},
			Upload:   body,
			Download: maxResponseBody,
		})
		if err != nil {
			status, sentence := http.StatusBadGateway, sentenceUnreachable
			var ce *connect.Error
			if errors.As(err, &ce) {
				sentence = ce.Message()
				if ce.Code() == connect.CodeDeadlineExceeded {
					status = http.StatusGatewayTimeout
				}
			}
			plain(w, status, sentence)
			return
		}
		if failure := result.Reply.GetError(); failure != nil {
			sentence := failure.GetDetail()
			if failure.GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND || sentence == "" || len(sentence) > 256 {
				sentence = errNotRunning.Error()
			}
			plain(w, http.StatusBadGateway, sentence)
			return
		}
		head := result.Reply.GetHttpExchange()
		if head == nil || result.EndError != nil || head.GetStatus() < 200 || head.GetStatus() > 999 ||
			len(head.GetHeaders()) > maxHeaders {
			plain(w, http.StatusBadGateway, sentenceBadAnswer)
			return
		}
		out := make(http.Header, len(head.GetHeaders()))
		for _, h := range head.GetHeaders() {
			name := h.GetName()
			if name == "" || len(name)+len(h.GetValue()) > maxHeaderBytes || !validHeader(name, h.GetValue()) {
				plain(w, http.StatusBadGateway, sentenceBadAnswer)
				return
			}
			out.Add(name, h.GetValue())
		}
		removeHopHeaders(out)
		out.Del("Content-Length")
		if display.ForbiddenSetCookie(out) {
			// The display listener refuses the same answer. The check here keeps its body unread.
			plain(w, http.StatusBadGateway, "The page set a cookie of the website.")
			return
		}
		for name, values := range out {
			w.Header()[name] = values
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(result.Data)))
		w.WriteHeader(int(head.GetStatus()))
		_, _ = w.Write(result.Data)
	})
}

// linkHeaders turns a request's headers into the link's headers, at most 100 of at most 8 KiB.
func linkHeaders(header http.Header) ([]*linkv1.HttpHeader, bool) {
	var out []*linkv1.HttpHeader
	for name, values := range header {
		for _, value := range values {
			if len(out) == maxHeaders || len(name)+len(value) > maxHeaderBytes {
				return nil, false
			}
			out = append(out, &linkv1.HttpHeader{Name: name, Value: value})
		}
	}
	return out, true
}

// validHeader accepts a header name of token characters and a value without a line break or a
// zero byte.
func validHeader(name, value string) bool {
	if textproto.CanonicalMIMEHeaderKey(name) == "" || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	for _, c := range name {
		if c <= ' ' || c >= 0x7f || strings.ContainsRune("\"(),/:;<=>?@[\\]{}", c) {
			return false
		}
	}
	return true
}
