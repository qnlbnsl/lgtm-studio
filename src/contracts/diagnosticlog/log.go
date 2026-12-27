// Package diagnosticlog defines the allow list for service events on both sides
// of the link. It never serializes the source message or a log attribute map.
package diagnosticlog

import (
	"context"
	"log/slog"
	"regexp"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

var token = regexp.MustCompile("^[a-z][a-z0-9_.-]{0,95}$")
var uuid = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func ID(value string) string {
	if uuid.MatchString(value) {
		return value
	}
	return ""
}

// Screen creates a fresh message, dropping unknown wire fields too.
func Screen(in *web.DiagnosticLog) *web.DiagnosticLog {
	if in == nil || !token.MatchString(in.Name) {
		return nil
	}
	out := &web.DiagnosticLog{Name: in.Name, AgentId: ID(in.AgentId), StartId: ID(in.StartId), CommandId: ID(in.CommandId), Item: in.Item, Attempt: in.Attempt}
	if len(in.Code) <= 64 && token.MatchString(in.Code) {
		out.Code = in.Code
	}
	switch in.Level {
	case "warn", "error", "info":
		out.Level = in.Level
	}
	out.Count, out.Status, out.DurationMs, out.ElapsedMs, out.ExitCode = in.Count, in.Status, in.DurationMs, in.ElapsedMs, in.ExitCode
	return out
}

// Handler observes only warnings and errors. Never format an arbitrary value.
// Ignore grouped attributes, including nested error details.
type Handler struct {
	Record func(machine string, row *web.DiagnosticLog)
	attrs  []slog.Attr
}

func (h Handler) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelWarn }

func (h Handler) WithAttrs(a []slog.Attr) slog.Handler {
	h.attrs = append(h.attrs[:len(h.attrs):len(h.attrs)], a...)
	return h
}

func (h Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return slog.DiscardHandler
}

func (h Handler) Handle(_ context.Context, r slog.Record) error {
	if r.Level < slog.LevelWarn {
		return nil
	}
	row := &web.DiagnosticLog{Name: r.Message, Level: "warn"}
	if r.Level >= slog.LevelError {
		row.Level = "error"
	}
	switch r.Message {
	case "Keeper refused the agent start":
		row.Name = "keeper_start_refused"
	case "Agent start refused during the account check":
		row.Name = "account_check_refused"
	default:
		if !token.MatchString(row.Name) {
			row.Name = "service_" + row.Level
		}
	}
	var machine string
	add := func(a slog.Attr) bool {
		switch a.Value.Kind() {
		case slog.KindString:
			v := a.Value.String()
			switch a.Key {
			case "machine_id", "runner_id":
				machine = ID(v)
			case "agent_id":
				row.AgentId = v
			case "start_id":
				row.StartId = v
			case "command_id":
				row.CommandId = v
			case "code":
				row.Code = v
			}
		case slog.KindInt64, slog.KindUint64:
			v, ok := a.Value.Any().(int64)
			if !ok {
				v = int64(a.Value.Uint64())
			}
			switch a.Key {
			case "count":
				row.Count = &v
			case "status":
				row.Status = &v
			case "duration_ms":
				row.DurationMs = &v
			case "elapsed_ms":
				row.ElapsedMs = &v
			case "exit_code":
				row.ExitCode = &v
			case "attempt":
				row.Attempt = uint32(v)
			}
		}
		return true
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(add)
	h.Record(machine, Screen(row))
	return nil
}

// Trace associates results with the bounded recent command history. The owner
// serializes access. Retain only screened identifiers, never the command body.
type Trace struct {
	commands [128]*web.DiagnosticLog
	next     int
}

func (t *Trace) Command(name string, c *link.Command) *web.DiagnosticLog {
	if c == nil {
		return nil
	}
	row := &web.DiagnosticLog{Name: name, CommandId: c.Id, Attempt: c.Attempt, Level: "info"}
	m := c.ProtoReflect()
	if field := m.WhichOneof(m.Descriptor().Oneofs().ByName("action")); field != nil {
		row.Code = string(field.Name())
		action := m.Get(field).Message().Interface()
		if a, ok := action.(interface{ GetAgentId() string }); ok {
			row.AgentId = a.GetAgentId()
		}
		if a, ok := action.(interface{ GetStartId() string }); ok {
			row.StartId = a.GetStartId()
		}
	}
	if c.GetStartAgent() != nil {
		row.StartId = c.Id
	}
	if p := c.GetPrompt(); p != nil {
		row.Item = p.Turn
	}
	if p := c.GetSteer(); p != nil {
		row.Item = p.Item
	}
	row = Screen(row)
	t.commands[t.next] = row
	t.next = (t.next + 1) % len(t.commands)
	return row
}

func (t *Trace) Result(result *link.CommandResult) *web.DiagnosticLog {
	if result == nil {
		return nil
	}
	row := &web.DiagnosticLog{Name: "command_result", Level: "info", CommandId: result.CommandId, Attempt: result.Attempt, Code: code(result.Outcome.String(), "COMMAND_OUTCOME_")}
	if result.Outcome != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		row.Level = "warn"
	}
	for _, cmd := range t.commands {
		if cmd != nil && cmd.CommandId == result.CommandId && cmd.Attempt == result.Attempt {
			row.AgentId, row.StartId, row.Item = cmd.AgentId, cmd.StartId, cmd.Item
			break
		}
	}
	return Screen(row)
}

func code(value, prefix string) string { return strings.ToLower(strings.TrimPrefix(value, prefix)) }

func (t *Trace) Report(e *link.Event) *web.DiagnosticLog {
	row := &web.DiagnosticLog{Level: "info"}
	switch {
	case e.GetAgentStartFailed() != nil:
		a := e.GetAgentStartFailed()
		row.Name, row.Level, row.AgentId, row.StartId, row.CommandId = "agent_start_failed", "warn", a.AgentId, a.StartId, a.StartId
		row.Code = code(a.Reason.String(), "AGENT_REPORT_REASON_")
		if a.AdapterRefusal != "" {
			row.Code = "account_check_refused"
		}
	case e.GetAgentStarted() != nil:
		a := e.GetAgentStarted()
		row.Name, row.AgentId, row.StartId, row.CommandId = "agent_started", a.AgentId, a.StartId, a.StartId
	case e.GetAgentEnded() != nil:
		a := e.GetAgentEnded()
		row.Name, row.AgentId, row.StartId, row.Code = "agent_ended", a.AgentId, a.StartId, code(a.Reason.String(), "AGENT_REPORT_REASON_")
	case e.GetMessageDelivered() != nil:
		a := e.GetMessageDelivered()
		row.Name, row.AgentId, row.StartId, row.Item, row.Code = "message_delivery", a.AgentId, a.StartId, a.Item, code(a.Outcome.String(), "MESSAGE_DELIVERY_OUTCOME_")
		if a.Outcome == link.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD {
			row.Level = "warn"
		}
	case e.GetTurnEnded() != nil:
		a := e.GetTurnEnded()
		row.Name, row.AgentId, row.StartId, row.Item, row.Code = "turn_ended", a.AgentId, a.StartId, a.Turn, code(a.Outcome.String(), "TURN_OUTCOME_")
	default:
		return nil
	}
	// A withheld message can be dispatched again. Match its latest attempt,
	// never a different message of the same start.
	if row.Item != 0 {
		for offset := 1; offset <= len(t.commands); offset++ {
			command := t.commands[(len(t.commands)+t.next-offset)%len(t.commands)]
			if command != nil && command.AgentId == row.AgentId && command.StartId == row.StartId && command.Item == row.Item {
				row.CommandId, row.Attempt = command.CommandId, command.Attempt
				break
			}
		}
	}
	return Screen(row)
}
