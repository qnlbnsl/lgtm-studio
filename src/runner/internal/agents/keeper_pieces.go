package agents

import (
	"slices"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A keeper masks its agent's output with the secrets that the runner gave it. A secret that the
// link's filter learned since then can be cut across two pieces, which the link's final check
// screens one by one. The runner therefore masks the end of a piece that can still grow into a
// secret that the keeper lacked, and the start of the next piece that completes a secret (issue
// 1876). Each mask keeps the piece's byte count, so the positions of later pieces stay right.

// keeperPieceKey names a text item or the output of one tool call.
type keeperPieceKey struct {
	item string
	tool bool
}

// keeperPieceEnd is where the last piece of an item ended, and the end of its text as the keeper
// sent it.
type keeperPieceEnd struct {
	position uint64
	tail     string
}

// keeperPieceItems bounds the items whose ends the runner keeps. An item older than that has ended.
const keeperPieceItems = 64

// An answer often ends in a letter that a new secret begins with. An end of at most keeperOpenEnd bytes therefore
// stays when it could only begin a secret of keeperLongSecret bytes or more, of which it tells next to nothing. The
// next piece still loses the rest of that secret (issue 2575).
const (
	keeperOpenEnd    = 3
	keeperLongSecret = 32
)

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

// guardPiece masks the parts of a text piece or a piece of a tool's output that could leave a
// secret split across two pieces. secrets are all secrets of the filter, and stale those that the
// keeper lacked when it screened the piece.
func (k *keeperLink) guardPiece(event *linkv1.Event, secrets, stale []string) {
	output := event.GetThreadOutput()
	var text *string
	var position uint64
	key := keeperPieceKey{item: output.GetItemId()}
	switch part := output.GetPart().(type) {
	case *linkv1.ThreadOutput_Text:
		text, position = &part.Text.Text, uint64(part.Text.GetPosition())
	case *linkv1.ThreadOutput_ToolOutput:
		text, position, key.tool = &part.ToolOutput.Text, uint64(part.ToolOutput.GetPosition()), true
	default:
		return
	}
	window := 0
	for _, secret := range secrets {
		// An escape spells one byte of a secret in at most three.
		window = max(window, 3*len(secret))
	}
	original := *text
	masked := []byte(original)
	before := ""
	if end, ok := k.pieces[key]; ok && end.position == position {
		before = end.tail
	}

	// The start: a secret that begins in the previous piece and ends in this one.
	all := slices.Values(secrets)
	for q := range len(before) {
		size, _ := SecretSpan(before[q:]+original, all, true)
		if end := q + size - len(before); end > 0 {
			maskSameLength(masked, 0, end)
		}
	}
	// The end: text that can still grow into a secret that the keeper lacked.
	if len(stale) > 0 {
		short := slices.DeleteFunc(slices.Clone(stale), func(secret string) bool { return len(secret) >= keeperLongSecret })
		for q := max(0, len(original)-window); q < len(original); q++ {
			lacked := stale
			if len(original)-q <= keeperOpenEnd {
				lacked = short
			}
			if _, hold := SecretSpan(original[q:], slices.Values(lacked), false); hold {
				maskSameLength(masked, q, len(original))
				break
			}
		}
	}
	*text = string(masked)

	if k.pieces == nil || len(k.pieces) >= keeperPieceItems {
		k.pieces = make(map[keeperPieceKey]keeperPieceEnd)
	}
	tail := before + original
	k.pieces[key] = keeperPieceEnd{position: position + uint64(len(original)), tail: tail[max(0, len(tail)-window):]}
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
