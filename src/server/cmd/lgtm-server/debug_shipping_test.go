package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/qnlbnsl/lgtm-studio/src/debuglog"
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
	"unicode/utf8"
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
	for _, source := range []string{
		"record", "handler", "nested record", "nested handler", "many record strings", "many handler strings",
		"substring", "key", "group name", "message substring",
	} {
		t.Run(source, func(t *testing.T) {
			p := stalledServerDebugProducer(t)
			logger := slog.New(&debugServerHandler{normal: discardDebugHandler{}, p: p})
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := range 64 {
				attr := slog.String("payload", strings.Repeat(string(rune('a'+i%26)), 1<<20))
				switch source {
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
			runtime.GC()
			runtime.ReadMemStats(&after)
			runtime.KeepAlive(logger)
			retained := int64(after.HeapAlloc) - int64(before.HeapAlloc)
			t.Logf("retained heap growth: %d bytes", retained)
			if retained > debuglog.QueueBytes {
				t.Errorf("retained attributes exceed the %d-byte raw queue budget: %d", debuglog.QueueBytes, retained)
			}
			if p.Stats().InputChunks == 0 {
				t.Fatal("queue overflow did not count input loss")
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
	h := (&debugServerHandler{normal: consumingDebugHandler{}}).WithAttrs([]slog.Attr{
		slog.Group("outer", slog.String("payload", "original value")),
	}).(*debugServerHandler)
	var data bytes.Buffer
	handler := h.decorate(slog.NewJSONHandler(&data, nil))
	if err := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelWarn, "message", 0)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data.String(), `"outer":{"payload":"original value"}`) {
		t.Fatalf("normal handler consumed debug attributes: %s", &data)
	}
}

func TestServerDebugAttributesDoNotFormatOnCaller(t *testing.T) {
	p := stalledServerDebugProducer(t)
	logger := slog.New(&debugServerHandler{normal: discardDebugHandler{}, p: p})
	var calls atomic.Int64
	err := debugErrorFunc(func() string { calls.Add(1); return "deferred error" })
	value := debugLogValueFunc(func() slog.Value { calls.Add(1); return slog.StringValue("deferred value") })
	begin := time.Now()
	logger.WithGroup("outer").With("error", err).Warn("deferred formatting", slog.Group("inner", slog.Any("value", value)))
	if elapsed := time.Since(begin); elapsed >= 5*time.Millisecond {
		t.Errorf("caller spent %v capturing deferred values", elapsed)
	}
	if calls.Load() != 0 {
		t.Fatal("debug capture formatted a value on the caller")
	}
	attrs := make([]any, 40)
	for i := range attrs {
		attrs[i] = slog.Any("opaque", value)
	}
	logger.Warn("opaque reservations exceed the queue budget", attrs...)
	logger.With(attrs...).Warn("handler reservations exceed the queue budget")
	if s := p.Stats(); s.InputChunks != 2 || s.InputDropBytes <= 2*debuglog.QueueBytes {
		t.Fatalf("opaque reservations did not reject and count oversized records: %+v", s)
	}
	if calls.Load() != 0 {
		t.Fatal("rejected records resolved opaque values")
	}
}

func TestServerDebugTruncationPreservesUnicode(t *testing.T) {
	for _, prefix := range []string{"", "x"} {
		value := debugServerString(prefix + strings.Repeat("λ", debuglog.InputBytes))
		if !utf8.ValidString(value) || len(value) > debuglog.InputBytes || !strings.HasSuffix(value, "[truncated]") {
			t.Fatalf("truncated string lost a character boundary: length %d, valid %t", len(value), utf8.ValidString(value))
		}
	}
}

func TestServerDebugWorkerBoundsFormattedAttributes(t *testing.T) {
	for _, kind := range []string{"string", "any", "error", "log valuer"} {
		t.Run(kind, func(t *testing.T) {
			const session = "0123456789abcdef0123456789abcdef"
			dir := filepath.Join(t.TempDir(), "logs")
			collector, err := debuglog.NewCollector(dir, map[string]string{"sender": "test-token"}, debuglog.DefaultLimits())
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
	const session = "0123456789abcdef0123456789abcdef"
	dir := filepath.Join(t.TempDir(), "logs")
	c, err := debuglog.NewCollector(dir, map[string]string{"development": "test-token"}, debuglog.DefaultLimits())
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
	const session = "0123456789abcdef0123456789abcdef"
	dir := filepath.Join(t.TempDir(), "logs")
	collector, err := debuglog.NewCollector(dir, map[string]string{"sender": "test-token"}, debuglog.DefaultLimits())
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
