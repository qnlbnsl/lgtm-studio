package testruns

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// The edit list, seed and maximum are server choices. Reservoir sampling
// keeps only four candidates even for an expression-heavy source file.
const mutationLimit = 4

type mutationEdit struct {
	offset, line int
	from, to     string
}

var mutationOperators = map[string]string{
	"==": "!=", "!=": "==", "===": "!==", "!==": "===",
	">": "<=", "<=": ">", "<": ">=", ">=": "<",
	"&&": "||", "||": "&&", "+": "-", "-": "+",
	"true": "false", "false": "true", "0": "1", "1": "0",
}

func mutationLanguage(name string) string {
	switch path.Ext(name) {
	case ".go":
		if !strings.HasSuffix(name, "_test.go") {
			return "go"
		}
	case ".ts", ".tsx", ".mts", ".cts":
		if !strings.HasSuffix(name, ".d.ts") {
			return "typescript"
		}
	}
	return ""
}

func mutationEdits(language string, source []byte) []mutationEdit {
	var edits []mutationEdit
	seen := 0
	random := rand.New(rand.NewPCG(19, 73))
	add := func(offset, line int, from string) {
		to, ok := mutationOperators[from]
		if !ok {
			// Decimal constants are safe to change without guessing the
			// bases, suffixes or separators of other numeric literals.
			value, err := strconv.ParseUint(from, 10, 32)
			if err != nil || strings.HasPrefix(from, "0") {
				return
			}
			to = strconv.FormatUint(value-1, 10)
		}
		seen++
		edit := mutationEdit{offset, line, from, to}
		if seen <= mutationLimit {
			edits = append(edits, edit)
		} else if i := random.IntN(seen); i < mutationLimit {
			edits[i] = edit
		}
	}
	switch language {
	case "go":
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, "", source, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		constants := func(values []ast.Expr) {
			for _, value := range values {
				pos := set.PositionFor(value.Pos(), false)
				switch v := value.(type) {
				case *ast.Ident:
					add(pos.Offset, pos.Line, v.Name)
				case *ast.BasicLit:
					add(pos.Offset, pos.Line, v.Value)
				}
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch expr := node.(type) {
			case *ast.BinaryExpr:
				pos := set.PositionFor(expr.OpPos, false)
				add(pos.Offset, pos.Line, expr.Op.String())
			case *ast.ReturnStmt:
				constants(expr.Results)
			case *ast.ValueSpec:
				constants(expr.Values)
			}
			return true
		})
	case "typescript":
		typeScriptEdits(source, add)
	}
	return edits
}

// Keep comments, strings, template literals and regular expressions opaque.
// Treat an ambiguous slash-delimited sequence as a literal. A missed edit is
// preferable to planting one in data. Recognize multi-character tokens before
// considering arithmetic and comparison operators.
var typeScriptToken = regexp.MustCompile(`^(?:\s+|//[^\n]*|/\*(?s:.*?)\*/|"(?:\\(?s:.)|[^"\\])*"|'(?:\\(?s:.)|[^'\\])*'|` +
	"`(?:\\\\(?s:.)|[^`\\\\])*`" +
	`|/(?:\\.|[^/\\\n])+/[a-z]*|[\w$]+|===|!==|==|!=|=>|<=|>=|\+\+|--|[+-]=|&&=?|\|\|=?|>>|<<|.)`)

func typeScriptEdits(source []byte, add func(int, int, string)) {
	prev := ""
	line := 1
	for i := 0; i < len(source); {
		token := typeScriptToken.Find(source[i:])
		if len(token) == 0 {
			return
		}
		start, tokenLine := i, line
		i += len(token)
		line += bytes.Count(token, []byte("\n"))
		if len(bytes.TrimSpace(token)) == 0 || bytes.HasPrefix(token, []byte("//")) || bytes.HasPrefix(token, []byte("/*")) {
			continue
		}
		word := string(token)
		switch word {
		case "<", ">":
			// Avoid angle brackets in generics, type arguments and markup.
			if start > 0 && i < len(source) && (source[start-1] == ' ' && source[i] == ' ' || source[i] >= '0' && source[i] <= '9') {
				add(start, tokenLine, word)
			}
		case "+", "-":
			if prev != "" && prev != "return" && !strings.ContainsAny(prev, "=({[,!?:+-*/<>|&") {
				add(start, tokenLine, word)
			}
		case "==", "!=", "===", "!==", "<=", ">=", "&&", "||":
			add(start, tokenLine, word)
		default:
			if prev == "return" || prev == "=>" || prev == "=" {
				add(start, tokenLine, word)
			}
		}
		prev = word
	}
}
