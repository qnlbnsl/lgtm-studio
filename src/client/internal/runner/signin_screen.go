package runner

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"charm.land/cvt"
)

// The maintained emulator owns all cursor, tab, erasure and delayed-wrap
// behavior. This adapter bounds and admits the terminal operations whose cell
// provenance we can prove. It adds credential taint and soft-wrap metadata;
// it never relays the program's terminal bytes or the emulator's styled Render.
type claudeTokenScanner struct {
	mu                         sync.Mutex
	term                       *cvt.Emulator
	rows                       []signInScreenRow
	cols, height               int
	pending                    []byte
	read                       int
	paint, credentialAt        uint64
	found, discard, credential bool
	last                       []string
	reset                      bool
	pendingWrap                bool
	refused                    chan struct{}
	refusal                    string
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
	if s.refused == nil {
		s.refused = make(chan struct{})
	}
	if s.cols == 0 {
		s.setSize(signInTerminalColumns, signInTerminalRows)
	}
}

func (s *claudeTokenScanner) setSize(cols, rows int) {
	if s.term != nil {
		_ = s.term.Close()
	}
	s.cols, s.height = cols, rows
	s.term = cvt.NewEmulator(cols, rows)
	s.term.SetScrollbackSize(1)
	s.term.SetLogger(s)
	s.rows = make([]signInScreenRow, rows)
	s.last = make([]string, rows)
	s.reset = true
	s.pendingWrap = false
	for i := range s.rows {
		s.rows[i].cells = make([]signInScreenCell, cols)
	}
}

// Printf receives emulator diagnostics, never writes them to a log, and turns
// unhandled sequences into a refusal. They may contain private terminal bytes.
func (s *claudeTokenScanner) Printf(format string, _ ...any) {
	if strings.HasPrefix(format, "unhandled sequence:") {
		s.refuse("unknown-escape")
	}
}

// Call only while holding mu. Closing refused also wakes a conversation that
// is blocked waiting for output when a concurrent window resize is refused.
func (s *claudeTokenScanner) refuse(rule string) {
	if !s.discard {
		s.refusal = rule
		s.discard = true
		close(s.refused)
	}
	s.pending, s.rows = nil, nil
	if s.term != nil {
		_ = s.term.Close()
	}
}

func (s *claudeTokenScanner) refusalRule() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refusal
}

func (s *claudeTokenScanner) failure() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	return s.refused
}

func (s *claudeTokenScanner) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.term != nil {
		_ = s.term.Close()
	}
}

func (s *claudeTokenScanner) resize(cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if s.discard || s.found || cols == s.cols && rows == s.height {
		return
	}
	if cols < 10 || cols > 500 || rows < 5 || rows > 300 || s.credential {
		s.refuse("resize")
		return
	}
	// The program redraws after the window changes. Never guess a reflow.
	s.setSize(cols, rows)
}

func (s *claudeTokenScanner) push(piece []byte, final bool) ([]byte, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	s.read += len(piece)
	if s.read > 16*signInOutputLimit {
		s.refuse("output-limit")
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
		if !s.discard {
			s.pending = s.pending[n:]
		}
	}
	if len(s.pending) > signInAddressLimit+256 || final && len(s.pending) != 0 {
		s.refuse("incomplete-sequence")
	}
	if s.discard {
		return nil, ""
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
				} else if joined, completionCells := s.hardWrappedCredential(cells[i]); joined != "" {
					candidate = joined
					for _, cell := range completionCells {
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
		if final || strings.Contains(plain, "Store this token securely.") {
			s.refuse("credential-shape")
		}
		return nil, ""
	}
	var rendered strings.Builder
	if s.reset {
		rendered.WriteString("\x1b[H\x1b[2J")
		s.reset = false
	}
	if s.last == nil {
		s.last = make([]string, s.height)
	}
	for y := range s.rows {
		var row strings.Builder

		private := func(cell *signInScreenCell) bool {
			// After a prefix appears, only the verified completion text may
			// become newly public. Taint also survives erasure and repainting.
			return !instructions[cell] && (cell.private || mask[cell] || s.credential && cell.paint >= s.credentialAt)
		}
		for x := 0; x < s.cols; {
			cell := &s.rows[y].cells[x]
			if private(cell) {
				end := x + 1
				for end < s.cols && private(&s.rows[y].cells[end]) {
					end++
				}
				// Preserve the exact number of cells. Expanding a one-cell prefix
				// to a label could wrap and overwrite the next prompt row.
				n := end - x
				const marker = "[redacted]"
				if n >= len(marker) {
					row.WriteString(marker)
					n -= len(marker)
				}
				row.WriteString(strings.Repeat("*", n))
				x = end
			} else {
				if cell.char == 0 {
					row.WriteByte(' ')
				} else {
					row.WriteRune(cell.char)
				}
				x++
			}
		}
		text := strings.TrimRight(row.String(), " ")
		if text != s.last[y] {
			// Address and clear only changed rows. A spinner costs one short row,
			// instead of another copy of the entire welcome screen.
			rendered.WriteString("\x1b[" + strconv.Itoa(y+1) + ";1H\x1b[2K")
			rendered.WriteString(text)
			s.last[y] = text
		}
	}
	out := []byte(rendered.String())
	if !s.found && credentials == 1 && candidate != "" {
		s.found = true
		return out, candidate
	}
	if final {
		s.refuse("credential-missing")
	}
	return out, ""
}

// hardWrappedCredential admits the explicit row changes used by Claude Code's
// token box. The token must fill every row before a continuation, and every
// continuation must begin at the token's original column with no other text on
// that row. Only blank rows may separate the token from its completion text.
func (s *claudeTokenScanner) hardWrappedCredential(first *signInScreenCell) (string, []*signInScreenCell) {
	startX, y, ok := s.cellPosition(first)
	if !ok {
		return "", nil
	}
	x := startX
	hardRows := 0
	var token strings.Builder
	for {
		for x < s.cols && s.claudeCredentialCell(&s.rows[y].cells[x]) {
			token.WriteByte(byte(s.rows[y].cells[x].char))
			if token.Len() > claudeTokenLimit {
				return "", nil
			}
			x++
		}
		if x < s.cols {
			if hardRows == 0 || !s.blankScreenCells(y, x, s.cols) {
				return "", nil
			}
			completion, ok := s.completionAfter(y, startX)
			if !ok || token.Len() < claudeTokenShortest || !strings.HasPrefix(token.String(), claudeTerminalTokenPrefix) {
				return "", nil
			}
			return token.String(), completion
		}
		if s.rows[y].soft {
			// Automatic wraps are already joined by logical. Mixing them with an
			// explicit wrap would need a second, unobserved start-column rule.
			return "", nil
		}
		if completion, ok := s.completionAfter(y, startX); ok && hardRows > 0 {
			if token.Len() < claudeTokenShortest || !strings.HasPrefix(token.String(), claudeTerminalTokenPrefix) {
				return "", nil
			}
			return token.String(), completion
		}
		if y+1 >= s.height || !s.blankScreenCells(y+1, 0, startX) ||
			!s.claudeCredentialCell(&s.rows[y+1].cells[startX]) {
			return "", nil
		}
		y++
		x = startX
		hardRows++
	}
}

func (s *claudeTokenScanner) cellPosition(target *signInScreenCell) (int, int, bool) {
	for y := range s.rows {
		for x := range s.rows[y].cells {
			if &s.rows[y].cells[x] == target {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

func (s *claudeTokenScanner) claudeCredentialCell(cell *signInScreenCell) bool {
	return cell.paint >= s.credentialAt && cell.char > 0 && cell.char < 128 && claudeTokenCharacter(byte(cell.char))
}

func (s *claudeTokenScanner) blankScreenCells(y, start, end int) bool {
	for x := start; x < end; x++ {
		if c := s.rows[y].cells[x].char; c != 0 && c != ' ' {
			return false
		}
	}
	return true
}

func (s *claudeTokenScanner) completionAfter(tokenY, startX int) ([]*signInScreenCell, bool) {
	const completion = "Store this token securely."
	for y := tokenY + 1; y < s.height; y++ {
		if s.blankScreenCells(y, 0, s.cols) {
			continue
		}
		if startX+len(completion) > s.cols || !s.blankScreenCells(y, 0, startX) {
			return nil, false
		}
		cells := make([]*signInScreenCell, len(completion))
		for i := range len(completion) {
			cell := &s.rows[y].cells[startX+i]
			want := rune(completion[i])
			if want == ' ' && cell.char != 0 && cell.char != ' ' ||
				want != ' ' && (cell.paint < s.credentialAt || cell.char != want) {
				return nil, false
			}
			cells[i] = cell
		}
		return cells, true
	}
	return nil, false
}

// logical joins only automatic wraps. Hard line breaks and empty cells delimit
// words, so a status label cannot become part of the preceding credential.
func (s *claudeTokenScanner) logical() (string, []*signInScreenCell) {
	var text strings.Builder
	var cells []*signInScreenCell
	for y := range s.rows {
		for x := range s.rows[y].cells {
			c := s.cell(x, y)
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

// cell refreshes visible text from the emulator and preserves only our taint
// and paint metadata. Erased or overwritten bytes cannot be reconstructed.
func (s *claudeTokenScanner) cell(x, y int) *signInScreenCell {
	c := &s.rows[y].cells[x]
	c.char, c.link = 0, ""
	if visible := s.term.CellAt(x, y); visible != nil {
		c.char, _ = utf8.DecodeRuneInString(visible.Content)
		if visible.Content == "" {
			c.char = 0
		}
		c.link = visible.Link.URL
	}
	return c
}

func (s *claudeTokenScanner) scrollMetadata() {
	copy(s.rows, s.rows[1:])
	s.rows[s.height-1] = signInScreenRow{cells: make([]signInScreenCell, s.cols)}
}

func (s *claudeTokenScanner) writeTerminal(b []byte) {
	if _, err := s.term.Write(b); err != nil {
		s.refuse("emulator")
	}
}

// Frame complete operations before sending them to the emulator. Incomplete
// controls are bounded, and a split Unicode rune is never guessed at EOF.
func (s *claudeTokenScanner) consume(b []byte) int {
	// Terminals disagree on controls issued during delayed wrap. Refuse the
	// whole class before parsing even a split escape, on every screen row.
	// Color changes and operating system commands (hyperlinks, queries) move no
	// cursor and keep delayed wrap in every terminal, so they stay allowed; a
	// colored token can end in the last column at some window widths.
	if s.pendingWrap && b[0] != '\r' && b[0] != '\n' && (b[0] < 32 || b[0] == 127) {
		if b[0] == 0x1b {
			if len(b) < 2 {
				return 0
			}
			if b[1] == '[' {
				final := -1
				for i := 2; i < len(b); i++ {
					if b[i] >= 0x40 && b[i] <= 0x7e {
						final = i
						break
					}
				}
				if final < 0 {
					return 0
				}
				if b[final] != 'm' {
					s.refuse("wrap-control")
					return final + 1
				}
			} else if b[1] != ']' {
				s.refuse("wrap-control")
				return 2
			}
		} else {
			s.refuse("wrap-control")
			return 1
		}
	}
	if b[0] == 0x1b {
		if len(b) < 2 {
			return 0
		}
		switch b[1] {
		case '[':
			for i := 2; i < len(b); i++ {
				if b[i] >= 0x40 && b[i] <= 0x7e {
					s.control(b[:i+1])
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
				if b[i] == 0x1b && i+1 < len(b) && b[i+1] != '\\' || b[i] < 32 && b[i] != '\a' && b[i] != 0x1b {
					s.refuse("unknown-escape")
					return i + 1
				}
				if end != 0 {
					osc := string(b[2:i])
					// Only hyperlinks affect the cells we publish. Color and capability
					// queries from the pinned capture are nonvisual and need no reply.
					if strings.HasPrefix(osc, "8;") {
						s.writeTerminal(b[:end])
					} else if osc != "11;?" && osc != "7501;?" {
						s.refuse("unknown-escape")
					}
					return end
				}
			}
			return 0
		case '7', '8':
			s.writeTerminal(b[:2])
		case '(':
			// Claude Code's paste prompt resets G0 to US ASCII, which it already
			// is. Any other character set could redraw cells, so refuse it.
			if len(b) < 3 {
				return 0
			}
			if b[2] != 'B' {
				s.refuse("charset")
			}
			return 3
		default:
			s.refuse("unknown-escape")
		}
		return 2
	}
	switch b[0] {
	case '\r':
		s.pendingWrap = false
		s.writeTerminal(b[:1])
	case '\b', '\t', '\a':
		s.writeTerminal(b[:1])
	case 0x0f:
		// Shift In selects G0, which only ever holds US ASCII here (Shift Out and
		// other character sets are refused), so it changes nothing.
	case '\n':
		s.pendingWrap = false
		before := s.term.CursorPosition()
		s.rows[before.Y].soft = false
		s.writeTerminal(b[:1])
		if before.Y == s.height-1 {
			s.scrollMetadata()
		}
	default:
		if b[0] < 32 || b[0] == 127 {
			s.refuse("control")
			return 1
		}
		if !utf8.FullRune(b) {
			return 0
		}
		r, n := utf8.DecodeRune(b)
		// Width-changing and combining glyphs need provenance beyond this
		// adapter's single-cell trace. Refuse them, including across split reads.
		// Block elements (U+2580–U+259F) are single-cell; the welcome art uses them.
		if r == utf8.RuneError || r > 127 && !strings.ContainsRune("✓✔✢✶✻✽·…╭─╮│╰╯", r) && !(r >= 0x2580 && r <= 0x259f) {
			s.refuse("glyph")
			return n
		}
		before := s.term.CursorPosition()
		s.writeTerminal(b[:n])
		if s.discard {
			return n
		}
		after := s.term.CursorPosition()
		x, y := before.X, before.Y
		// With single-cell glyphs and the admitted full-screen modes, the
		// emulator moves from the margin to column 2 only on an automatic wrap.
		if before.X == s.cols-1 && after.X == 1 {
			if before.Y == s.height-1 {
				s.scrollMetadata()
				s.rows[s.height-2].soft = true
			} else {
				s.rows[before.Y].soft = true
			}
			x, y = 0, after.Y
		}
		// Reaching the last column does not itself start delayed wrap. Only
		// painting that column does; another character then wraps normally.
		s.pendingWrap = x == s.cols-1
		s.paint++
		s.cell(x, y).paint = s.paint
		if r < 128 && claudeTokenCharacter(byte(r)) {
			s.markCredential(x, y)
		}
		return n
	}
	return 1
}

// Mark while painting, including within one read that later erases the prefix.
func (s *claudeTokenScanner) markCredential(x, y int) {
	var tail []*signInScreenCell
	for len(tail) < len(claudeTokenPrefix)+1 {
		if x < 0 {
			if y == 0 || !s.rows[y-1].soft {
				break
			}
			y--
			x = s.cols - 1
		}
		tail = append(tail, s.cell(x, y))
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

// Admit operations for which the provenance trace is unambiguous. All terminal
// mutations, including cursor clamping at the margin, are performed by CVT.
func (s *claudeTokenScanner) control(b []byte) {
	raw, command := string(b[2:len(b)-1]), b[len(b)-1]
	if strings.HasPrefix(raw, "?") && (command == 'h' || command == 'l') {
		for _, mode := range strings.Split(raw[1:], ";") {
			switch mode {
			case "25", "2004", "2031", "1004":
			default:
				s.refuse("mode")
				return
			}
		}
		s.writeTerminal(b)
		return
	}
	// These capability probes cannot change screen cells. Suppress replies;
	// setup-token has always received no synthetic terminal input from Studio.
	if command == 'c' && (raw == "" || raw == "0") || command == 'q' && raw == ">0" || command == 'u' && raw == "?" {
		return
	}
	if command == 'm' {
		for _, c := range raw {
			if c != ';' && c != ':' && (c < '0' || c > '9') {
				s.refuse("style")
				return
			}
		}
		s.writeTerminal(b)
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
			s.refuse("control-argument")
			return
		}
		args[i] = n
	}
	pos := s.term.CursorPosition()
	switch command {
	case 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'd', 'H', 'f':
	case 'K':
		if args[0] > 2 {
			s.refuse("erase-line")
			return
		}
		if args[0] != 1 {
			s.rows[pos.Y].soft = false
		}
	case 'J':
		// CVT's prefix erasure clears the whole current row, and its
		// scrollback erasure also clears visible cells. Neither can prove
		// the same final credential as the website, so decline those modes.
		if args[0] != 0 && args[0] != 2 {
			s.refuse("erase-display")
			return
		}
		for y := range s.rows {
			if args[0] == 2 || y >= pos.Y {
				s.rows[y].soft = false
			}
		}
	case 'r', 's', 'u':
		if raw != "" {
			s.refuse("region")
			return
		}
	default:
		s.refuse("unknown-escape")
		return
	}
	s.writeTerminal(b)
}
