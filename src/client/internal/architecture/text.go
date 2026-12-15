package architecture

import (
	"net/url"
	"regexp"
	"strings"
)

// The helpers of this file read facts out of text that a source file holds in a string. Every
// analyzer uses them, so that a database table or a host is named the same way in each language.

var sqlStatement = regexp.MustCompile(`(?i)\b(insert\s+(?:or\s+\w+\s+)?into|update|delete\s+from|from|join|create\s+(?:temp(?:orary)?\s+|unlogged\s+)?table(?:\s+if\s+not\s+exists)?|alter\s+table(?:\s+if\s+exists)?|drop\s+table(?:\s+if\s+exists)?|truncate(?:\s+table)?)\s+(?:only\s+)?["` + "`" + `]?([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)?)["` + "`" + `]?`)

// sqlWords are words that follow FROM, JOIN or UPDATE in ordinary prose and in SQL that names no table.
var sqlWords = map[string]bool{
	"select": true, "set": true, "where": true, "the": true, "a": true, "an": true, "this": true, "that": true,
	"it": true, "its": true, "to": true, "of": true, "in": true, "on": true, "and": true, "or": true, "not": true,
	"lateral": true, "unnest": true, "generate_series": true, "json_each": true, "jsonb_array_elements": true,
	"values": true, "only": true, "each": true, "all": true, "any": true, "one": true, "your": true, "our": true,
	"their": true, "here": true, "there": true, "which": true, "what": true, "when": true, "then": true,
	"excluded": true, "information_schema": true, "pg_catalog": true, "sqlite_master": true, "dual": true,
	"skip": true, "nowait": true,
}

// sqlSet finds the word SET, which every UPDATE statement holds and prose with "update" rarely does.
var sqlSet = regexp.MustCompile(`(?i)\bset\b`)

// looksLikeSQL reports whether a text is a statement of SQL and not prose that holds the word "from".
func looksLikeSQL(text string) bool {
	upper := strings.ToUpper(text)
	for _, word := range []string{"SELECT ", "INSERT ", "UPDATE ", "DELETE ", "CREATE TABLE", "CREATE TEMP", "CREATE UNLOGGED", "ALTER TABLE", "DROP TABLE", "TRUNCATE "} {
		if strings.Contains(upper, word) {
			return true
		}
	}
	return false
}

// SQLStoreUses finds the tables that a text of SQL names. The line is the line of the text's
// first character, and a later line of the text adds to it. A text that is not SQL gives nothing.
func SQLStoreUses(text string, line int, symbol string) []StoreUse {
	if len(text) < 12 || len(text) > 64<<10 || !looksLikeSQL(text) {
		return nil
	}
	var out []StoreUse
	seen := map[string]bool{}
	for _, match := range sqlStatement.FindAllStringSubmatchIndex(text, 200) {
		verb := strings.ToLower(strings.Join(strings.Fields(text[match[2]:match[3]]), " "))
		name := strings.ToLower(text[match[4]:match[5]])
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		if sqlWords[name] || len(name) < 2 || len(name) > 63 {
			continue
		}
		if verb == "update" && !sqlSet.MatchString(text[match[1]:]) {
			continue
		}
		use := StoreUse{Kind: "table", Name: name, Line: line + strings.Count(text[:match[0]], "\n"), Symbol: symbol}
		switch {
		case strings.HasPrefix(verb, "create "):
			use.Defines, use.Write = true, true
		case verb == "from" || verb == "join":
		default:
			use.Write = true
		}
		key := name
		if use.Write {
			key += " w"
		}
		if use.Defines {
			key += " d"
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, use)
	}
	return out
}

// placeholderHosts are hosts that stand for no real service.
var placeholderHosts = map[string]bool{
	"localhost": true, "example.com": true, "example.org": true, "example.net": true, "host": true,
	"hostname": true, "server": true, "domain": true, "0.0.0.0": true, "host.docker.internal": true,
	"www.w3.org": true, "json-schema.org": true, "schemas.xmlsoap.org": true, "www.apache.org": true,
	"opensource.org": true, "creativecommons.org": true, "www.gnu.org": true, "spdx.org": true,
}

// ExternalHost returns the host of a web address that a source file holds in a string, in lower
// case. It returns nothing for a loopback address, a private name, a placeholder, an address with
// a variable in its host, and an address of a standards document.
func ExternalHost(literal string) string {
	literal = strings.TrimSpace(literal)
	if !strings.HasPrefix(literal, "https://") && !strings.HasPrefix(literal, "http://") &&
		!strings.HasPrefix(literal, "wss://") && !strings.HasPrefix(literal, "ws://") {
		return ""
	}
	parsed, err := url.Parse(literal)
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || strings.ContainsAny(host, "${}<>%[]*") || !strings.Contains(host, ".") ||
		placeholderHosts[host] || strings.HasSuffix(host, ".example.com") || strings.HasSuffix(host, ".example") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".test") ||
		strings.HasSuffix(host, ".invalid") || strings.HasSuffix(host, ".internal") {
		return ""
	}
	if strings.Trim(host, "0123456789.:") == "" {
		return ""
	}
	return host
}

var pathHole = regexp.MustCompile(`\$\{[^}]*\}|\{[^}/]*\}|:[A-Za-z_][A-Za-z0-9_]*|<[^>/]*>|\[[^\]/]*\]|%[sdv]|\*+`)

// NormalAddress writes the path of a web request in one form, so that a caller and a handler of
// the same address meet: the scheme, the host, the query and a trailing slash are removed, and
// every variable part, however the language writes it, becomes ":x".
func NormalAddress(address string) string {
	address = strings.TrimSpace(address)
	if i := strings.Index(address, "://"); i >= 0 {
		rest := address[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			address = rest[j:]
		} else {
			address = "/"
		}
	}
	if i := strings.IndexAny(address, "?#"); i >= 0 {
		address = address[:i]
	}
	address = pathHole.ReplaceAllString(address, ":x")
	if !strings.HasPrefix(address, "/") {
		address = "/" + address
	}
	for strings.Contains(address, "//") {
		address = strings.ReplaceAll(address, "//", "/")
	}
	if len(address) > 1 {
		address = strings.TrimSuffix(address, "/")
	}
	return address
}
