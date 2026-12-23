package agents

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// contextClock is a clock whose timers fire only when the test says so.
type contextClock struct {
	mu     sync.Mutex
	at     time.Time
	timers []*contextTimer
}

type contextTimer struct {
	due     time.Time
	run     func()
	stopped bool
}

func (c *contextClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *contextClock) after(d time.Duration, run func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &contextTimer{due: c.at.Add(d), run: run}
	c.timers = append(c.timers, timer)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		stopped := !timer.stopped
		timer.stopped = true
		return stopped
	}
}

// advance moves the clock and runs every timer that is due, in order.
func (c *contextClock) advance(d time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(d)
	var due []*contextTimer
	kept := c.timers[:0]
	for _, timer := range c.timers {
		switch {
		case timer.stopped:
		case !timer.due.After(c.at):
			timer.stopped = true
			due = append(due, timer)
		default:
			kept = append(kept, timer)
		}
	}
	c.timers = kept
	c.mu.Unlock()
	for _, timer := range due {
		timer.run()
	}
}

type contextSent struct {
	mu       sync.Mutex
	readings []contextReading
	notes    []string
}

func (s *contextSent) send(_ context.Context, reading contextReading) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readings = append(s.readings, reading)
	return true
}

func (s *contextSent) note(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes = append(s.notes, text)
}

func (s *contextSent) require(t *testing.T, want ...contextReading) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.readings) != len(want) {
		t.Fatalf("the reporter sent %v, want %v", s.readings, want)
	}
	for i := range want {
		if s.readings[i] != want[i] {
			t.Fatalf("the reporter sent %v, want %v", s.readings, want)
		}
	}
}

// The runner sends a changed reading of the context at most once every 10 seconds of a start, and
// always sends the newest unsent reading before a turn ends. An invalid reading is dropped with a
// fixed local diagnostic (s2-extras-C1).
func TestContextReadingsReported(t *testing.T) {
	t.Parallel()
	clock := &contextClock{at: time.Unix(1_800_000_000, 0)}
	sent := new(contextSent)
	reporter := &contextReporter{send: sent.send, lifetime: t.Context(), now: clock.now, after: clock.after, diagnostic: sent.note}

	reporter.observe(50_000, 200_000)
	clock.advance(0)
	sent.require(t, contextReading{used: 50_000, window: 200_000})

	// Ten more readings within 10 seconds give one more report, with the newest.
	for i := range 10 {
		clock.advance(500 * time.Millisecond)
		reporter.observe(uint64(60_000+i*1_000), 200_000)
	}
	sent.require(t, contextReading{used: 50_000, window: 200_000})
	clock.advance(5 * time.Second)
	sent.require(t, contextReading{used: 50_000, window: 200_000}, contextReading{used: 69_000, window: 200_000})

	// A reading that did not change is not sent again.
	clock.advance(time.Minute)
	reporter.observe(69_000, 200_000)
	clock.advance(time.Minute)
	sent.require(t, contextReading{used: 50_000, window: 200_000}, contextReading{used: 69_000, window: 200_000})

	// The end of a turn sends the newest reading at once, inside the 10 seconds.
	reporter.observe(70_000, 200_000)
	clock.advance(0)
	reporter.observe(170_000, 200_000)
	reporter.flush(t.Context())
	want := []contextReading{{50_000, 200_000}, {69_000, 200_000}, {70_000, 200_000}, {170_000, 200_000}}
	sent.require(t, want...)
	reporter.flush(t.Context())
	clock.advance(time.Minute)
	sent.require(t, want...)

	for _, invalid := range [][2]uint64{{1, 0}, {1, 10_000_001}, {10_000_001, 200_000}} {
		reporter.observe(invalid[0], invalid[1])
	}
	clock.advance(time.Minute)
	reporter.flush(t.Context())
	sent.require(t, want...)
	sent.mu.Lock()
	notes := sent.notes
	sent.mu.Unlock()
	if len(notes) != 3 || notes[0] != "context_reading_invalid" {
		t.Fatalf("the invalid readings left the diagnostics %v", notes)
	}
	reporter.observe(10_000_000, 10_000_000)
	reporter.flush(t.Context())
	sent.require(t, append(want, contextReading{used: 10_000_000, window: 10_000_000})...)
}

// usageUpdateFrame is the adapters' report of the context: used and size, beside other members.
func usageUpdateFrame(used, size string) acpFields {
	return acpFields{"method": "session/update", "params": json.RawMessage(`{"sessionId":"` + acpFixtureSession +
		`","update":{"sessionUpdate":"usage_update","used":` + used + `,"size":` + size +
		`,"cost":{"amount":0.5,"currency":"USD"}}}`)}
}

// The runner reads used and size of a usage_update of the session's own session, and nothing else.
func TestContextUsageFrame(t *testing.T) {
	t.Parallel()
	line := func(frame acpFields) []byte {
		frame["jsonrpc"] = "2.0"
		body, err := json.Marshal(frame)
		if err != nil {
			t.Fatal("could not encode the frame")
		}
		return body
	}
	for _, tc := range []struct {
		name       string
		frame      []byte
		used, size uint64
		read, ok   bool
	}{
		{"reading", line(usageUpdateFrame("50000", "200000")), 50_000, 200_000, true, true},
		{"zero_used", line(usageUpdateFrame("0", "1000000")), 0, 1_000_000, true, true},
		{"negative", line(usageUpdateFrame("-1", "200000")), 0, 0, true, false},
		{"fraction", line(usageUpdateFrame("1.5", "200000")), 0, 0, true, false},
		{"text", line(usageUpdateFrame(`"1"`, "200000")), 0, 0, true, false},
		{"missing_size", line(acpFields{"method": "session/update", "params": json.RawMessage(
			`{"sessionId":"` + acpFixtureSession + `","update":{"sessionUpdate":"usage_update","used":5}}`)}), 0, 0, true, false},
		{"other_session", []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"other","update":{"sessionUpdate":"usage_update","used":1,"size":2}}}`), 0, 0, false, false},
		{"other_kind", line(runnerText("used 1 size 2")), 0, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			update, read := readUsageUpdate(tc.frame, acpFixtureSession)
			if read != tc.read {
				t.Fatalf("the frame was read as a usage_update: %t, want %t", read, tc.read)
			}
			used, size, ok := update.contextReading()
			if ok != tc.ok || used != tc.used || size != tc.size {
				t.Fatalf("the reading was %d of %d (%t), want %d of %d (%t)", used, size, ok, tc.used, tc.size, tc.ok)
			}
		})
	}
}

// Through a keeper, the context's readings reach the client before each turn's end, a compaction by
// hand runs /compact as a turn with its note, and SetChoices changes the model and the effort of
// the session between turns, which the start's saved request takes for a handover (s2-extras-C1).
func TestKeeperExtras(t *testing.T) {
	t.Parallel()
	script := acpAutoScript().turn(runnerGoal).
		frame(usageUpdateFrame("50000", "200000")).reply(acpFields{"stopReason": "end_turn"}).
		turn("/compact").
		frame(compactionUpdate("compaction-1", "in_progress", "")).
		frame(compactionUpdate("compaction-1", "completed", "")).
		frame(compactionUpdate("compaction-1", "completed", "")).
		frame(usageUpdateFrame("20000", "200000")).reply(acpFields{"stopReason": "end_turn"}).
		expect(acpSetConfigMethod, acpSelection("model", "remote")).
		reply(acpConfigResult(acpFixtureConfig("auto", "remote", "medium"))).
		expect(acpSetConfigMethod, acpSelection("effort", "high")).
		reply(acpConfigResult(acpFixtureConfig("auto", "remote", "high"))).mark("changed").wait("stay")
	f := newKeeperFixture(t, script)
	r, cancel := f.open(t, "client-run")
	defer cancel()
	if outcome := run(t, f.ctx, r, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	ended := func(turn uint64) func(*linkv1.Event) bool {
		return func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == turn }
	}
	first := f.buffer.wait(t, f.ctx, "the end of the first turn", ended(1))

	compact := &linkv1.Command{Id: "compact", Action: &linkv1.Command_Compact{Compact: &linkv1.Compact{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 4,
	}}}
	if outcome := run(t, f.ctx, r, compact); outcome != runnerDone {
		t.Fatalf("Compact through the keeper ended with %s", outcome)
	}
	second := f.buffer.wait(t, f.ctx, "the end of the compaction's turn", ended(4))

	reading := func(used uint64) func(*linkv1.Event) bool {
		return func(e *linkv1.Event) bool {
			observed := e.GetContextObserved()
			return observed.GetUsedTokens() == used && observed.GetWindowTokens() == 200_000 &&
				observed.GetAgentId() == runnerAgent && observed.GetStartId() == runnerStart && observed.GetRunId() == "client-run"
		}
	}
	if before := f.buffer.find(reading(50_000)); before == nil || before.GetNumber() > first.GetNumber() {
		t.Fatal("the first turn's reading of the context was not numbered before its end")
	}
	if before := f.buffer.find(reading(20_000)); before == nil || before.GetNumber() > second.GetNumber() {
		t.Fatal("the compaction's reading of the context was not numbered before its end")
	}
	var notes []*linkv1.ThreadOutput
	f.buffer.mu.Lock()
	for _, row := range f.buffer.rows {
		if output := row.GetThreadOutput(); output.GetKind() == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE {
			notes = append(notes, output)
		}
	}
	f.buffer.mu.Unlock()
	if len(notes) != 1 || notes[0].GetTurn() != 4 || notes[0].GetNote().GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED {
		t.Fatalf("the compaction gave the notes %v, want one note compacted in its turn", notes)
	}

	choices := &linkv1.Command{Id: "set-choices", Action: &linkv1.Command_SetChoices{SetChoices: &linkv1.SetChoices{
		AgentId: runnerAgent, StartId: runnerStart, ModelId: "remote", EffortId: proto.String("high"),
	}}}
	if outcome := run(t, f.ctx, r, choices); outcome != runnerDone {
		t.Fatalf("SetChoices through the keeper ended with %s", outcome)
	}
	f.marker(t, "changed")
	saved, err := r.readStartRequest(runnerStart)
	if err != nil || saved.GetModelId() != "remote" || saved.GetEffortId() != "high" {
		t.Fatalf("the start's saved request holds the model %q and the effort %q", saved.GetModelId(), saved.GetEffortId())
	}
}
