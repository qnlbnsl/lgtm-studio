package agentfiles

// This file reads and writes the Tom's Obvious Minimal Language (TOML) of a Codex document. It
// reads the whole language of TOML 1.0 that a configuration uses: comments, bare, quoted and
// dotted keys, tables, arrays of tables, the four kinds of strings, integers, floats, booleans,
// dates and times, arrays and inline tables. It writes a table back in a canonical form. A date or
// a time keeps its text, because the server never reads its value.

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// tomlDatetime is a date, a time or both, kept as its text.
type tomlDatetime string

// tomlArrayOfTables marks an array that a [[header]] made, so that a later [[header]] may extend
// it and the writer writes it back with headers.
type tomlArrayOfTables []any

var errTOML = errors.New("The document is not valid TOML.")

// tomlError names the line of a parse failure.
func tomlError(line int, what string) error {
	return fmt.Errorf("The document is not valid TOML: line %d, %s.", line, what)
}

type tomlParser struct {
	src  string
	pos  int
	line int
	root map[string]any
	// defined holds the tables that a header defined, so that a second header is refused.
	defined map[*map[string]any]bool
	// inline holds the tables and arrays that a value made, which a later header may not extend.
	inline map[any]bool
	// current is the table that key and value lines go into.
	current map[string]any
	// dotted holds the tables that a dotted key of the current section made.
	dotted map[string]bool
	// dottedTables holds every table that a dotted key made, which no header may define again.
	dottedTables map[any]bool
}

// parseTOML reads a document into a table.
func parseTOML(src string) (map[string]any, error) {
	if !utf8.ValidString(src) {
		return nil, errTOML
	}
	p := &tomlParser{src: src, line: 1, root: map[string]any{}, inline: map[any]bool{}, dottedTables: map[any]bool{}}
	p.current = p.root
	headers := map[string]bool{}
	for {
		p.skipBlank()
		if p.pos >= len(p.src) {
			return p.root, nil
		}
		switch c := p.src[p.pos]; {
		case c == '\n':
			p.pos++
			p.line++
		case c == '\r':
			if !strings.HasPrefix(p.src[p.pos:], "\r\n") {
				return nil, tomlError(p.line, "a lone carriage return")
			}
			p.pos += 2
			p.line++
		case c == '#':
			if err := p.skipComment(); err != nil {
				return nil, err
			}
		case c == '[':
			if err := p.header(headers); err != nil {
				return nil, err
			}
			if err := p.endOfLine(); err != nil {
				return nil, err
			}
		default:
			if err := p.keyValue(p.current, true); err != nil {
				return nil, err
			}
			if err := p.endOfLine(); err != nil {
				return nil, err
			}
		}
	}
}

func (p *tomlParser) skipBlank() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

func (p *tomlParser) skipComment() error {
	for p.pos < len(p.src) && p.src[p.pos] != '\n' {
		c := p.src[p.pos]
		if (c < 0x20 && c != '\t' && c != '\r') || c == 0x7f {
			return tomlError(p.line, "a control character in a comment")
		}
		if c == '\r' && !strings.HasPrefix(p.src[p.pos:], "\r\n") {
			return tomlError(p.line, "a lone carriage return")
		}
		if c == '\r' {
			return nil
		}
		p.pos++
	}
	return nil
}

// endOfLine accepts blanks, a comment and the end of the line or of the document.
func (p *tomlParser) endOfLine() error {
	p.skipBlank()
	if p.pos < len(p.src) && p.src[p.pos] == '#' {
		if err := p.skipComment(); err != nil {
			return err
		}
	}
	if p.pos >= len(p.src) {
		return nil
	}
	if p.src[p.pos] == '\n' || strings.HasPrefix(p.src[p.pos:], "\r\n") {
		return nil
	}
	return tomlError(p.line, "more text after a value")
}

// header reads [table] or [[array of tables]].
func (p *tomlParser) header(headers map[string]bool) error {
	array := strings.HasPrefix(p.src[p.pos:], "[[")
	if array {
		p.pos += 2
	} else {
		p.pos++
	}
	p.skipBlank()
	keys, err := p.key()
	if err != nil {
		return err
	}
	p.skipBlank()
	closing := "]"
	if array {
		closing = "]]"
	}
	if !strings.HasPrefix(p.src[p.pos:], closing) {
		return tomlError(p.line, "an unclosed table header")
	}
	p.pos += len(closing)
	table := p.root
	for _, k := range keys[:len(keys)-1] {
		next, err := p.descend(table, k)
		if err != nil {
			return err
		}
		table = next
	}
	last := keys[len(keys)-1]
	p.dotted = map[string]bool{}
	if array {
		existing, ok := table[last]
		var list tomlArrayOfTables
		if ok {
			list, ok = existing.(tomlArrayOfTables)
			if !ok {
				return tomlError(p.line, "a key defined twice")
			}
		}
		fresh := map[string]any{}
		table[last] = append(list, fresh)
		p.current = fresh
		return nil
	}
	path := strings.Join(quoteKeys(keys), ".")
	if headers[path] {
		return tomlError(p.line, "a table defined twice")
	}
	headers[path] = true
	existing, ok := table[last]
	if !ok {
		fresh := map[string]any{}
		table[last] = fresh
		p.current = fresh
		return nil
	}
	sub, ok := existing.(map[string]any)
	if !ok || p.inline[mapKey(sub)] || p.dottedTables[mapKey(sub)] {
		return tomlError(p.line, "a key defined twice")
	}
	p.current = sub
	return nil
}

// descend returns the table under key k, making it when it is missing. The last element of an
// array of tables stands for the array.
func (p *tomlParser) descend(table map[string]any, k string) (map[string]any, error) {
	existing, ok := table[k]
	if !ok {
		fresh := map[string]any{}
		table[k] = fresh
		return fresh, nil
	}
	switch v := existing.(type) {
	case map[string]any:
		if p.inline[mapKey(v)] {
			return nil, tomlError(p.line, "an inline table extended")
		}
		return v, nil
	case tomlArrayOfTables:
		return v[len(v)-1].(map[string]any), nil
	default:
		return nil, tomlError(p.line, "a key defined twice")
	}
}

// mapKey identifies a table for the set of inline tables.
func mapKey(m map[string]any) any { return fmt.Sprintf("%p", m) }

// keyValue reads key = value into the table.
func (p *tomlParser) keyValue(table map[string]any, topLevel bool) error {
	keys, err := p.key()
	if err != nil {
		return err
	}
	p.skipBlank()
	if p.pos >= len(p.src) || p.src[p.pos] != '=' {
		return tomlError(p.line, "a key without a value")
	}
	p.pos++
	p.skipBlank()
	value, err := p.value()
	if err != nil {
		return err
	}
	for i, k := range keys[:len(keys)-1] {
		existing, ok := table[k]
		if !ok {
			fresh := map[string]any{}
			table[k] = fresh
			if topLevel {
				p.dotted[strings.Join(quoteKeys(keys[:i+1]), ".")] = true
				p.dottedTables[mapKey(fresh)] = true
			}
			table = fresh
			continue
		}
		sub, isTable := existing.(map[string]any)
		// A dotted key extends only a table that a dotted key of the same section made.
		if !isTable || p.inline[mapKey(sub)] || (topLevel && !p.dotted[strings.Join(quoteKeys(keys[:i+1]), ".")]) {
			return tomlError(p.line, "a key defined twice")
		}
		table = sub
	}
	last := keys[len(keys)-1]
	if _, exists := table[last]; exists {
		return tomlError(p.line, "a key defined twice")
	}
	table[last] = value
	return nil
}

// key reads a bare, quoted or dotted key.
func (p *tomlParser) key() ([]string, error) {
	var keys []string
	for {
		p.skipBlank()
		if p.pos >= len(p.src) {
			return nil, tomlError(p.line, "a missing key")
		}
		var k string
		switch p.src[p.pos] {
		case '"':
			s, err := p.basicString()
			if err != nil {
				return nil, err
			}
			k = s
		case '\'':
			s, err := p.literalString()
			if err != nil {
				return nil, err
			}
			k = s
		default:
			start := p.pos
			for p.pos < len(p.src) && bareKeyByte(p.src[p.pos]) {
				p.pos++
			}
			if p.pos == start {
				return nil, tomlError(p.line, "an invalid key")
			}
			k = p.src[start:p.pos]
		}
		keys = append(keys, k)
		p.skipBlank()
		if p.pos < len(p.src) && p.src[p.pos] == '.' {
			p.pos++
			continue
		}
		return keys, nil
	}
}

func bareKeyByte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// value reads one value.
func (p *tomlParser) value() (any, error) {
	if p.pos >= len(p.src) {
		return nil, tomlError(p.line, "a missing value")
	}
	rest := p.src[p.pos:]
	switch {
	case strings.HasPrefix(rest, `"""`):
		return p.multilineBasic()
	case strings.HasPrefix(rest, "'''"):
		return p.multilineLiteral()
	case rest[0] == '"':
		return p.basicString()
	case rest[0] == '\'':
		return p.literalString()
	case rest[0] == '[':
		return p.array()
	case rest[0] == '{':
		return p.inlineTable()
	case strings.HasPrefix(rest, "true") && !bareKeyByteAt(rest, 4):
		p.pos += 4
		return true, nil
	case strings.HasPrefix(rest, "false") && !bareKeyByteAt(rest, 5):
		p.pos += 5
		return false, nil
	}
	return p.scalar()
}

func bareKeyByteAt(s string, i int) bool { return i < len(s) && bareKeyByte(s[i]) }

// scalar reads a number, a date or a time.
func (p *tomlParser) scalar() (any, error) {
	start := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == ',' || c == ']' || c == '}' || c == '\n' || c == '\r' || c == '#' || c == '\t' {
			break
		}
		// A space separates a date from its time; nothing else holds one.
		if c == ' ' {
			if p.pos-start == 10 && p.pos+1 < len(p.src) && p.src[p.pos+1] >= '0' && p.src[p.pos+1] <= '9' && isDate(p.src[start:p.pos]) {
				p.pos++
				continue
			}
			break
		}
		p.pos++
	}
	text := p.src[start:p.pos]
	if text == "" {
		return nil, tomlError(p.line, "a missing value")
	}
	switch text {
	case "inf", "+inf":
		return math.Inf(1), nil
	case "-inf":
		return math.Inf(-1), nil
	case "nan", "+nan", "-nan":
		return math.NaN(), nil
	}
	if isDatetime(text) {
		return tomlDatetime(text), nil
	}
	if n, ok := tomlInteger(text); ok {
		return n, nil
	}
	if f, ok := tomlFloat(text); ok {
		return f, nil
	}
	return nil, tomlError(p.line, "an invalid value")
}

func isDate(s string) bool {
	return len(s) == 10 && s[4] == '-' && s[7] == '-' && allDigits(s[:4]) && allDigits(s[5:7]) && allDigits(s[8:])
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// isDatetime accepts a local date, a local time, or a date and time with an optional offset.
func isDatetime(s string) bool {
	isTime := func(t string) bool {
		if len(t) < 8 || t[2] != ':' || t[5] != ':' || !allDigits(t[:2]) || !allDigits(t[3:5]) || !allDigits(t[6:8]) {
			return false
		}
		rest := t[8:]
		if strings.HasPrefix(rest, ".") {
			i := 1
			for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
				i++
			}
			if i == 1 {
				return false
			}
			rest = rest[i:]
		}
		switch {
		case rest == "", rest == "Z", rest == "z":
			return true
		case len(rest) == 6 && (rest[0] == '+' || rest[0] == '-') && rest[3] == ':' && allDigits(rest[1:3]) && allDigits(rest[4:]):
			return true
		}
		return false
	}
	if isDate(s) {
		return true
	}
	if len(s) > 11 && isDate(s[:10]) && (s[10] == 'T' || s[10] == 't' || s[10] == ' ') {
		return isTime(s[11:])
	}
	return isTime(s) && !strings.ContainsAny(s[8:], "Zz+-")
}

func tomlInteger(text string) (int64, bool) {
	digits := func(s string, ok func(byte) bool) bool {
		if s == "" || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
			return false
		}
		for i := 0; i < len(s); i++ {
			if s[i] != '_' && !ok(s[i]) {
				return false
			}
		}
		return true
	}
	for _, base := range []struct {
		prefix string
		base   int
		ok     func(byte) bool
	}{
		{"0x", 16, func(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }},
		{"0o", 8, func(c byte) bool { return c >= '0' && c <= '7' }},
		{"0b", 2, func(c byte) bool { return c == '0' || c == '1' }},
	} {
		if strings.HasPrefix(text, base.prefix) {
			body := text[2:]
			if !digits(body, base.ok) {
				return 0, false
			}
			n, err := strconv.ParseInt(strings.ReplaceAll(body, "_", ""), base.base, 64)
			return n, err == nil
		}
	}
	body := strings.TrimLeft(text, "+-")
	if len(text)-len(body) > 1 || !digits(body, func(c byte) bool { return c >= '0' && c <= '9' }) {
		return 0, false
	}
	if len(body) > 1 && body[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(text, "_", ""), 10, 64)
	return n, err == nil
}

func tomlFloat(text string) (float64, bool) {
	body := strings.TrimLeft(text, "+-")
	if len(text)-len(body) > 1 || body == "" || body[0] < '0' || body[0] > '9' {
		return 0, false
	}
	if strings.Contains(body, "_.") || strings.Contains(body, "._") || strings.HasSuffix(body, ".") ||
		strings.Contains(body, ".e") || strings.Contains(body, ".E") || strings.Contains(body, "__") {
		return 0, false
	}
	if !strings.ContainsAny(body, ".eE") {
		return 0, false
	}
	intPart := body
	if i := strings.IndexAny(body, ".eE"); i >= 0 {
		intPart = body[:i]
	}
	if len(intPart) > 1 && intPart[0] == '0' {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(text, "_", ""), 64)
	return f, err == nil
}

func (p *tomlParser) basicString() (string, error) {
	p.pos++
	var b strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		switch {
		case c == '"':
			p.pos++
			return b.String(), nil
		case c == '\\':
			if err := p.escape(&b); err != nil {
				return "", err
			}
		case c == '\n' || c == '\r' || (c < 0x20 && c != '\t') || c == 0x7f:
			return "", tomlError(p.line, "a control character in a string")
		default:
			b.WriteByte(c)
			p.pos++
		}
	}
	return "", tomlError(p.line, "an unclosed string")
}

func (p *tomlParser) escape(b *strings.Builder) error {
	if p.pos+1 >= len(p.src) {
		return tomlError(p.line, "an unclosed string")
	}
	c := p.src[p.pos+1]
	p.pos += 2
	switch c {
	case 'b':
		b.WriteByte('\b')
	case 't':
		b.WriteByte('\t')
	case 'n':
		b.WriteByte('\n')
	case 'f':
		b.WriteByte('\f')
	case 'r':
		b.WriteByte('\r')
	case '"':
		b.WriteByte('"')
	case '\\':
		b.WriteByte('\\')
	case 'u', 'U':
		n := 4
		if c == 'U' {
			n = 8
		}
		if p.pos+n > len(p.src) {
			return tomlError(p.line, "an invalid escape")
		}
		code, err := strconv.ParseUint(p.src[p.pos:p.pos+n], 16, 32)
		if err != nil || !utf8.ValidRune(rune(code)) {
			return tomlError(p.line, "an invalid escape")
		}
		b.WriteRune(rune(code))
		p.pos += n
	default:
		return tomlError(p.line, "an invalid escape")
	}
	return nil
}

func (p *tomlParser) literalString() (string, error) {
	p.pos++
	start := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '\'' {
			s := p.src[start:p.pos]
			p.pos++
			return s, nil
		}
		if c == '\n' || c == '\r' || (c < 0x20 && c != '\t') || c == 0x7f {
			return "", tomlError(p.line, "a control character in a string")
		}
		p.pos++
	}
	return "", tomlError(p.line, "an unclosed string")
}

// skipFirstNewline drops a newline right after the opening of a multi-line string.
func (p *tomlParser) skipFirstNewline() {
	if strings.HasPrefix(p.src[p.pos:], "\n") {
		p.pos++
		p.line++
	} else if strings.HasPrefix(p.src[p.pos:], "\r\n") {
		p.pos += 2
		p.line++
	}
}

func (p *tomlParser) multilineBasic() (string, error) {
	p.pos += 3
	p.skipFirstNewline()
	var b strings.Builder
	for p.pos < len(p.src) {
		rest := p.src[p.pos:]
		switch {
		case strings.HasPrefix(rest, `"""`):
			// Up to two quotes may close the content before the closing three.
			extra := 0
			for extra < 2 && strings.HasPrefix(rest[3+extra:], `"`) {
				extra++
			}
			b.WriteString(strings.Repeat(`"`, extra))
			p.pos += 3 + extra
			return b.String(), nil
		case rest[0] == '\\':
			// A backslash at the end of a line removes the line break and the blanks after it.
			i := 1
			for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
				i++
			}
			if i < len(rest) && (rest[i] == '\n' || strings.HasPrefix(rest[i:], "\r\n")) {
				p.pos += i
				for p.pos < len(p.src) {
					c := p.src[p.pos]
					if c == '\n' {
						p.line++
						p.pos++
					} else if c == ' ' || c == '\t' || c == '\r' {
						p.pos++
					} else {
						break
					}
				}
				continue
			}
			if err := p.escape(&b); err != nil {
				return "", err
			}
		case rest[0] == '\n':
			b.WriteByte('\n')
			p.pos++
			p.line++
		case strings.HasPrefix(rest, "\r\n"):
			b.WriteString("\r\n")
			p.pos += 2
			p.line++
		case (rest[0] < 0x20 && rest[0] != '\t') || rest[0] == 0x7f:
			return "", tomlError(p.line, "a control character in a string")
		default:
			b.WriteByte(rest[0])
			p.pos++
		}
	}
	return "", tomlError(p.line, "an unclosed string")
}

func (p *tomlParser) multilineLiteral() (string, error) {
	p.pos += 3
	p.skipFirstNewline()
	var b strings.Builder
	for p.pos < len(p.src) {
		rest := p.src[p.pos:]
		switch {
		case strings.HasPrefix(rest, "'''"):
			extra := 0
			for extra < 2 && strings.HasPrefix(rest[3+extra:], "'") {
				extra++
			}
			b.WriteString(strings.Repeat("'", extra))
			p.pos += 3 + extra
			return b.String(), nil
		case rest[0] == '\n':
			b.WriteByte('\n')
			p.pos++
			p.line++
		case strings.HasPrefix(rest, "\r\n"):
			b.WriteString("\r\n")
			p.pos += 2
			p.line++
		case (rest[0] < 0x20 && rest[0] != '\t') || rest[0] == 0x7f:
			return "", tomlError(p.line, "a control character in a string")
		default:
			b.WriteByte(rest[0])
			p.pos++
		}
	}
	return "", tomlError(p.line, "an unclosed string")
}

// skipArrayBlank skips blanks, line breaks and comments inside an array.
func (p *tomlParser) skipArrayBlank() error {
	for p.pos < len(p.src) {
		switch c := p.src[p.pos]; {
		case c == ' ' || c == '\t':
			p.pos++
		case c == '\n':
			p.pos++
			p.line++
		case c == '\r' && strings.HasPrefix(p.src[p.pos:], "\r\n"):
			p.pos += 2
			p.line++
		case c == '#':
			if err := p.skipComment(); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	return nil
}

func (p *tomlParser) array() (any, error) {
	p.pos++
	list := []any{}
	for {
		if err := p.skipArrayBlank(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.src) {
			return nil, tomlError(p.line, "an unclosed array")
		}
		if p.src[p.pos] == ']' {
			p.pos++
			return list, nil
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		list = append(list, v)
		if err := p.skipArrayBlank(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.src) {
			return nil, tomlError(p.line, "an unclosed array")
		}
		switch p.src[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return list, nil
		default:
			return nil, tomlError(p.line, "a missing comma in an array")
		}
	}
}

func (p *tomlParser) inlineTable() (any, error) {
	p.pos++
	table := map[string]any{}
	p.inline[mapKey(table)] = true
	saved := p.dotted
	p.dotted = map[string]bool{}
	defer func() { p.dotted = saved }()
	p.skipBlank()
	if p.pos < len(p.src) && p.src[p.pos] == '}' {
		p.pos++
		return table, nil
	}
	for {
		p.skipBlank()
		if err := p.keyValueInline(table); err != nil {
			return nil, err
		}
		p.skipBlank()
		if p.pos >= len(p.src) {
			return nil, tomlError(p.line, "an unclosed inline table")
		}
		switch p.src[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return table, nil
		default:
			return nil, tomlError(p.line, "a missing comma in an inline table")
		}
	}
}

// keyValueInline reads key = value inside an inline table, whose dotted keys may share a table.
func (p *tomlParser) keyValueInline(table map[string]any) error {
	keys, err := p.key()
	if err != nil {
		return err
	}
	p.skipBlank()
	if p.pos >= len(p.src) || p.src[p.pos] != '=' {
		return tomlError(p.line, "a key without a value")
	}
	p.pos++
	p.skipBlank()
	value, err := p.value()
	if err != nil {
		return err
	}
	for i, k := range keys[:len(keys)-1] {
		path := strings.Join(quoteKeys(keys[:i+1]), ".")
		existing, ok := table[k]
		if !ok {
			fresh := map[string]any{}
			table[k] = fresh
			p.dotted[path] = true
			table = fresh
			continue
		}
		sub, isTable := existing.(map[string]any)
		if !isTable || !p.dotted[path] {
			return tomlError(p.line, "a key defined twice")
		}
		table = sub
	}
	last := keys[len(keys)-1]
	if _, exists := table[last]; exists {
		return tomlError(p.line, "a key defined twice")
	}
	table[last] = value
	return nil
}

// quoteKeys writes each key as TOML writes it.
func quoteKeys(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = tomlKey(k)
	}
	return out
}

func tomlKey(k string) string {
	if k == "" {
		return `""`
	}
	for i := 0; i < len(k); i++ {
		if !bareKeyByte(k[i]) {
			return tomlString(k)
		}
	}
	return k
}

func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// writeTOML writes a table in a canonical form: the plain values of each table in the order of
// their keys, then its tables and arrays of tables as sections.
func writeTOML(table map[string]any) string {
	var b strings.Builder
	writeTOMLTable(&b, nil, table)
	return b.String()
}

// isSection reports whether a value is written as a section of its own.
func isSection(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		return true
	case tomlArrayOfTables:
		return true
	case []any:
		if len(t) == 0 {
			return false
		}
		for _, e := range t {
			if _, ok := e.(map[string]any); !ok {
				return false
			}
		}
		return true
	}
	return false
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func writeTOMLTable(b *strings.Builder, path []string, table map[string]any) {
	keys := sortedKeys(table)
	for _, k := range keys {
		if v := table[k]; !isSection(v) {
			b.WriteString(tomlKey(k))
			b.WriteString(" = ")
			writeTOMLValue(b, v)
			b.WriteByte('\n')
		}
	}
	for _, k := range keys {
		v := table[k]
		if !isSection(v) {
			continue
		}
		sub := append(append([]string(nil), path...), k)
		header := strings.Join(quoteKeys(sub), ".")
		switch t := v.(type) {
		case map[string]any:
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("[" + header + "]\n")
			writeTOMLTable(b, sub, t)
		default:
			for _, e := range asList(t) {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString("[[" + header + "]]\n")
				writeTOMLTable(b, sub, e.(map[string]any))
			}
		}
	}
}

func asList(v any) []any {
	switch t := v.(type) {
	case tomlArrayOfTables:
		return t
	case []any:
		return t
	}
	return nil
}

func writeTOMLValue(b *strings.Builder, v any) {
	switch t := v.(type) {
	case string:
		b.WriteString(tomlString(t))
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case int64:
		b.WriteString(strconv.FormatInt(t, 10))
	case float64:
		switch {
		case math.IsInf(t, 1):
			b.WriteString("inf")
		case math.IsInf(t, -1):
			b.WriteString("-inf")
		case math.IsNaN(t):
			b.WriteString("nan")
		default:
			s := strconv.FormatFloat(t, 'g', -1, 64)
			if !strings.ContainsAny(s, ".eEn") {
				s += ".0"
			}
			b.WriteString(s)
		}
	case tomlDatetime:
		b.WriteString(string(t))
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteString(", ")
			}
			writeTOMLValue(b, e)
		}
		b.WriteByte(']')
	case tomlArrayOfTables:
		writeTOMLValue(b, []any(t))
	case map[string]any:
		b.WriteByte('{')
		for i, k := range sortedKeys(t) {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(tomlKey(k))
			b.WriteString(" = ")
			writeTOMLValue(b, t[k])
		}
		b.WriteByte('}')
	}
}
