package agents

import (
	"slices"
	"unicode/utf8"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A keeper masks its agent's output with the secrets that the runner gave it. A secret that the
// link's filter learned since then can be cut across pieces, which the link's final check screens
// one by one. The runner therefore looks at the pieces of one text together (issue 1876).
//
// A piece whose end can still grow into a secret that the keeper lacked waits, with every report
// after it, until the text goes on or ends. A text that only looked like the start of a secret then
// leaves unchanged (issue 2575). A waiting report is not confirmed, so the keeper keeps it, and the
// next runner gets it again when this one stops. A wait that cannot go on masks the open end.
//
// Each mask keeps the byte count of its piece, so the positions of later pieces stay right.

const (
	// keeperPieceItems bounds the items whose ends the runner keeps. An item older than that has ended.
	keeperPieceItems = 64
	// keeperWaitingReports bounds the reports that wait for the rest of a text.
	keeperWaitingReports = 64
	// keeperOpenEnd is the longest start of a secret that stays at the confirmed end of a text.
	// Nothing follows it, so no more of the secret can leave.
	keeperOpenEnd = 3
	// keeperKeptEnd is the least that the runner keeps of the end of a text that left.
	keeperKeptEnd = 6 << 10
)

// keeperPieceKey names a text item or the output of one tool call.
type keeperPieceKey struct {
	item string
	tool bool
}

// keeperSegment is a piece of a text as the keeper sent it. frame is the last frame of secrets that
// the keeper had when it screened the piece.
type keeperSegment struct {
	text  string
	frame uint64
}

// keeperPieceEnd is the end of a text whose pieces left: the position after it and its last bytes.
type keeperPieceEnd struct {
	position uint64
	tail     []keeperSegment
}

// keeperWaiting is a report that has not left yet, and its piece of text, if it has one.
type keeperWaiting struct {
	report *keeperv1.Report
	text   *string
	key    keeperPieceKey
	start  uint64
	frame  uint64
}

func stringBytes(values []string) [][]byte {
	out := make([][]byte, len(values))
	for i, value := range values {
		out[i] = []byte(value)
	}
	return out
}

// staleSecrets lists the secrets that the keeper did not have when it screened a piece that names
// frame: every secret that no frame up to it carried.
func (k *keeperLink) staleSecrets(frame uint64, secrets []string) []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	held := make(map[string]struct{})
	for _, values := range k.frames[:min(frame, uint64(len(k.frames)))] {
		for _, value := range values {
			held[value] = struct{}{}
		}
	}
	var stale []string
	for _, secret := range secrets {
		if _, ok := held[secret]; !ok {
			stale = append(stale, secret)
		}
	}
	return stale
}

// waitingReport reads the piece of text of a report.
func waitingReport(report *keeperv1.Report) keeperWaiting {
	waiting := keeperWaiting{report: report, frame: report.GetSecretFrames()}
	output := report.GetThreadOutput()
	waiting.key.item = output.GetItemId()
	switch part := output.GetPart().(type) {
	case *linkv1.ThreadOutput_Text:
		waiting.text, waiting.start = &part.Text.Text, uint64(part.Text.GetPosition())
	case *linkv1.ThreadOutput_ToolOutput:
		waiting.text, waiting.start, waiting.key.tool = &part.ToolOutput.Text, uint64(part.ToolOutput.GetPosition()), true
	}
	return waiting
}

// endsText says whether a report proves that the text of key goes no further. A turn's end ends
// every text. The sender starts another item only after it closed the text before it.
func (w keeperWaiting) endsText(key keeperPieceKey) bool {
	if w.report.GetTurnEnded() != nil {
		return true
	}
	output := w.report.GetThreadOutput()
	if key.tool {
		status := output.GetTool().GetStatus()
		return output.GetItemId() == key.item && (status == linkv1.ToolStatus_TOOL_STATUS_COMPLETED || status == linkv1.ToolStatus_TOOL_STATUS_FAILED)
	}
	return output != nil && w.key != key
}

// passesText says whether a report can wait behind an open text. An observation of the session
// comes at any time and nothing waits for it.
func (w keeperWaiting) passesText(key keeperPieceKey) bool {
	return w.text != nil && w.key == key || w.report.GetContextObserved() != nil || w.report.GetAccountUsageObserved() != nil
}

// continuesFull says whether a report goes on with the text of a full item, which the sender does in
// a new item.
func (w keeperWaiting) continuesFull(key keeperPieceKey, position uint64) bool {
	return position == maxOutputItem && !key.tool && w.text != nil && !w.key.tool && w.key != key && w.start == 0
}

// textBefore returns the end of the text that left before a piece.
func (k *keeperLink) textBefore(piece keeperWaiting) []keeperSegment {
	if end, ok := k.pieces[piece.key]; ok && end.position == piece.start {
		return end.tail
	}
	if piece.start == 0 && !piece.key.tool {
		return k.full
	}
	return nil
}

// screen adds a report behind the waiting ones and returns the reports that can leave, in order.
// secrets are all secrets of the filter.
func (k *keeperLink) screen(report *keeperv1.Report, secrets []string) []*keeperv1.Report {
	k.waiting = append(k.waiting, waitingReport(report))
	return k.release(secrets, len(k.waiting) > keeperWaitingReports)
}

// release returns the waiting reports that can leave. With all, every report leaves, and an open
// end of a text is masked.
func (k *keeperLink) release(secrets []string, all bool) []*keeperv1.Report {
	var ready []*keeperv1.Report
	for len(k.waiting) > 0 {
		count := 1
		if k.waiting[0].text != nil {
			count = k.settleText(secrets, all)
		}
		if count == 0 {
			break
		}
		for _, waiting := range k.waiting[:count] {
			if waiting.text == nil && (waiting.report.GetThreadOutput() != nil || waiting.report.GetTurnEnded() != nil) {
				k.full = nil
			}
			ready = append(ready, waiting.report)
		}
		k.waiting = slices.Delete(k.waiting, 0, count)
	}
	return ready
}

// settleText masks the secrets of the text that the first waiting report belongs to, and returns
// how many waiting reports can leave.
func (k *keeperLink) settleText(secrets []string, all bool) int {
	key := k.waiting[0].key
	// The pieces of the text that wait one after another, with the observations between them.
	var pieces []int
	var ended, blocked bool
	next := k.waiting[0].start
	for i, waiting := range k.waiting {
		if waiting.continuesFull(key, next) {
			key, next = waiting.key, 0
		}
		if !waiting.passesText(key) || waiting.text != nil && waiting.start != next {
			ended = waiting.endsText(key)
			blocked = !ended
			break
		}
		if waiting.text != nil {
			pieces = append(pieces, i)
			next += uint64(len(*waiting.text))
		}
	}

	var segments []keeperSegment
	left := 0
	for _, segment := range k.textBefore(k.waiting[0]) {
		segments = append(segments, segment)
		left += len(segment.text)
	}
	for _, i := range pieces {
		segments = append(segments, keeperSegment{*k.waiting[i].text, k.waiting[i].frame})
	}
	masked, open, joined := k.maskText(segments, secrets)

	if open < len(joined) && (all || blocked || ended && len(joined)-open > keeperOpenEnd) {
		maskSameLength(masked, max(open, left), len(joined))
		open = len(joined)
	}
	if ended {
		open = len(joined)
	}
	// Every piece that lies before the open end can leave.
	leaving, at := 0, left
	for _, i := range pieces {
		size := len(*k.waiting[i].text)
		if at+size > open {
			break
		}
		*k.waiting[i].text = string(masked[at : at+size])
		at += size
		leaving = i + 1
		k.keepEnd(k.waiting[i], keeperSegment{joined[at-size : at], k.waiting[i].frame}, secrets)
	}
	return leaving
}

// maskText masks every whole secret in a text and returns the text, and where an end starts that can
// still grow into a secret that the keeper lacked when it screened that place.
func (k *keeperLink) maskText(segments []keeperSegment, secrets []string) (masked []byte, open int, joined string) {
	for _, segment := range segments {
		joined += segment.text
	}
	masked, open = []byte(joined), len(joined)
	at := 0
	for _, segment := range segments {
		stale := k.staleSecrets(segment.frame, secrets)
		for q := at; len(stale) > 0 && q < at+len(segment.text); q++ {
			if size, _ := SecretSpan(joined[q:], slices.Values(stale), true); size > 0 {
				maskSameLength(masked, q, q+size)
			}
			if open < len(joined) {
				continue
			}
			if _, hold := SecretSpan(joined[q:], slices.Values(stale), false); hold {
				open = q
			}
		}
		at += len(segment.text)
	}
	return masked, open, joined
}

// keepEnd keeps the last bytes of a text that left, as many as a spelling of a secret takes. The filter
// can learn a longer secret later, so it keeps keeperKeptEnd bytes at least.
func (k *keeperLink) keepEnd(piece keeperWaiting, segment keeperSegment, secrets []string) {
	window := keeperKeptEnd
	for _, secret := range secrets {
		// An escape spells one byte of a secret in at most three.
		window = max(window, 3*len(secret))
	}
	tail := append(slices.Clone(k.textBefore(piece)), segment)
	if !piece.key.tool {
		k.full = nil
	}
	if _, known := k.pieces[piece.key]; k.pieces == nil || !known && len(k.pieces) >= keeperPieceItems {
		k.pieces = make(map[keeperPieceKey]keeperPieceEnd)
	}
	size := 0
	for _, segment := range tail {
		size += len(segment.text)
	}
	for size > window && len(tail) > 0 {
		cut := min(size-window, len(tail[0].text))
		tail[0].text = tail[0].text[cut:]
		size -= cut
		if tail[0].text == "" {
			tail = tail[1:]
		}
	}
	position := piece.start + uint64(len(segment.text))
	k.pieces[piece.key] = keeperPieceEnd{position: position, tail: tail}
	if position == maxOutputItem && !piece.key.tool {
		k.full = tail
	}
}

// maskSameLength replaces the bytes from..to of text with a mark of the same length. The span grows
// to whole characters, so the text stays valid.
func maskSameLength(text []byte, from, to int) {
	for from > 0 && !utf8.RuneStart(text[from]) {
		from--
	}
	for to < len(text) && !utf8.RuneStart(text[to]) {
		to++
	}
	copy(text[from:to], sameLengthMark(to-from))
}
