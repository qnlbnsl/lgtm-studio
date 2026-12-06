package screen

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
)

type State uint8

const (
	Unknown State = iota
	Working
	Waiting
	Idle
)

type Input uint8

const (
	Unseen Input = iota
	Occupied
	Empty
)

// DialogLimit is the size of a dialog's text in a report, after the keeper screened the whole text.
const DialogLimit = 2048

type Observation struct {
	State      State
	Input      Input
	BlankDraft bool
	Overlay    bool
	Dialog     string
	EditorText string
}

//go:embed claude.json
var claudeJSON []byte

var claudeRules = loadRules(claudeJSON)

type Rules struct {
	version        string
	border, footer *regexp.Regexp
	marker         string
	rules          []rule
}

type rule struct {
	region         string
	match, heading *regexp.Regexp
	state          State
	overlay        bool
}

func ForHarness(name string) *Rules {
	if name == "claude" {
		return claudeRules
	}
	return nil
}

func (r *Rules) Version() string { return r.version }

func loadRules(data []byte) *Rules {
	var file struct {
		Version string
		Editor  struct{ Border, Marker, Footer string }
		Rules   []struct {
			Region, Match, Heading, State string
			Overlay                       bool
		}
	}
	if err := json.Unmarshal(data, &file); err != nil {
		panic(err)
	}
	r := &Rules{version: file.Version, border: regexp.MustCompile(file.Editor.Border),
		footer: regexp.MustCompile(file.Editor.Footer), marker: file.Editor.Marker}
	for _, entry := range file.Rules {
		next := rule{region: entry.Region, match: regexp.MustCompile(entry.Match), overlay: entry.Overlay,
			state: map[string]State{"working": Working, "waiting": Waiting, "idle": Idle}[entry.State]}
		if entry.Heading != "" {
			next.heading = regexp.MustCompile(entry.Heading)
		}
		r.rules = append(r.rules, next)
	}
	return r
}

// Read classifies the drawn viewport. An absent or incomplete editor is never treated as empty.
func (r *Rules) Read(s *Screen) Observation {
	if r == nil || s == nil || len(s.pending) != 0 || s.discard || s.modes[2026] {
		return Observation{}
	}
	lines := s.Lines(40)
	footer := len(lines) - 1
	for footer >= 0 && strings.TrimSpace(lines[footer]) == "" {
		footer--
	}
	if footer < 0 {
		return Observation{}
	}
	first, last, input := r.editor(s, lines, footer)
	for _, rule := range r.rules {
		var target []string
		switch rule.region {
		case "footer":
			target = lines[footer : footer+1]
		case "editor-footer":
			if input != Unseen {
				target = lines[last+1 : footer+1]
			}
		case "editor":
			if input != Unseen {
				target = lines[first : first+1]
			}
		}
		for _, line := range target {
			if rule.region != "editor" {
				line = strings.TrimSpace(line)
			}
			if !rule.match.MatchString(line) {
				continue
			}
			if rule.heading != nil {
				for i := footer - 1; i >= 0; i-- {
					if rule.heading.MatchString(strings.TrimSpace(lines[i])) {
						return Observation{State: rule.state, Overlay: rule.overlay, Dialog: rule.dialog(lines[i:footer])}
					}
				}
				continue
			}
			result := Observation{State: rule.state, Input: input}
			if input == Occupied {
				result.BlankDraft = strings.TrimSpace(strings.TrimPrefix(lines[first], r.marker)) == ""
				for _, row := range lines[first+1 : last] {
					result.BlankDraft = result.BlankDraft && strings.TrimSpace(row) == ""
				}
				if !result.BlankDraft {
					result.EditorText = editorText(s, s.rows-len(lines)+first, s.rows-len(lines)+last)
				}
			}
			return result
		}
	}
	return Observation{}
}

// editorText keeps the visible row breaks. The cursor must be at the visible end of the draft.
func editorText(s *Screen, first, end int) string {
	b := s.active()
	row := b.lines[end-1]
	col := b.cursor.col
	if b.cursor.row != end-1 || col <= 2 || b.cursor.wrap || lineText(row[col:]) != "" {
		return ""
	}
	var text strings.Builder
	for i, line := range b.lines[first:end] {
		if i != 0 {
			if lineText(line[:2]) != "" {
				return ""
			}
			text.WriteByte('\n')
		}
		if first+i == end-1 {
			line = line[:col]
		} else {
			// Skip undrawn terminal padding and retain spaces the program actually wrote.
			for len(line) > 2 && line[len(line)-1] == (cell{}) {
				line = line[:len(line)-1]
			}
		}
		text.WriteString(cellsText(line[2:]))
	}
	return text.String()
}

func (rule rule) dialog(lines []string) string {
	if rule.state != Waiting {
		return ""
	}
	var body []string
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			body = append(body, line)
		}
	}
	// The text is whole: the keeper screens it for secrets before it cuts it to DialogLimit, so
	// that a secret across the cut is found (issue 1931).
	return strings.Join(body, "\n")
}

func (r *Rules) editor(s *Screen, lines []string, footer int) (first, last int, input Input) {
	if !r.footer.MatchString(strings.TrimSpace(lines[footer])) {
		return 0, 0, Unseen
	}
	last = footer - 1
	for last >= max(0, footer-4) && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	if last < 2 || !r.border.MatchString(lines[last]) {
		return 0, 0, Unseen
	}
	for first = last - 1; first > 0; first-- {
		if r.border.MatchString(lines[first-1]) && strings.HasPrefix(lines[first], r.marker) {
			break
		}
	}
	if first == 0 {
		return 0, 0, Unseen
	}
	b := s.active()
	row := s.rows - len(lines) + first
	// A space typed in the editor may draw as an explicit blank or only move its cursor.
	if b.cursor.row < row || b.cursor.row >= row+last-first {
		return first, last, Unseen
	}
	if first+1 != last || b.cursor.col != 2 || b.cursor.wrap {
		return first, last, Occupied
	}
	if claudeEditorHint(b.lines[row][2:]) {
		return first, last, Empty
	}
	if c := b.lines[row][2]; c.text != "" && c.text != " " {
		return first, last, Occupied
	}
	for _, c := range b.lines[row][3:] {
		if c.text != "" {
			return first, last, Occupied
		}
	}
	return first, last, Empty
}

// Claude 2.1.331 draws an editor hint in faint text with its first character
// under the inverse cursor. A draft at the start of the line also inverts that
// character, so the rest of the hint must be faint.
func claudeEditorHint(cells []cell) bool {
	if len(cells) < 2 || cells[0].text == "" || !(cells[0].inverse || cells[0].faint) {
		return false
	}
	faint := false
	for _, c := range cells[1:] {
		if c.text != "" {
			if !c.faint {
				return false
			}
			faint = true
		}
	}
	return faint
}
