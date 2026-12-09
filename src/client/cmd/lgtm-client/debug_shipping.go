package main

// Temporary debug integration. Remove this module, its installation block, the
// Options.DebugOutput fields, and the runner's debug_shipping module to remove it.
import (
	"encoding/json"
	"io"
	"os"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/app"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/debuglog"
	"google.golang.org/protobuf/encoding/protojson"
)

func installClientDebug(args []string, opts *app.Options, stdout, stderr io.Writer) ([]string, io.Writer, io.Writer, func(), error) {
	if len(args) == 0 || args[0] != "run" {
		return args, stdout, stderr, func() {}, nil
	}
	lookup := func(k string) (string, bool) { return os.LookupEnv(k) }
	remaining, cfg, err := debuglog.ProcessArgs(args, lookup)
	if err != nil {
		return nil, stdout, stderr, func() {}, err
	}
	if cfg != nil {
		cfg.Build = "client-" + version
	}
	p, err := debuglog.StartProcess(cfg, nil)
	if err != nil {
		return nil, stdout, stderr, func() {}, err
	}
	if p == nil {
		return remaining, stdout, stderr, func() {}, nil
	}
	opts.DebugOutput = func(e *linkv1.Event, secrets []string) {
		if !p.Register(secrets) {
			return
		}
		data, err := protojson.Marshal(e)
		if err != nil {
			return
		}
		var fields map[string]json.RawMessage
		var agent, start string
		if json.Unmarshal(data, &fields) == nil {
			for _, value := range fields {
				var ids struct {
					Agent string `json:"agentId"`
					Start string `json:"startId"`
				}
				if json.Unmarshal(value, &ids) == nil && ids.Agent != "" {
					agent, start = ids.Agent, ids.Start
					break
				}
			}
		}
		if out := e.GetThreadOutput(); out != nil {
			if text := out.GetText(); text != nil {
				p.Capture("agent", agent, start, text.GetText())
			}
			if text := out.GetToolOutput(); text != nil {
				p.Capture("agent", agent, start, text.GetText())
			}
		}
		// Adapter reports retain every captured field, including diagnostics and
		// arbitrary tool metadata. There is no diagnostic message catalogue here.
		p.Capture("adapter", agent, start, string(data))
	}
	return remaining, p.Writer(stdout, "client", "stdout"), p.Writer(stderr, "client", "stderr"), p.Close, nil
}
