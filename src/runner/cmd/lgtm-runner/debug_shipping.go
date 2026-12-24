package main

// Temporary debug integration. Remove this module, its installation block, the
// Options.DebugOutput fields, and the runner's debug_shipping module to remove it.
import (
	"encoding/json"
	"io"
	"os"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/app"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func installRunnerDebug(args []string, opts *app.Options, stdout, stderr io.Writer) ([]string, io.Writer, io.Writer, func(), error) {
	if len(args) == 0 || args[0] != "run" {
		return args, stdout, stderr, func() {}, nil
	}
	lookup := func(k string) (string, bool) { return os.LookupEnv(k) }
	remaining, cfg, err := debuglog.ProcessArgs(args, lookup)
	if err != nil {
		return nil, stdout, stderr, func() {}, err
	}
	if cfg != nil {
		cfg.Build = "runner-" + version
	}
	p, err := debuglog.StartProcess(cfg, nil)
	if err != nil {
		return nil, stdout, stderr, func() {}, err
	}
	if p == nil {
		return remaining, stdout, stderr, func() {}, nil
	}
	opts.DebugOutput = func(event *linkv1.Event, snapshot func() ([]string, bool)) {
		p.CaptureDeferred(proto.Size(event), func() func() ([]debuglog.Input, []string, bool) {
			e := proto.CloneOf(event)
			return func() ([]debuglog.Input, []string, bool) {
				var secrets []string
				if snapshot != nil {
					var ok bool
					secrets, ok = snapshot()
					if !ok {
						return nil, nil, false
					}
				}
				data, err := protojson.Marshal(e)
				if err != nil {
					return nil, secrets, true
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
				inputs := []debuglog.Input{{Component: "adapter", Agent: agent, Start: start, Message: string(data), Final: true}}
				if out := e.GetThreadOutput(); out != nil {
					if text := out.GetText(); text != nil {
						inputs = append(inputs, debuglog.Input{Component: "agent", Agent: agent, Start: start, Message: text.GetText(), Final: true})
					}
					if text := out.GetToolOutput(); text != nil {
						inputs = append(inputs, debuglog.Input{Component: "agent", Agent: agent, Start: start, Message: text.GetText(), Final: true})
					}
				}
				return inputs, secrets, true
			}
		})
	}

	return remaining, p.Writer(stdout, "runner", "stdout"), p.Writer(stderr, "runner", "stderr"), p.Close, nil
}
