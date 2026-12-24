package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/diagnostics"
)

// Ignore normal output so these tests measure only the debug attachment.
type discardDebugHandler struct {
	attrs []slog.Attr
	group string
}

func (h discardDebugHandler) Enabled(context.Context, slog.Level) bool  { return true }
func (h discardDebugHandler) Handle(context.Context, slog.Record) error { return nil }
func (h discardDebugHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.attrs = attrs
	return h
}
func (h discardDebugHandler) WithGroup(name string) slog.Handler {
	h.group = name
	return h
}

func stalledServerDebugProducer(t *testing.T) *debuglog.ProcessProducer {
	t.Helper()
	started, release := make(chan struct{}, 1), make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	credential := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(credential, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{
		Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()),
		CredentialFile: credential, Session: "0123456789abcdef0123456789abcdef",
	}}
	p, err := debuglog.StartProcess(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(release); p.Close() })
	p.Capture("server", "", "", "start collector request")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("collector request did not start")
	}
	return p
}

func TestServerDebugStalledCollectorBoundsAttributeMemory(t *testing.T) {
	// Serial. The allocation measurement covers the whole process.
	for _, source := range []string{
		"record", "handler", "nested record", "nested handler", "many record strings", "many handler strings",
		"substring", "key", "group name", "message substring",
		"opaque record", "opaque handler",
	} {
		t.Run(source, func(t *testing.T) {
			// Serial. The allocation measurement covers the whole process.
			p := stalledServerDebugProducer(t)
			logger := slog.New(&debugServerHandler{normal: discardDebugHandler{}, p: p})
			// Two collections release formatting buffers held in standard-library pools.
			runtime.GC()
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := range 64 {
				attr := slog.String("payload", strings.Repeat(string(rune('a'+i%26)), 1<<20))
				switch source {
				case "opaque record":
					logger.Warn("opaque attribute", "payload", map[string]string{"text": attr.Value.String()})
				case "opaque handler":
					logger.With("payload", map[string]string{"text": attr.Value.String()}).Warn("opaque attribute")
				case "record":
					logger.Warn("large attribute", attr)
				case "handler":
					logger.With(attr).Warn("large attribute")
				case "nested record":
					logger.Warn("large attribute", slog.Group("outer", slog.Group("inner", attr)))
				case "nested handler":
					logger.WithGroup("outer").With(slog.Group("inner", attr)).Warn("large attribute")
				case "many record strings", "many handler strings":
					// Each string is below the per-input cap. Clipping a single
					// large string cannot substitute for charging all the bytes.
					attrs := make([]slog.Attr, 32)
					for j := range attrs {
						attrs[j] = slog.String("part", strings.Repeat("m", 32<<10))
					}
					group := slog.Attr{Key: "parts", Value: slog.GroupValue(attrs...)}
					if source == "many record strings" {
						logger.Warn("many strings", group)
					} else {
						logger.With(group).Warn("many strings")
					}
				case "substring":
					logger.Warn("small substring", "payload", attr.Value.String()[:128])
				case "key":
					logger.With(slog.String(attr.Value.String(), "value")).Warn("large key")
				case "group name":
					logger.WithGroup(attr.Value.String()).Warn("large group", "key", "value")
				case "message substring":
					logger.Warn(attr.Value.String()[:128])
				}
			}
			// Two collections release formatting buffers held in standard-library pools.
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&after)
			runtime.KeepAlive(logger)
			retained := int64(after.HeapAlloc) - int64(before.HeapAlloc)
			t.Logf("retained heap growth: %d bytes", retained)
			if retained > debuglog.QueueBytes {
				t.Errorf("retained attributes exceed the %d-byte raw queue budget: %d", debuglog.QueueBytes, retained)
			}
			if source != "substring" && source != "message substring" && p.Stats().InputChunks == 0 {
				t.Fatal("queue overflow did not count input loss")
			}
		})
	}
}

func TestServerDebugLargeStringAttributeHasBoundedCallerCost(t *testing.T) {
	// Serial. The allocation measurement covers the whole process.
	value := strings.Repeat("x", 128<<20)
	logger := slog.New(&debugServerHandler{normal: discardDebugHandler{}})
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	begin := time.Now()
	logger.Warn("large string attribute", "payload", value)
	elapsed := time.Since(begin)
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(value)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("capture returned in %v and allocated %d bytes", elapsed, allocated)
	if elapsed > testtime.Prompt(t, 250*time.Millisecond) {
		t.Errorf("capture exceeded the logging heartbeat: %v", elapsed)
	}
	if allocated > 4*debuglog.CaptureBytes {
		t.Errorf("capture allocated %d bytes for a %d-byte limit", allocated, debuglog.CaptureBytes)
	}
}

func TestServerDebugDeepGroupsUseSlogFormatting(t *testing.T) {
	t.Parallel()
	p := stalledServerDebugProducer(t)
	var calls atomic.Int64
	attr := slog.Any("leaf", debugLogValueFunc(func() slog.Value {
		calls.Add(1)
		return slog.StringValue("formatted leaf")
	}))
	for range 20000 {
		attr = slog.Attr{Key: "group", Value: slog.GroupValue(attr)}
	}
	// The normal JSON handler is the reference for the cost and traversal of
	// the same preconstructed group. Debug capture must add no separate walk.
	baseline := time.Now()
	slog.New(slog.NewJSONHandler(io.Discard, nil)).Warn("deep groups", attr)
	baselineElapsed := time.Since(baseline)
	calls.Store(0)
	begin := time.Now()
	slog.New(&debugServerHandler{normal: discardDebugHandler{}, p: p}).Warn("deep groups", attr)
	if elapsed := time.Since(begin); elapsed > 5*baselineElapsed+50*time.Millisecond {
		t.Errorf("debug formatting took %v; slog took %v", elapsed, baselineElapsed)
	}
	if calls.Load() != 1 {
		t.Fatalf("deep attributes were retained or walked outside slog formatting: %d leaf resolutions", calls.Load())
	}
}

func TestServerDebugMasksBeforeTruncation(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"message", "record", "handler", "key", "group"} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			const session = "0123456789abcdef0123456789abcdef"
			const secret = "synthetic-boundary-credential"
			dir := filepath.Join(t.TempDir(), "logs")
			collector, err := diagnostics.NewCollector(dir, map[string]string{"sender": "test-token"}, diagnostics.DefaultLimits())
			if err != nil {
				t.Fatal(err)
			}
			defer collector.Close()
			server := httptest.NewTLSServer(collector)
			defer server.Close()
			credential := filepath.Join(t.TempDir(), "credential")
			if err := os.WriteFile(credential, []byte("test-token"), 0600); err != nil {
				t.Fatal(err)
			}
			p, err := debuglog.StartProcess(&debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{
				Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()),
				CredentialFile: credential, Session: session,
			}}, []string{secret})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			emit := func(handler slog.Handler, value string) {
				record := slog.NewRecord(time.Unix(1, 0), slog.LevelWarn, "boundary", 0)
				switch source {
				case "message":
					record.Message = value
				case "record":
					record.AddAttrs(slog.String("payload", value))
				case "handler":
					handler = handler.WithAttrs([]slog.Attr{slog.String("payload", value)})
				case "key":
					record.AddAttrs(slog.String(value, "value"))
				case "group":
					handler = handler.WithGroup(value)
					record.AddAttrs(slog.String("key", "value"))
				}
				if err := handler.Handle(context.Background(), record); err != nil {
					t.Fatal(err)
				}
			}
			// Measure the ordinary JSON envelope with a fixed timestamp so the
			// secret starts exactly 25 bytes before the final output limit.
			var reference bytes.Buffer
			emit(slog.NewJSONHandler(&reference, nil), secret)
			offset := strings.Index(reference.String(), secret)
			if offset < 0 {
				t.Fatal("reference secret not found")
			}
			value := strings.Repeat("x", debuglog.InputBytes-25-offset) + secret + strings.Repeat("y", 500)
			emit(&debugServerHandler{normal: discardDebugHandler{}, p: p}, value)
			p.Close()
			data, err := os.ReadFile(filepath.Join(dir, "sender", session, "server.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			var joined strings.Builder
			for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
				var record struct{ Message string }
				if err := json.Unmarshal(line, &record); err != nil {
					t.Fatal(err)
				}
				joined.WriteString(record.Message)
			}
			if strings.Contains(joined.String(), "synthetic") || !strings.Contains(joined.String(), "[REDACTED]") || !strings.HasSuffix(joined.String(), "[truncated]") || joined.Len() > debuglog.InputBytes {
				t.Fatalf("boundary secret was exposed or output was not capped: %q", joined.String()[max(0, joined.Len()-160):])
			}
		})
	}
}

type debugLogValueFunc func() slog.Value

func (f debugLogValueFunc) LogValue() slog.Value { return f() }

type debugErrorFunc func() string

func (f debugErrorFunc) Error() string { return f() }

type consumingDebugHandler struct{ discardDebugHandler }

func (h consumingDebugHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clear(attrs)
	return h
}

func TestServerDebugSnapshotsAttrsBeforeNormalHandlerConsumesThem(t *testing.T) {
	t.Parallel()
	var data bytes.Buffer
	h := (&debugServerHandler{normal: consumingDebugHandler{}, json: slog.NewJSONHandler(&data, nil)}).WithAttrs([]slog.Attr{
		slog.Group("outer", slog.String("payload", "original value")),
	}).(*debugServerHandler)
	if err := h.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelWarn, "message", 0)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data.String(), `"outer":{"payload":"original value"}`) {
		t.Fatalf("normal handler consumed debug attributes: %s", &data)
	}
}

func TestServerDebugAttributesFormatOnceOnCaller(t *testing.T) {
	t.Parallel()
	p := stalledServerDebugProducer(t)
	logger := slog.New(&debugServerHandler{normal: discardDebugHandler{}, p: p})
	var calls atomic.Int64
	err := debugErrorFunc(func() string { calls.Add(1); return "formatted error" })
	value := debugLogValueFunc(func() slog.Value { calls.Add(1); return slog.StringValue("formatted value") })
	logger.WithGroup("outer").With("error", err).Warn("caller formatting", slog.Group("inner", slog.Any("value", value)))
	if calls.Load() != 2 {
		t.Fatalf("debug capture did not format each value once on the caller: %d", calls.Load())
	}
	attrs := make([]any, 40)
	for i := range attrs {
		attrs[i] = slog.Any("opaque", value)
	}
	logger.Warn("many small opaque values", attrs...)
	logger.With(attrs...).Warn("many small handler values")
	if s := p.Stats(); s.InputChunks != 0 {
		t.Fatalf("small formatted values were charged opaque reservations: %+v", s)
	}
	if calls.Load() != 82 {
		t.Fatalf("opaque values were not formatted exactly once: %d", calls.Load())
	}
}

func TestServerDebugWorkerBoundsFormattedAttributes(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"string", "any", "error", "log valuer"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			const session = "0123456789abcdef0123456789abcdef"
			dir := filepath.Join(t.TempDir(), "logs")
			collector, err := diagnostics.NewCollector(dir, map[string]string{"sender": "test-token"}, diagnostics.DefaultLimits())
			if err != nil {
				t.Fatal(err)
			}
			defer collector.Close()
			server := httptest.NewTLSServer(collector)
			defer server.Close()
			credential := filepath.Join(t.TempDir(), "credential")
			if err := os.WriteFile(credential, []byte("test-token"), 0600); err != nil {
				t.Fatal(err)
			}
			p, err := debuglog.StartProcess(&debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{
				Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()),
				CredentialFile: credential, Session: session,
			}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			var value any
			switch kind {
			case "string":
				value = strings.Repeat("s", 1<<20)
			case "any":
				value = map[string]string{"text": strings.Repeat("a", 1<<20)}
			case "error":
				value = debugErrorFunc(func() string { return strings.Repeat("e", 1<<20) })
			case "log valuer":
				value = debugLogValueFunc(func() slog.Value { return slog.StringValue(strings.Repeat("v", 1<<20)) })
			}
			slog.New(&debugServerHandler{normal: discardDebugHandler{}, p: p}).Warn("large formatted attribute", "payload", value)
			p.Close()
			data, err := os.ReadFile(filepath.Join(dir, "sender", session, "server.jsonl"))
			if err != nil {
				t.Fatalf("formatted input was lost instead of truncated: %v; stats: %+v", err, p.Stats())
			}
			var joined strings.Builder
			for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
				var record struct{ Message string }
				if err := json.Unmarshal(line, &record); err != nil {
					t.Fatal(err)
				}
				joined.WriteString(record.Message)
			}
			if joined.Len() > debuglog.InputBytes || !strings.Contains(joined.String(), "[truncated]") {
				t.Fatalf("formatted input has no bounded truncation marker: %d bytes", joined.Len())
			}
		})
	}
}

func TestTemporaryServerDebugIsOffByDefault(t *testing.T) {
	t.Parallel()
	calls := 0
	lookup := func(k string) (string, bool) { calls++; return "", false }
	out, errout, close, err := installServerDebug(nil, lookup, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	if out != io.Discard || errout != io.Discard {
		t.Fatal("ordinary launch wrapped the normal log output")
	}
	if calls != 0 {
		t.Fatal("inactive shipping inspected secret settings")
	}
}

func TestServerDebugMirrorsFullNormalOutputAndMasksConfiguredSecrets(t *testing.T) {
	// Serial. The test replaces the process logger.
	const session = "0123456789abcdef0123456789abcdef"
	dir := filepath.Join(t.TempDir(), "logs")
	c, err := diagnostics.NewCollector(dir, map[string]string{"development": "test-token"}, diagnostics.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	server := httptest.NewTLSServer(c)
	defer server.Close()
	credential := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(credential, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()), CredentialFile: credential, Session: session}}
	lookup := func(k string) (string, bool) {
		if k == "LGTM_WEB_PASSWORD" {
			return "synthetic/+password=", true
		}
		return "", false
	}
	var normal, structured bytes.Buffer
	original := slog.Default()
	priorOutput, priorFlags := log.Writer(), log.Flags()
	prior := slog.New(slog.NewJSONHandler(&structured, nil))
	slog.SetDefault(prior)
	defer func() { slog.SetDefault(original); log.SetOutput(priorOutput); log.SetFlags(priorFlags) }()
	out, _, close, err := installServerDebug(cfg, lookup, &normal, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	message := strings.Repeat("full ordinary λ\n", 6000) + "synthetic%2F%2Bpassword%3D\n"
	io.WriteString(out, message)
	slog.Warn("test sweep failed", "error", "synthetic/+password=")
	slog.Warn("action queue sweep failed")
	close()
	if slog.Default() != prior {
		t.Fatal("default logger was not restored")
	}
	slog.Warn("after debug shutdown")
	if !strings.Contains(structured.String(), "test sweep failed") || !strings.Contains(structured.String(), "after debug shutdown") {
		t.Fatal("normal structured output changed")
	}
	if normal.String() != message {
		t.Fatal("debug integration changed normal output")
	}
	data, err := os.ReadFile(filepath.Join(dir, "development", session, "server.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var joined strings.Builder
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var record struct{ Message string }
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		joined.WriteString(record.Message)
	}
	if !strings.HasPrefix(joined.String(), strings.ReplaceAll(message, "synthetic%2F%2Bpassword%3D", "[REDACTED]")) || !strings.Contains(joined.String(), "test sweep failed") || !strings.Contains(joined.String(), "action queue sweep failed") || strings.Contains(joined.String(), "synthetic") || strings.Contains(joined.String(), "after debug shutdown") {
		t.Fatal("server output was truncated or its secret was not masked")
	}
}

func TestServerDebugPreservesStockDefaultLogger(t *testing.T) {
	// Serial. The test replaces the process logger.
	const session = "0123456789abcdef0123456789abcdef"
	dir := filepath.Join(t.TempDir(), "logs")
	collector, err := diagnostics.NewCollector(dir, map[string]string{"sender": "test-token"}, diagnostics.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()
	server := httptest.NewTLSServer(collector)
	defer server.Close()
	credential := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(credential, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()), CredentialFile: credential, Session: session}}
	original := slog.Default()
	priorOutput, priorFlags := log.Writer(), log.Flags()
	defer func() { slog.SetDefault(original); log.SetOutput(priorOutput); log.SetFlags(priorFlags) }()
	var normal bytes.Buffer
	log.SetOutput(&normal)
	_, _, close, err := installServerDebug(cfg, func(string) (string, bool) { return "", false }, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	slog.Warn("stock default warning")
	close()
	slog.Warn("after stock debug shutdown")
	if slog.Default() != original || !strings.Contains(normal.String(), "stock default warning") || !strings.Contains(normal.String(), "after stock debug shutdown") {
		t.Fatal("stock logger changed behavior")
	}
	data, err := os.ReadFile(filepath.Join(dir, "sender", session, "server.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("stock default warning")) || bytes.Contains(data, []byte("after stock debug shutdown")) {
		t.Fatal("stock logger capture lifetime was wrong")
	}
}
