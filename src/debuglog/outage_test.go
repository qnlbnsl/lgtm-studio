package debuglog

import (
	"bytes"
	"fmt"
	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"os"
	"strings"
	"testing"
	"time"
)

func reconcile(t *testing.T, s ForwardStats) {
	t.Helper()
	d := s.Drops
	dropped := d.Admission.Fragments + d.Age.Fragments + d.Capacity.Fragments + d.Screening.Fragments + d.Shutdown.Fragments
	if s.Produced.Fragments != s.Acknowledged.Fragments+uint64(s.Records)+dropped {
		t.Fatalf("loss does not reconcile: %+v", s)
	}
	droppedBytes := d.Admission.Bytes + d.Age.Bytes + d.Capacity.Bytes + d.Screening.Bytes + d.Shutdown.Bytes
	if s.Produced.Bytes != s.Acknowledged.Bytes+uint64(s.Bytes)+droppedBytes+s.RescreenedBytesSaved {
		t.Fatalf("byte loss does not reconcile: %+v", s)
	}
}
func recoverableFixture(t *testing.T) *Forwarder {
	t.Helper()
	f := NewForwarder(sid, "test")
	total := 0
	for i := range 5000 {
		f.Capture(Input{Process: pid, Component: "desktop", MessageID: fmt.Sprintf("%032x", i), Message: strings.Repeat("x", 400) + "\n", Final: true, Level: "info", Stream: "stdout"})
	}
	for _, q := range f.queue {
		total += len(q.Encoded)
	}
	// Pad bounded synthetic fragments to exactly four mebibytes without changing the fragment count.
	for i := len(f.queue) - 1; total < 4<<20 && i >= 0; i-- {
		q := f.queue[i]
		old := len(q.Encoded)
		padding := min(12000, (4<<20)-total)
		q.Record.Message += strings.Repeat("x", padding)
		q.Encoded, _ = protojson.Marshal(q.Record)
		q.Encoded = append(q.Encoded, '\n')
		difference := len(q.Encoded) - old
		if len(q.Encoded) > RecordLimit {
			t.Fatal("fixture record too large")
		}
		f.bytes += difference
		f.highBytes = f.bytes
		f.stats.Produced.Bytes += uint64(difference)
		total += difference
	}

	if total != 4<<20 {
		t.Fatal("fixture exceeds recoverable guarantee", total)
	}
	return f
}
func TestRecoverableQueueOutage(t *testing.T) {
	t.Parallel()
	f := recoverableFixture(t)
	start := time.Now()
	s := f.Stats()
	reconcile(t, s)
	if s.Drops.Capacity.Fragments > 0 || s.Records != 5000 {
		t.Fatal(s)
	}
	f.Expire(start.Add(30 * time.Second))
	for batch := f.Batch(time.Now()); len(batch) > 0; batch = f.Batch(time.Now()) {
		f.AcceptAll(batch)
	}
	s = f.Stats()
	reconcile(t, s)
	if s.Acknowledged.Fragments != 5000 {
		t.Fatal(s)
	}
	t.Logf("recoverable queue high-water: %+v", s)
}
func TestTenMinuteForwarderOutage(t *testing.T) {
	t.Parallel()
	if os.Getenv("LGTM_DEBUG_OUTAGE") != "1" {
		t.Skip("set LGTM_DEBUG_OUTAGE=1 for ten real minutes")
	}
	f := NewForwarder(sid, "test")
	start := time.Now()
	var high ForwardStats
	for i := range 4800 {
		deadline := start.Add(time.Duration(i) * 125 * time.Millisecond)
		if d := time.Until(deadline); d > 0 {
			time.Sleep(d)
		}
		f.Capture(Input{Process: pid, Component: "desktop", MessageID: fmt.Sprintf("%032x", i), Message: strings.Repeat("x", 32<<10), Final: true, Level: "info", Stream: "stdout"})
		s := f.Stats()
		high = s
		if s.Bytes > 8<<20 || s.Records > 10000 {
			t.Fatal(s)
		}
		for _, q := range f.queue {
			if time.Since(q.created) > 60*time.Second {
				t.Fatal("retained expired fragment")
			}
		}
		reconcile(t, s)
	}
	if wait := time.Until(start.Add(10 * time.Minute)); wait > 0 {
		time.Sleep(wait)
	}
	for batch := f.Batch(time.Now()); len(batch) > 0; batch = f.Batch(time.Now()) {
		f.AcceptAll(batch)
	}
	reconcile(t, f.Stats())
	t.Logf("ten-minute outage: duration=%s source-bytes=%d high=%+v final=%+v", time.Since(start), 4800*(32<<10), high, f.Stats())
}
func TestInFlightReferencesStayInsideQueueCap(t *testing.T) {
	t.Parallel()
	f := NewForwarder(sid, "test")
	for i := range 9000 {
		f.Capture(Input{Process: pid, Component: "desktop", MessageID: fmt.Sprintf("%032x", i), Message: strings.Repeat("x", 1000), Final: true, Stream: "stdout", Level: "info"})
	}
	batch := f.Batch(time.Now())
	for i := range 1000 {
		f.Capture(Input{Process: pid, Component: "desktop", MessageID: fmt.Sprintf("%032x", i+9000), Message: strings.Repeat("x", 1000), Final: true, Stream: "stdout", Level: "info"})
	}
	for _, q := range batch {
		found := false
		for _, pending := range f.queue {
			if q == pending {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("in-flight payload escaped the accounted queue")
		}
	}
	if f.Stats().Bytes > QueueBytes {
		t.Fatal(f.Stats())
	}
	f.ReleaseBatch(batch)
	reconcile(t, f.Stats())
}

// This wall-clock check combines the exact encoded queue fixture with real
// synchronized collector appends. Electron responsiveness is checked separately.
func TestThirtySecondDurableRecovery(t *testing.T) {
	t.Parallel()
	if os.Getenv("LGTM_DEBUG_RECOVERY") != "1" {
		t.Skip("set LGTM_DEBUG_RECOVERY=1 for the real thirty-second recovery check")
	}
	fixture := recoverableFixture(t)
	f := NewForwarder(sid, "test")
	start := time.Now()
	emitted := 0
	for _, q := range fixture.queue {
		if delay := time.Until(start.Add(time.Duration(emitted) * 30 * time.Second / (4 << 20))); delay > 0 {
			time.Sleep(delay)
		}
		q.created = time.Now()
		f.admit(q)
		emitted += len(q.Encoded)
	}
	if delay := time.Until(start.Add(30 * time.Second)); delay > 0 {
		time.Sleep(delay)
	}
	c := collector(t)
	recovery := time.Now()
	for batch := f.Batch(time.Now()); len(batch) > 0; batch = f.Batch(time.Now()) {
		var body bytes.Buffer
		for _, q := range batch {
			body.Write(q.Encoded)
		}
		response := post(c, body.Bytes(), "test-token")
		if response.Code == 429 {
			f.ReleaseBatch(batch)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
		var ack debugv1.DebugAck
		if err := protojson.Unmarshal(response.Body.Bytes(), &ack); err != nil {
			t.Fatal(err)
		}
		f.Accept(&ack)
		f.ReleaseBatch(batch)
	}
	stats := f.Stats()
	reconcile(t, stats)
	elapsed := time.Since(start)
	if stats.Acknowledged.Fragments != 5000 || stats.Acknowledged.Bytes != 4<<20 || elapsed >= 60*time.Second {
		t.Fatalf("recovery duration=%s stats=%+v", elapsed, stats)
	}
	if time.Since(recovery) > 16*time.Second {
		t.Fatal("recovered collector did not sustain 256 kibibytes per second")
	}
	t.Logf("exact four-mebibyte durable recovery: %s total, %s recovery, %+v", elapsed, time.Since(recovery), stats)
}
