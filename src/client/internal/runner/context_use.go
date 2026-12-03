package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// The runner reads used and size of every usage_update of the agent's own session, inside a turn
// and outside it, and reports a changed reading as ContextObserved. Both pinned adapters send them:
// the Claude Code adapter 0.113.0 after each result (used is the context of the last model
// response, size the model's context window), the Codex adapter 2.12.1 from Codex's token usage of
// the thread (last.totalTokens and modelContextWindow). The design of the extras of a conversation
// of 2026-12-02 describes the reports in "Context usage". The reading never enters the token
// ledger of the usage design, which counts turns from the prompt's response.
const (
	// contextReportInterval is the least time between two reports of one start.
	contextReportInterval = 10 * time.Second
	// contextTokenLimit bounds both numbers of a valid reading.
	contextTokenLimit = 10_000_000
	// contextReadingInvalid is the fixed local diagnostic of a dropped reading.
	contextReadingInvalid = "context_reading_invalid"
)

// contextReading is one reading of the context: the tokens in use and the context window.
type contextReading struct {
	used, window uint64
}

func validContextReading(used, window uint64) bool {
	return window >= 1 && window <= contextTokenLimit && used <= contextTokenLimit
}

// contextReporter sends the readings of one start's context. It sends a changed reading at once
// when the last report is 10 seconds old, and otherwise when 10 seconds have passed, with the
// newest reading. flush sends the newest unsent reading at once, before a turn ends.
type contextReporter struct {
	// send numbers one reading. It reports false when the reading was not numbered.
	send     func(context.Context, contextReading) bool
	lifetime context.Context
	now      func() time.Time
	// after runs a function after the time, and returns the function that stops it.
	after      func(time.Duration, func()) func() bool
	diagnostic func(string)

	// lane lets one send run at a time, so that readings are numbered in their order.
	lane sync.Mutex

	mu             sync.Mutex
	newest, sent   contextReading
	unsent, posted bool
	sentAt         time.Time
	stop           func() bool
}

// newContextReporter returns the reporter of a start with the system clock.
func newContextReporter(lifetime context.Context, send func(context.Context, contextReading) bool, diagnostic func(string)) *contextReporter {
	return &contextReporter{
		send: send, lifetime: lifetime, now: time.Now, diagnostic: diagnostic,
		after: func(d time.Duration, run func()) func() bool { return time.AfterFunc(d, run).Stop },
	}
}

// observe takes one reading of the adapter. An invalid reading is dropped with a fixed local
// diagnostic.
func (c *contextReporter) observe(used, window uint64) {
	if !validContextReading(used, window) {
		if c.diagnostic != nil {
			c.diagnostic(contextReadingInvalid)
		}
		return
	}
	reading := contextReading{used: used, window: window}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.newest = reading
	c.unsent = !c.posted || reading != c.sent
	if c.unsent && c.stop == nil {
		c.armLocked()
	}
}

// armLocked arms the send of the newest reading for the time when the last report is 10 seconds
// old. The caller holds mu.
func (c *contextReporter) armLocked() {
	wait := time.Duration(0)
	if c.posted {
		wait = max(contextReportInterval-c.now().Sub(c.sentAt), 0)
	}
	c.stop = c.after(wait, c.due)
}

// due sends the newest reading when it is still unsent.
func (c *contextReporter) due() {
	c.lane.Lock()
	defer c.lane.Unlock()
	c.mu.Lock()
	c.stop = nil
	c.mu.Unlock()
	c.sendNewest(c.lifetime, false)
}

// flush sends the newest unsent reading at once. The end of a turn calls it before its TurnEnded.
func (c *contextReporter) flush(ctx context.Context) {
	if c == nil {
		return
	}
	c.lane.Lock()
	defer c.lane.Unlock()
	c.mu.Lock()
	if c.stop != nil && c.stop() {
		c.stop = nil
	}
	c.mu.Unlock()
	c.sendNewest(ctx, true)
}

// sendNewest sends the newest reading when it is unsent. The caller holds the lane. A reading that
// changes while the send runs is armed again; a reading that the start could not number stays
// unsent for the next turn's end.
func (c *contextReporter) sendNewest(ctx context.Context, flushing bool) {
	c.mu.Lock()
	reading, unsent := c.newest, c.unsent
	c.mu.Unlock()
	if !unsent {
		return
	}
	sent := c.send(ctx, reading)
	c.mu.Lock()
	defer c.mu.Unlock()
	if sent {
		c.sent, c.posted, c.sentAt = reading, true, c.now()
		c.unsent = c.newest != reading
	}
	if sent && c.unsent && c.stop == nil && !flushing {
		c.armLocked()
	}
}

// usageUpdate is a usage_update of the session, with the members that the runner reads.
type usageUpdate struct {
	used, size json.RawMessage
	meta       map[string]json.RawMessage
}

// readUsageUpdate reads one complete session/update line of the named session. It reports false
// for a line of another kind or of another session.
func readUsageUpdate(line []byte, session string) (usageUpdate, bool) {
	var frame struct {
		Method string `json:"method"`
		Params struct {
			SessionID string `json:"sessionId"`
			Update    struct {
				SessionUpdate string                     `json:"sessionUpdate"`
				Used          json.RawMessage            `json:"used"`
				Size          json.RawMessage            `json:"size"`
				Meta          map[string]json.RawMessage `json:"_meta"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &frame) != nil || frame.Method != "session/update" ||
		frame.Params.SessionID != session || frame.Params.Update.SessionUpdate != "usage_update" {
		return usageUpdate{}, false
	}
	update := frame.Params.Update
	return usageUpdate{used: update.Used, size: update.Size, meta: update.Meta}, true
}

// contextReading returns used and size of the update. A missing member, or one that is no whole
// number from 0, gives false.
func (u usageUpdate) contextReading() (used, size uint64, ok bool) {
	parse := func(raw json.RawMessage) (uint64, bool) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || raw[0] < '0' || raw[0] > '9' {
			return 0, false
		}
		value, err := strconv.ParseUint(string(raw), 10, 64)
		return value, err == nil
	}
	used, usedOK := parse(u.used)
	size, sizeOK := parse(u.size)
	if !usedOK || !sizeOK {
		return 0, 0, false
	}
	return used, size, true
}

// startContextReporter returns the reporter of a start's context. A reading is numbered after the
// start's AgentStarted, and never after the start began to end.
func (r *Runner) startContextReporter(l *lead) *contextReporter {
	send := func(ctx context.Context, reading contextReading) bool {
		r.mu.Lock()
		if r.closing || l.endReason != 0 || l.interrupted {
			r.mu.Unlock()
			return false
		}
		r.workers.Add(1)
		r.mu.Unlock()
		defer r.workers.Done()
		select {
		case <-l.startNumber:
		case <-l.startAbort:
			return false
		case <-ctx.Done():
			return false
		}
		_, err := r.emit(ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ContextObserved{
			ContextObserved: &linkv1.ContextObserved{
				AgentId: l.agent, StartId: l.id, RunId: l.run, UsedTokens: reading.used, WindowTokens: reading.window,
			},
		}})
		return err == nil
	}
	logger := r.opts.Logger
	return newContextReporter(r.ctx, send, func(diagnostic string) {
		if logger != nil {
			logger.Warn(diagnostic)
		}
	})
}
