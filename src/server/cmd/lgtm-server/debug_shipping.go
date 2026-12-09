package main

// Temporary debug integration. Remove this file and the installation block in
// run to restore the ordinary server without any debug service dependency.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/debuglog"
)

func serverDebugLaunch(args []string, lookup func(string) (string, bool), stdout, stderr io.Writer) ([]string, io.Writer, io.Writer, func(), error) {
	// Administrative commands and health probes never attach, even when the
	// container's foreground server has an explicit debug environment.
	if len(args) > 0 && (args[0] == "health" || args[0] == "join-token" || args[0] == "website-admin") {
		return args, stdout, stderr, func() {}, nil
	}
	remaining, cfg, err := debuglog.ProcessArgs(args, lookup)
	if err != nil {
		return nil, stdout, stderr, func() {}, err
	}
	out, errout, close, err := installServerDebug(cfg, lookup, stdout, stderr)
	return remaining, out, errout, close, err
}

func installServerDebug(cfg *debuglog.ProcessConfig, lookup func(string) (string, bool), stdout, stderr io.Writer) (io.Writer, io.Writer, func(), error) {
	if cfg == nil {
		return stdout, stderr, func() {}, nil
	}
	cfg.Build = "server-development"
	var secrets []string
	if v, _ := lookup("LGTM_WEB_PASSWORD"); v != "" {
		secrets = append(secrets, v)
	}
	for _, name := range []string{"LGTM_POSTGRES_PASSWORD_FILE", "LGTM_OPENBAO_CREDENTIAL_FILE"} {
		path, _ := lookup(name)
		if path == "" {
			continue
		}
		value, err := debuglog.ReadCredential(path)
		if err != nil {
			return stdout, stderr, func() {}, errors.New("debug secret screening unavailable")
		}
		secrets = append(secrets, value)
		if name == "LGTM_OPENBAO_CREDENTIAL_FILE" {
			var fields map[string]string
			if json.Unmarshal([]byte(value), &fields) != nil {
				return stdout, stderr, func() {}, errors.New("debug vault screening unavailable")
			}
			for _, v := range fields {
				secrets = append(secrets, v)
			}
		}
	}
	p, err := debuglog.StartProcess(cfg, secrets)
	if err != nil {
		return stdout, stderr, func() {}, err
	}
	prior := slog.Default()
	priorOutput, priorFlags := log.Writer(), log.Flags()
	slog.SetDefault(slog.New(&debugServerHandler{normal: prior.Handler(), p: p}))
	// SetDefault redirects the standard logger. Preserve its sink so forwarding
	// to the original default handler cannot recurse into this wrapper.
	log.SetOutput(priorOutput)
	log.SetFlags(priorFlags)
	var once sync.Once
	close := func() {
		once.Do(func() { slog.SetDefault(prior); log.SetOutput(priorOutput); log.SetFlags(priorFlags); p.Close() })
	}
	return p.Writer(stdout, "server", "stdout"), p.Writer(stderr, "server", "stderr"), close, nil
}

type debugServerHandler struct {
	normal        slog.Handler
	p             *debuglog.ProcessProducer
	decorate      func(slog.Handler) slog.Handler
	retainedBytes int
}

func (h *debugServerHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.normal.Enabled(ctx, level)
}
func (h *debugServerHandler) Handle(ctx context.Context, record slog.Record) error {
	err := h.normal.Handle(ctx, record)
	// Charge the bounded strings and attribute storage, plus a worker output
	// reservation. Never resolve or format opaque values on the caller.
	size := debugServerAddBytes(debuglog.InputBytes+512, h.retainedBytes)
	size = debugServerAddBytes(size, min(len(record.Message), debuglog.InputBytes))
	record.Attrs(func(attr slog.Attr) bool {
		size = debugServerAddBytes(size, debugServerAttrBytes(attr))
		return size <= debuglog.QueueBytes
	})
	// The queued closure must not retain h: its normal handler can own the
	// original, unbounded WithAttrs values.
	decorate := h.decorate
	h.p.CaptureDeferred(size, func() func() ([]debuglog.Input, []string, bool) {
		copy := slog.NewRecord(record.Time, record.Level, debugServerString(record.Message), record.PC)
		attrs := make([]slog.Attr, 0, record.NumAttrs())
		record.Attrs(func(attr slog.Attr) bool {
			attrs = append(attrs, debugServerCopyAttr(attr))
			return true
		})
		copy.AddAttrs(attrs...)
		return func() ([]debuglog.Input, []string, bool) {
			var data bytes.Buffer
			var handler slog.Handler = slog.NewJSONHandler(&data, &slog.HandlerOptions{Level: slog.LevelDebug})
			if decorate != nil {
				handler = decorate(handler)
			}
			if handler.Handle(context.Background(), copy) != nil {
				return nil, nil, true
			}
			return []debuglog.Input{{Component: "server", Stream: "stderr", Message: debugServerString(data.String()), Final: true}}, nil, true
		}
	})
	return err
}
func (h *debugServerHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	copy := *h
	copy.retainedBytes = debugServerAddBytes(copy.retainedBytes, 128)
	for _, attr := range attrs {
		copy.retainedBytes = debugServerAddBytes(copy.retainedBytes, debugServerAttrBytes(attr))
		if copy.retainedBytes > debuglog.QueueBytes {
			break
		}
	}
	// Snapshot before WithAttrs transfers ownership of the original slice to
	// the normal handler, which is allowed to modify it.
	var captured []slog.Attr
	if copy.retainedBytes <= debuglog.QueueBytes {
		captured = debugServerCopyAttrs(attrs)
	}
	copy.normal = h.normal.WithAttrs(attrs)
	if copy.retainedBytes > debuglog.QueueBytes {
		// No record using these decorations can be admitted. Keep neither
		// the original attributes nor an oversized debug copy.
		copy.decorate = nil
		return &copy
	}
	prior := h.decorate
	copy.decorate = func(handler slog.Handler) slog.Handler {
		if prior != nil {
			handler = prior(handler)
		}
		return handler.WithAttrs(captured)
	}
	return &copy
}
func (h *debugServerHandler) WithGroup(name string) slog.Handler {
	copy := *h
	copy.normal = h.normal.WithGroup(name)
	if name == "" {
		return &copy
	}
	copy.retainedBytes = debugServerAddBytes(copy.retainedBytes, 128+min(len(name), debuglog.InputBytes))
	if copy.retainedBytes > debuglog.QueueBytes {
		copy.decorate = nil
		return &copy
	}
	name = debugServerString(name)
	prior := h.decorate
	copy.decorate = func(handler slog.Handler) slog.Handler {
		if prior != nil {
			handler = prior(handler)
		}
		return handler.WithGroup(name)
	}
	return &copy
}

const debugServerTruncated = "[truncated]"

// Clone short strings too: even a tiny substring can pin a huge allocation.
func debugServerString(value string) string {
	if len(value) <= debuglog.InputBytes {
		return strings.Clone(value)
	}
	end := debuglog.InputBytes - len(debugServerTruncated)
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + debugServerTruncated
}

func debugServerAddBytes(size, extra int) int {
	if size > debuglog.QueueBytes-extra {
		return debuglog.QueueBytes + 1
	}
	return size + extra
}

func debugServerAttrBytes(attr slog.Attr) int {
	// This allowance covers the Attr, slice growth, and group bookkeeping.
	size := 128 + min(len(attr.Key), debuglog.InputBytes)
	switch attr.Value.Kind() {
	case slog.KindString:
		size = debugServerAddBytes(size, min(len(attr.Value.String()), debuglog.InputBytes))
	case slog.KindGroup:
		for _, child := range attr.Value.Group() {
			size = debugServerAddBytes(size, debugServerAttrBytes(child))
			if size > debuglog.QueueBytes {
				break
			}
		}
	case slog.KindAny, slog.KindLogValuer:
		// These values have no cheaply knowable size. Their formatting stays
		// deferred, with a fixed reservation and bounded final worker output.
		size = debugServerAddBytes(size, debuglog.InputBytes)
	}
	return size
}

func debugServerCopyAttrs(attrs []slog.Attr) []slog.Attr {
	copy := make([]slog.Attr, len(attrs))
	for i, attr := range attrs {
		copy[i] = debugServerCopyAttr(attr)
	}
	return copy
}

func debugServerCopyAttr(attr slog.Attr) slog.Attr {
	attr.Key = debugServerString(attr.Key)
	switch attr.Value.Kind() {
	case slog.KindString:
		attr.Value = slog.StringValue(debugServerString(attr.Value.String()))
	case slog.KindGroup:
		attr.Value = slog.GroupValue(debugServerCopyAttrs(attr.Value.Group())...)
	}
	return attr
}
