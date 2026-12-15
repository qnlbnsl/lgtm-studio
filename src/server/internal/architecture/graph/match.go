package graph

import (
	"strings"
)

// pattern is one compiled path pattern of a plan.
//
// A pattern is written with forward slashes. `**` crosses folders, `*` stays in one folder, and `?`
// is one character of a name. A pattern without a wildcard names a file or a whole folder.
type pattern struct {
	raw string
	// lit is the text before the first wildcard. A path that does not start with it cannot match.
	lit string
	// plain is true for a pattern without a wildcard.
	plain bool
	// under is true for the form `folder/**`, which claims everything below the folder.
	under bool
	// weight is the number of characters that are not wildcards. A heavier pattern is more specific.
	weight int
}

// cleanPattern removes what a person may write around a pattern without changing its meaning.
func cleanPattern(raw string) string {
	p := strings.TrimSpace(raw)
	p = strings.Trim(p, "`\"'")
	p = strings.ReplaceAll(p, "\\", "/")
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	p = strings.TrimPrefix(p, "/")
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	for strings.Contains(p, "**/**") {
		p = strings.ReplaceAll(p, "**/**", "**")
	}
	for strings.Contains(p, "***") {
		p = strings.ReplaceAll(p, "***", "**")
	}
	if p != "/" {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

// compilePattern compiles a pattern. It returns false for a pattern that can claim nothing.
func compilePattern(raw string) (pattern, bool) {
	p := cleanPattern(raw)
	if p == "" || p == "." || strings.Contains("/"+p+"/", "/../") || len(p) > 512 {
		return pattern{}, false
	}
	out := pattern{raw: p}
	first := strings.IndexAny(p, "*?")
	if first < 0 {
		out.plain = true
		out.lit = p
		out.weight = len(p)
		return out, true
	}
	out.lit = p[:first]
	for i := 0; i < len(p); i++ {
		if p[i] != '*' && p[i] != '?' {
			out.weight++
		}
	}
	if strings.HasSuffix(p, "/**") && !strings.ContainsAny(p[:len(p)-3], "*?") {
		out.under = true
		out.lit = p[:len(p)-2]
	}
	return out, true
}

// match reports whether the pattern claims the path.
func (p *pattern) match(path string) bool {
	if p.plain {
		if !strings.HasPrefix(path, p.lit) {
			return false
		}
		return len(path) == len(p.lit) || path[len(p.lit)] == '/'
	}
	if !strings.HasPrefix(path, p.lit) {
		return false
	}
	if p.under {
		return true
	}
	return globMatch(p.raw, path)
}

// globMatch matches a whole path against a pattern with wildcards.
func globMatch(p, s string) bool {
	for len(p) > 0 {
		if strings.HasPrefix(p, "**") {
			rest := p[2:]
			if rest == "" {
				return true
			}
			if rest[0] == '/' {
				// `**/` stands for no folder or for any number of folders.
				rest = rest[1:]
				if globMatch(rest, s) {
					return true
				}
				for i := 0; i < len(s); i++ {
					if s[i] == '/' && globMatch(rest, s[i+1:]) {
						return true
					}
				}
				return false
			}
			for i := 0; i <= len(s); i++ {
				if globMatch(rest, s[i:]) {
					return true
				}
			}
			return false
		}
		switch p[0] {
		case '*':
			rest := p[1:]
			for i := 0; ; i++ {
				if globMatch(rest, s[i:]) {
					return true
				}
				if i >= len(s) || s[i] == '/' {
					return false
				}
			}
		case '?':
			if len(s) == 0 || s[0] == '/' {
				return false
			}
		default:
			if len(s) == 0 || s[0] != p[0] {
				return false
			}
		}
		p, s = p[1:], s[1:]
	}
	return len(s) == 0
}

// matchAny returns the weight of the heaviest pattern that claims the path, or -1.
func matchAny(patterns []pattern, path string) int {
	best := -1
	for i := range patterns {
		if patterns[i].weight > best && patterns[i].match(path) {
			best = patterns[i].weight
		}
	}
	return best
}

// dirOf returns the folder of a path, or the empty string for a file of the root.
func dirOf(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[:i]
	}
	return ""
}

// baseOf returns the last name of a path.
func baseOf(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

// under reports whether a path is the folder or lies below it. The empty folder is the root.
func under(path, folder string) bool {
	if folder == "" {
		return true
	}
	return strings.HasPrefix(path, folder) && (len(path) == len(folder) || path[len(folder)] == '/')
}
