package runner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Claude Code's limits.
//
// The pinned adapter 0.113.0 answers /usage with Markdown, which loses the reset time. The client
// starts the verified companion of the same pin, Claude Code itself, under the guard in a private
// folder, with the runner's sign-in and no setting sources. It sends the native initialization,
// reads the account's address and organization from its answer, then sends the experimental SDK
// control get_usage with skip_behaviors, and reads only the plan windows: utilization from 0 to 100
// and an ISO 8601 reset time. It sends no user turn. A timeout, a changed shape or an unknown
// identity make the read unavailable. Pinned SDK declarations 0.3.331, SDKControlGetUsageResponse
// and AccountInfo.
//
// During a turn, the adapter forwards the SDK's rate_limit_event in a usage_update under
// _meta["_claude/rateLimit"]: a window type, utilization as a fraction, Unix reset seconds and a
// status. Overage is not a subscription window and is left out.

// claudeWindows maps the plan windows that the client reports to their length and the model
// family that a model-specific window applies to. The family names are the pinned adapter's model
// choices. Overage and the windows of other applications are left out.
var claudeWindows = map[string]struct {
	minutes uint32
	model   string
}{
	"five_hour":        {300, ""},
	"seven_day":        {10080, ""},
	"seven_day_opus":   {10080, "opus"},
	"seven_day_sonnet": {10080, "sonnet"},
}

// claudeCompanionArgs start Claude Code for a control-only exchange on standard input and output.
var claudeCompanionArgs = []string{
	"--output-format", "stream-json", "--verbose", "--input-format", "stream-json",
	"--setting-sources", "", "--strict-mcp-config",
}

// claudeUsageLaunch returns the launch of the pinned companion, which the adapter's own entry holds
// beside the adapter. It is false when the launch has no companion.
func claudeUsageLaunch(launch adapterLaunch) (adapterLaunch, bool) {
	for path := range launch.Members {
		if path != launch.Program && filepath.Base(path) == adapterCompanionName {
			usage := launch
			usage.Program, usage.Args = path, append([]string(nil), claudeCompanionArgs...)
			usage.ClaudeOverride, usage.CodexTools = "", nil
			return usage, true
		}
	}
	return adapterLaunch{}, false
}

type claudeControlResponse struct {
	Type     string `json:"type"`
	Response struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Response  json.RawMessage `json:"response"`
	} `json:"response"`
}

type claudeUsageWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    *string  `json:"resets_at"`
}

// readClaudeAccount runs the control-only exchange on a started companion.
func readClaudeAccount(ctx context.Context, process *guardProcess, withLimits bool) (usageAccount, error) {
	exchange := usageExchange{process: process}
	defer exchange.close()
	var initialized struct {
		Account struct {
			Email        string `json:"email"`
			Organization string `json:"organization"`
		} `json:"account"`
	}
	if err := exchange.claudeControl(ctx, "lgtm-usage-1", map[string]any{"subtype": "initialize"}, &initialized); err != nil {
		return usageAccount{}, err
	}
	email := strings.TrimSpace(initialized.Account.Email)
	if email == "" {
		// Without an account address the identity is unknown.
		return usageAccount{known: true}, nil
	}
	account := usageAccount{subject: "email\x00" + strings.ToLower(email) + "\x00organization\x00" + initialized.Account.Organization, known: true}
	if !withLimits {
		return account, nil
	}
	var usage struct {
		Available  *bool                       `json:"rate_limits_available"`
		RateLimits map[string]*json.RawMessage `json:"rate_limits"`
	}
	sampledAt := time.Now()
	if err := exchange.claudeControl(ctx, "lgtm-usage-2", map[string]any{"subtype": "get_usage", "skip_behaviors": true}, &usage); err != nil {
		// A signed-in account without a reading keeps its identity.
		return account, nil
	}
	if usage.Available == nil {
		return account, nil
	}
	account.read = true
	account.sampledAt = sampledAt
	for key, raw := range usage.RateLimits {
		window, known := claudeWindows[key]
		if !known || raw == nil {
			continue
		}
		var value *claudeUsageWindow
		if json.Unmarshal(*raw, &value) != nil || value == nil {
			continue
		}
		reading := &linkv1.AccountLimitReading{Key: key, WindowMinutes: proto.Uint32(window.minutes)}
		if window.model != "" {
			reading.ModelId = proto.String(window.model)
		}
		if value.Utilization != nil {
			reading.UsedBasisPoints = usageBasisPoints(*value.Utilization)
		}
		if value.ResetsAt != nil {
			if at, err := time.Parse(time.RFC3339Nano, *value.ResetsAt); err == nil {
				reading.ResetsAt = timestamppb.New(at)
			}
		}
		if reading.UsedBasisPoints == nil && reading.ResetsAt == nil {
			continue
		}
		account.limits = append(account.limits, reading)
	}
	sortUsageLimits(account.limits)
	return account, nil
}

// claudeControl sends one control request and waits for its answer. Every other line is skipped.
func (e *usageExchange) claudeControl(ctx context.Context, id string, request map[string]any, result any) error {
	if err := e.send(ctx, map[string]any{"type": "control_request", "request_id": id, "request": request}); err != nil {
		return err
	}
	for {
		line, err := e.receive(ctx)
		if err != nil {
			return err
		}
		var response claudeControlResponse
		if json.Unmarshal(line, &response) != nil || response.Type != "control_response" || response.Response.RequestID != id {
			continue
		}
		if response.Response.Subtype != "success" || len(response.Response.Response) == 0 ||
			json.Unmarshal(response.Response.Response, result) != nil {
			return errUsageUnavailable
		}
		return nil
	}
}

// claudeRateLimit reads one forwarded rate-limit event. The status gives the signal. It returns
// nil for overage, an unknown window and an event without a window type.
func claudeRateLimit(raw json.RawMessage) *linkv1.AccountLimitReading {
	var info struct {
		Status        string   `json:"status"`
		ResetsAt      *float64 `json:"resetsAt"`
		RateLimitType string   `json:"rateLimitType"`
		Utilization   *float64 `json:"utilization"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return nil
	}
	window, known := claudeWindows[info.RateLimitType]
	if !known {
		return nil
	}
	reading := &linkv1.AccountLimitReading{Key: info.RateLimitType, WindowMinutes: proto.Uint32(window.minutes)}
	if window.model != "" {
		reading.ModelId = proto.String(window.model)
	}
	switch info.Status {
	case "allowed":
		reading.Signal = linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED
	case "allowed_warning":
		reading.Signal = linkv1.LimitSignal_LIMIT_SIGNAL_WARNING
	case "rejected":
		reading.Signal = linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED
	}
	if info.Utilization != nil {
		reading.UsedBasisPoints = usageBasisPoints(*info.Utilization * 100)
	}
	if info.ResetsAt != nil {
		reading.ResetsAt = usageUnixTime(*info.ResetsAt)
	}
	return reading
}

// claudeRateLimitFrame reads the forwarded rate-limit event of one complete session/update line of
// the named session, or returns nil.
func claudeRateLimitFrame(line []byte, session string) *linkv1.AccountLimitReading {
	var frame struct {
		Method string `json:"method"`
		Params struct {
			SessionID string `json:"sessionId"`
			Update    struct {
				SessionUpdate string                     `json:"sessionUpdate"`
				Meta          map[string]json.RawMessage `json:"_meta"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &frame) != nil || frame.Method != "session/update" ||
		frame.Params.SessionID != session || frame.Params.Update.SessionUpdate != "usage_update" {
		return nil
	}
	raw, ok := frame.Params.Update.Meta["_claude/rateLimit"]
	if !ok {
		return nil
	}
	return claudeRateLimit(raw)
}
