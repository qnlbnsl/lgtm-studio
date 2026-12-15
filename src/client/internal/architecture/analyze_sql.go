package architecture

import (
	"regexp"
	"strings"
)

// sqlAnalyzer reads SQL files: the tables that they define and the tables that they use.
type sqlAnalyzer struct{}

func init() { Register(sqlAnalyzer{}) }

// Languages implements Analyzer.
func (sqlAnalyzer) Languages() []string { return []string{LangSQL} }

var (
	sqlCreate = regexp.MustCompile(`(?is)^\s*create\s+(?:or\s+replace\s+)?(?:global\s+|local\s+)?(?:temp\s+|temporary\s+|unlogged\s+|materialized\s+|unique\s+|virtual\s+)*(table|view|index|function|procedure|type|trigger|sequence)\s+(?:concurrently\s+)?(?:if\s+not\s+exists\s+)?["` + "`" + `\[]?([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)?)`)
	sqlOn     = regexp.MustCompile(`(?is)\bon\s+(?:only\s+)?["` + "`" + `\[]?([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)?)`)
	sqlCTE    = regexp.MustCompile(`(?i)(?:\bwith\s+(?:recursive\s+)?|,\s*)["` + "`" + `]?([A-Za-z_][A-Za-z0-9_]*)["` + "`" + `]?\s*(?:\([^)]*\)\s*)?as\s+(?:not\s+materialized\s+|materialized\s+)?\(`)
)

// sqlUses finds the tables that a text of SQL names, as SQLStoreUses does, and leaves out the
// names that the statement gives its own subqueries.
func sqlUses(text string, line int, symbol string) []StoreUse {
	uses := SQLStoreUses(text, line, symbol)
	if len(uses) == 0 {
		return nil
	}
	matches := sqlCTE.FindAllStringSubmatch(text, 40)
	if len(matches) == 0 {
		return uses
	}
	own := map[string]bool{}
	for _, match := range matches {
		own[strings.ToLower(match[1])] = true
	}
	kept := uses[:0]
	for _, use := range uses {
		if !own[use.Name] || use.Defines {
			kept = append(kept, use)
		}
	}
	return kept
}

// sqlPart is one statement of a file with the line of its first word.
type sqlPart struct {
	text string
	line int
}

// sqlParts removes the comments of a SQL file and cuts it at the semicolons that are outside
// of texts and of bodies in dollar quotes. It also returns the leading comment.
func sqlParts(content []byte) ([]sqlPart, string) {
	var statements []sqlPart
	var current strings.Builder
	var leading []string
	line, start := 1, 0
	sawCode := false
	flush := func() {
		if text := current.String(); strings.TrimSpace(text) != "" {
			statements = append(statements, sqlPart{text: text, line: start})
		}
		current.Reset()
	}
	begin := func() {
		if current.Len() == 0 {
			start = line
		}
	}
	for i := 0; i < len(content); {
		c := content[i]
		switch {
		case c == '-' && i+1 < len(content) && content[i+1] == '-':
			end := i
			for end < len(content) && content[end] != '\n' {
				end++
			}
			if !sawCode {
				leading = append(leading, strings.TrimSpace(strings.TrimLeft(string(content[i:end]), "-")))
			}
			i = end
		case c == '/' && i+1 < len(content) && content[i+1] == '*':
			end := i + 2
			for end+1 < len(content) && !(content[end] == '*' && content[end+1] == '/') {
				if content[end] == '\n' {
					line++
					begin()
					current.WriteByte('\n')
				}
				end++
			}
			i = min(end+2, len(content))
		case c == '\'' || c == '"' || c == '`':
			begin()
			sawCode = true
			end := i + 1
			for end < len(content) {
				if content[end] == c {
					if c == '\'' && end+1 < len(content) && content[end+1] == '\'' {
						end += 2
						continue
					}
					break
				}
				if content[end] == '\n' {
					line++
				}
				end++
			}
			end = min(end+1, len(content))
			if c == '\'' {
				// The words of a text are not names of tables.
				current.WriteString("''")
				current.WriteString(strings.Repeat("\n", strings.Count(string(content[i:end]), "\n")))
			} else {
				current.Write(content[i:end])
			}
			i = end
		case c == '$':
			end := i + 1
			for end < len(content) && (content[end] == '_' || content[end] >= 'a' && content[end] <= 'z' || content[end] >= 'A' && content[end] <= 'Z' || content[end] >= '0' && content[end] <= '9') {
				end++
			}
			if end < len(content) && content[end] == '$' {
				tag := string(content[i : end+1])
				closing := strings.Index(string(content[end+1:]), tag)
				if closing >= 0 {
					begin()
					sawCode = true
					body := content[end+1 : end+1+closing]
					// The body of a function is read with its statement, without cutting at its semicolons.
					current.WriteString(strings.ReplaceAll(string(body), ";", " "))
					line += strings.Count(string(body), "\n")
					i = end + 1 + closing + len(tag)
					continue
				}
			}
			begin()
			current.WriteByte(c)
			i++
		case c == ';':
			flush()
			i++
		case c == '\n':
			if current.Len() > 0 {
				current.WriteByte('\n')
			}
			line++
			i++
		default:
			if c != ' ' && c != '\t' && c != '\r' {
				begin()
				sawCode = true
				current.WriteByte(c)
			} else if current.Len() > 0 {
				current.WriteByte(c)
			}
			i++
		}
	}
	flush()
	return statements, strings.Join(leading, " ")
}

// Analyze implements Analyzer.
func (sqlAnalyzer) Analyze(_, _ string, content []byte) *FileFacts {
	facts := &FileFacts{}
	statements, leading := sqlParts(content)
	facts.Doc = FirstSentence(leading)
	for _, statement := range statements {
		text := statement.text
		end := statement.line + strings.Count(strings.TrimRight(text, " \t\r\n"), "\n")
		if match := sqlCreate.FindStringSubmatch(text); match != nil {
			name := strings.ToLower(match[2])
			if i := strings.LastIndexByte(name, '.'); i >= 0 {
				name = name[i+1:]
			}
			kind := ""
			switch strings.ToLower(match[1]) {
			case "table", "view":
				kind = "table"
			case "function", "procedure":
				kind = "function"
			case "type":
				kind = "type"
			case "index":
				if on := sqlOn.FindStringSubmatch(text); on != nil && len(facts.StoreUses) < MaxStoreUses {
					table := strings.ToLower(on[1])
					if i := strings.LastIndexByte(table, '.'); i >= 0 {
						table = table[i+1:]
					}
					facts.StoreUses = append(facts.StoreUses, StoreUse{Kind: "table", Name: table, Line: statement.line, Write: true})
				}
			}
			if kind != "" && len(facts.Symbols) < MaxSymbols {
				facts.Symbols = append(facts.Symbols, Symbol{Name: name, Kind: kind, Line: statement.line, EndLine: end, Exported: true})
			}
		}
		if len(text) > 60<<10 {
			text = text[:60<<10]
		}
		for _, use := range sqlUses(text, statement.line, "") {
			if len(facts.StoreUses) < MaxStoreUses {
				facts.StoreUses = append(facts.StoreUses, use)
			}
		}
	}
	return facts
}
