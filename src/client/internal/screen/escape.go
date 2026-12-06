package screen

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const sequenceLimit = 4096

// Feed applies output in wire order, including sequences and characters split across reads.
func (s *Screen) Feed(data []byte) {
	for _, ch := range data {
		if s.discard {
			if ch == '\a' || ch == 0x18 || ch == 0x1a || s.stringEscape && ch == '\\' {
				s.discard = false
			}
			s.stringEscape = ch == 0x1b
			continue
		}
		if len(s.pending) == 0 {
			switch {
			case ch == 0x1b || ch >= utf8.RuneSelf:
				s.pending = append(s.pending, ch)
			case ch < ' ' || ch == 0x7f:
				s.control(ch)
			default:
				s.put(rune(ch))
			}
		} else {
			s.pending = append(s.pending, ch)
			if s.pending[0] == 0x1b {
				s.escape(ch)
			} else {
				for utf8.FullRune(s.pending) {
					r, size := utf8.DecodeRune(s.pending)
					s.pending = s.pending[size:]
					if r < ' ' || r == 0x7f {
						s.control(byte(r))
					} else {
						s.put(r)
					}
				}
			}
		}
	}
}

func (s *Screen) control(ch byte) {
	p := &s.active().cursor
	switch ch {
	case '\b':
		p.col, p.wrap = max(0, p.col-1), false
	case '\t':
		p.col, p.wrap = min((p.col/8+1)*8, s.cols-1), false
	case '\r':
		p.col, p.wrap = 0, false
	case '\n', '\v', '\f':
		s.index(1)
	}
}

func (s *Screen) escape(last byte) {
	p := s.pending
	if last == 0x18 || last == 0x1a {
		s.pending = s.pending[:0]
		return
	}
	switch p[1] {
	case '[', ']', 'P', '_', '^', 'X', '(', ')', '#', '%':
		if len(p) == 2 {
			return
		}
	}
	switch p[1] {
	case '[':
		if last == 0x1b {
			s.pending = s.pending[:1]
			return
		}
		if last >= 0x40 && last <= 0x7e {
			s.csi(last, string(p[2:len(p)-1]))
		} else if len(p) <= sequenceLimit {
			return
		}
	case ']', 'P', '_', '^', 'X':
		end := len(p)
		switch {
		case last == '\a':
			end--
		case last == '\\' && p[end-2] == 0x1b:
			end -= 2
		case end > sequenceLimit:
			s.discard, s.stringEscape = true, last == 0x1b
			end = 2
		default:
			return
		}
		if p[1] == ']' {
			kind, text, ok := strings.Cut(string(p[2:end]), ";")
			if ok && (kind == "0" || kind == "2") {
				s.title = strings.Map(func(r rune) rune {
					if unicode.IsControl(r) {
						return -1
					}
					return r
				}, text)
			}
		}
	default:
		b := s.active()
		switch p[1] {
		case '7':
			b.saved = b.cursor
		case '8':
			b.cursor = b.saved
		case 'D':
			s.index(1)
		case 'E':
			b.cursor.col = 0
			s.index(1)
		case 'M':
			s.index(-1)
		case 'c':
			s.reset()
		}
	}
	s.pending = s.pending[:0]
}

func (s *Screen) csi(final byte, raw string) {
	private := strings.HasPrefix(raw, "?")
	raw = strings.TrimPrefix(raw, "?")
	if strings.ContainsAny(raw, " !\"#$%&'()*+,-./:<=>") {
		return
	}
	args := strings.Split(raw, ";")
	arg := func(i, fallback int) int {
		if i < len(args) {
			if n, err := strconv.Atoi(args[i]); err == nil && n > 0 {
				return min(n, 1<<16)
			}
		}
		return fallback
	}
	b := s.active()
	p := &b.cursor
	n := arg(0, 1)
	top, bottom := 0, s.rows-1
	if s.origin {
		top, bottom = b.top, b.bottom
	}
	switch final {
	case 'A':
		p.row = max(top, p.row-n)
	case 'B', 'e':
		p.row = min(bottom, p.row+n)
	case 'C', 'a':
		p.col = min(s.cols-1, p.col+n)
	case 'D':
		p.col = max(0, p.col-n)
	case 'E':
		p.row, p.col = min(bottom, p.row+n), 0
	case 'F':
		p.row, p.col = max(top, p.row-n), 0
	case 'G', '`':
		p.col = min(s.cols-1, n-1)
	case 'd':
		p.row = min(bottom, top+n-1)
	case 'H', 'f':
		p.row, p.col = min(bottom, top+n-1), min(s.cols-1, arg(1, 1)-1)
	case 'J':
		s.eraseDisplay(arg(0, 0))
	case 'K':
		line := b.lines[p.row]
		switch arg(0, 0) {
		case 0:
			eraseCells(line, p.col, s.cols)
		case 1:
			eraseCells(line, 0, p.col+1)
		case 2:
			clear(line)
		}
	case 'X':
		eraseCells(b.lines[p.row], p.col, min(s.cols, p.col+n))
	case '@', 'P':
		n = min(n, s.cols-p.col)
		if final == 'P' {
			n = -n
		}
		shiftCells(b.lines[p.row], p.col, n)
	case 'L', 'M':
		if p.row >= b.top && p.row <= b.bottom {
			if final == 'L' {
				n = -n
			}
			b.scroll(p.row, b.bottom, n)
		}
	case 'S':
		b.scroll(b.top, b.bottom, n)
	case 'T':
		b.scroll(b.top, b.bottom, -n)
	case 'r':
		t, end := n-1, min(s.rows-1, arg(1, s.rows)-1)
		if t < end {
			b.top, b.bottom = t, end
			p.row, p.col = 0, 0
			if s.origin {
				p.row = t
			}
		}
	case 's':
		b.saved = *p
		return
	case 'u':
		b.cursor = b.saved
		return
	case 'm':
		if !private {
			s.graphics(args)
		}
		return
	case 'h', 'l':
		for i := range args {
			s.mode(private, arg(i, 0), final == 'h')
		}
		return
	default:
		return
	}
	p.wrap = false
}

// graphics tracks the attributes that distinguish a program hint from editable text.
func (s *Screen) graphics(args []string) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "", "0":
			s.faint, s.inverse = false, false
		case "2":
			s.faint = true
		case "22":
			s.faint = false
		case "7":
			s.inverse = true
		case "27":
			s.inverse = false
		case "38", "48", "58":
			// The selectors and channels of a colour are parameters, too.
			if i+1 < len(args) {
				switch args[i+1] {
				case "2":
					i += 4
				case "5":
					i += 2
				}
			}
		}
	}
}

func (s *Screen) eraseDisplay(mode int) {
	b := s.active()
	p := b.cursor
	switch mode {
	case 0:
		eraseCells(b.lines[p.row], p.col, s.cols)
		for _, line := range b.lines[p.row+1:] {
			clear(line)
		}
	case 1:
		for _, line := range b.lines[:p.row] {
			clear(line)
		}
		eraseCells(b.lines[p.row], 0, p.col+1)
	case 2:
		for _, line := range b.lines {
			clear(line)
		}
	}
}

func (s *Screen) mode(private bool, number int, on bool) {
	if !private {
		if number == 4 {
			s.insert = on
		}
		return
	}
	switch number {
	case 6:
		s.origin = on
		b := s.active()
		b.cursor = position{}
		if on {
			b.cursor.row = b.top
		}
	case 7:
		s.autowrap = on
		s.active().cursor.wrap = false
	case 25:
		s.visible = on
	case 47, 1047, 1049:
		if on && !s.alternate {
			if number != 47 {
				s.alt = s.blank()
			}
			if number == 1049 {
				s.main.saved = s.main.cursor
			}
			s.alternateMode = number
		} else if !on && s.alternate && number == 1049 {
			s.main.cursor = s.main.saved
		}
		s.alternate = on
	case 1048:
		b := s.active()
		if on {
			b.saved = b.cursor
		} else {
			b.cursor = b.saved
		}
	case 1, 66, 1000, 1002, 1003, 1004, 1005, 1006, 1015, 2004, 2026:
		s.modes[number] = on
	}
}
