package agents

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// keeperRedacted replaces a secret in the keeper's text, as the link's filter does.
const keeperRedacted = "[redacted]"

// keeperFilter masks every secret that a runner gave the keeper. Text that the keeper takes while
// no runner is attached is masked with that list. The runner's link screens every report again
// when it numbers it.
type keeperFilter struct {
	mu      sync.Mutex
	secrets []string
	known   map[string]int

	// The frames of secrets (issue 1876). The list only grows, so its length names the secrets that
	// screened a text. needs holds, for each frame of the attached client, the length of the list
	// that holds that frame and every frame before it. screened is the shortest length with which a
	// stream screened text since the last piece took it, and taken the length that the last piece
	// took.
	needs           []int
	attached        bool
	screened, taken int
	screenedSet     bool
	// foreign holds the secrets of earlier runners that the attached runner did not name in its Attach.
	foreign map[string]struct{}
}

// handoff adds the secrets of the keeper's handoff: frame 1 of the runner that starts the keeper.
func (f *keeperFilter) handoff(values []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.needs = []int{f.addFrameLocked(0, stringBytes(values))}
}

// attach adds the secrets of a runner's Attach. The first Attach of the runner that started the
// keeper continues the numbering of its handoff; any other starts a numbering of its own.
// continued says which of the two happened.
func (f *keeperFilter) attach(values [][]byte, continues bool) (continued bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	continued = continues && !f.attached && len(f.needs) == 1
	if !continued {
		f.needs = nil
	}
	f.attached = true
	f.foreign = make(map[string]struct{})
	if !continued {
		for _, secret := range f.secrets {
			f.foreign[secret] = struct{}{}
		}
		for _, value := range values {
			delete(f.foreign, string(value))
		}
	}
	f.needs = append(f.needs, f.addFrameLocked(f.lastNeedLocked(), values))
	return continued
}

// addFrame adds one numbered frame of secrets. Only the next frame of the attached client counts;
// a frame of a runner that is gone only adds its secrets, which the attached client may not know. conn
// says whether the frame came from the attached client. It reports whether the frame counts.
func (f *keeperFilter) addFrame(conn bool, frame uint64, values [][]byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, value := range values {
		if _, ok := f.known[string(value)]; !ok && !conn && f.foreign != nil {
			f.foreign[string(value)] = struct{}{}
		}
	}
	need := f.addFrameLocked(f.lastNeedLocked(), values)
	if !conn || frame != uint64(len(f.needs))+1 {
		return false
	}
	f.needs = append(f.needs, need)
	return true
}

func (f *keeperFilter) lastNeedLocked() int {
	if len(f.needs) == 0 {
		return 0
	}
	return f.needs[len(f.needs)-1]
}

// addFrameLocked adds the secrets of a frame and returns the length of the list that holds them
// and the frames before, whose length is need.
func (f *keeperFilter) addFrameLocked(need int, values [][]byte) int {
	for _, value := range values {
		if index := f.addLocked(value); index >= 0 {
			need = max(need, index+1)
		}
	}
	return need
}

// takeLength returns the length of the list with which a text piece was screened: the shortest
// with which a stream screened text since the last piece, or the last piece's own when no stream
// screened since. Only the sender's streams and a title's stream screen, so the shortest is never
// longer than the piece's own.
func (f *keeperFilter) takeLength() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.screenedSet {
		f.taken, f.screenedSet = f.screened, false
	}
	return f.taken
}

// framesHeld returns the last frame of the attached client that a list of a length held, with every
// frame before it.
func (f *keeperFilter) framesHeld(length int) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	held := uint64(0)
	for _, need := range f.needs {
		if need > length {
			break
		}
		held++
	}
	return held
}

// add adds secrets to the list. The list never forgets a value, as the link's filter never does,
// so a runner can give it in several frames. An empty value is ignored.
func (f *keeperFilter) add(values [][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, value := range values {
		f.addLocked(value)
	}
}

// addLocked adds one secret and returns its place in the list, or -1 for an empty value.
func (f *keeperFilter) addLocked(value []byte) int {
	if len(value) == 0 {
		return -1
	}
	if index, ok := f.known[string(value)]; ok {
		return index
	}
	if f.known == nil {
		f.known = make(map[string]int)
	}
	f.known[string(value)] = len(f.secrets)
	f.secrets = append(f.secrets, string(value))
	return len(f.secrets) - 1
}

func (f *keeperFilter) outputFilter() OutputFilter {
	return OutputFilter{
		NewText: func() TextStream { return &keeperText{filter: f} },
		Display: func(text string, limit int) string {
			text = f.mask(text, true)
			if len(text) <= limit {
				return text
			}
			return strings.ToValidUTF8(text[:outputPrefix([]byte(text), limit)], "")
		},
		SafeKey: func(key string) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return !ContainsSpelling(key, slices.Values(f.secrets))
		},
	}
}

// mask replaces every secret in text. Without final, it keeps back a suffix that can still grow
// into a secret, and an incomplete character; maskPrefix returns that suffix.
func (f *keeperFilter) mask(text string, final bool) string {
	masked, _ := f.maskPrefix(text, final)
	return masked
}

func (f *keeperFilter) maskPrefix(text string, final bool) (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maskLocked(text, final)
}

// screenStream masks a stream's text like maskPrefix and records the state of the secrets that
// screened it.
func (f *keeperFilter) screenStream(text string, final bool) (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.screenedSet || len(f.secrets) < f.screened {
		f.screened, f.screenedSet = len(f.secrets), true
	}
	return f.maskLocked(text, final)
}

func (f *keeperFilter) maskLocked(text string, final bool) (string, string) {
	var out strings.Builder
	pos := 0
	for pos < len(text) {
		tail := text[pos:]
		if !final && !utf8.FullRuneInString(tail) {
			break
		}
		size, hold := SecretSpan(tail, slices.Values(f.secrets), final)
		if hold {
			break
		}
		if size > 0 {
			out.WriteString(keeperRedacted)
			pos += size
			continue
		}
		character, width := utf8.DecodeRuneInString(tail)
		if character == utf8.RuneError && width == 1 || character == 0 {
			out.WriteRune(utf8.RuneError)
		} else {
			out.WriteString(tail[:width])
		}
		pos += width
	}
	return out.String(), text[pos:]
}

// keeperText masks the pieces of one text in order.
type keeperText struct {
	filter  *keeperFilter
	pending []byte
}

func (s *keeperText) Push(piece []byte) string {
	text, rest := s.filter.screenStream(string(append(s.pending, piece...)), false)
	s.pending = bytes.Clone([]byte(rest))
	return text
}

// Held is the number of input bytes that the next Flush gives out.
func (s *keeperText) Held() int { return len(s.pending) }

func (s *keeperText) Flush() string {
	text, _ := s.filter.screenStream(string(s.pending), true)
	s.pending = nil
	return text
}

// rescreenReport screens the text of an agent's output report again with the current secrets. It
// reports whether that masked anything; a report that it leaves the same stays refused.
func rescreenReport(event *linkv1.Event, secrets []string) bool {
	output := event.GetThreadOutput()
	masked := false
	if text := output.GetText(); text != nil {
		text.Text, masked = rescreenText(text.GetText(), secrets)
	}
	if piece := output.GetToolOutput(); piece != nil {
		var changed bool
		piece.Text, changed = rescreenText(piece.GetText(), secrets)
		masked = masked || changed
	}
	return masked
}

// rescreenText masks every secret in a complete text that a keeper screened with an older list.
// Each masked span becomes a mark of its own length, so the text keeps its byte count: the positions of
// the item's later pieces stay right (issue 1867). It reports whether it masked anything.
func rescreenText(text string, secrets []string) (string, bool) {
	var out strings.Builder
	masked := false
	for pos := 0; pos < len(text); {
		size, _ := SecretSpan(text[pos:], slices.Values(secrets), true)
		if size == 0 {
			_, width := utf8.DecodeRuneInString(text[pos:])
			out.WriteString(text[pos : pos+width])
			pos += width
			continue
		}
		masked = true
		out.WriteString(sameLengthMark(size))
		pos += size
	}
	return out.String(), masked
}

// sameLengthMark is the mark of a secret of size bytes: the keeper's mark, filled up with stars,
// or stars alone for a secret shorter than the mark.
func sameLengthMark(size int) string {
	if size < len(keeperRedacted) {
		return strings.Repeat("*", size)
	}
	return keeperRedacted + strings.Repeat("*", size-len(keeperRedacted))
}
