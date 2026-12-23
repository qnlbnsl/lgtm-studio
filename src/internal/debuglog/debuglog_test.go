package debuglog

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

const sid = "0123456789abcdef0123456789abcdef"
const pid = "abcdef0123456789abcdef0123456789"

func TestFragmentRedactionAndLateSecrets(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Register([]string{"abc/+=", "overlap", "lapping"})
	text := strings.Repeat("λ\n", 33000) + "abc%2F%2B%3D overlapping new-credential\n"
	f.Capture(Input{Process: pid, Component: "desktop", MessageID: sid, Message: text, Final: true, Stream: "stdout", Level: "error"})
	f.Register([]string{"new-credential"})
	batch := f.Batch(time.Now())
	var joined strings.Builder
	for len(batch) > 0 {
		for _, x := range batch {
			if len(x.Encoded) > RecordLimit {
				t.Fatal(len(x.Encoded))
			}
			joined.WriteString(x.Record.Message)
		}
		f.AcceptAll(batch)
		batch = f.Batch(time.Now())
	}
	want := strings.Repeat("λ\n", 33000) + "[REDACTED] [REDACTED] **************\n"
	if joined.String() != want {
		t.Fatalf("reassembled bytes: got %d want %d", joined.Len(), len(want))
	}
}
func TestQueueOutageExpiryAndGeneration(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	for i := range 12000 {
		f.Capture(Input{Process: pid, Component: "desktop", MessageID: fmt.Sprintf("%032x", i), Message: strings.Repeat("x", 900), Final: true, Stream: "stdout", Level: "info"})
	}
	s := f.Stats()
	if s.Bytes > QueueBytes || s.Records > QueueRecords || s.Drops.Capacity.Fragments == 0 {
		t.Fatal(s)
	}
	f.Expire(time.Now().Add(61 * time.Second))
	if f.Stats().Bytes != 0 {
		t.Fatal(f.Stats())
	}
	f.Revoke()
	f.Capture(Input{Process: pid, Component: "desktop", MessageID: sid, Message: "stale", Final: true})
	if f.Stats().Bytes != 0 {
		t.Fatal("accepted stale generation")
	}
}
func TestInputChunkRedaction(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	f.Register([]string{"abc/+=", "overlap", "lapping"})
	for i, p := range []string{"plain abc%2", "F%2B%3D over", "lapping end"} {
		f.Capture(Input{Process: pid, Component: "desktop", MessageID: sid, Chunk: uint64(i), Message: p, Final: i == 2, Stream: "stdout", Level: "info"})
	}
	var out strings.Builder
	for _, x := range f.Batch(time.Now()) {
		out.WriteString(x.Record.Message)
	}
	if out.String() != "plain [REDACTED] [REDACTED] end" {
		t.Fatal(out.String())
	}
	b, _ := json.Marshal(f.Stats())
	t.Log(string(b))
}
