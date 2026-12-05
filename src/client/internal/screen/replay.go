package screen

import "fmt"

// Replay redraws both buffers, restores the active cursor and terminal modes, and hands off to
// the next byte of program output. Colours and scrollback are outside the visible text model.
func (s *Screen) Replay() []byte {
	out := []byte("\x1b[?1049l\x1b[?6l\x1b[4l\x1b[r\x1b[0m\x1b[?7l\x1b[?25l\x1b[3J\x1b[2J")
	out = s.paint(out, &s.main, s.origin && !s.alternate)
	// Paint the inactive alternate buffer as well. The program can switch to it with mode 47.
	if s.alternate || hasText(s.alt.lines) {
		mode := 47
		if s.alternate {
			mode = s.alternateMode
		}
		out = fmt.Appendf(out, "\x1b[?%dh\x1b[2J", mode)
		out = s.paint(out, &s.alt, s.origin && s.alternate)
		if !s.alternate {
			out = append(out, "\x1b[?47l"...)
		}
	}
	out = append(out, "\x1b]2;"...)
	out = append(out, s.title...)
	out = append(out, '\a')
	for _, mode := range []int{1, 66, 1000, 1002, 1003, 1004, 1005, 1006, 1015, 2004, 2026} {
		end := 'l'
		if s.modes[mode] {
			end = 'h'
		}
		out = fmt.Appendf(out, "\x1b[?%d%c", mode, end)
	}
	if s.visible {
		out = append(out, "\x1b[?25h"...)
	}
	if s.insert {
		out = append(out, "\x1b[4h"...)
	}
	if s.discard {
		out = append(out, "\x1bP"...)
		if s.stringEscape {
			out = append(out, 0x1b)
		}
	}
	return append(out, s.pending...)
}

func hasText(lines [][]cell) bool {
	for _, line := range lines {
		for _, c := range line {
			if c.text != "" {
				return true
			}
		}
	}
	return false
}

func (s *Screen) paint(out []byte, b *buffer, origin bool) []byte {
	out = append(out, "\x1b[?6l\x1b[?7l"...)
	for row, line := range b.lines {
		if text := lineText(line); text != "" {
			out = fmt.Appendf(out, "\x1b[%d;1H%s", row+1, text)
		}
	}
	out = fmt.Appendf(out, "\x1b[%d;%dr", b.top+1, b.bottom+1)
	if origin {
		out = append(out, "\x1b[?6h"...)
	}
	if s.autowrap {
		out = append(out, "\x1b[?7h"...)
	}
	place := func(data []byte, p position) []byte {
		row := p.row + 1
		if origin {
			row -= b.top
		}
		col := p.col
		if p.wrap && s.autowrap {
			line := b.lines[p.row]
			if line[col].continuation {
				col--
			}
			data = fmt.Appendf(data, "\x1b[%d;%dH%s", row, col+1, line[col].text)
			return data
		}
		return fmt.Appendf(data, "\x1b[%d;%dH", row, col+1)
	}
	out = place(out, b.saved)
	out = append(out, "\x1b7"...)
	return place(out, b.cursor)
}
