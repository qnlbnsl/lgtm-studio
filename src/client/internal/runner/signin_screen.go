package runner

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// This small terminal implements the sequences in the pinned setup-token capture:
// cursor addressing, save/restore, erase, scrolling, rendition and OSC hyperlinks.
// It also tracks delayed automatic wrapping. Unknown screen-changing sequences,
// excessive input and resizes after a credential appears fail closed. No terminal
// input bytes are ever relayed. The only output is a masked rendering of the cells.
// Keeping the subset here lets unsupported behavior refuse credentials explicitly.
type claudeTokenScanner struct {
	mu                                 sync.Mutex
	rows                               []signInScreenRow
	x, y, savedX, savedY, cols, height int
	pending                            []byte
	link                               string
	read                               int
	paint, credentialAt                uint64
	found, discard, credential         bool
	last                               string
}

type signInScreenCell struct {
	char    rune
	private bool
	link    string
	paint   uint64
}

type signInScreenRow struct {
	cells []signInScreenCell
	soft  bool
}

func (s *claudeTokenScanner) init() {
	if s.cols == 0 {
		s.setSize(signInTerminalColumns, signInTerminalRows)
	}
}

func (s *claudeTokenScanner) setSize(cols, rows int) {
	s.cols, s.height = cols, rows
	s.rows = make([]signInScreenRow, rows)
	for i := range s.rows {
		s.rows[i].cells = make([]signInScreenCell, cols)
	}
	s.x, s.y, s.savedX, s.savedY = 0, 0, 0, 0
}

func (s *claudeTokenScanner) resize(cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if cols == s.cols && rows == s.height {
		return
	}
	if cols < 10 || cols > 500 || rows < 5 || rows > 300 || s.credential {
		s.discard = true
		return
	}
	// The program redraws after SIGWINCH. Do not guess how old rows reflow.
	s.setSize(cols, rows)
}

func (s *claudeTokenScanner) push(piece []byte, final bool) ([]byte, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	s.read += len(piece)
	if s.read > 16*signInOutputLimit {
		s.discard = true
	}
	// The one completed masked screen is the last terminal output. No later
	// repaint can disclose a credential copied to a previously unrelated cell.
	if s.discard || s.found {
		return nil, ""
	}
	s.pending = append(s.pending, piece...)
	for len(s.pending) > 0 && !s.discard {
		n := s.consume(s.pending)
		if n == 0 {
			break
		}
		s.pending = s.pending[n:]
	}
	if len(s.pending) > signInAddressLimit+256 || final && len(s.pending) != 0 {
		s.discard = true
	}
	if s.discard {
		s.pending, s.rows = nil, nil
		return []byte("\x1b[H\x1b[2J[redacted]"), ""
	}
	plain, cells := s.logical()
	// Temporary masks cover a prefix split after its first character. Permanent
	// cell taint is assigned while painting, before any later erase or repaint.
	mask := make(map[*signInScreenCell]bool)
	var candidate string
	instructions := make(map[*signInScreenCell]bool)
	credentials := 0
	for i := 0; i < len(plain); {
		if !claudeTokenCharacter(plain[i]) {
			i++
			continue
		}
		end := i + 1
		for end < len(plain) && claudeTokenCharacter(plain[end]) {
			end++
		}
		word := plain[i:end]
		full := strings.HasPrefix(word, claudeTokenPrefix)
		if full || strings.HasPrefix(claudeTokenPrefix, word) {
			for _, cell := range cells[i:end] {
				mask[cell] = true
				if full {
					cell.private = true
				}
			}
			if full {
				credentials++
				for _, cell := range cells[i : i+len(claudeTokenPrefix)] {
					if !s.credential || cell.paint < s.credentialAt {
						s.credentialAt = cell.paint
					}
					s.credential = true
				}
				// A punctuation mark cannot silently terminate an invalid token.
				terminated := end == len(plain) || plain[end] == ' ' || plain[end] == '\n'
				completion := strings.Index(plain[end:], "Store this token securely.")
				gap := ""
				if completion >= 0 {
					gap = strings.TrimSpace(plain[end : end+completion])
				}
				if terminated && strings.HasPrefix(word, claudeTerminalTokenPrefix) &&
					len(word) >= claudeTokenShortest && len(word) <= claudeTokenLimit &&
					completion >= 0 && (gap == "" || gap == "Copied") {
					candidate = word
					for _, cell := range cells[end+completion : end+completion+len("Store this token securely.")] {
						instructions[cell] = true
					}
				}
			}
		}
		i = end
	}
	// Once a credential starts, do not publish speculative continuation rows.
	// Hard-wrapped or malformed displays may contain private words with no prefix.
	if s.credential && (credentials != 1 || candidate == "") {
		if final {
			s.discard = true
			s.rows, s.pending = nil, nil
			return []byte("\x1b[H\x1b[2J[redacted]"), ""
		}
		return nil, ""
	}
	var rendered strings.Builder
	for y := range s.rows {
		var row strings.Builder
		redacting := false
		for x := range s.rows[y].cells {
			cell := &s.rows[y].cells[x]
			// A repaint can copy only a suffix into entirely different cells.
			// After the first credential prefix, only the known completion text
			// may become newly public. Earlier prompt cells remain readable.
			if !instructions[cell] && (cell.private || mask[cell] || s.credential && cell.paint >= s.credentialAt) {
				if !redacting {
					row.WriteString("[redacted]")
				}
				redacting = true
			} else {
				redacting = false
				if cell.char == 0 {
					row.WriteByte(' ')
				} else {
					row.WriteRune(cell.char)
				}
			}
		}
		rendered.WriteString(strings.TrimRight(row.String(), " "))
		rendered.WriteString("\r\n")
	}
	text := strings.TrimRight(rendered.String(), "\r\n")
	var out []byte
	if text != s.last {
		s.last = text
		out = []byte("\x1b[H\x1b[2J" + text)
	}
	if !s.found && credentials == 1 && candidate != "" {
		s.found = true
		return out, candidate
	}
	return out, ""
}

// logical joins only automatic wraps. Hard line breaks and empty cells delimit
// words, so a status label cannot become part of the preceding credential.
func (s *claudeTokenScanner) logical() (string, []*signInScreenCell) {
	var text strings.Builder
	var cells []*signInScreenCell
	for y := range s.rows {
		for x := range s.rows[y].cells {
			c := &s.rows[y].cells[x]
			ch := byte(' ')
			if c.char > 0 && c.char < 128 {
				ch = byte(c.char)
			}
			text.WriteByte(ch)
			cells = append(cells, c)
		}
		if !s.rows[y].soft {
			text.WriteByte('\n')
			cells = append(cells, nil)
		}
	}
	return text.String(), cells
}

// hyperlink reconstructs metadata from visible, noncredential cells. It never
// forwards an OSC sequence from the program. The existing URL validator and the
// output filter still screen this target before it reaches the website.
func (s *claudeTokenScanner) hyperlink() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discard || s.credential {
		return ""
	}
	for _, row := range s.rows {
		for _, c := range row.cells {
			if c.char != 0 && !c.private && c.link != "" && !strings.Contains(c.link, "sk-ant-") {
				return "\x1b]8;;" + c.link + "\a"
			}
		}
	}
	return ""
}

func (s *claudeTokenScanner) newline(soft bool) {
	s.rows[s.y].soft = soft
	s.y++
	if s.y == s.height {
		copy(s.rows, s.rows[1:])
		s.rows[s.height-1] = signInScreenRow{cells: make([]signInScreenCell, s.cols)}
		s.y--
	}
}

func (s *claudeTokenScanner) consume(b []byte) int {
	if b[0] == 0x1b {
		if len(b) < 2 {
			return 0
		}
		switch b[1] {
		case '[':
			for i := 2; i < len(b); i++ {
				if b[i] >= 0x40 && b[i] <= 0x7e {
					s.csi(string(b[2:i]), b[i])
					return i + 1
				}
			}
			return 0
		case ']':
			for i := 2; i < len(b); i++ {
				end := 0
				if b[i] == '\a' {
					end = i + 1
				}
				if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
					end = i + 2
				}
				if end != 0 {
					osc := string(b[2:i])
					if strings.HasPrefix(osc, "8;") {
						_, target, ok := strings.Cut(osc[2:], ";")
						if ok {
							s.link = target
						}
					}
					return end
				}
			}
			return 0
		case '7':
			s.savedX, s.savedY = s.x, s.y
		case '8':
			s.x, s.y = s.savedX, s.savedY
		default:
			s.discard = true
		}
		return 2
	}
	switch b[0] {
	case '\r':
		s.x = 0
	case '\n':
		s.x = min(s.x, s.cols-1)
		s.newline(false)
	case '\b':
		s.x = max(0, s.x-1)
	case '\t':
		s.x = min(s.cols-1, (s.x/8+1)*8)
	case '\a':
	default:
		if b[0] < 32 || b[0] == 127 {
			s.discard = true
			return 1
		}
		if !utf8.FullRune(b) {
			return 0
		}
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError || r > 127 && !strings.ContainsRune("✓✔✢✶✻✽·…╭─╮│╰╯", r) {
			s.discard = true
			return n
		}
		if s.x == s.cols {
			s.newline(true)
			s.x = 0
		}
		cell := &s.rows[s.y].cells[s.x]
		cell.char, cell.link = r, s.link
		s.paint++
		cell.paint = s.paint
		if r < 128 && claudeTokenCharacter(byte(r)) {
			s.markCredential()
		}
		s.x++
		return n
	}
	return 1
}

// Mark while painting, including within one read that later erases or replaces
// the prefix. Screening only once per read would miss that history.
func (s *claudeTokenScanner) markCredential() {
	y, x := s.y, s.x
	var tail []*signInScreenCell
	for len(tail) < len(claudeTokenPrefix)+1 {
		if x < 0 {
			if y == 0 || !s.rows[y-1].soft {
				break
			}
			y--
			x = s.cols - 1
		}
		tail = append(tail, &s.rows[y].cells[x])
		x--
	}
	current := tail[0]
	if len(tail) > 1 && tail[1].private && tail[1].char < 128 && claudeTokenCharacter(byte(tail[1].char)) {
		current.private = true
	}
	if len(tail) < len(claudeTokenPrefix) {
		return
	}
	for i := range len(claudeTokenPrefix) {
		if tail[i].char != rune(claudeTokenPrefix[len(claudeTokenPrefix)-1-i]) {
			return
		}
	}
	if !s.credential {
		s.credentialAt = tail[len(claudeTokenPrefix)-1].paint
	}
	s.credential = true
	for _, cell := range tail[:len(claudeTokenPrefix)] {
		cell.private = true
	}
}

func (s *claudeTokenScanner) erase(y, start, end int) {
	for x := start; x < end; x++ {
		// Taint survives erase and repaint; isolated suffixes have no prefix.
		s.rows[y].cells[x].char, s.rows[y].cells[x].link = 0, ""
	}
}

func (s *claudeTokenScanner) csi(raw string, command byte) {
	// These private modes only affect input or cursor visibility in the capture.
	if strings.HasPrefix(raw, "?") && (command == 'h' || command == 'l') {
		for _, mode := range strings.Split(raw[1:], ";") {
			switch mode {
			case "25", "2004", "2031", "1004":
			default:
				s.discard = true
			}
		}
		return
	}
	if command == 'm' || command == 'c' || command == 'q' || command == 'u' && raw == "?" {
		return
	}
	parts := strings.Split(raw, ";")
	args := make([]int, len(parts))
	for i, part := range parts {
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || n > 100000 {
			s.discard = true
			return
		}
		args[i] = n
	}
	n := max(1, args[0])
	switch command {
	case 'A':
		s.y = max(0, s.y-n)
	case 'B':
		s.y = min(s.height-1, s.y+n)
	case 'C':
		s.x = min(s.cols-1, s.x+n)
	case 'D':
		s.x = max(0, s.x-n)
	case 'E':
		s.y, s.x = min(s.height-1, s.y+n), 0
	case 'F':
		s.y, s.x = max(0, s.y-n), 0
	case 'G':
		s.x = min(s.cols-1, n-1)
	case 'd':
		s.y = min(s.height-1, n-1)
	case 'H', 'f':
		s.y, s.x = min(s.height-1, n-1), 0
		if len(args) > 1 {
			s.x = min(s.cols-1, max(1, args[1])-1)
		}
	case 'K':
		switch args[0] {
		case 0:
			s.erase(s.y, min(s.x, s.cols), s.cols)
			s.rows[s.y].soft = false
		case 1:
			s.erase(s.y, 0, min(s.x+1, s.cols))
		case 2:
			s.erase(s.y, 0, s.cols)
			s.rows[s.y].soft = false
		default:
			s.discard = true
		}
	case 'J':
		for y := range s.rows {
			switch args[0] {
			case 0:
				if y > s.y {
					s.erase(y, 0, s.cols)
					s.rows[y].soft = false
				}
				if y == s.y {
					s.erase(y, min(s.x, s.cols), s.cols)
					s.rows[y].soft = false
				}
			case 1:
				if y < s.y {
					s.erase(y, 0, s.cols)
					s.rows[y].soft = false
				}
				if y == s.y {
					s.erase(y, 0, min(s.x+1, s.cols))
				}
			case 2, 3:
				s.erase(y, 0, s.cols)
				s.rows[y].soft = false
			default:
				s.discard = true
			}
		}
	case 'r':
		if raw != "" {
			s.discard = true
		} // Full-height region in the capture.
	case 's':
		s.savedX, s.savedY = s.x, s.y
	case 'u':
		s.x, s.y = s.savedX, s.savedY
	default:
		s.discard = true
	}
}
