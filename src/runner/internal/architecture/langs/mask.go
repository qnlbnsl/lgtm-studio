package langs

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf8"
)

// codeSpec says how a language writes its comments and its strings.
type codeSpec struct {
	// hash is true when "#" starts a comment, and slashes when "//" does.
	hash, slashes bool
	// block is true when "/*" and "*/" hold a comment, and nested when such comments nest.
	block, nested bool
	// quotes are the characters that open and close a string.
	quotes string
	// triple is true when three quotes open a string of several lines.
	triple bool
	// multiline is true when an ordinary string may run over several lines.
	multiline bool
	// char is true when a single quote holds one character, so that 'a in Rust is not a string.
	char bool
	// rawHash is true for the raw strings of Rust, such as r#"text"#.
	rawHash bool
	// verbatim is true for the strings of C# that start with @" and double their quotes.
	verbatim bool
	// php is true when code stands between "<?php" and "?>".
	php bool
}

// maskedCode is a file with its comments and the contents of its strings made blank.
type maskedCode struct {
	src []byte
	// code has the length of src. A comment and the content of a string are spaces in it. The
	// quotes of a string and every line break stay.
	code []byte
	// strings are the contents of the strings, in order.
	strings []span
	// comments are the comments, in order. A run of line comments is one comment.
	comments []span
	lines    lineIndex
}

const (
	maxMaskedStrings  = 200000
	maxMaskedComments = 100000
	// maxStringBytes is the longest string of several lines. A quote with no partner within this
	// distance is not a string.
	maxStringBytes = 64 << 10
)

func maskCode(src []byte, spec codeSpec) *maskedCode {
	m := &maskedCode{src: src, code: make([]byte, len(src)), lines: newLineIndex(src)}
	copy(m.code, src)
	n := len(src)
	lineRun := false
	blank := func(from, to int) {
		for k := from; k < to && k < n; k++ {
			if m.code[k] != '\n' {
				m.code[k] = ' '
			}
		}
	}
	comment := func(from, to int, line bool) {
		blank(from, to)
		if last := len(m.comments) - 1; line && lineRun && last >= 0 {
			gap := src[m.comments[last].end:from]
			if bytes.Count(gap, []byte{'\n'}) == 1 && len(bytes.TrimSpace(gap)) == 0 {
				m.comments[last].end = int32(to)
				return
			}
		}
		lineRun = line
		if len(m.comments) < maxMaskedComments {
			m.comments = append(m.comments, span{int32(from), int32(to)})
		}
	}
	text := func(from, to int) {
		blank(from, to)
		if len(m.strings) < maxMaskedStrings {
			m.strings = append(m.strings, span{int32(from), int32(to)})
		}
	}
	i := 0
	if spec.php {
		open := bytes.Index(src, []byte("<?"))
		if open < 0 {
			blank(0, n)
			return m
		}
		blank(0, open)
		i = open
	}
	for i < n {
		c := src[i]
		switch {
		case spec.php && c == '?' && i+1 < n && src[i+1] == '>':
			open := bytes.Index(src[i+2:], []byte("<?"))
			if open < 0 {
				blank(i+2, n)
				return m
			}
			blank(i+2, i+2+open)
			i += 2 + open
		case c == '#' && spec.hash && !(spec.php && i+1 < n && src[i+1] == '['):
			end := bytes.IndexByte(src[i:], '\n')
			if end < 0 {
				end = n - i
			}
			comment(i, i+end, true)
			i += end
		case c == '/' && spec.slashes && i+1 < n && src[i+1] == '/':
			end := bytes.IndexByte(src[i:], '\n')
			if end < 0 {
				end = n - i
			}
			comment(i, i+end, true)
			i += end
		case c == '/' && spec.block && i+1 < n && src[i+1] == '*':
			end := blockCommentEnd(src, i, spec.nested)
			comment(i, end, false)
			i = end
		case spec.rawHash && c == 'r' && i+1 < n && (src[i+1] == '"' || src[i+1] == '#') && (i == 0 || !isIdentPart(src[i-1])):
			hashes := 0
			j := i + 1
			for j < n && src[j] == '#' {
				hashes++
				j++
			}
			if j >= n || src[j] != '"' || hashes > 16 {
				i++
				continue
			}
			closing := append([]byte{'"'}, bytes.Repeat([]byte{'#'}, hashes)...)
			end := bytes.Index(src[j+1:], closing)
			if end < 0 {
				end = n - j - 1
			}
			text(j+1, j+1+end)
			i = min(n, j+1+end+len(closing))
		case spec.verbatim && c == '@' && i+1 < n && src[i+1] == '"':
			j := i + 2
			for j < n {
				if src[j] == '"' {
					if j+1 < n && src[j+1] == '"' {
						j += 2
						continue
					}
					break
				}
				j++
			}
			text(i+2, j)
			i = min(n, j+1)
		case bytes.IndexByte([]byte(spec.quotes), c) >= 0:
			if spec.triple && i+2 < n && src[i+1] == c && src[i+2] == c {
				end := bytes.Index(src[i+3:], []byte{c, c, c})
				if end < 0 {
					end = n - i - 3
				}
				text(i+3, i+3+end)
				i = min(n, i+end+6)
				continue
			}
			if spec.char && c == '\'' {
				// One character between single quotes, or an escape. Anything else is a lifetime or a label.
				// The character is made blank, because it may be a quote or a brace.
				size := 1
				if i+1 < n && src[i+1] >= 0x80 {
					_, size = utf8.DecodeRune(src[i+1 : min(n, i+5)])
				}
				switch {
				case i+1+size < n && src[i+1] != '\\' && src[i+1] != '\n' && src[i+1+size] == '\'':
					for at := i + 1; at < i+1+size; at++ {
						m.code[at] = ' '
					}
					i += size + 2
				case i+2 < n && src[i+1] == '\\':
					end := bytes.IndexByte(src[i+3:min(n, i+13)], '\'')
					if end < 0 {
						i++
					} else {
						for at := i + 1; at < i+3+end; at++ {
							m.code[at] = ' '
						}
						i += end + 4
					}
				default:
					i++
				}
				continue
			}
			end := stringEnd(src, i, spec.multiline)
			if end < 0 {
				i++
				continue
			}
			text(i+1, end)
			i = min(n, end+1)
		default:
			i++
		}
	}
	return m
}

// blockCommentEnd returns the index after the block comment that starts at i.
func blockCommentEnd(src []byte, i int, nested bool) int {
	if !nested {
		end := bytes.Index(src[i+2:], []byte("*/"))
		if end < 0 {
			return len(src)
		}
		return i + end + 4
	}
	depth := 0
	for j := i; j+1 < len(src); j++ {
		switch {
		case src[j] == '/' && src[j+1] == '*':
			depth++
			j++
		case src[j] == '*' && src[j+1] == '/':
			depth--
			j++
			if depth == 0 {
				return j + 1
			}
		}
	}
	return len(src)
}

// stringEnd returns the index of the quote that closes the string that opens at i, or -1 when
// the quote at i opens no string.
func stringEnd(src []byte, i int, multiline bool) int {
	quote := src[i]
	limit := len(src)
	if multiline && limit > i+maxStringBytes {
		limit = i + maxStringBytes
	}
	for j := i + 1; j < limit; j++ {
		switch src[j] {
		case quote:
			return j
		case '\\':
			j++
		case '\n':
			if !multiline {
				// The string never closed. Its line is still taken as its text.
				return j
			}
		}
	}
	if multiline {
		return -1
	}
	return len(src)
}

// text returns the content of a string.
func (m *maskedCode) text(at int) string {
	s := m.strings[at]
	if s.end-s.start > maxLiteral {
		return ""
	}
	return string(m.src[s.start:s.end])
}

// stringAt returns the index of the first string that starts at or after an offset, or -1.
func (m *maskedCode) stringAt(offset int) int {
	at := sort.Search(len(m.strings), func(i int) bool { return int(m.strings[i].start) >= offset })
	if at >= len(m.strings) {
		return -1
	}
	return at
}

// firstString returns the content of the first string that lies between two offsets.
func (m *maskedCode) firstString(from, to int) (string, bool) {
	at := m.stringAt(from)
	if at < 0 || int(m.strings[at].start) > to {
		return "", false
	}
	return m.text(at), true
}

// callee returns the name before the bracket that opens the call in which a string is the first
// argument, such as "Command::new" for Command::new("git"). It is empty when the string is not a
// first argument.
func (m *maskedCode) callee(at int) string {
	i := int(m.strings[at].start) - 2
	for steps := 0; i >= 0 && steps < 8 && (m.code[i] == ' ' || m.code[i] == '[' || m.code[i] == '&' || m.code[i] == 'f' || m.code[i] == 'r' || m.code[i] == 'b' || m.code[i] == '$' || m.code[i] == '@'); steps++ {
		if c := m.code[i]; (c == 'f' || c == 'r' || c == 'b') && i > 0 && isIdentPart(m.code[i-1]) {
			break
		}
		i--
	}
	if i < 0 || m.code[i] != '(' {
		return ""
	}
	end := i
	i--
	for i >= 0 && end-i < 64 && (isIdentPart(m.code[i]) || m.code[i] == '.' || m.code[i] == ':' || m.code[i] == '\\' || m.code[i] == '!' || m.code[i] == '?') {
		i--
	}
	return string(m.code[i+1 : end])
}

// commentBefore returns the comment that ends directly before the line of an offset.
func (m *maskedCode) commentBefore(offset int) string {
	line := m.lines.line(offset)
	if line < 2 {
		return ""
	}
	lineStart := int(m.lines.starts[line-1])
	at := sort.Search(len(m.comments), func(i int) bool { return int(m.comments[i].end) > lineStart })
	if at == 0 {
		return ""
	}
	comment := m.comments[at-1]
	gap := m.src[comment.end:lineStart]
	if len(bytes.TrimSpace(gap)) != 0 || bytes.Count(gap, []byte{'\n'}) > 1 {
		return ""
	}
	// A comment at the end of a line of code describes that line and not the next.
	start := int(comment.start)
	before := m.code[int(m.lines.starts[m.lines.line(start)-1]):start]
	if len(bytes.TrimSpace(before)) != 0 {
		return ""
	}
	return string(m.src[comment.start:comment.end])
}

// leadingDoc returns the first sentence of the first comment that speaks to a reader and stands
// before the code.
func (m *maskedCode) leadingDoc(f *factSet) string {
	firstCode := len(m.code)
	for i, c := range m.code {
		if !isSpace(c) {
			firstCode = i
			break
		}
	}
	if rest := m.code[firstCode:]; bytes.HasPrefix(rest, []byte("<?")) {
		// The tag that opens a file of PHP is not code of the file.
		firstCode += 2
		for firstCode < len(m.code) && isIdentPart(m.code[firstCode]) {
			firstCode++
		}
		for firstCode < len(m.code) && isSpace(m.code[firstCode]) {
			firstCode++
		}
	}
	doc := ""
	for at, comment := range m.comments {
		if at >= 6 || int(comment.start) > firstCode && at > 0 {
			break
		}
		text := string(m.src[comment.start:comment.end])
		if generatedComment(text) {
			f.hint("generated")
			continue
		}
		if int(comment.start) <= firstCode && deprecatedComment(text) {
			f.hint("deprecated")
		}
		// The first lines of a run of line comments may speak to a tool.
		for tries := 0; tries < 4; tries++ {
			end := strings.IndexByte(text, '\n')
			if end < 0 || !directiveComment(text[:end]) && !strings.HasPrefix(text, "#!") {
				break
			}
			text = text[end+1:]
		}
		if int(comment.start) > firstCode || doc != "" || directiveComment(text) || len(text) > 1 && text[1] == '!' {
			continue
		}
		doc = docSentence(text)
	}
	return doc
}

// lineOf returns the code of a line, from 1, without its line break, and the offset of its start.
func (m *maskedCode) lineOf(line int) ([]byte, int) {
	start := int(m.lines.starts[line-1])
	end := len(m.code)
	if line < len(m.lines.starts) {
		end = int(m.lines.starts[line]) - 1
	}
	if end > start && m.code[end-1] == '\r' {
		end--
	}
	return m.code[start:end], start
}

// blocks holds, for a language with braces, the depth at the start of each line and the line on
// which the first brace that a line opens is closed.
type blocks struct {
	depth []int32
	end   []int32
}

func (m *maskedCode) blocks() blocks {
	count := len(m.lines.starts)
	b := blocks{depth: make([]int32, count+2), end: make([]int32, count+2)}
	type opened struct{ line int32 }
	var stack []opened
	line := int32(1)
	b.depth[1] = 0
	for _, c := range m.code {
		switch c {
		case '\n':
			line++
			b.depth[line] = int32(len(stack))
		case '{':
			stack = append(stack, opened{line})
		case '}':
			if depth := len(stack); depth > 0 {
				open := stack[depth-1].line
				stack = stack[:depth-1]
				// The outermost brace that a line opens closes last, so the last write stands.
				b.end[open] = line
			}
		}
	}
	return b
}

// bodyEnd returns the last line of the definition that starts on a line: the line that closes
// the first brace opened at the depth of the definition, or the line itself when it has no body.
// The head of a definition may run over several lines while a round bracket is open or while the
// next line starts with a word that continues it.
func (b blocks) bodyEnd(m *maskedCode, line int) int {
	base := b.depth[line]
	balance := 0
	for at := line; at < len(b.end)-1 && at <= line+12; at++ {
		code, _ := m.lineOf(at)
		trimmed := bytes.TrimSpace(code)
		if at > line {
			if b.depth[at] != base {
				break
			}
			if balance <= 0 && !continuesHead(trimmed) {
				break
			}
		}
		if b.end[at] != 0 {
			return int(b.end[at])
		}
		if len(trimmed) > 0 && trimmed[len(trimmed)-1] == ';' {
			return at
		}
		if len(code) > 4096 {
			code = code[:4096]
		}
		balance += bytes.Count(code, []byte{'('}) - bytes.Count(code, []byte{')'})
	}
	return line
}

// continuesHead reports whether a line continues the head of the definition above it.
func continuesHead(trimmed []byte) bool {
	if len(trimmed) == 0 {
		return false
	}
	switch trimmed[0] {
	case '{', ':', ',', ')', '=', '|', '&', '-', '<', '>', '.':
		return true
	}
	for _, word := range []string{"where", "throws", "extends", "implements", "with", "permits"} {
		if bytes.HasPrefix(trimmed, []byte(word)) {
			return true
		}
	}
	return false
}
