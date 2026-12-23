package main

import (
	"os"
	"time"
)

// Check V2 of full survival (docs/specs/2026-12-01-full-survival-design.md, "Paired checks") hands
// a steering message to an agent's keeper and kills the client before the message's outcome. The
// stand-in therefore holds its answer to a steering message while the marker file steerHoldMark of
// its start exists. It writes the marker steerHeldMark once the message arrived, and answers the
// message as usual once the marker steerReleaseMark exists. It goes on reading its input meanwhile,
// so a cancellation or the end of its input still reaches it.
const (
	steerHoldMark    = "hold-steer"
	steerHeldMark    = "steer-held"
	steerReleaseMark = "release-steer"
)

// holdSteer reports whether the stand-in holds a steering message. A held message is answered
// later by a goroutine of its own.
func (s *standIn) holdSteer(message frame) bool {
	if s.cfg.Marks == "" {
		return false
	}
	if _, err := os.Stat(s.cfg.Marks + steerHoldMark); err != nil {
		return false
	}
	_ = os.WriteFile(s.cfg.Marks+steerHeldMark, nil, 0o600)
	go func() {
		for {
			if _, err := os.Stat(s.cfg.Marks + steerReleaseMark); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		_ = s.steer(message)
	}()
	return true
}
