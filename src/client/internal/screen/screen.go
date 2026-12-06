// Package screen keeps the visible text and cursor of a pseudo-terminal.
package screen

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

type cell struct {
	text         string
	wide         bool
	continuation bool
	faint        bool
	inverse      bool
}

type position struct {
	row, col int
	wrap     bool
}

type buffer struct {
	lines         [][]cell
	cursor, saved position
	top, bottom   int
}

type Screen struct {
	cols, rows                        int
	main, alt                         buffer
	alternate                         bool
	alternateMode                     int
	title                             string
	visible, autowrap, origin, insert bool
	faint, inverse                    bool
	modes                             map[int]bool
	pending                           []byte
	discard, stringEscape             bool
	input                             EditorInput
}

func New(cols, rows int) *Screen {
	s := &Screen{cols: max(cols, 1), rows: max(rows, 1)}
	s.reset()
	return s
}

func (s *Screen) reset() {
	s.main, s.alt = s.blank(), s.blank()
	s.alternate, s.origin, s.insert = false, false, false
	s.visible, s.autowrap = true, true
	s.faint, s.inverse = false, false
	s.modes = make(map[int]bool)
	s.title = ""
	s.alternateMode = 0
}

func (s *Screen) blank() buffer {
	b := buffer{lines: make([][]cell, s.rows), bottom: s.rows - 1}
	for row := range b.lines {
		b.lines[row] = make([]cell, s.cols)
	}
	return b
}

func (s *Screen) active() *buffer {
	if s.alternate {
		return &s.alt
	}
	return &s.main
}

func (s *Screen) Title() string { return s.title }

// Rows returns the number of rows of the screen.
func (s *Screen) Rows() int { return s.rows }

func lineText(line []cell) string {
	return strings.TrimRight(cellsText(line), " ")
}

func cellsText(line []cell) string {
	var out strings.Builder
	for _, c := range line {
		switch {
		case c.continuation:
		case c.text == "":
			out.WriteByte(' ')
		default:
			out.WriteString(c.text)
		}
	}
	return out.String()
}

// Lines returns up to count displayed lines ending at the bottom of the terminal.
func (s *Screen) Lines(count int) []string {
	b := s.active()
	rows := b.lines[s.rows-min(max(count, 0), s.rows):]
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = lineText(row)
	}
	return out
}

// Resize changes the viewport. The program can redraw once it receives the new size.
func (s *Screen) Resize(cols, rows int) bool {
	cols, rows = max(cols, 1), max(rows, 1)
	if cols == s.cols && rows == s.rows {
		return false
	}
	s.cols, s.rows = cols, rows
	for _, b := range []*buffer{&s.main, &s.alt} {
		lines := b.lines
		drop := max(0, b.cursor.row-rows+1)
		for i := range lines {
			if len(lines[i]) > cols && lines[i][cols-1].wide {
				lines[i][cols-1] = cell{}
			}
		}
		resized := s.blank()
		for i, line := range lines[drop:min(len(lines), drop+rows)] {
			copy(resized.lines[i], line)
		}
		resized.cursor = position{row: min(b.cursor.row-drop, rows-1), col: min(b.cursor.col, cols-1)}
		resized.saved = position{row: min(max(b.saved.row-drop, 0), rows-1), col: min(b.saved.col, cols-1)}
		*b = resized
	}
	return true
}

func (s *Screen) put(r rune) {
	b := s.active()
	p := &b.cursor
	w := columns(r)
	if w == 0 {
		col := p.col - 1
		if p.wrap {
			col = p.col
		}
		line := b.lines[p.row]
		if col >= 0 && line[col].continuation {
			col--
		}
		if col >= 0 && line[col].text != "" && len(line[col].text) < 32 {
			line[col].text += string(r)
		}
		return
	}
	if p.wrap || p.col+w > s.cols && s.autowrap {
		p.col = 0
		s.index(1)
	}
	p.wrap = false
	if p.col+w > s.cols {
		return
	}
	line := b.lines[p.row]
	if s.insert {
		shiftCells(line, p.col, w)
	}
	eraseCells(line, p.col, p.col+w)
	line[p.col] = cell{text: string(r), wide: w == 2, faint: s.faint, inverse: s.inverse}
	if w == 2 {
		line[p.col+1] = cell{continuation: true}
	}
	p.col += w
	if p.col == s.cols {
		p.col--
		p.wrap = s.autowrap
	}
}

func columns(r rune) int {
	switch {
	case r < utf8.RuneSelf:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case r >= 0x1f300 && r <= 0x1faff && !(r >= 0x1f3fb && r <= 0x1f3ff):
		return 2
	case r >= 0x1f3fb && r <= 0x1f3ff:
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

func eraseCells(line []cell, from, to int) {
	if from >= to {
		return
	}
	if line[from].continuation && from > 0 {
		from--
	}
	if to < len(line) && line[to].continuation {
		to++
	}
	clear(line[from:to])
}

func shiftCells(line []cell, col, shift int) {
	if shift > 0 {
		if line[col].continuation {
			eraseCells(line, col, col+1)
		}
		copy(line[col+shift:], line[col:])
		clear(line[col : col+shift])
	} else {
		eraseCells(line, col, col-shift)
		copy(line[col:], line[col-shift:])
		clear(line[len(line)+shift:])
	}
	if line[len(line)-1].wide {
		line[len(line)-1] = cell{}
	}
}

func (s *Screen) index(direction int) {
	b := s.active()
	p := &b.cursor
	p.wrap = false
	if direction > 0 && p.row == b.bottom || direction < 0 && p.row == b.top {
		b.scroll(b.top, b.bottom, direction)
		return
	}
	p.row = min(max(p.row+direction, 0), s.rows-1)
}

func (b *buffer) scroll(top, bottom, count int) {
	region := b.lines[top : bottom+1]
	if count < 0 {
		count = min(-count, len(region))
		for i := 0; i < count; i++ {
			line := region[len(region)-1]
			copy(region[1:], region)
			clear(line)
			region[0] = line
		}
		return
	}
	count = min(count, len(region))
	for i := 0; i < count; i++ {
		line := region[0]
		copy(region, region[1:])
		clear(line)
		region[len(region)-1] = line
	}
}
