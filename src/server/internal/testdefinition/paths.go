package testdefinition

import (
	"regexp"
	"slices"
	"strings"
)

// MatchingPaths treats an unrecognized pattern as a reason to run the whole suite.
func (suite Suite) MatchingPaths(changed []string) []string {
	if len(suite.Paths) == 0 {
		return changed
	}
	var included, excluded []*regexp.Regexp
	for _, pattern := range suite.Paths {
		match, exclude := pathPattern(pattern)
		if match == nil {
			return changed
		}
		if exclude {
			excluded = append(excluded, match)
		} else {
			included = append(included, match)
		}
	}
	var paths []string
	for _, filename := range changed {
		if (len(included) == 0 || matchesPath(included, filename)) && !matchesPath(excluded, filename) {
			paths = append(paths, filename)
		}
	}
	return paths
}

func matchesPath(patterns []*regexp.Regexp, name string) bool {
	return slices.ContainsFunc(patterns, func(pattern *regexp.Regexp) bool { return pattern.MatchString(name) })
}

func pathPattern(pattern string) (*regexp.Regexp, bool) {
	var literal, glob, exclude, icase bool
	pattern = strings.TrimPrefix(pattern, "./")
	if magic, rest, ok := strings.Cut(strings.TrimPrefix(pattern, ":("), ")"); strings.HasPrefix(pattern, ":(") && ok {
		pattern = rest
		for _, flag := range strings.Split(magic, ",") {
			switch strings.TrimSpace(flag) {
			case "top", "":
			case "glob":
				glob = true
			case "literal":
				literal = true
			case "icase":
				icase = true
			case "exclude", "!", "^":
				exclude = true
			default:
				return nil, false
			}
		}
	} else {
		if strings.HasPrefix(pattern, ":!") || strings.HasPrefix(pattern, ":^") {
			exclude, pattern = true, pattern[2:]
		} else if strings.HasPrefix(pattern, ":/") {
			pattern = pattern[2:]
		} else if strings.HasPrefix(pattern, ":") {
			return nil, false
		}
	}
	pattern = strings.Trim(pattern, "/")
	if literal && glob {
		return nil, false
	}
	if pattern == "" || pattern == "." {
		return regexp.MustCompile("^"), exclude
	}
	var expression strings.Builder
	if icase {
		expression.WriteString("(?i)")
	}
	expression.WriteByte('^')
	for i := 0; i < len(pattern); i++ {
		if literal {
			expression.WriteString(regexp.QuoteMeta(pattern[i:]))
			break
		}
		switch pattern[i] {
		case '*':
			if strings.HasPrefix(pattern[i:], "**/") {
				expression.WriteString("(?:.*/)?")
				i += 2
			} else if strings.HasPrefix(pattern[i:], "**") {
				expression.WriteString(".*")
				i++
			} else if glob {
				expression.WriteString("[^/]*")
			} else {
				expression.WriteString(".*")
			}
		case '?':
			if glob {
				expression.WriteString("[^/]")
			} else {
				expression.WriteByte('.')
			}
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				return nil, false
			}
			content := pattern[i+1 : i+1+end]
			if strings.HasPrefix(content, "!") {
				content = "^" + content[1:]
			}
			expression.WriteString("[" + content + "]")
			i += end + 1
		case '\\':
			i++
			if i == len(pattern) {
				return nil, false
			}
			expression.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		default:
			expression.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	expression.WriteString("(?:/|$)")
	match, _ := regexp.Compile(expression.String())
	return match, exclude
}
