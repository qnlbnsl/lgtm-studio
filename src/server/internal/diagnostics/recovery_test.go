package diagnostics

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
	"google.golang.org/protobuf/encoding/protojson"
)

// This wall-clock check sends thirty seconds of queued output, a little over four
// mebibytes encoded, through real synchronized collector appends.
func TestThirtySecondDurableRecovery(t *testing.T) {
	t.Parallel()
	if os.Getenv("LGTM_DEBUG_RECOVERY") != "1" {
		t.Skip("set LGTM_DEBUG_RECOVERY=1 for the real thirty-second recovery check")
	}
	const records, total = 5000, 4 << 20
	input := func(i, size int) debuglog.Input {
		return debuglog.Input{Process: pid, Component: "desktop", MessageID: fmt.Sprintf("%032x", i), Message: strings.Repeat("x", size) + "\n", Final: true, Level: "info", Stream: "stdout"}
	}
	// Size each message so that the encoded records together pass four mebibytes.
	probe := debuglog.NewForwarder(sid, "test")
	probe.Capture(input(records, 400))
	size := 400 + total/records + 1 - probe.Stats().Bytes
	f := debuglog.NewForwarder(sid, "test")
	start := time.Now()
	for i := range records {
		if delay := time.Until(start.Add(time.Duration(i) * 30 * time.Second / records)); delay > 0 {
			time.Sleep(delay)
		}
		f.Capture(input(i, size))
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
	elapsed := time.Since(start)
	if stats.Acknowledged != stats.Produced || stats.Acknowledged.Fragments != records || stats.Acknowledged.Bytes < total || elapsed >= 60*time.Second {
		t.Fatalf("recovery duration=%s stats=%+v", elapsed, stats)
	}
	if time.Since(recovery) > 16*time.Second {
		t.Fatal("recovered collector did not sustain 256 kibibytes per second")
	}
	t.Logf("durable recovery: %s total, %s recovery, %+v", elapsed, time.Since(recovery), stats)
}
