package debuglog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

const sid = "0123456789abcdef0123456789abcdef"
const pid = "abcdef0123456789abcdef0123456789"

func record(n uint64, text string) *debugv1.DebugRecord {
	return &debugv1.DebugRecord{SchemaVersion: 1, SessionId: sid, ProcessInstance: pid, Sequence: n, Component: debugv1.Component_COMPONENT_DESKTOP, Level: debugv1.Level_LEVEL_INFO, Time: time.Now().UTC().Format(time.RFC3339Nano), MessageId: sid, FinalFragment: true, Message: text, Stream: debugv1.Stream_STREAM_STDOUT, Build: "test"}
}
func wire(t *testing.T, r *debugv1.DebugRecord) []byte {
	t.Helper()
	b, e := protojson.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	return append(b, '\n')
}
func post(c *Collector, body []byte, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://collector/v1/records", bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	return w
}
func collector(t *testing.T, opts ...func(*Limits)) *Collector {
	t.Helper()
	l := DefaultLimits()
	for _, o := range opts {
		o(&l)
	}
	c, e := NewCollector(filepath.Join(t.TempDir(), "logs"), map[string]string{"sender": "test-token"}, l)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func TestCollectorDurabilityAndValidation(t *testing.T) {
	t.Parallel()
	c := collector(t)
	b := wire(t, record(1, "uncatalogued\nλ"))
	if w := post(c, b, "wrong"); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for range 2 {
		w := post(c, b, "test-token")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var a debugv1.DebugAck
		if e := protojson.Unmarshal(w.Body.Bytes(), &a); e != nil || len(a.Ranges) != 1 || a.Ranges[0].First != 1 {
			t.Fatal(e, &a)
		}
	}
	p := filepath.Join(c.dir, "sender", sid, "desktop.jsonl")
	disk, e := os.ReadFile(p)
	if e != nil || bytes.Count(disk, []byte("\n")) != 1 {
		t.Fatal(e, string(disk))
	}
	for _, bad := range [][]byte{bytes.Replace(b, []byte(`"schemaVersion":1`), []byte(`"schemaVersion":2`), 1), append([]byte(`{"unknown":1,`), b[1:]...), wire(t, record(2, strings.Repeat("x", RecordLimit)))} {
		if w := post(c, bad, "test-token"); w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
func TestCollectorRotationPartialWritesAndCaps(t *testing.T) {
	t.Parallel()
	c := collector(t, func(l *Limits) { l.FileBytes = 1800; l.SessionBytes = 4000; l.TotalBytes = 8000 })
	for i := 1; i < 8; i++ {
		r := record(uint64(i), strings.Repeat("a", 700))
		w := post(c, wire(t, r), "test-token")
		if w.Code != 200 && w.Code != 507 {
			t.Fatal(w.Code)
		}
	}
	if s := c.Stats(); s.DiskBytes > 8000 || s.Sessions > 64 {
		t.Fatal(s)
	}
	c.failSync = true
	if w := post(c, wire(t, record(20, "partial")), "test-token"); w.Code == 200 {
		t.Fatal("acknowledged a failed sync")
	}
	c.failSync = false
	if w := post(c, wire(t, record(20, "partial")), "test-token"); w.Code != 200 && w.Code != 507 {
		t.Fatal(w.Code)
	}
}
func TestCollectorRejectsSymlinks(t *testing.T) {
	t.Parallel()
	c := collector(t)
	os.Mkdir(filepath.Join(c.dir, "sender"), 0700)
	os.Symlink(t.TempDir(), filepath.Join(c.dir, "sender", sid))
	if w := post(c, wire(t, record(1, "secret")), "test-token"); w.Code == 200 {
		t.Fatal("followed symlink")
	}
}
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
func TestDuplicateChurnAndExpiration(t *testing.T) {
	t.Parallel()
	c := collector(t)
	now := time.Now()
	c.mu.Lock()
	c.now = func() time.Time { return now }
	c.mu.Unlock()
	for i := range 1500 {
		r := record(1, "churn")
		r.ProcessInstance = fmt.Sprintf("%032x", i)
		for j := range 40 {
			c.mu.Lock()
			now = now.Add(time.Millisecond)
			c.mu.Unlock()
			r.Sequence = uint64(j*2 + 1)
			if w := post(c, wire(t, r), "test-token"); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
		}
	}
	s := c.Stats()
	if s.Processes > 256 || s.MaxRanges > 32 || s.DuplicateBytes > 4<<20 {
		t.Fatal(s)
	}
	c.mu.Lock()
	now = now.Add(11 * time.Minute)
	c.mu.Unlock()
	c.Expire()
	if c.Stats().Processes != 0 {
		t.Fatal(c.Stats())
	}
	if w := post(c, wire(t, record(1, "after eviction")), "test-token"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	t.Logf("collector high-water: %+v", s)
}
func TestDestinationAndPinnedTLS(t *testing.T) {
	t.Parallel()
	for _, v := range []string{":1", "host:0", "host:65536", "user@host:4", "host:3/path", "[::]:4", "8.8.8.8:443"} {
		if _, e := Destination(context.Background(), v, false); e == nil {
			t.Fatal(v)
		}
	}
	c := collector(t)
	server := httptest.NewTLSServer(c)
	defer server.Close()
	dest := strings.TrimPrefix(server.URL, "https://")
	client, e := PinnedRunner(dest, CertificatePin(server.Certificate()), false)
	if e != nil {
		t.Fatal(e)
	}
	req, _ := http.NewRequest("POST", server.URL+"/v1/records", bytes.NewReader(wire(t, record(1, "pinned"))))
	req.Header.Set("Authorization", "Bearer test-token")
	resp, e := client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	client, e = PinnedRunner(dest, "sha256/"+strings.Repeat("A", 43)+"=", false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = client.Do(req); e == nil {
		t.Fatal("bad pin accepted")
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

func TestExpiredActiveFileCannotEscapeStorageAccounting(t *testing.T) {
	t.Parallel()
	c := collector(t)
	now := time.Now()
	c.mu.Lock()
	c.now = func() time.Time { return now }
	c.mu.Unlock()
	if w := post(c, wire(t, record(1, "first")), "test-token"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	c.mu.Lock()
	now = now.Add(8 * 24 * time.Hour)
	c.mu.Unlock()
	post(c, wire(t, record(2, "after retention")), "test-token")
	if w := post(c, wire(t, record(2, "after retention")), "test-token"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if c.Stats().DiskBytes == 0 {
		t.Fatal("active file escaped disk accounting")
	}
}

func TestFullMessagesSurviveRetryAndRotation(t *testing.T) {
	t.Parallel()
	c := collector(t, func(l *Limits) { l.FileBytes = 32 << 10 })
	f := NewForwarder(sid, "test")
	f.Register([]string{"abc/+=", "overlap", "lapping"})
	text := strings.Repeat("λ", 5998) + "abc/+=\nError: uncatalogued\n    at source.ts:4\n"
	text += strings.Repeat("λ", (98303-len(text))/2)
	text += strings.Repeat("x", 98303-len(text)) + "\n"
	want := strings.ReplaceAll(text, "abc/+=", "******")
	for _, component := range []string{"desktop", "renderer"} {
		process := RandomID()
		f.Capture(Input{Process: process, Component: component, MessageID: sid, Message: text, Final: true, Level: "error", Stream: "console"})
	}
	for batch := f.Batch(time.Now()); len(batch) > 0; batch = f.Batch(time.Now()) {
		for _, q := range batch {
			for range 2 {
				if w := post(c, q.Encoded, "test-token"); w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
			}
		}
		f.AcceptAll(batch)
	}
	for _, component := range []string{"desktop", "renderer"} {
		files, e := filepath.Glob(filepath.Join(c.dir, "sender", sid, component+"*.jsonl"))
		if e != nil || len(files) < 2 {
			t.Fatal(e, files)
		}
		fragments := map[uint32]*debugv1.DebugRecord{}
		for _, path := range files {
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
				var stored map[string]json.RawMessage
				if json.Unmarshal(line, &stored) != nil {
					t.Fatal("invalid stored record")
				}
				delete(stored, "receivedAt")
				wire, _ := json.Marshal(stored)
				r := new(debugv1.DebugRecord)
				if e := protojson.Unmarshal(wire, r); e != nil {
					t.Fatal(e)
				}
				if _, ok := fragments[r.FragmentIndex]; ok {
					t.Fatal("duplicate retry was appended")
				}
				fragments[r.FragmentIndex] = r
			}
		}
		var got strings.Builder
		for i := 0; i < len(fragments); i++ {
			r := fragments[uint32(i)]
			if r == nil {
				t.Fatal("missing fragment")
			}
			got.WriteString(r.Message)
			if (i == len(fragments)-1) != r.FinalFragment {
				t.Fatal("invalid final fragment")
			}
		}
		if got.String() != want {
			t.Fatalf("%s: reassembled bytes %d, expected %d", component, got.Len(), len(want))
		}
	}
}

func TestRestartSealsPartialAppend(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "logs")
	c, e := NewCollector(dir, map[string]string{"sender": "test-token"}, DefaultLimits())
	if e != nil {
		t.Fatal(e)
	}
	if w := post(c, wire(t, record(1, "durable")), "test-token"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	c.Close()
	path := filepath.Join(dir, "sender", sid, "desktop.jsonl")
	file, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	file.WriteString(`{"schemaVersion":1,"message":"interrupted`)
	file.Close()
	c, e = NewCollector(dir, map[string]string{"sender": "test-token"}, DefaultLimits())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if w := post(c, wire(t, record(2, "after restart")), "test-token"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	content, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if !json.Valid(bytes.TrimSpace(content)) {
		t.Fatal("acknowledged record was joined to a partial line", string(content))
	}
}

func TestEvictedRangesAndProcessesAreDurableAgain(t *testing.T) {
	t.Parallel()
	c := collector(t)
	for n := uint64(1); n <= 79; n += 2 {
		if w := post(c, wire(t, record(n, "range")), "test-token"); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if w := post(c, wire(t, record(1, "retry evicted range")), "test-token"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for i := range 256 {
		r := record(1, "process")
		r.ProcessInstance = fmt.Sprintf("%032x", i)
		if w := post(c, wire(t, r), "test-token"); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if w := post(c, wire(t, record(79, "retry evicted process")), "test-token"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	content, e := os.ReadFile(filepath.Join(c.dir, "sender", sid, "desktop.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	counts := map[string]int{}
	for _, line := range bytes.Split(bytes.TrimSpace(content), []byte("\n")) {
		var r struct {
			Process  string `json:"processInstance"`
			Sequence string `json:"sequence"`
		}
		if json.Unmarshal(line, &r) != nil {
			t.Fatal("invalid durable line")
		}
		if r.Process == pid {
			counts[r.Sequence]++
		}
	}
	if counts["1"] != 2 || counts["79"] != 2 {
		t.Fatal(counts)
	}
}

type heldBody struct{ release <-chan struct{} }

func (r heldBody) Read([]byte) (int, error) { <-r.release; return 0, io.EOF }
func TestOpenRequestsThrottleWithoutSideTables(t *testing.T) {
	t.Parallel()
	c := collector(t)
	release := make(chan struct{})
	var done sync.WaitGroup
	for range 2 {
		done.Add(1)
		go func() {
			defer done.Done()
			r := httptest.NewRequest("POST", "https://collector/v1/records", heldBody{release})
			r.Header.Set("Authorization", "Bearer test-token")
			c.ServeHTTP(httptest.NewRecorder(), r)
		}()
	}
	deadline := time.Now().Add(time.Second)
	for len(c.slots) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(c.slots) != 2 {
		close(release)
		done.Wait()
		t.Fatal("request slots not occupied")
	}
	for range 100 {
		if w := post(c, wire(t, record(1, "must throttle")), "test-token"); w.Code != 429 {
			close(release)
			done.Wait()
			t.Fatal(w.Code)
		}
	}
	close(release)
	done.Wait()
	if c.Stats().Processes != 0 {
		t.Fatal("rejected records created duplicate state")
	}
}
