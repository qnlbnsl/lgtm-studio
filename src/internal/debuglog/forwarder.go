package debuglog

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/screening"
	"google.golang.org/protobuf/encoding/protojson"
)

// Input is a temporary capture frame. Components identify trusted capture boundaries.
// Register frames have no message. The generation is immutable for one helper lifetime.
type Input struct {
	// These flags belong only to in-process capture, never to external frames.
	truncate       bool
	clipped        bool
	Continuous     bool     `json:"continuous,omitempty"`
	Boundary       bool     `json:"boundary,omitempty"`
	Agent          string   `json:"agent,omitempty"`
	Start          string   `json:"start,omitempty"`
	CapturedNS     uint64   `json:"capturedNs,string,omitempty"`
	MessageBase64  string   `json:"messageBase64,omitempty"`
	SecretFile     string   `json:"secretFile,omitempty"`
	Generation     string   `json:"generation,omitempty"`
	Process        string   `json:"process,omitempty"`
	Component      string   `json:"component,omitempty"`
	MessageID      string   `json:"messageId,omitempty"`
	Chunk          uint64   `json:"chunk,omitempty"`
	Message        string   `json:"message,omitempty"`
	Final          bool     `json:"final,omitempty"`
	Stream         string   `json:"stream,omitempty"`
	Level          string   `json:"level,omitempty"`
	Secrets        []string `json:"secrets,omitempty"`
	Revoke         bool     `json:"revoke,omitempty"`
	InputDrops     uint64   `json:"inputDrops,omitempty"`
	InputDropBytes uint64   `json:"inputDropBytes,omitempty"`
}
type Loss struct {
	Fragments uint64 `json:"fragments"`
	Bytes     uint64 `json:"bytes"`
}
type LossCounters struct{ Admission, Age, Capacity, Screening, Shutdown Loss }
type ForwardStats struct {
	Produced, Acknowledged                  Loss
	RescreenedBytesSaved                    uint64
	Bytes, Records, HighBytes, HighRecords  int
	Drops                                   LossCounters
	InputChunks, InputDropBytes             uint64
	ReportedInputChunks, ReportedInputBytes uint64
	ScreeningFailures                       uint64
	Disabled                                bool
}
type Queued struct {
	Record     *debugv1.DebugRecord
	Encoded    []byte
	created    time.Time
	generation uint64
	pinned     bool
}
type sourceState struct {
	process, message                   string
	component, agent, start, streamKey string
	pending                            string
	fragment                           uint32
	chunk                              uint64
	sequence                           uint64
	started                            time.Time
	created                            time.Time
	broken                             bool
	final                              bool
	stream, level                      string
}
type Forwarder struct {
	// Only the desktop helper subscribes. The callback must never block capture.
	view                              func(*debugv1.DebugRecord)
	localOnly                         bool
	mu                                sync.Mutex
	stop                              <-chan struct{}
	session, build                    string
	secrets                           []string
	secretBytes                       int
	generation                        uint64
	queue                             []*Queued
	bytes, highBytes, highRecords     int
	queueBytes                        int
	sources                           [256]sourceState
	stats                             ForwardStats
	revoked                           bool
	contentionChunks, contentionBytes atomic.Uint64
	summarySequence                   uint64
	summaryProcess                    string
	sequenceProcess                   [256]string
	sequenceNumber                    [256]uint64
	processStarted                    [256]time.Time
}

func RandomID() string {
	var v [16]byte
	if _, e := rand.Read(v[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(v[:])
}
func NewForwarder(session, build string) *Forwarder {
	return newForwarder(session, build, QueueBytes)
}

func newForwarder(session, build string, queueBytes int) *Forwarder {
	return &Forwarder{session: session, build: build, summaryProcess: RandomID(), generation: 1, queue: make([]*Queued, 0, QueueRecords), queueBytes: queueBytes}
}

// TryRegister fails closed when screening cannot be updated without waiting.
func (f *Forwarder) TryRegister(values []string) bool {
	if !f.mu.TryLock() {
		f.contentionChunks.Add(1)
		return false
	}
	defer f.mu.Unlock()
	f.register(values)
	return !f.stats.Disabled && !f.revoked
}

func (f *Forwarder) Register(values []string) { f.mu.Lock(); defer f.mu.Unlock(); f.register(values) }
func (f *Forwarder) register(values []string) {
	for _, raw := range values {
		forms := []string{raw}
		encoded, _ := json.Marshal(raw)
		spelling := string(encoded[1 : len(encoded)-1])
		if spelling != raw {
			forms = append(forms, spelling)
		}
		for _, value := range forms {
			if value == "" || slices.Contains(f.secrets, value) {
				continue
			}
			if len(value) > MaxSecretBytes || len(f.secrets) >= 4096 || f.secretBytes+len(value) > 1<<20 {
				f.disable()
				return
			}
			f.secrets = append(f.secrets, value)
			f.secretBytes += len(value)
			f.generation++
		}
	}
}
func (f *Forwarder) disable() {
	f.stats.Disabled = true
	f.stats.ScreeningFailures++
	for _, q := range f.queue {
		f.drop(q, "screening")
	}
	clear(f.queue)
	f.queue = f.queue[:0]
	f.bytes = 0
	for i := range f.sources {
		if f.sources[i].pending != "" {
			f.stats.InputChunks++
			f.stats.InputDropBytes += uint64(len(f.sources[i].pending))
		}
		f.sources[i].pending = ""
	}
}

// mask holds possible escaped and overlapping spellings, following keeperText.
// A final unresolved suffix is intentionally withheld from diagnostics.
func (f *Forwarder) mask(text string, final bool) (string, string) {
	var out strings.Builder
	pos := 0
	nextCheck := 0
	for pos < len(text) {
		if pos >= nextCheck {
			nextCheck = pos + 256
			select {
			case <-f.stop:
				f.disable()
				return "", ""
			default:
			}
		}
		tail := text[pos:]
		if !utf8.FullRuneInString(tail) {
			break
		}
		n, hold := screening.SecretSpan(tail, slices.Values(f.secrets), false)
		if hold {
			if final {
				n, _ = screening.SecretSpan(tail, slices.Values(f.secrets), true)
				if n == 0 {
					break
				}
			} else {
				break
			}
		}
		if n > 0 {
			if n < len("[REDACTED]") {
				out.WriteString(strings.Repeat("*", n))
			} else {
				out.WriteString("[REDACTED]")
			}
			pos += n
			continue
		}
		_, width := utf8.DecodeRuneInString(tail)
		out.WriteString(tail[:width])
		pos += width
	}
	rest := text[pos:]
	if final {
		rest = ""
	}
	return out.String(), rest
}
func (f *Forwarder) Capture(in Input) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.capture(in)
}

// TryCapture never waits for the sender or another producer. A contended input
// is counted and discarded before it enters any shipping buffer.
func (f *Forwarder) TryCapture(in Input) bool {
	if !f.mu.TryLock() {
		f.contentionChunks.Add(1)
		f.contentionBytes.Add(uint64(len(in.Message)))
		return false
	}
	defer f.mu.Unlock()
	f.capture(in)
	return true
}

func (f *Forwarder) capture(in Input) {
	if f.revoked {
		return
	}
	f.stats.InputChunks += in.InputDrops
	f.stats.InputDropBytes += in.InputDropBytes
	f.stats.ReportedInputChunks += in.InputDrops
	f.stats.ReportedInputBytes += in.InputDropBytes
	if len(in.Secrets) > 0 {
		f.register(in.Secrets)
		return
	}
	inputLimit := InputBytes
	if in.truncate && in.Final && !in.Continuous {
		inputLimit = CaptureBytes
	}
	if !ValidID(in.Process) || !ValidID(in.MessageID) || len(in.Message) > inputLimit {
		f.stats.InputChunks++
		f.stats.InputDropBytes += uint64(len(in.Message))
		return
	}
	component, ok := captureComponents[in.Component]
	if !ok {
		return
	}
	if len(in.Agent) > 128 || len(in.Start) > 128 {
		f.stats.InputChunks++
		f.stats.InputDropBytes += uint64(len(in.Message))
		return
	}
	in.Agent, _ = f.mask(in.Agent, true)
	in.Start, _ = f.mask(in.Start, true)
	index := -1
	oldest := -1
	for i := range f.sources {
		v := &f.sources[i]
		if v.process == in.Process && v.component == in.Component && v.agent == in.Agent && v.streamKey == in.Stream {
			index = i
			break
		}
		if v.process == "" {
			oldest = i
		} else if oldest < 0 && (v.final || v.broken) && v.pending == "" {
			oldest = i
		}
	}
	if index < 0 {
		index = oldest
		if index >= 0 {
			f.sources[index] = sourceState{process: in.Process, component: in.Component, agent: in.Agent, start: in.Start, streamKey: in.Stream, started: time.Now()}
		}
	}
	if index < 0 {
		f.stats.InputChunks++
		f.stats.InputDropBytes += uint64(len(in.Message))
		return
	}
	source := &f.sources[index]
	if in.Continuous {
		if source.message == "" || source.final || source.broken {
			in.MessageID = RandomID()
			in.Chunk = 0
		} else {
			in.MessageID = source.message
			in.Chunk = source.chunk
		}
	}

	now := time.Now()
	created := now
	if in.CapturedNS != 0 {
		ticks, err := monotonicNanos()
		if err != nil || in.CapturedNS > ticks+uint64(time.Second) {
			f.disable()
			f.stats.InputChunks++
			f.stats.InputDropBytes += uint64(len(in.Message))
			return
		}
		if ticks > in.CapturedNS {
			age := ticks - in.CapturedNS
			if age >= uint64(60*time.Second) {
				f.stats.InputChunks++
				f.stats.InputDropBytes += uint64(len(in.Message))
				return
			}
			created = now.Add(-time.Duration(age))
		}
	}
	processIndex := -1
	empty := -1
	for i, process := range f.sequenceProcess {
		if process == in.Process {
			processIndex = i
			break
		}
		if process == "" {
			empty = i
		}
	}
	if processIndex < 0 {
		processIndex = empty
		if processIndex < 0 {
			f.stats.InputChunks++
			f.stats.InputDropBytes += uint64(len(in.Message))
			return
		}
		f.sequenceProcess[processIndex] = in.Process
		f.processStarted[processIndex] = now
	}
	if f.stats.Disabled || len(in.Message)+len(source.pending) > inputLimit || !ValidID(in.Process) || !ValidID(in.MessageID) {
		f.stats.InputChunks++
		f.stats.InputDropBytes += uint64(len(in.Message))
		return
	}
	if source.process != in.Process {
		*source = sourceState{process: in.Process, started: now}
	}
	if source.message != in.MessageID {
		source.message = in.MessageID
		source.pending = ""
		source.fragment = 0
		source.chunk = 0
		source.created = created
		source.broken = false
	}
	if source.broken || in.Chunk != source.chunk || source.pending != "" && now.Sub(source.created) > 60*time.Second {
		source.broken = true
		source.pending = ""
		f.stats.InputChunks++
		f.stats.InputDropBytes += uint64(len(in.Message))
		return
	}
	source.chunk++
	source.final = in.Final
	source.stream = in.Stream
	source.level = in.Level
	if source.pending == "" {
		source.created = created
	}
	created = source.created
	text, rest := f.mask(source.pending+in.Message, in.Final)
	if in.truncate {
		text = truncateCaptured(text, in.clipped)
	}
	if f.stats.Disabled {
		f.stats.InputChunks++
		f.stats.InputDropBytes += uint64(len(in.Message))
		return
	}
	source.pending = strings.Clone(rest)
	if in.Boundary && rest == "" {
		in.Final = true
		source.final = true
	}

	held := 0
	for i := range f.sources {
		held += len(f.sources[i].pending)
	}
	if held > 64<<10 {
		f.disable()
		return
	}
	agent, _ := f.mask(in.Agent, true)
	start, _ := f.mask(in.Start, true)
	correlation := map[string]string{}
	if agent != "" {
		correlation["agent_id"] = agent
	}
	if start != "" {
		correlation["start_id"] = start
	}
	level := debugv1.Level_LEVEL_INFO
	switch in.Level {
	case "trace":
		level = debugv1.Level_LEVEL_TRACE
	case "debug":
		level = debugv1.Level_LEVEL_DEBUG
	case "warn", "warning":
		level = debugv1.Level_LEVEL_WARN
	case "error":
		level = debugv1.Level_LEVEL_ERROR
	}
	stream := debugv1.Stream_STREAM_STDOUT
	switch in.Stream {
	case "stderr":
		stream = debugv1.Stream_STREAM_STDERR
	case "console":
		stream = debugv1.Stream_STREAM_CONSOLE
	case "runtime_error":
		stream = debugv1.Stream_STREAM_RUNTIME_ERROR
	}
	// Screen before fragmentation. Encoded envelopes, including escaping, choose boundaries.
	for len(text) > 0 || in.Final {
		f.sequenceNumber[processIndex]++
		r := &debugv1.DebugRecord{SchemaVersion: 1, SessionId: f.session, ProcessInstance: in.Process, Sequence: f.sequenceNumber[processIndex], Component: component, Correlation: correlation, Level: level, Time: now.UTC().Format(time.RFC3339Nano), ElapsedMs: uint64(now.Sub(f.processStarted[processIndex]).Milliseconds()), MessageId: in.MessageID, FragmentIndex: source.fragment, Stream: stream, Build: f.build}
		n := len(text)
		if n > 12000 {
			n = 12000
		}
		if n < len(text) {
			for n > 0 && !utf8.RuneStart(text[n]) {
				n--
			}
		}
		for {
			r.Message = text[:n]
			r.FinalFragment = in.Final && n == len(text)
			encoded, _ := protojson.Marshal(r)
			encoded = append(encoded, '\n')
			if len(encoded) <= RecordLimit {
				q := &Queued{Record: r, Encoded: encoded, created: created, generation: f.generation}
				f.admit(q)
				break
			}
			if n == 0 {
				f.disable()
				return
			}
			n = n * 3 / 4
			for n > 0 && n < len(text) && !utf8.RuneStart(text[n]) {
				n--
			}
		}
		source.fragment++
		text = text[n:]
		if len(text) == 0 {
			break
		}
	}
}

const truncatedMarker = "[truncated]"

// truncateCaptured runs only after masking. A clipped raw suffix is marked
// even when masking shrinks the retained text below the ordinary input limit.
func truncateCaptured(text string, clipped bool) string {
	if len(text) <= InputBytes && !clipped {
		return text
	}
	end := min(len(text), InputBytes-len(truncatedMarker))
	for end > 0 && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + truncatedMarker
}
func (f *Forwarder) drop(q *Queued, reason string) {
	var c *Loss
	switch reason {
	case "age":
		c = &f.stats.Drops.Age
	case "capacity":
		c = &f.stats.Drops.Capacity
	case "screening":
		c = &f.stats.Drops.Screening
	case "shutdown":
		c = &f.stats.Drops.Shutdown
	default:
		c = &f.stats.Drops.Admission
	}
	c.Fragments++
	c.Bytes += uint64(len(q.Encoded))
}
func (f *Forwarder) admit(q *Queued) {
	f.stats.Produced.Fragments++
	f.stats.Produced.Bytes += uint64(len(q.Encoded))
	if time.Since(q.created) >= 60*time.Second {
		f.drop(q, "age")
		return
	}
	if f.view != nil {
		f.view(q.Record)
		if f.localOnly {
			return
		}
	}
	f.expire(time.Now())
	for len(f.queue) >= QueueRecords || f.bytes+len(q.Encoded) > f.queueBytes {
		index := -1
		for i, old := range f.queue {
			if !old.pinned && old.Record.Level < debugv1.Level_LEVEL_WARN {
				index = i
				break
			}
		}
		if index < 0 {
			for i, old := range f.queue {
				if !old.pinned {
					index = i
					break
				}
			}
		}
		if index < 0 {
			f.drop(q, "admission")
			return
		}
		f.remove(index, "capacity")
	}
	f.queue = append(f.queue, q)
	f.bytes += len(q.Encoded)
	f.highBytes = max(f.highBytes, f.bytes)
	f.highRecords = max(f.highRecords, len(f.queue))
}
func (f *Forwarder) remove(i int, reason string) {
	q := f.queue[i]
	if reason != "" {
		f.drop(q, reason)
	} else {
		f.stats.Acknowledged.Fragments++
		f.stats.Acknowledged.Bytes += uint64(len(q.Encoded))
	}
	f.bytes -= len(q.Encoded)
	copy(f.queue[i:], f.queue[i+1:])
	f.queue[len(f.queue)-1] = nil
	f.queue = f.queue[:len(f.queue)-1]
}
func (f *Forwarder) Expire(now time.Time) { f.mu.Lock(); defer f.mu.Unlock(); f.expire(now) }
func (f *Forwarder) expire(now time.Time) {
	for i := len(f.queue) - 1; i >= 0; i-- {
		if !f.queue[i].pinned && now.Sub(f.queue[i].created) >= 60*time.Second {
			f.remove(i, "age")
		}
	}
	for i := range f.sources {
		if f.sources[i].pending != "" && now.Sub(f.sources[i].created) >= 60*time.Second {
			f.stats.InputChunks++
			f.stats.InputDropBytes += uint64(len(f.sources[i].pending))
			f.sources[i].pending = ""
			f.sources[i].broken = true
		}
	}
}

// rescreen scans a message across its existing fragment boundaries. Replacements
// keep their byte length, so identifiers and encoded-size bounds remain valid.
func (f *Forwarder) rescreen() {
	stale := false
	for _, q := range f.queue {
		if q.generation != f.generation {
			stale = true
			break
		}
	}
	if !stale {
		return
	}
	groups := make(map[[2]string][]*Queued)
	for _, q := range f.queue {
		key := [2]string{q.Record.ProcessInstance, q.Record.MessageId}
		groups[key] = append(groups[key], q)
	}
	for _, group := range groups {
		f.rescreenGroup(group)
	}

	f.bytes = 0
	for i := len(f.queue) - 1; i >= 0; i-- {
		q := f.queue[i]
		if q.generation == 0 {
			f.remove(i, "screening")
		}
	}
	f.bytes = 0
	for _, q := range f.queue {
		f.bytes += len(q.Encoded)
	}
}
func (f *Forwarder) rescreenGroup(group []*Queued) {
	for i := 1; i < len(group); i++ {
		if group[i].Record.FragmentIndex != group[i-1].Record.FragmentIndex+1 {
			for _, q := range group {
				q.generation = 0
			}
			return
		}
	}

	if len(group) == 0 {
		return
	}
	stale := false
	for _, q := range group {
		stale = stale || q.generation != f.generation
	}
	if !stale {
		return
	}
	if group[0].Record.FragmentIndex != 0 {
		for _, q := range group {
			q.generation = 0
		}
		return
	}
	// Only the suffix plus one record is transient. Match spans can cross records.
	pending := ""
	output := ""
	target := 0
	for _, q := range group {
		pending += q.Record.Message
		pos := 0
		nextCheck := 0
		var masked strings.Builder
		for pos < len(pending) {
			if pos >= nextCheck {
				nextCheck = pos + 256
				select {
				case <-f.stop:
					f.disable()
					return
				default:
				}
			}
			n, hold := screening.SecretSpan(pending[pos:], slices.Values(f.secrets), false)
			if hold {
				if q.Record.FinalFragment {
					n, _ = screening.SecretSpan(pending[pos:], slices.Values(f.secrets), true)
					if n == 0 {
						break
					}
				} else {
					break
				}
			}
			if n > 0 {
				masked.WriteString(strings.Repeat("*", n))
				pos += n
			} else {
				_, w := utf8.DecodeRuneInString(pending[pos:])
				masked.WriteString(pending[pos : pos+w])
				pos += w
			}
		}
		output += masked.String()
		pending = pending[pos:]
		if len(pending) > 64<<10 {
			for _, q := range group {
				q.generation = 0
			}
			return
		}
		for target < len(group) && len(output) >= len(group[target].Record.Message) {
			item := group[target]
			n := len(item.Record.Message)
			item.Record.Message = output[:n]
			output = output[n:]
			oldSize := len(item.Encoded)
			item.generation = f.generation
			for key, value := range item.Record.Correlation {
				item.Record.Correlation[key], _ = f.mask(value, true)
			}
			item.Encoded, _ = protojson.Marshal(item.Record)
			item.Encoded = append(item.Encoded, '\n')
			f.stats.RescreenedBytesSaved += uint64(max(0, oldSize-len(item.Encoded)))
			target++
		}
	}
	// A final possible secret is discarded conservatively, along with affected fragments.
	for target < len(group) {
		group[target].generation = 0
		target++
	}
}
func (f *Forwarder) Batch(now time.Time) []*Queued {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expire(now)
	f.rescreen()
	var result []*Queued
	n := 0
	for _, q := range f.queue {
		if len(result) >= BatchRecords || n+len(q.Encoded) > BatchBytes {
			break
		}
		q.pinned = true
		result = append(result, q)
		n += len(q.Encoded)
	}
	return result
}
func (f *Forwarder) AcceptAll(batch []*Queued) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.queue) - 1; i >= 0; i-- {
		if slices.Contains(batch, f.queue[i]) {
			f.remove(i, "")
		}
	}
}
func (f *Forwarder) Accept(ack *debugv1.DebugAck) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.queue) - 1; i >= 0; i-- {
		r := f.queue[i].Record
		for _, a := range ack.Ranges {
			if a.SessionId == r.SessionId && a.ProcessInstance == r.ProcessInstance && r.Sequence >= a.First && r.Sequence <= a.Last {
				f.remove(i, "")
				break
			}
		}
	}
}
func (f *Forwarder) Stats() ForwardStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.stats
	s.InputChunks += f.contentionChunks.Load()
	s.InputDropBytes += f.contentionBytes.Load()
	s.Bytes = f.bytes
	s.Records = len(f.queue)
	s.HighBytes = f.highBytes
	s.HighRecords = f.highRecords
	return s
}
func (f *Forwarder) Revoke() { f.mu.Lock(); defer f.mu.Unlock(); f.revoked = true }
func (f *Forwarder) Discard() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for len(f.queue) > 0 {
		f.remove(0, "shutdown")
	}
	for i := range f.sources {
		f.sources[i].pending = ""
	}
}
func (f *Forwarder) ScreeningAvailable() error {
	if f.Stats().Disabled {
		return errors.New("screening unavailable")
	}
	return nil
}
func (f *Forwarder) LossSummary() string {
	s := f.Stats()
	return fmt.Sprintf("loss-summary: %+v", s)
}

// ReleaseBatch drops transport references before expired records can leave the queue.
func (f *Forwarder) ReleaseBatch(batch []*Queued) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, q := range batch {
		q.pinned = false
	}
	f.expire(time.Now())
}

// Summary has fixed metadata and cumulative counters outside the evictable queue.
func (f *Forwarder) Summary() {
	text := f.LossSummary()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stats.Disabled {
		return
	}
	f.summarySequence++
	r := &debugv1.DebugRecord{SchemaVersion: 1, SessionId: f.session, ProcessInstance: f.summaryProcess, Sequence: f.summarySequence, Component: debugv1.Component_COMPONENT_FORWARDER, Level: debugv1.Level_LEVEL_INFO, Time: time.Now().UTC().Format(time.RFC3339Nano), MessageId: RandomID(), FinalFragment: true, Message: text, Stream: debugv1.Stream_STREAM_STDOUT, Build: f.build}
	b, _ := protojson.Marshal(r)
	f.admit(&Queued{Record: r, Encoded: append(b, '\n'), created: time.Now(), generation: f.generation})
}

// FlushSources closes unfinished standard streams at the private input's end.
func (f *Forwarder) FlushSources() {
	f.mu.Lock()
	sources := f.sources
	f.mu.Unlock()
	for _, s := range sources {
		if s.message == "" || s.final || s.broken {
			continue
		}
		f.Capture(Input{Process: s.process, Component: s.component, Agent: s.agent, Start: s.start, MessageID: s.message, Chunk: s.chunk, Final: true, Stream: s.stream, Level: s.level})
	}
}

var captureComponents = map[string]debugv1.Component{
	"desktop": debugv1.Component_COMPONENT_DESKTOP, "renderer": debugv1.Component_COMPONENT_RENDERER,
	"server": debugv1.Component_COMPONENT_SERVER, "runner": debugv1.Component_COMPONENT_RUNNER,
	"adapter": debugv1.Component_COMPONENT_ADAPTER, "agent": debugv1.Component_COMPONENT_AGENT,
	"database": debugv1.Component_COMPONENT_DATABASE, "vault": debugv1.Component_COMPONENT_VAULT,
	"editor": debugv1.Component_COMPONENT_EDITOR,
}
