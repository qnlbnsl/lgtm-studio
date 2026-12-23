package main

// Temporary debug integration. Remove this file and the installation block in
// run to restore the ordinary server without any debug service dependency.
import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"sync"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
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
		value, err := debuglog.ReadMaskValue(path)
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
	normal slog.Handler
	p      *debuglog.ProcessProducer
	json   slog.Handler
}

func (h *debugServerHandler) jsonHandler() slog.Handler {
	if h.json != nil {
		return h.json
	}
	return slog.NewJSONHandler(debugServerWriter{p: h.p}, &slog.HandlerOptions{Level: slog.LevelDebug, ReplaceAttr: boundDebugString})
}

func boundDebugString(_ []string, attr slog.Attr) slog.Attr {
	if attr.Value.Kind() != slog.KindString {
		return attr
	}
	value := attr.Value.String()
	if len(value) <= debuglog.CaptureBytes {
		return attr
	}
	end := debuglog.CaptureBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	attr.Value = slog.StringValue(value[:end])
	return attr
}

func (h *debugServerHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.normal.Enabled(ctx, level)
}
func (h *debugServerHandler) Handle(ctx context.Context, record slog.Record) error {
	err := h.normal.Handle(ctx, record)
	// Format once with slog's ordinary traversal. Only capped bytes enter the
	// raw queue; no record, opaque value, or handler is retained by the worker.
	_ = h.jsonHandler().Handle(ctx, record)
	return err
}
func (h *debugServerHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	copy := *h
	// slog preformats handler attributes before the normal handler can consume
	// its slice. The raw queue never retains this handler or its decorations.
	copy.json = h.jsonHandler().WithAttrs(attrs)
	copy.normal = h.normal.WithAttrs(attrs)
	return &copy
}
func (h *debugServerHandler) WithGroup(name string) slog.Handler {
	copy := *h
	copy.json = h.jsonHandler().WithGroup(name)
	copy.normal = h.normal.WithGroup(name)
	return &copy
}

type debugServerWriter struct{ p *debuglog.ProcessProducer }

func (w debugServerWriter) Write(data []byte) (int, error) {
	// The JSON handler owns its formatting buffer. CaptureLog keeps at most
	// CaptureBytes and discards the rest without retaining that buffer.
	w.p.CaptureLog("server", "stderr", data)
	return len(data), nil
}
