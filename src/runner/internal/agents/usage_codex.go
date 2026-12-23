package agents

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Codex's limits.
//
// The pinned Codex 0.172.0 app-server speaks JSON-RPC on standard input and output. A bounded
// probe under the guard initializes it, reads the account with account/read, then calls
// account/rateLimits/read. The answer's accountId is the verified subject; without it the identity
// is unknown. The client prefers rateLimitsByLimitId and uses rateLimits only when the map is
// missing or supplies no usable windows, and keeps each bucket's primary and secondary window apart, because two buckets can report
// windows of the same length. ordinaryUsageAllowed is read only from a snapshot tied to the verified
// account. Pinned protocol, codex-rs/app-server-protocol/src/protocol/v2/account.rs.

// codexUsageLaunch returns the launch of the pinned Codex app-server. It is false when the launch
// has no verified Codex program.
func codexUsageLaunch(launch adapterLaunch) (adapterLaunch, bool) {
	if launch.CodexOverride == "" {
		return adapterLaunch{}, false
	}
	if _, ok := launch.Members[launch.CodexOverride]; !ok {
		return adapterLaunch{}, false
	}
	usage := launch
	usage.Program, usage.Args, usage.Tools = launch.CodexOverride, []string{"app-server"}, nil
	return usage, true
}

type codexWindow struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins *float64 `json:"windowDurationMins"`
	ResetsAt           *float64 `json:"resetsAt"`
}

type codexSnapshot struct {
	LimitID              *string      `json:"limitId"`
	NormalModelSlug      *string      `json:"normalModelSlug"`
	Primary              *codexWindow `json:"primary"`
	Secondary            *codexWindow `json:"secondary"`
	RateLimitReachedType *string      `json:"rateLimitReachedType"`
}

type codexRateLimits struct {
	OrdinaryUsageAllowed *bool                     `json:"ordinaryUsageAllowed"`
	RateLimits           *codexSnapshot            `json:"rateLimits"`
	RateLimitsByLimitID  map[string]*codexSnapshot `json:"rateLimitsByLimitId"`
	AccountID            *string                   `json:"accountId"`
}

// readCodexAccount runs the probe on a started app-server.
func readCodexAccount(ctx context.Context, process *guardProcess, withLimits bool) (usageAccount, error) {
	exchange := usageExchange{process: process}
	defer exchange.close()
	var initialized json.RawMessage
	if err := exchange.codexCall(ctx, 1, "initialize", map[string]any{
		"clientInfo": map[string]any{"name": "lgtm_studio", "title": nil, "version": "1"},
	}, &initialized); err != nil {
		return usageAccount{}, err
	}
	if err := exchange.send(ctx, map[string]any{"method": "initialized"}); err != nil {
		return usageAccount{}, err
	}
	var read struct {
		Account *struct {
			Type string `json:"type"`
		} `json:"account"`
	}
	if err := exchange.codexCall(ctx, 2, "account/read", map[string]any{"refreshToken": false}, &read); err != nil {
		return usageAccount{}, err
	}
	if read.Account == nil || read.Account.Type != "chatgpt" {
		// A signed-out harness or a sign-in with an interface key has no plan limits to read, and
		// its identity is unknown.
		return usageAccount{known: true}, nil
	}
	var limits codexRateLimits
	sampledAt := time.Now()
	if err := exchange.codexCall(ctx, 3, "account/rateLimits/read", nil, &limits); err != nil {
		return usageAccount{}, err
	}
	if limits.AccountID == nil || strings.TrimSpace(*limits.AccountID) == "" {
		// A limit read that names no verified account leaves the identity unknown.
		return usageAccount{known: true}, nil
	}
	account := usageAccount{subject: "account\x00" + *limits.AccountID, known: true}
	if !withLimits {
		return account, nil
	}
	account.read = true
	account.sampledAt = sampledAt
	account.ordinary = limits.OrdinaryUsageAllowed
	for id, snapshot := range limits.RateLimitsByLimitID {
		account.limits = append(account.limits, codexReadings(id, snapshot)...)
	}
	if len(account.limits) == 0 && limits.RateLimits != nil {
		id := "codex"
		if limits.RateLimits.LimitID != nil {
			id = *limits.RateLimits.LimitID
		}
		account.limits = codexReadings(id, limits.RateLimits)
	}
	sortUsageLimits(account.limits)
	return account, nil
}

// codexCall sends one request and waits for its answer. Notifications and other answers are
// skipped.
func (e *usageExchange) codexCall(ctx context.Context, id int, method string, params, result any) error {
	request := map[string]any{"id": id, "method": method}
	if params != nil {
		request["params"] = params
	}
	if err := e.send(ctx, request); err != nil {
		return err
	}
	for {
		line, err := e.receive(ctx)
		if err != nil {
			return err
		}
		var answer struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(line, &answer) != nil || answer.ID == nil || *answer.ID != id || answer.Method != "" {
			continue
		}
		if len(answer.Error) != 0 || len(answer.Result) == 0 || json.Unmarshal(answer.Result, result) != nil {
			return errUsageUnavailable
		}
		return nil
	}
}

// codexReadings returns the windows of one bucket, keyed by the bucket and its slot. A bucket of a
// named model applies to that model only. A bucket that the provider marks as reached rejects its
// used-up windows, or every window when none reports a full percentage.
func codexReadings(id string, snapshot *codexSnapshot) []*linkv1.AccountLimitReading {
	if snapshot == nil || !validCodexLimitID(id) {
		return nil
	}
	var readings []*linkv1.AccountLimitReading
	full := false
	for _, slot := range []struct {
		name   string
		window *codexWindow
	}{{"primary", snapshot.Primary}, {"secondary", snapshot.Secondary}} {
		if slot.window == nil {
			continue
		}
		reading := &linkv1.AccountLimitReading{Key: id + "." + slot.name}
		if snapshot.NormalModelSlug != nil && *snapshot.NormalModelSlug != "" {
			reading.ModelId = proto.String(*snapshot.NormalModelSlug)
		}
		if slot.window.UsedPercent != nil {
			reading.UsedBasisPoints = usageBasisPoints(*slot.window.UsedPercent)
			full = full || reading.GetUsedBasisPoints() >= usageBasisPointsMax
		}
		if slot.window.WindowDurationMins != nil {
			reading.WindowMinutes = usageWindowMinutes(*slot.window.WindowDurationMins)
		}
		if slot.window.ResetsAt != nil {
			reading.ResetsAt = usageUnixTime(*slot.window.ResetsAt)
		}
		readings = append(readings, reading)
	}
	if snapshot.RateLimitReachedType != nil {
		for _, reading := range readings {
			if !full || reading.GetUsedBasisPoints() >= usageBasisPointsMax {
				reading.Signal = linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED
			}
		}
	}
	return readings
}

// validCodexLimitID accepts a machine-readable bucket that leaves room for its slot in a key.
func validCodexLimitID(id string) bool {
	return id != "" && len(id) <= usageWindowKeyLimit-len(".secondary") && validUsageWindowKey(id) && !strings.Contains(id, ".")
}
