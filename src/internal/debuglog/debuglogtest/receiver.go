// Package debuglogtest stands in for the server's collector in tests of a program that sends diagnostics.
package debuglogtest

import (
	"bufio"
	"net/http"
	"strings"
	"sync"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
	"google.golang.org/protobuf/encoding/protojson"
)

// Receiver acknowledges every record that carries its token and keeps the received lines.
type Receiver struct {
	Token string

	mu    sync.Mutex
	lines map[string]string
}

// Lines returns the records of one component, such as "agent", as they arrived.
func (r *Receiver) Lines(component string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lines[component]
}

func (r *Receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Header.Get("Authorization") != "Bearer "+r.Token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ack := &debugv1.DebugAck{}
	received := map[string]string{}
	scanner := bufio.NewScanner(req.Body)
	scanner.Buffer(nil, 2*debuglog.RecordLimit)
	for scanner.Scan() {
		record := &debugv1.DebugRecord{}
		if err := protojson.Unmarshal(scanner.Bytes(), record); err != nil {
			http.Error(w, "invalid record", http.StatusBadRequest)
			return
		}
		component := strings.ToLower(strings.TrimPrefix(record.Component.String(), "COMPONENT_"))
		received[component] += scanner.Text() + "\n"
		ack.Ranges = append(ack.Ranges, &debugv1.DurableRange{SessionId: record.SessionId, ProcessInstance: record.ProcessInstance, First: record.Sequence, Last: record.Sequence})
	}
	if scanner.Err() != nil {
		http.Error(w, "unreadable batch", http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	if r.lines == nil {
		r.lines = map[string]string{}
	}
	for component, lines := range received {
		r.lines[component] += lines
	}
	r.mu.Unlock()
	body, err := protojson.Marshal(ack)
	if err != nil {
		http.Error(w, "invalid acknowledgement", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}
