package agents

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	maxPendingOutput      = 65536
	maxOutputPiece        = 16384
	maxOutputItem         = 32768
	outputWorkspace       = maxOutputPiece + 16
	outputInterval        = 300 * time.Millisecond
	outputRecordRoom      = 8 << 10
	outputTitleLimit      = 512
	outputSubjectLimit    = 1024
	outputEllipsis        = "…"
	omittedToolDiagnostic = "The agent returned an unknown tool status."
	fullToolDiagnostic    = "The agent's tool table is full."
	unboundToolDiagnostic = "The agent sent too much output before identifying its tool call."
	// Each entry covers a screened title, the item identifier and the
	// record keyed by the digest of the tool call identifier.
	outputToolEntry         = outputTitleLimit + 160
	outputFinishedToolBytes = 8 * outputToolEntry
	// The initial reservation also covers replacement title scratch.
	outputToolStorage = outputFinishedToolBytes + 256 + outputTitleLimit
)

var (
	errOutputCheckpoint = errors.New("The output checkpoint failed.")
	errOutputSend       = errors.New("The agent output could not be saved.")
	errOutputStop       = errors.New("The agent process group could not be stopped.")
)

// ErrStaleOutputScreening asks the sender to rederive the uncommitted text.
var ErrStaleOutputScreening = errors.New("Agent output must be screened again.")

// ErrScreeningUnavailable refuses an append while the source of the secrets cannot be read. The
// refusal lasts until the source can be read again, so the append is tried again later.
var ErrScreeningUnavailable = errors.New("Credential screening is unavailable.")

// TextStream screens a stream while holding a possible credential suffix.
type TextStream interface {
	Push([]byte) string
	Flush() string
}

// OutputFilter supplies the shared display and exact-key screening policy.
type OutputFilter struct {
	NewText func() TextStream
	Display func(string, int) string
	SafeKey func(string) bool
}

// complete says whether the filter has all three parts. A describer and a live session refuse to
// start without them, so that nothing they show skips the screening (issue 1781).
func (f OutputFilter) complete() bool {
	return f.NewText != nil && f.Display != nil && f.SafeKey != nil
}

// outputPieceFilter maps screened bytes to their input for a retry or commit.
type outputPieceFilter interface {
	ScreenOutput(raw []byte, final bool, prefix string, limit int) (text string, consumed int, rest string, err error)
}

// OutputOptions supplies the correlation and boundaries for one output stream.
type OutputOptions struct {
	AgentID   string
	StartID   string
	RunID     string
	SessionID string
	Turn      uint64
	Filter    OutputFilter

	// TryEmit makes one append attempt. ErrStaleOutputScreening retries
	// immediately. Ready wakes a full queue or a paused credential source.
	TryEmit func(context.Context, *linkv1.Event) (bool, error)
	Ready   <-chan struct{}
	Refresh func() error

	Stop      <-chan *linkv1.StopAgent
	StopGroup func(context.Context) error
	End       func(context.Context, linkv1.AgentReportReason) error

	Diagnostic func(string)
	Checkpoint func(context.Context, string, string, string, uint64) error
	Credit     func(int)

	lifetime       context.Context
	promotion      *promotionLedger
	checkoutPath   string
	haltRead       <-chan struct{}
	abort          <-chan struct{}
	spaceAvailable func() <-chan struct{}
}

// RunOutput reads validated frames and numbers their visible reports in order.
// A caller with a blocking input releases it when its process stops or the
// parent context is cancelled.
func RunOutput(ctx context.Context, reader *bufio.Reader, opts OutputOptions) error {
	if opts.TryEmit == nil || reader.Size()+acpLookahead+outputWorkspace >= maxPendingOutput {
		return errOutputSend
	}
	sinkCtx, cancelSink := context.WithCancel(ctx)
	defer cancelSink()
	readCtx, cancelRead := context.WithCancel(sinkCtx)
	defer cancelRead()
	s := outputSink{ctx: sinkCtx, requests: make(chan outputRequest), filter: opts.Filter, checkoutPath: opts.checkoutPath}
	sender := outputSender{ctx: ctx, opts: opts, cancelRead: cancelRead, credit: outputWorkspace}
	if opts.Filter.NewText != nil {
		sender.stream = opts.Filter.NewText()
	}
	sender.reportCredit()
	finished := make(chan error, 1)
	go func() {
		for {
			if err := readCtx.Err(); err != nil && reader.Buffered() == 0 {
				finished <- err
				return
			}
			if err := readACPFrame(readCtx, reader, opts.SessionID, &s); err != nil {
				finished <- err
				return
			}
		}
	}()
	return sender.run(s.requests, finished)
}

type outputRequestKind uint8

const (
	outputAcquire outputRequestKind = iota
	outputRelease
	outputPrepareText
	outputText
	outputRecord
	outputToolHold
	outputToolBegin
	outputPrepareToolText
	outputToolText
	outputToolEnd
	outputTryReserve
	// outputToolItem asks for the thread item of a tool call. A request reports it as its
	// item_id.
	outputToolItem
)

type outputRequest struct {
	kind    outputRequestKind
	size    int
	bytes   []byte
	titles  acpVisibleTitles
	begin   *toolBegin
	details *toolDetails
	held    *[]byte
	// item receives the thread item that an outputToolItem request asks for.
	item *string
	done chan error
}

type outputSink struct {
	ctx          context.Context
	promotion    *promotionLedger
	requests     chan outputRequest
	checkoutPath string
	// frame holds the tool details of the frame being decoded. Only the
	// decoding goroutine uses it.
	frame toolFrame
	// calls are the turn's calls of the server lgtm on Codex. Only the decoding goroutine uses
	// it, which also reads the turn's permission requests.
	calls codexCalls
	// filter screens the titles that the decoder keeps (issue 1755).
	filter OutputFilter
}

func (s *outputSink) Acquire(_ context.Context, size int) error {
	return s.request(outputRequest{kind: outputAcquire, size: size})
}

func (s *outputSink) Release(size int) {
	select {
	case s.requests <- outputRequest{kind: outputRelease, size: size}:
	case <-s.ctx.Done():
	}
}

func (s *outputSink) Text(text []byte) error {
	return s.request(outputRequest{kind: outputText, bytes: text, size: len(text)})
}

func (s *outputSink) prepareText(size int) error {
	return s.request(outputRequest{kind: outputPrepareText, size: size})
}

func (s *outputSink) Record(record json.RawMessage) error {
	return s.recordWithTitles(record, acpVisibleTitles{})
}

func (s *outputSink) recordWithTitles(record json.RawMessage, titles acpVisibleTitles) error {
	details := s.frame.details()
	s.calls.observe(&s.frame)
	s.frame = toolFrame{}
	return s.request(outputRequest{kind: outputRecord, bytes: record, titles: titles, details: details})
}

// toolItem returns the thread item of the tool call with the adapter's identifier, or nil when
// the turn sent no revision of that call. The sender answers once it has sent the records that the
// reader handed it before, so a request names the item of a call that its turn already reported.
func (s *outputSink) toolItem(call string) *string {
	if call == "" {
		return nil
	}
	var item string
	if s.request(outputRequest{kind: outputToolItem, bytes: []byte(call), item: &item}) != nil || item == "" {
		return nil
	}
	return &item
}

func (s *outputSink) request(request outputRequest) error {
	request.done = make(chan error, 1)
	// The read context stops refills. Requests for buffered data can still
	// use credit and reach the sender until the drain finishes.
	select {
	case s.requests <- request:
		// The decoder owns the bytes until the sender answers or cancels
		// this request. In particular it cannot reuse a borrowed record.
		select {
		case err := <-request.done:
			return err
		case <-s.ctx.Done():
			return s.ctx.Err()
		}
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

type outputSender struct {
	ctx        context.Context
	opts       OutputOptions
	cancelRead context.CancelFunc
	stream     TextStream

	credit       int
	accepted     uint64
	raw          []byte
	spill        string
	rejected     [sha256.Size]byte
	item         string
	position     int
	tools        map[[sha256.Size]byte]toolOutput
	toolCapacity int
	toolSeq      uint64
	tool         toolStream

	parked    *outputRequest
	visible   *visibleOutput
	paused    bool
	flush     bool
	waitSpace bool
	closed    bool
	stopping  bool
	checked   bool
	stop      linkv1.AgentReportReason
	readErr   error
}

func (s *outputSender) run(requests <-chan outputRequest, finished <-chan error) error {
	tick := time.NewTicker(outputInterval)
	defer tick.Stop()
	defer func() {
		s.credit = 0
		s.reportCredit()
	}()

	stop, ready, halt := s.opts.Stop, s.opts.Ready, s.opts.haltRead
	s.refresh()
	for {
		// Give an already received stop priority over ordinary append work.
		select {
		case <-halt:
			s.haltInput()
			halt = nil
		default:
		}
		if s.opts.spaceAvailable != nil && !s.waitSpace {
			ready = s.opts.spaceAvailable()
		}
		select {
		case cmd, open := <-stop:
			if !open {
				stop = nil
			} else if err := s.handleStop(cmd); err != nil {
				return err
			}
		default:
		}
		if !s.paused && !s.checked && !s.stopping {
			if !s.safeIdentity() {
				s.refresh()
				if !s.paused {
					return errOutputSend
				}
			} else {
				s.checked = true
			}
		}
		if s.parked != nil && s.tryAccept(*s.parked) {
			s.parked = nil
		}
		final := s.closed || s.visible != nil || s.tool.urgent()
		if !s.paused && !s.waitSpace && (final || s.flush) {
			progress, err := s.send(final)
			if err != nil {
				if !errors.Is(err, errOutputSend) {
					return err
				}
				if !s.stopping {
					if stopErr := s.stopGroup(linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER); stopErr != nil {
						return stopErr
					}
				}
				return s.finish(err)
			}
			if progress {
				continue
			}
		}
		if s.closed && !s.paused && !s.waitSpace && s.visible == nil && len(s.raw) == 0 && s.spill == "" && s.tool.drained() {
			return s.finish(s.readErr)
		}

		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-s.opts.abort:
			return errOutputSend
		case <-halt:
			s.haltInput()
			halt = nil
		case request := <-requests:
			if err := s.receive(request); err != nil {
				return err
			}
		case err := <-finished:
			s.closed = true
			if !s.stopping && err != io.EOF {
				s.readErr = err
				if err := s.stopGroup(linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER); err != nil {
					return err
				}
			}
			s.refresh()
		case cmd, open := <-stop:
			if !open {
				stop = nil
			} else if err := s.handleStop(cmd); err != nil {
				return err
			}
		case _, open := <-ready:
			if !open {
				ready = nil
			}
			s.waitSpace = false
			s.refresh()
		case <-tick.C:
			// A sender with a wake channel waits for room to avoid polling a
			// known full queue. A stand-alone caller can use the timer alone.
			if ready == nil {
				s.waitSpace = false
			}
			s.flush = true
			s.refresh()
		}
	}
}

func (s *outputSender) finish(err error) error {
	if s.stop != linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED && s.opts.End != nil {
		if s.opts.End(s.ctx, s.stop) != nil {
			return errOutputSend
		}
	}
	return err
}

func (s *outputSender) refresh() {
	s.paused = s.opts.Refresh != nil && s.opts.Refresh() != nil
}

func (s *outputSender) safeIdentity() bool {
	check := s.opts.Filter.SafeKey
	return check == nil || check(s.opts.AgentID) && check(s.opts.StartID) &&
		check(s.opts.RunID) && check(s.opts.SessionID)
}

func (s *outputSender) handleStop(cmd *linkv1.StopAgent) error {
	if cmd == nil || cmd.GetAgentId() != s.opts.AgentID || cmd.GetStartId() != s.opts.StartID ||
		s.stopping {
		return nil
	}
	return s.stopGroup(linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
}

func (s *outputSender) stopGroup(reason linkv1.AgentReportReason) error {
	s.stopping = true
	s.cancelRead()
	if s.opts.StopGroup == nil {
		// A caller without a process boundary cannot confirm a release.
		return nil
	}
	if s.opts.StopGroup(s.ctx) != nil {
		return errOutputStop
	}
	s.stop = reason
	return nil
}

// haltInput discards a parked request before accepting any more bytes.
func (s *outputSender) haltInput() {
	s.stopping = true
	s.cancelRead()
	if s.parked != nil {
		s.parked.done <- context.Canceled
		s.parked = nil
	}
}

func (s *outputSender) receive(request outputRequest) error {
	if s.opts.haltRead != nil && s.stopping && request.kind != outputRelease {
		request.done <- context.Canceled
		return nil
	}
	switch request.kind {
	case outputRelease:
		s.release(request.size)
	case outputToolEnd:
		s.tool.final = true
		s.finishToolStream()
		request.done <- nil
	case outputTryReserve:
		request.done <- s.tryReserve(request.size)
	case outputToolHold:
		// Keep room to classify the record and open its first item. The
		// reader transfers this reservation with the bytes or releases it.
		if len(s.raw) < cap(s.raw) && len(s.raw) <= maxPendingOutput-s.credit {
			s.resizeRaw(len(s.raw))
		}
		size := max(0, maxPendingOutput-s.credit-acpPermissionRoom-outputToolStorage-outputTitleLimit-toolPreviewCharge)
		s.reserve(size)
		*request.held = make([]byte, 0, size)
		request.done <- nil
	case outputToolItem:
		if entry, known := s.tools[sha256.Sum256(request.bytes)]; known {
			*request.item = entry.item
		}
		request.done <- nil
	case outputToolBegin, outputPrepareToolText, outputToolText:
		if request.kind != outputToolBegin && !s.tool.discard && request.size > maxPendingOutput-s.credit+cap(s.tool.raw) {
			request.done <- errACPFrame
			return nil
		}
		if !s.tryAccept(request) {
			if err := s.checkpoint("output-backpressured", 0); err != nil {
				return err
			}
			s.parked = &request
		}
	case outputAcquire, outputPrepareText, outputRecord, outputText:
		if request.kind == outputRecord {
			// Unmarshalling may allocate both an unescaped buffer and
			// decoded strings. An invalid byte can expand to three bytes.
			request.size = 2 * len(request.bytes)
			if !utf8.Valid(request.bytes) {
				request.size *= utf8.UTFMax - 1
			}
			request.size += max(len(request.titles.tool), len(request.titles.permission))
		}
		if request.size > maxPendingOutput-s.credit+cap(s.raw) {
			request.done <- errACPFrame
			return nil
		}
		if request.kind == outputAcquire || request.kind == outputRecord {
			s.refresh()
		}
		if !s.tryAccept(request) {
			if err := s.checkpoint("output-backpressured", 0); err != nil {
				return err
			}
			s.parked = &request
		}
	}
	return nil
}

func (s *outputSender) tryAccept(request outputRequest) bool {
	// The decoder can return the chunk reserved before screening paused.
	if s.paused && request.kind != outputText && request.kind != outputToolText {
		return false
	}
	switch request.kind {
	case outputToolBegin:
		if !s.tool.idle() {
			return false
		}
		s.beginTool(request.begin)
		if request.bytes != nil {
			s.tool.raw, s.tool.final = request.bytes, true
			if s.tool.discard {
				s.dropToolText()
			}
			s.finishToolStream()
		}
	case outputPrepareToolText, outputToolText:
		if !s.acceptToolText(request) {
			return false
		}
		request.done <- nil
		return true
	case outputAcquire:
		if !s.reserveRecord(request.size) {
			return false
		}
	case outputPrepareText, outputText:
		if !s.growRaw(request.size) {
			return false
		}
	case outputRecord:
		if !s.reserveRecord(request.size) {
			return false
		}
		s.visible = s.visibleRecord(request.bytes, request.titles)
		if s.visible != nil {
			s.visible.details = request.details
			s.visible.title = strings.ReplaceAll(s.visible.title, "\x00", "\uFFFD")
			s.visible.credit = len(s.visible.title)
			s.release(request.size - s.visible.credit)
			s.visible.done = request.done
			return true
		}
		s.release(request.size)
	}
	s.accept(request)
	return true
}

func (s *outputSender) accept(request outputRequest) {
	var err error
	if request.kind == outputText {
		s.raw = append(s.raw, request.bytes...)
		s.accepted += uint64(request.size)
		err = s.checkpoint("output-accepted", s.accepted)
	}
	request.done <- err
}

func (s *outputSender) reserve(size int) bool {
	if size > maxPendingOutput-s.credit {
		return false
	}
	s.credit += size
	s.reportCredit()
	return true
}

func (s *outputSender) release(size int) {
	s.credit -= size
	s.reportCredit()
}

func (s *outputSender) reserveRecord(size int) bool {
	if s.reserve(size) {
		return true
	}
	// A short held suffix can survive compaction without waiting for a
	// queue acknowledgement that would leave the suffix unchanged.
	excess := cap(s.raw) - len(s.raw)
	if excess == 0 || size > maxPendingOutput-s.credit+excess || !s.resizeRaw(len(s.raw)) {
		return false
	}
	return s.reserve(size)
}

func (s *outputSender) growRaw(size int) bool {
	return s.growBuffer(&s.raw, size)
}

// growBuffer grows a raw text buffer of the agent or of a tool call.
func (s *outputSender) growBuffer(raw *[]byte, size int) bool {
	required := len(*raw) + size
	if required <= cap(*raw) {
		return true
	}
	// Leave space for the next record's classification while a text suffix
	// waits for more input. Reserve the new array while the old one is live.
	capacity := max(required, maxPendingOutput-s.credit-outputRecordRoom)
	return s.resizeBuffer(raw, capacity)
}

func (s *outputSender) resizeRaw(capacity int) bool {
	return s.resizeBuffer(&s.raw, capacity)
}

func (s *outputSender) resizeBuffer(raw *[]byte, capacity int) bool {
	if !s.reserve(capacity) {
		return false
	}
	old := cap(*raw)
	bytes := make([]byte, len(*raw), capacity)
	copy(bytes, *raw)
	*raw = bytes
	s.release(old)
	return true
}

func (s *outputSender) checkpoint(name string, value uint64) error {
	if s.opts.Checkpoint != nil && s.opts.Checkpoint(s.ctx, name, s.opts.AgentID, s.opts.StartID, value) != nil {
		return errOutputCheckpoint
	}
	return nil
}

func (s *outputSender) reportCredit() {
	if s.opts.Credit != nil {
		s.opts.Credit(s.credit)
	}
}

func (s *outputSender) send(final bool) (bool, error) {
	if len(s.raw) != 0 || s.spill != "" {
		progress, err := s.sendText(final)
		if err != nil || progress || s.waitSpace || s.paused {
			return progress, err
		}
	}
	if len(s.raw) == 0 && s.spill == "" && !s.tool.idle() {
		progress, err := s.sendToolStream()
		if err != nil || progress || s.waitSpace || s.paused {
			return progress, err
		}
	}
	if s.visible != nil && len(s.raw) == 0 && s.spill == "" && s.tool.drained() {
		s.item, s.position = "", 0
		return s.sendVisible()
	}
	if s.parked != nil && s.rejected == ([sha256.Size]byte{}) {
		// A blocked append can free credit on a wake. A parser allocation
		// with no sendable text or pending append cannot make progress.
		s.parked.done <- errACPFrame
		s.parked = nil
	}
	s.flush = false
	return false, nil
}

func (s *outputSender) sendText(final bool) (bool, error) {
	limit := min(maxOutputPiece, maxOutputItem-s.position)
	text, consumed, rest, err := s.screenText(s.raw, s.spill, final, limit)
	if err != nil || s.paused {
		return false, err
	}
	if text == "" {
		if s.position == 0 {
			return false, nil
		}
		// A text suffix that is still pending should not close the current
		// item unless a complete character actually will not fit.
		if limit >= utf8.UTFMax {
			return false, nil
		}
		text, _, _, err := s.screenText(s.raw, s.spill, final, utf8.UTFMax)
		if err != nil || text == "" {
			return false, err
		}
		s.item, s.position = "", 0
		return true, nil
	}
	if s.item == "" {
		s.item = newOutputItem()
	}
	fingerprint := sha256.Sum256([]byte(text))
	if s.rejected == fingerprint {
		// A fresh screen can still derive the rejected bytes if a
		// registered value occurs within the replacement marker.
		return false, errOutputSend
	}
	event := s.outputEvent(s.item, linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT)
	event.GetThreadOutput().Part = &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{
		Text: text, Position: uint32(s.position),
	}}
	committed, err := s.emit(event)
	if errors.Is(err, ErrStaleOutputScreening) {
		s.rejected = fingerprint
		return true, nil
	}
	if err != nil || !committed {
		return false, err
	}
	s.rejected = [sha256.Size]byte{}
	s.position += len(text)
	if s.position == maxOutputItem {
		s.item, s.position = "", 0
	}
	s.spill = rest
	copy(s.raw, s.raw[consumed:])
	clear(s.raw[len(s.raw)-consumed:])
	s.raw = s.raw[:len(s.raw)-consumed]
	if len(s.raw) == 0 {
		capacity := cap(s.raw)
		s.raw = nil
		s.release(capacity)
	}
	return true, nil
}

// screenText screens a prefix of raw text after the spill of an earlier piece.
func (s *outputSender) screenText(raw []byte, spill string, final bool, limit int) (string, int, string, error) {
	if pieceFilter, ok := s.stream.(outputPieceFilter); ok {
		text, consumed, rest, err := pieceFilter.ScreenOutput(raw, final, spill, limit)
		if err == nil {
			return text, consumed, rest, nil
		}
		s.refresh()
		if s.paused {
			return "", 0, "", nil
		}
		return "", 0, "", errOutputSend
	}
	if !final {
		// The rest of a character that was cut arrives with the next bytes. A stream would show the cut
		// bytes as replacement characters, which are longer than the bytes that they stand for.
		raw = raw[:len(raw)-cutCharacter(raw)]
	}
	if s.opts.Filter.NewText == nil {
		text := string(raw[:outputPrefix(raw, limit)])
		return text, len(text), "", nil
	}
	// The basic stream interface can also serve small independent filters.
	// Feed a bounded prefix and preserve its pending suffix across retries.
	stream := s.opts.Filter.NewText()
	end := outputPrefix(raw, min(len(raw), limit))
	safe := stream.Push(raw[:end])
	held, tail := flushHeld(stream)
	if final && end == len(raw) {
		safe += tail
		held, tail = 0, ""
	}
	if end < len(raw) && len(tail) != 0 && len(safe) < limit {
		// A match may cross the piece boundary. Extend the input until the
		// stream classifies it, then split only the replacement itself.
		stream = s.opts.Filter.NewText()
		safe = stream.Push(raw[:end])
		for end < len(raw) && len(safe) < limit {
			_, width := utf8.DecodeRune(raw[end:])
			safe += stream.Push(raw[end : end+width])
			end += width
		}
		held, tail = flushHeld(stream)
		if final && end == len(raw) {
			safe += tail
			held = 0
		}
	}
	safe = spill + safe
	if !final || end < len(raw) {
		end -= min(end, held)
	}
	cut := outputPrefix([]byte(safe), limit)
	if cut == 0 || end == 0 && spill == "" {
		// Text without its bytes would be sent again and again.
		return "", 0, "", nil
	}
	return safe[:cut], end, safe[cut:], nil
}

// flushHeld ends a stream and returns the text that it held back, with the number of input bytes that
// this text stands for. A masked secret and a broken character have another length than their input.
func flushHeld(stream TextStream) (int, string) {
	if s, ok := stream.(interface{ Held() int }); ok {
		held := s.Held()
		return held, stream.Flush()
	}
	tail := stream.Flush()
	return len(tail), tail
}

// cutCharacter returns how many bytes at the end of text begin a character that needs more bytes.
func cutCharacter(text []byte) int {
	for n := 1; n < utf8.UTFMax && n <= len(text); n++ {
		if last := text[len(text)-n:]; utf8.RuneStart(last[0]) {
			if utf8.FullRune(last) {
				return 0
			}
			return n
		}
	}
	return 0
}

func outputPrefix(text []byte, limit int) int {
	n := min(len(text), limit)
	for n > 0 && n < len(text) && !utf8.RuneStart(text[n]) {
		n--
	}
	return n
}

// emit makes one append attempt. A refusal ends the agent only when no later attempt can succeed:
// a refusal of the report itself, or a stale screening that yields the same text again (sendText).
// A refusal that lasts only while the source of the secrets is unreadable holds the report until
// the sender's next tick, and the agent goes on (issue 1745).
func (s *outputSender) emit(event *linkv1.Event) (bool, error) {
	committed, err := s.opts.TryEmit(s.ctx, event)
	if err != nil {
		s.refresh()
		if errors.Is(err, ErrStaleOutputScreening) {
			return false, ErrStaleOutputScreening
		}
		if s.paused || errors.Is(err, ErrScreeningUnavailable) {
			return false, nil
		}
		return false, errOutputSend
	}
	s.waitSpace = !committed
	return committed, nil
}

func (s *outputSender) outputEvent(item string, kind linkv1.ThreadOutputKind) *linkv1.Event {
	return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ThreadOutput{
		ThreadOutput: &linkv1.ThreadOutput{
			AgentId: s.opts.AgentID, StartId: s.opts.StartID, RunId: s.opts.RunID, Turn: s.opts.Turn, ItemId: item, Kind: kind,
		},
	}}
}

func newOutputItem() string {
	var id [16]byte
	binary.BigEndian.PutUint64(id[:8], uint64(time.Now().UnixMilli())<<16)
	rand.Read(id[6:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

type toolRecord struct {
	ID     string  `json:"toolCallId"`
	Title  *string `json:"title"`
	Status string  `json:"status"`
}

type visibleOutput struct {
	done     chan error
	item     string
	title    string
	hasTitle bool
	status   linkv1.ToolStatus
	note     bool
	// noteKind is the kind of a note. Unspecified is the note "permission refused".
	noteKind linkv1.OutputNoteKind
	toolKey  [sha256.Size]byte
	update   bool
	credit   int
	details  *toolDetails
}

const helperStartedTitle = "Built-in helper started"

type toolOutput struct {
	helper, helperStarted bool
	item                  string
	title                 string
	revision              uint64
	last                  uint64
	terminal              bool
	// status is the status of the last revision, which an update without a status keeps.
	status linkv1.ToolStatus
	// The details of revision 4: the kind, the size of the whole output sent
	// so far, whether it was cut, and the preview while the call runs.
	kind    linkv1.ToolKind
	bytes   int
	cut     bool
	preview *toolPreview
}

func (s *outputSender) visibleRecord(raw json.RawMessage, titles acpVisibleTitles) *visibleOutput {
	var frame struct {
		Method string `json:"method"`
		Params struct {
			SessionID string `json:"sessionId"`
			Update    struct {
				Kind string `json:"sessionUpdate"`
				toolRecord
			} `json:"update"`
			Tool toolRecord `json:"toolCall"`
		} `json:"params"`
	}
	if json.Unmarshal(raw, &frame) != nil || frame.Params.SessionID != s.opts.SessionID {
		return nil
	}
	switch frame.Method {
	case "session/request_permission":
		note := &visibleOutput{item: newOutputItem(), note: true}
		if titles.permission != nil {
			note.title = string(titles.permission)
		} else if frame.Params.Tool.Title != nil {
			note.title = *frame.Params.Tool.Title
		}
		return note
	case acpModeSetBackMethod:
		// The runner set back a mode above the agent's level, which the title names (level.go).
		note := &visibleOutput{item: newOutputItem(), note: true, noteKind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_MODE_SET_BACK}
		if titles.permission != nil {
			note.title = string(titles.permission)
		}
		return note
	case acpCompactionMethod:
		// The harness compacted the conversation, or could not (compaction.go).
		return &visibleOutput{item: newOutputItem(), note: true, noteKind: compactionNoteKind(frame.Params.Update.Status)}
	case "session/update":
		if frame.Params.Update.Kind != "tool_call" && frame.Params.Update.Kind != "tool_call_update" {
			return nil
		}
		record := frame.Params.Update.toolRecord
		update := frame.Params.Update.Kind == "tool_call_update"
		status := outputToolStatus(record.Status)
		if status == linkv1.ToolStatus_TOOL_STATUS_UNSPECIFIED {
			// An update without a status keeps the call's status. Both pinned adapters send
			// one for each piece of terminal output, and such an update without a title changes
			// nothing that a revision shows.
			if !update || record.Status != "" {
				s.reportToolDiagnostic(omittedToolDiagnostic)
				return nil
			}
			if titles.tool == nil && record.Title == nil {
				return nil
			}
		}
		if record.ID == "" || s.opts.Filter.SafeKey != nil && !s.opts.Filter.SafeKey(record.ID) {
			return nil
		}
		key := sha256.Sum256([]byte(record.ID))
		if _, exists := s.tools[key]; update && !exists {
			// An orphan result must not even split the current answer.
			s.reportToolDiagnostic(omittedToolDiagnostic)
			return nil
		}
		visible := &visibleOutput{toolKey: key, status: status, update: update}
		if titles.tool != nil {
			visible.title, visible.hasTitle = string(titles.tool), true
		} else if record.Title != nil {
			visible.title, visible.hasTitle = *record.Title, true
		}
		return visible
	}
	return nil
}

func (s *outputSender) sendVisible() (bool, error) {
	visible := s.visible
	if visible.note {
		event := s.outputEvent(visible.item, linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE)
		subject := s.display(visible.title, outputSubjectLimit)
		note := &linkv1.OutputNote{Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED}
		if visible.noteKind != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_UNSPECIFIED {
			note.Kind = visible.noteKind
		}
		if subject != "" {
			note.Subject = proto.String(subject)
		}
		event.GetThreadOutput().Part = &linkv1.ThreadOutput_Note{Note: note}
		if committed, err := s.emit(event); err != nil || !committed {
			return false, err
		}
	} else {
		return s.sendTool(visible)
	}
	s.finishVisible()
	return true, nil
}

func (s *outputSender) sendTool(visible *visibleOutput) (bool, error) {
	progress, _, err := s.toolRevision(visible)
	if err != nil || !progress {
		return progress, err
	}
	s.finishVisible()
	return true, nil
}

// toolRevision numbers one revision of a tool item. It reports progress
// without an error once the revision was sent or refused with a diagnostic.
func (s *outputSender) toolRevision(visible *visibleOutput) (progress, refused bool, err error) {
	key := visible.toolKey
	current, exists := s.tools[key]
	if visible.status == linkv1.ToolStatus_TOOL_STATUS_UNSPECIFIED && exists {
		// An update without a status keeps the status of the call.
		visible.status = current.status
	}
	terminal := visible.status == linkv1.ToolStatus_TOOL_STATUS_COMPLETED ||
		visible.status == linkv1.ToolStatus_TOOL_STATUS_FAILED
	if current.terminal && (!terminal || current.status == linkv1.ToolStatus_TOOL_STATUS_FAILED && visible.status != current.status) {
		// A later failure can correct a completion. A stale update cannot
		// reopen a finished call or erase evidence of failure.
		return true, true, nil
	}
	reserved := 0
	var evicted bool
	var oldest [sha256.Size]byte
	if !exists {
		if visible.update {
			s.reportToolDiagnostic(omittedToolDiagnostic)
			return true, true, nil
		}
		var finishedBytes int
		oldest, finishedBytes = s.finishedTools()
		if terminal && finishedBytes >= outputFinishedToolBytes {
			evicted = true
		} else {
			reserved = s.toolStartCharge()
			// Leave room to classify more frames, including permission requests.
			if reserved != 0 && (reserved+acpPermissionRoom > maxPendingOutput-s.credit || !s.reserve(reserved)) {
				if finishedBytes == 0 {
					s.reportToolDiagnostic(fullToolDiagnostic)
					return true, true, nil
				}
				reserved, evicted = 0, true
			}
		}
		if visible.item == "" {
			visible.item = newOutputItem()
		}
		current.item = visible.item
	}
	title := current.title
	if visible.hasTitle {
		title = visible.title
	}
	// The adapters replace the tool name with a description on later
	// revisions. Keep the request identifiable even when it was refused.
	if details := visible.details; details != nil && !visible.update {
		current.helper = details.helper || details.kind == linkv1.ToolKind_TOOL_KIND_THINK && title == "task" ||
			details.kind == linkv1.ToolKind_TOOL_KIND_OTHER && (title == "spawnAgent" || title == "resumeAgent")
	}
	if visible.details != nil && visible.details.helperStarted && (current.helper || strings.HasPrefix(title, "Start subagent ")) {
		current.helperStarted = true
	}
	if current.helperStarted {
		title = helperStartedTitle
	} else if current.helper {
		title = "Built-in helper request"
	}
	title = s.shortDisplay(title, outputTitleLimit)
	kind, preview, previewCharge := s.toolDetailsFor(&current, visible.details, title)
	if visible.details != nil && visible.details.omitted {
		s.reportToolDiagnostic(unboundToolDiagnostic)
	}
	event := s.outputEvent(current.item, linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS)
	event.GetThreadOutput().Part = &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{
		Title: title, Status: visible.status, Revision: current.revision + 1,
		Kind: kind, Preview: preview.render(kind), OutputBytes: uint64(current.bytes), OutputCut: current.cut,
	}}
	if committed, err := s.emit(event); err != nil || !committed {
		if reserved != 0 {
			s.release(reserved)
		}
		if previewCharge != 0 {
			s.release(previewCharge)
		}
		return false, false, err
	}
	if terminal && preview != nil {
		// A finished call keeps no preview. Its last revision carried it.
		s.release(toolPreviewCharge)
		preview = nil
	}
	if s.tools == nil {
		s.toolCapacity = outputFinishedToolBytes / outputToolEntry
		s.tools = make(map[[sha256.Size]byte]toolOutput, s.toolCapacity)
	}
	if evicted {
		delete(s.tools, oldest)
	}
	s.toolSeq++
	s.tools[key] = toolOutput{
		helper: current.helper, helperStarted: current.helperStarted, item: current.item, title: strings.Clone(title), revision: current.revision + 1,
		last: s.toolSeq, terminal: terminal, status: visible.status,
		kind: kind, bytes: current.bytes, cut: current.cut, preview: preview,
	}
	s.toolCapacity = max(s.toolCapacity, len(s.tools))
	if exists && terminal && !current.terminal {
		s.trimFinishedTools()
	}
	return true, false, nil
}

func (s *outputSender) toolStartCharge() int {
	switch {
	case s.tools == nil:
		return outputToolStorage
	case len(s.tools)*outputToolEntry < outputFinishedToolBytes:
		return 0
	case len(s.tools) == s.toolCapacity:
		return outputToolEntry
	default:
		return outputTitleLimit
	}
}

func (s *outputSender) finishedTools() (oldest [sha256.Size]byte, bytes int) {
	var last uint64
	for key, entry := range s.tools {
		if entry.terminal {
			bytes += outputToolEntry
			if last == 0 || entry.last < last {
				oldest, last = key, entry.last
			}
		}
	}
	return oldest, bytes
}

func (s *outputSender) trimFinishedTools() {
	oldest, bytes := s.finishedTools()
	if bytes > outputFinishedToolBytes {
		delete(s.tools, oldest)
		if len(s.tools)*outputToolEntry >= outputFinishedToolBytes {
			// The map can retain its allocated capacity. Release the title
			// while keeping the entry's structural credit available for reuse.
			s.release(outputTitleLimit)
		}
	}
}

func (s *outputSender) reportToolDiagnostic(diagnostic string) {
	if s.opts.Diagnostic != nil {
		s.opts.Diagnostic(diagnostic)
	}
}

func (s *outputSender) finishVisible() {
	visible := s.visible
	s.visible = nil
	s.release(visible.credit)
	visible.done <- nil
}

func (s *outputSender) display(text string, limit int) string {
	if s.opts.Filter.Display != nil {
		text = s.opts.Filter.Display(text, limit)
	}
	return text[:outputPrefix([]byte(text), limit)]
}

// shortDisplay masks a text and shortens it to the limit with one ellipsis.
func (s *outputSender) shortDisplay(text string, limit int) string {
	text = s.display(text, limit+utf8.UTFMax)
	if len(text) > limit {
		text = strings.TrimRight(text[:outputPrefix([]byte(text), limit-len(outputEllipsis))], outputEllipsis) + outputEllipsis
	}
	return text
}

func outputToolStatus(status string) linkv1.ToolStatus {
	switch status {
	case "pending":
		return linkv1.ToolStatus_TOOL_STATUS_PENDING
	case "in_progress":
		return linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS
	case "completed":
		return linkv1.ToolStatus_TOOL_STATUS_COMPLETED
	case "failed", "cancelled":
		return linkv1.ToolStatus_TOOL_STATUS_FAILED
	default:
		return linkv1.ToolStatus_TOOL_STATUS_UNSPECIFIED
	}
}
