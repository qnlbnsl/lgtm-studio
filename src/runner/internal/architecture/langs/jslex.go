package langs

import "bytes"

// The kinds of a token of TypeScript and JavaScript.
const (
	tkIdent uint8 = iota + 1
	tkNumber
	tkString
	// tkTemplate covers a whole template literal. The tokens of its variable parts follow it, each
	// part between a "{" and a "}".
	tkTemplate
	tkRegex
	tkPunct
	// tkJSXOpen covers the name of an opening tag. The name is empty for a fragment.
	tkJSXOpen
	// tkJSXAttr covers the name of an attribute of an opening tag.
	tkJSXAttr
	// tkJSXEnd ends an opening tag. Its ch is '/' for a tag that closes itself, and '>' otherwise.
	tkJSXEnd
)

// The ch of a punctuation of more than one character.
const (
	chArrow   = 'A' // =>
	chSpread  = 'E' // ...
	chChain   = 'Q' // ?.
	chCompare = 'c' // == === != !== <= >=
	chLogic   = 'o' // && || ??
)

// tok is one token. The ch of a punctuation of one character is that character.
type tok struct {
	start, end int32
	kind, ch   uint8
}

// maxTokens bounds the memory of one file. The tokens past it are not read.
const maxTokens = 1 << 20

// The frames of the lexer's stack. A frame says what a closing brace returns to.
const (
	frBrace    uint8 = iota + 1 // a brace of code
	frTemplate                  // a variable part of a template literal
	frJSXTag                    // an expression among the attributes of a tag
	frJSXChild                  // an expression among the children of an element
	frJSXElem                   // an element whose children are being read
)

type lexFrame struct {
	kind uint8
	tok  int32
}

// The states of the reader of JSX, the syntax that writes the elements of a page inside JavaScript.
const (
	jsxTag = iota
	jsxChildren
	jsxAfter
)

// jsComment is one comment, or one run of line comments, with the number of tokens before it.
type jsComment struct {
	span
	before int32
	line   bool
}

type jsLexer struct {
	src []byte
	// jsx is true for a file that may hold JSX, and ts is true for TypeScript.
	jsx, ts bool
	toks    []tok
	// docs maps a token to the comment that stands directly before it.
	docs     map[int32]span
	comments []jsComment
	// closes holds, for each closing tag of an element, the number of tokens before it.
	closes []int32
	stack  []lexFrame
	// noRegexUntil is the end of a line on which a regular expression literal did not close.
	noRegexUntil int
	// afterValue is the number of tokens at the moment a template literal closed.
	afterValue int
	doc        jsComment
	hasDoc     bool
	shebang    bool
}

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c >= 0x80
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || c >= '0' && c <= '9'
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func (lx *jsLexer) emit(kind, ch uint8, start, end int) {
	if lx.hasDoc {
		gap := lx.src[lx.doc.end:start]
		if first := bytes.IndexByte(gap, '\n'); first < 0 || bytes.IndexByte(gap[first+1:], '\n') < 0 {
			if len(lx.docs) < 50000 {
				lx.docs[int32(len(lx.toks))] = lx.doc.span
			}
		}
		lx.hasDoc = false
	}
	lx.toks = append(lx.toks, tok{int32(start), int32(end), kind, ch})
}

func (lx *jsLexer) comment(start, end int, line bool) {
	if line && lx.hasDoc && lx.doc.line && lx.doc.before == int32(len(lx.toks)) {
		gap := lx.src[lx.doc.end:start]
		if bytes.Count(gap, []byte{'\n'}) == 1 && len(bytes.TrimSpace(gap)) == 0 {
			lx.doc.end = int32(end)
			if n := len(lx.comments); n > 0 && lx.comments[n-1].start == lx.doc.start {
				lx.comments[n-1].end = int32(end)
			}
			return
		}
	}
	lx.doc = jsComment{span{int32(start), int32(end)}, int32(len(lx.toks)), line}
	lx.hasDoc = true
	if len(lx.comments) < 12 {
		lx.comments = append(lx.comments, lx.doc)
	}
}

// regexAllowed reports whether a slash at this place starts a regular expression literal.
func (lx *jsLexer) regexAllowed() bool {
	n := len(lx.toks)
	if n == 0 {
		return true
	}
	if lx.afterValue == n {
		return false
	}
	last := lx.toks[n-1]
	switch last.kind {
	case tkIdent:
		return jsOperatorWords[string(lx.src[last.start:last.end])]
	case tkPunct:
		return last.ch != ')' && last.ch != ']'
	}
	return false
}

// jsOperatorWords are the words after which an expression starts.
var jsOperatorWords = map[string]bool{
	"return": true, "typeof": true, "instanceof": true, "in": true, "of": true, "new": true, "delete": true,
	"void": true, "throw": true, "case": true, "do": true, "else": true, "yield": true, "await": true,
}

// jsxAllowed reports whether a "<" at this place starts an element.
func (lx *jsLexer) jsxAllowed(i int) bool {
	src := lx.src
	if i+1 >= len(src) || !(isIdentStart(src[i+1]) || src[i+1] == '>') {
		return false
	}
	n := len(lx.toks)
	if n > 0 {
		if lx.afterValue == n {
			return false
		}
		last := lx.toks[n-1]
		switch last.kind {
		case tkIdent:
			switch string(src[last.start:last.end]) {
			case "return", "yield", "default", "else", "do":
			default:
				return false
			}
		case tkPunct:
			switch last.ch {
			case '(', ',', '=', ':', '?', '[', '{', chArrow, chLogic, ';', '!':
			default:
				return false
			}
		default:
			return false
		}
	}
	if !lx.ts || src[i+1] == '>' {
		return true
	}
	// A type parameter list of TypeScript looks like an opening tag. It is told apart by what
	// follows the first name.
	j := i + 1
	for j < len(src) && isIdentPart(src[j]) {
		j++
	}
	name := src[i+1 : j]
	for j < len(src) && isSpace(src[j]) {
		j++
	}
	if j >= len(src) {
		return true
	}
	switch {
	case src[j] == ',' || src[j] == '=':
		return false
	case bytes.HasPrefix(src[j:], []byte("extends")) && j+7 < len(src) && isSpace(src[j+7]):
		return false
	case src[j] == '>' && typeParameterName(name):
		k := j + 1
		for k < len(src) && (src[k] == ' ' || src[k] == '\t') {
			k++
		}
		return k >= len(src) || src[k] != '('
	}
	return true
}

// typeParameterName reports whether a name looks like a type parameter, such as T, K2 or TValue.
func typeParameterName(name []byte) bool {
	if len(name) == 0 || name[0] < 'A' || name[0] > 'Z' {
		return false
	}
	if len(name) == 1 {
		return true
	}
	if name[0] == 'T' && name[1] >= 'A' && name[1] <= 'Z' {
		return true
	}
	for _, c := range name[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// lexScript reads the tokens of a file of TypeScript or JavaScript.
func lexScript(src []byte, jsx, ts bool) *jsLexer {
	lx := &jsLexer{src: src, jsx: jsx, ts: ts, docs: map[int32]span{}, afterValue: -1}
	lx.toks = make([]tok, 0, min(len(src)/5+16, maxTokens))
	lx.run()
	return lx
}

func (lx *jsLexer) run() {
	src := lx.src
	n := len(src)
	i := 0
	if n >= 2 && src[0] == '#' && src[1] == '!' {
		lx.shebang = true
		if end := bytes.IndexByte(src, '\n'); end >= 0 {
			i = end
		} else {
			i = n
		}
	}
	for i < n && len(lx.toks) < maxTokens {
		c := src[i]
		switch {
		case isSpace(c):
			i++
		case c == '/':
			switch {
			case i+1 < n && src[i+1] == '/':
				end := bytes.IndexByte(src[i:], '\n')
				if end < 0 {
					end = n - i
				}
				lx.comment(i, i+end, true)
				i += end
			case i+1 < n && src[i+1] == '*':
				end := bytes.Index(src[i+2:], []byte("*/"))
				if end < 0 {
					lx.comment(i, n, false)
					i = n
				} else {
					lx.comment(i, i+end+4, false)
					i += end + 4
				}
			default:
				if end := lx.regex(i); end > 0 {
					lx.emit(tkRegex, 0, i, end)
					i = end
				} else {
					lx.emit(tkPunct, '/', i, i+1)
					i++
				}
			}
		case c == '"' || c == '\'':
			end := lx.quoted(i)
			lx.emit(tkString, 0, i, end)
			i = end
		case c == '`':
			lx.emit(tkTemplate, 0, i, i+1)
			i = lx.template(i+1, len(lx.toks)-1)
		case isIdentStart(c):
			j := i + 1
			for j < n && isIdentPart(src[j]) {
				j++
			}
			lx.emit(tkIdent, 0, i, j)
			i = j
		case c >= '0' && c <= '9' || c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9':
			j := i + 1
			for j < n && (isIdentPart(src[j]) || src[j] == '.' && j+1 < n && src[j+1] >= '0' && src[j+1] <= '9') {
				j++
			}
			lx.emit(tkNumber, 0, i, j)
			i = j
		case c == '{':
			lx.stack = append(lx.stack, lexFrame{frBrace, 0})
			lx.emit(tkPunct, '{', i, i+1)
			i++
		case c == '}':
			lx.emit(tkPunct, '}', i, i+1)
			i++
			if depth := len(lx.stack); depth > 0 {
				frame := lx.stack[depth-1]
				switch frame.kind {
				case frBrace:
					lx.stack = lx.stack[:depth-1]
				case frTemplate:
					lx.stack = lx.stack[:depth-1]
					i = lx.template(i, int(frame.tok))
				case frJSXTag:
					lx.stack = lx.stack[:depth-1]
					i = lx.readJSX(i, jsxTag)
				case frJSXChild:
					lx.stack = lx.stack[:depth-1]
					i = lx.readJSX(i, jsxChildren)
				}
			}
		case c == '<' && lx.jsx && lx.jsxAllowed(i):
			j := lx.tagName(i + 1)
			lx.emit(tkJSXOpen, 0, i+1, j)
			i = lx.readJSX(j, jsxTag)
		default:
			i = lx.punct(i)
		}
	}
	// A template literal that never closed ends where the tokens end.
	for _, frame := range lx.stack {
		if frame.kind == frTemplate && int(frame.tok) < len(lx.toks) {
			lx.toks[frame.tok].end = int32(n)
		}
	}
}

func (lx *jsLexer) punct(i int) int {
	src := lx.src
	n := len(src)
	c := src[i]
	next := byte(0)
	if i+1 < n {
		next = src[i+1]
	}
	switch {
	case c == '=' && next == '>':
		lx.emit(tkPunct, chArrow, i, i+2)
		return i + 2
	case c == '.' && next == '.' && i+2 < n && src[i+2] == '.':
		lx.emit(tkPunct, chSpread, i, i+3)
		return i + 3
	case c == '?' && next == '.' && !(i+2 < n && src[i+2] >= '0' && src[i+2] <= '9'):
		lx.emit(tkPunct, chChain, i, i+2)
		return i + 2
	case (c == '=' || c == '!') && next == '=':
		j := i + 2
		if j < n && src[j] == '=' {
			j++
		}
		lx.emit(tkPunct, chCompare, i, j)
		return j
	case (c == '<' || c == '>') && next == '=':
		lx.emit(tkPunct, chCompare, i, i+2)
		return i + 2
	case (c == '&' || c == '|' || c == '?') && next == c:
		lx.emit(tkPunct, chLogic, i, i+2)
		return i + 2
	}
	lx.emit(tkPunct, c, i, i+1)
	return i + 1
}

// quoted returns the end of the string literal that starts at i. A literal that does not close
// ends at the end of its line.
func (lx *jsLexer) quoted(i int) int {
	src := lx.src
	quote := src[i]
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case quote:
			return j + 1
		case '\\':
			j++
		case '\n':
			return j
		}
	}
	return len(src)
}

// regex returns the end of the regular expression literal that starts at i, or zero when the
// slash is a division.
func (lx *jsLexer) regex(i int) int {
	if i < lx.noRegexUntil || !lx.regexAllowed() {
		return 0
	}
	src := lx.src
	class := false
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case '[':
			class = true
		case ']':
			class = false
		case '\n':
			lx.noRegexUntil = j
			return 0
		case '/':
			if !class {
				j++
				for j < len(src) && isIdentPart(src[j]) {
					j++
				}
				return j
			}
		}
	}
	lx.noRegexUntil = len(src)
	return 0
}

// template reads the text of a template literal from i. It returns where code continues: after
// the closing mark, or inside a variable part.
func (lx *jsLexer) template(i, open int) int {
	src := lx.src
	for j := i; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case '`':
			lx.toks[open].end = int32(j + 1)
			lx.afterValue = len(lx.toks)
			return j + 1
		case '$':
			if j+1 < len(src) && src[j+1] == '{' {
				lx.stack = append(lx.stack, lexFrame{frTemplate, int32(open)})
				lx.emit(tkPunct, '{', j+1, j+2)
				return j + 2
			}
		}
	}
	lx.toks[open].end = int32(len(src))
	return len(src)
}

// tagName returns the end of the name of a tag that starts at i.
func (lx *jsLexer) tagName(i int) int {
	src := lx.src
	for i < len(src) && (isIdentPart(src[i]) || src[i] == '.' || src[i] == '-' || src[i] == ':') {
		i++
	}
	return i
}

// readJSX reads tags and text from i until code starts again. It returns where the code starts.
// It keeps no state on Go's stack, so an element of any depth is read in a loop.
func (lx *jsLexer) readJSX(i, state int) int {
	src := lx.src
	n := len(src)
	for i < n && len(lx.toks) < maxTokens {
		switch state {
		case jsxTag:
			c := src[i]
			switch {
			case isSpace(c) || c == '=':
				i++
			case c == '>':
				lx.emit(tkJSXEnd, '>', i, i+1)
				lx.stack = append(lx.stack, lexFrame{frJSXElem, 0})
				i++
				state = jsxChildren
			case c == '/' && i+1 < n && src[i+1] == '>':
				lx.emit(tkJSXEnd, '/', i, i+2)
				i += 2
				state = jsxAfter
			case c == '{':
				lx.emit(tkPunct, '{', i, i+1)
				lx.stack = append(lx.stack, lexFrame{frJSXTag, 0})
				return i + 1
			case c == '"' || c == '\'':
				end := bytes.IndexByte(src[i+1:], c)
				if end < 0 {
					return n
				}
				lx.emit(tkString, 0, i, i+end+2)
				i += end + 2
			case isIdentStart(c):
				j := lx.tagName(i)
				lx.emit(tkJSXAttr, 0, i, j)
				i = j
			default:
				i++
			}
		case jsxChildren:
			next := bytes.IndexAny(src[i:], "<{")
			if next < 0 {
				return n
			}
			i += next
			if src[i] == '{' {
				lx.emit(tkPunct, '{', i, i+1)
				lx.stack = append(lx.stack, lexFrame{frJSXChild, 0})
				return i + 1
			}
			switch {
			case i+1 < n && src[i+1] == '/':
				end := bytes.IndexByte(src[i:], '>')
				if end < 0 {
					return n
				}
				i += end + 1
				if depth := len(lx.stack); depth > 0 && lx.stack[depth-1].kind == frJSXElem {
					lx.stack = lx.stack[:depth-1]
				}
				if len(lx.closes) < maxTokens/8 {
					lx.closes = append(lx.closes, int32(len(lx.toks)))
				}
				state = jsxAfter
			case i+1 < n && (isIdentStart(src[i+1]) || src[i+1] == '>'):
				j := lx.tagName(i + 1)
				lx.emit(tkJSXOpen, 0, i+1, j)
				i = j
				state = jsxTag
			default:
				i++
			}
		case jsxAfter:
			if depth := len(lx.stack); depth > 0 && lx.stack[depth-1].kind == frJSXElem {
				state = jsxChildren
				continue
			}
			lx.afterValue = len(lx.toks)
			return i
		}
	}
	return i
}

// matchBrackets pairs the brackets of the tokens. An entry is the index of the partner, or -1.
func matchBrackets(toks []tok) []int32 {
	match := make([]int32, len(toks))
	var stack []int32
	for i, t := range toks {
		match[i] = -1
		if t.kind != tkPunct {
			continue
		}
		switch t.ch {
		case '(', '[', '{':
			stack = append(stack, int32(i))
		case ')', ']':
			open := byte('(')
			if t.ch == ']' {
				open = '['
			}
			if depth := len(stack); depth > 0 && toks[stack[depth-1]].ch == open {
				match[i] = stack[depth-1]
				match[stack[depth-1]] = int32(i)
				stack = stack[:depth-1]
			}
		case '}':
			// A brace closes every round and square bracket that is still open inside it.
			for len(stack) > 0 && toks[stack[len(stack)-1]].ch != '{' {
				stack = stack[:len(stack)-1]
			}
			if depth := len(stack); depth > 0 {
				match[i] = stack[depth-1]
				match[stack[depth-1]] = int32(i)
				stack = stack[:depth-1]
			}
		}
	}
	return match
}
