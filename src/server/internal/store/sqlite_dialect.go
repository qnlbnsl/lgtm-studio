package store

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// sqliteSQL translates the SQL vocabulary used by the server. Only the
// server's query text passes through here. Values stay bound by index, even
// when a query uses an argument more than once or in a different order.
// Translate tokens so that quoted text, identifiers and comments cannot
// accidentally introduce parameters or keywords.
func sqliteSQL(query string) string {
	return sqliteSQLAt(query, time.Now().UTC().Format(sqliteTimeLayout))
}

// The server's own query text repeats for as long as it runs, so its translation is kept. A query that is put
// together from parts can take many forms, so the kept texts are dropped when there are too many of them.
var sqliteTranslations = struct {
	sync.Mutex
	byQuery map[string]string
}{byQuery: make(map[string]string)}

const (
	maxSQLiteTranslations = 4096
	// sqliteStarted stands for the start of the transaction in a kept translation. No query has a zero byte.
	sqliteStarted = "\x00started\x00"
)

func sqliteSQLAt(query, started string) string {
	sqliteTranslations.Lock()
	sql, known := sqliteTranslations.byQuery[query]
	sqliteTranslations.Unlock()
	if !known {
		sql = sqliteTranslate(query)
		sqliteTranslations.Lock()
		if len(sqliteTranslations.byQuery) >= maxSQLiteTranslations {
			clear(sqliteTranslations.byQuery)
		}
		sqliteTranslations.byQuery[query] = sql
		sqliteTranslations.Unlock()
	}
	return strings.ReplaceAll(sql, sqliteStarted, started)
}

func sqliteTranslate(query string) string {
	tokens := sqliteTokens(query)
	// PostgreSQL fixes these three expressions at transaction start.
	// Replace only complete tokens. Quoted text and identifiers stay intact.
	out := tokens[:0]
	for len(tokens) > 0 {
		word := tokens[0]
		tokens = tokens[1:]
		switch {
		case word == "current_timestamp":
			word = "'" + sqliteStarted + "'"
		case (word == "now" || word == "transaction_timestamp") && len(tokens) >= 2 && tokens[0] == "(" && tokens[1] == ")":
			word = "'" + sqliteStarted + "'"
			tokens = tokens[2:]
		}
		out = append(out, word)
	}
	tokens = out
	// Some maintenance queries batch several statements. Scope rewrites
	// of a WITH or DISTINCT ON clause to its own statement.
	if !slices.Contains(tokens, ";") {
		return sqliteStatement(tokens)
	}
	var sql strings.Builder
	for {
		stmt, rest, more := sqliteCut(tokens, ";")
		sql.WriteString(sqliteStatement(stmt))
		if !more {
			return sql.String()
		}
		sql.WriteString("; ")
		tokens = rest
	}
}

func sqliteStatement(tokens []string) string {
	if len(tokens) > 0 && tokens[0] == "with" {
		tokens = sqliteWriteCTE(tokens)
	}
	if len(tokens) > 6 && tokens[0] == "select" && tokens[1] == "distinct" && tokens[2] == "on" {
		return sqliteDistinctOn(tokens)
	}
	return sqliteRender(tokens)
}

var sqliteToken = regexp.MustCompile(`(?s)--[^\n]*|/\*.*?\*/|[Ee]?'(?:''|[^'])*'|"(?:""|[^"])*"|\$[0-9]+|[a-zA-Z_][a-zA-Z_0-9]*(?:\.[a-zA-Z_][a-zA-Z_0-9]*)?|[0-9]+(?:\.[0-9]+)?|::\w+(?:\[\])?|<=|>=|<>|!=|=>|->>|->|\|\||&&|@>|\S`)

func sqliteTokens(query string) []string {
	tokens := sqliteToken.FindAllString(query, -1)
	out := tokens[:0]
	for _, t := range tokens {
		switch {
		case strings.HasPrefix(t, "--"), strings.HasPrefix(t, "/*"):
			continue
		case t[0] == '$':
			t = "?" + t[1:]
		case t[0] == '\'', t[0] == '"', strings.HasPrefix(t, "E'"):
		default:
			t = strings.ToLower(t)
			if strings.HasSuffix(t, ".commit") {
				t = strings.TrimSuffix(t, "commit") + `"commit"`
			}
		}
		out = append(out, t)
	}
	return out
}

// sqliteEnd returns the index just past the balanced expression beginning
// at t[0]. Leave malformed SQL to SQLite for error reporting.
func sqliteEnd(t []string) int {
	depth := 0
	for i, word := range t {
		switch word {
		case "(", "[":
			depth++
		case ")", "]":
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return 0
}

type sqlitePattern struct {
	source      []string
	replacement string
}

// Match complete SQL expressions. The replacements are native SQLite SQL.
// Index by first token to keep the common path independent of rule count.
func sqlitePatterns(pairs ...string) map[string][]sqlitePattern {
	patterns := make(map[string][]sqlitePattern)
	for i := 0; i < len(pairs); i += 2 {
		source := sqliteTokens(pairs[i])
		patterns[source[0]] = append(patterns[source[0]], sqlitePattern{source, pairs[i+1]})
	}
	return patterns
}

func sqliteRender(tokens []string) string {
	out := make([]string, 0, len(tokens))
next:
	for len(tokens) > 0 {
		word := tokens[0]
		for _, p := range sqliteExpressions[word] {
			if len(tokens) >= len(p.source) && slices.Equal(tokens[:len(p.source)], p.source) {
				out = append(out, p.replacement)
				tokens = tokens[len(p.source):]
				continue next
			}
		}
		rest := tokens[1:]
		switch word {
		case "::text", "::text[]", "::integer", "::integer[]", "::bigint", "::bigint[]", "::boolean", "::bytea", "::bytea[]", "::smallint", "::timestamptz", "::int", "::int4", "::numeric":
			// The store binds scalar parameters using the target SQLite type.
			tokens = rest
			continue
		case "pg_advisory_xact_lock", "pg_advisory_xact_lock_shared":
			// The immediate transaction already excludes every other
			// writer. Replace only the lock expression, preserving any
			// other statements or columns in the query.
			if len(rest) > 0 && rest[0] == "(" {
				if n := sqliteEnd(rest); n > 0 {
					word = "1"
					rest = rest[n:]
				}
			}
		case "for":
			if n := sqliteRowLock(rest); n > 0 {
				tokens = rest[n:]
				continue
			}
		case "update":
			if len(rest) >= 3 && rest[2] == "set" && rest[1] != "as" {
				word = "update " + rest[0] + " as " + rest[1]
				rest = rest[2:]
			}
		case "delete":
			if len(rest) >= 4 && rest[0] == "from" && (rest[3] == "where" || rest[3] == "using") {
				word = "delete from " + rest[1] + " as " + rest[2]
				rest = rest[3:]
				if rest[0] == "using" {
					// The server's DELETE USING predicates are all existential.
					n := slices.Index(rest, ";")
					if n < 0 {
						n = len(rest)
					}
					word += " where exists (select 1 from " + sqliteRender(rest[1:n]) + ")"
					rest = rest[n:]
				}
			}
		case "to_regclass":
			if len(rest) >= 3 && rest[0] == "(" && rest[2] == ")" {
				word = "(select name from sqlite_schema where type='table' and name=" + rest[1] + ")"
				rest = rest[3:]
			}
		case "=", "<>":
			if len(rest) >= 4 && rest[1] == "(" && (word == "=" && rest[0] == "any" || word == "<>" && rest[0] == "all") {
				if n := sqliteEnd(rest[1:]); n > 0 {
					op := "in"
					if word == "<>" {
						op = "not in"
					}
					word = op + " (select value from json_each(" + sqliteRender(rest[2:n]) + "))"
					rest = rest[n+1:]
				}
			}
		case "array":
			if len(rest) > 0 && (rest[0] == "(" || rest[0] == "[") {
				if n := sqliteEnd(rest); n > 0 {
					if rest[0] == "[" {
						word = "json_array(" + sqliteRender(rest[1:n-1]) + ")"
					} else {
						// Give the subquery a single column name without
						// changing its own ordering, aliases or UNION.
						word = "(with array_rows(v) as (" + sqliteRender(rest[1:n-1]) + ") select json_group_array(v) from array_rows)"
					}
					rest = rest[n:]
				}
			}
		case "&&", "@>":
			if len(out) > 0 && len(rest) > 0 {
				column := out[len(out)-1]
				out = out[:len(out)-1]
				if word == "&&" {
					word = "exists (select 1 from json_each(" + column + ") where value in (select value from json_each(" + rest[0] + ")))"
				} else {
					word = "not exists (select value from json_each(" + rest[0] + ") except select value from json_each(" + column + "))"
				}
				rest = rest[1:]
			}
		case "+", "-":
			if n, delta := sqliteInterval(rest); n > 0 && len(out) > 0 {
				i := len(out) - 1
				if out[i] == ")" {
					for i > 0 && out[i] != "(" {
						i--
					}
					if i > 0 && out[i-1] == "coalesce" {
						i--
					}
				}
				word = "lgtm_add(" + strings.Join(out[i:], " ") + ", " + delta + ", " + word + "1)"
				out = out[:i]
				rest = rest[n:]
			}
		}
		out = append(out, word)
		tokens = rest
	}
	return strings.Join(out, " ")
}

// Each writer enters an immediate transaction before reading any candidates.
// It cannot race another writer for rows, including NOWAIT and SKIP LOCKED.
func sqliteRowLock(t []string) int {
	i := 0
	if len(t) > 1 && t[0] == "no" && t[1] == "key" {
		i = 2
	} else if len(t) > 0 && t[0] == "key" {
		i = 1
	}
	if i >= len(t) || t[i] != "update" && t[i] != "share" {
		return 0
	}
	i++
	if i+1 < len(t) && t[i] == "of" {
		i += 2
		for i+1 < len(t) && t[i] == "," {
			i += 2
		}
	}
	if i < len(t) && t[i] == "nowait" {
		i++
	}
	if i+1 < len(t) && t[i] == "skip" && t[i+1] == "locked" {
		i += 2
	}
	return i
}

// Both uses of DISTINCT ON pick the latest row per key. Rank only the
// eligible rows and project the original columns from the selected IDs.
func sqliteDistinctOn(t []string) string {
	key, id := t[4], "id"
	switch key {
	case "sign_in_id":
	case "j.machine_id":
		id = "j.id"
	default:
		return sqliteRender(t)
	}
	from, where, order := 0, 0, 0
	for i := 6; i < len(t); i++ {
		switch t[i] {
		case "(":
			if n := sqliteEnd(t[i:]); n > 0 {
				i += n - 1
			}
		case "from":
			from = i
		case "where":
			where = i
		case "order":
			order = i
		}
	}
	if from == 0 || from >= where || where >= order {
		return sqliteRender(t)
	}
	ordered := sqliteRender(t[order:])
	return "WITH ranked AS (SELECT " + id + " AS chosen, row_number() OVER (PARTITION BY " + key + " " + ordered + ") AS rank " + sqliteRender(t[from:order]) +
		") SELECT " + sqliteRender(t[6:where]) + " WHERE " + id + " IN (SELECT chosen FROM ranked WHERE rank=1) " + ordered
}
