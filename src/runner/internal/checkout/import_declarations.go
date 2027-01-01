package checkout

import (
	"context"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Verify each distinct source once, without sending file bodies to the server.
func (c *Checkout) checkDeclarations(ctx context.Context, request *link.ResolveObjects, objects []string) ([]bool, error) {
	if len(request.Declarations) == 0 {
		return nil, nil
	}
	if len(request.Declarations) != len(objects) || request.PreviewDependencies {
		return nil, gitFailed()
	}
	byPath := map[string][]int{}
	var paths []string
	for i, item := range request.Declarations {
		if item == nil || item.SourcePath != request.Paths[i] || (item.Name == "") == (item.Route == "") || len(item.Name) > 160 || len(item.Route) > 4096 {
			return nil, gitFailed()
		}
		if objects[i] == "" {
			continue
		}
		if byPath[item.SourcePath] == nil {
			paths = append(paths, item.SourcePath)
		}
		byPath[item.SourcePath] = append(byPath[item.SourcePath], i)
	}
	matched := make([]bool, len(objects))
	if len(paths) == 0 {
		return matched, nil
	}
	err := c.ImportSources(ctx, request.Commit, paths, func(file string, data []byte) error {
		for _, i := range byPath[file] {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			matched[i] = uiSourceMatches(request.Declarations[i], data)
		}
		return nil
	})
	return matched, err
}

// Confirm source references against the commit that the import covers. Literal
// routes, parameterized router paths and file-based pages all occur in
// normal imports. The live check still has to reach the exact URL.
var routeLiteral = regexp.MustCompile("['\"`](/[^'\"`\\s]*)['\"`]")

// A relative child can be nested below a parent in a different module.
// Only accept such suffixes from router path declarations.
var relativeRoute = regexp.MustCompile("(?i)\\bpath['\"]?\\s*[:=]\\s*['\"`]([^/'\"`\\s][^'\"`\\s]*)['\"`]")

var catchAll = regexp.MustCompile(`^\[\.\.\.[a-zA-Z0-9_-]+\]$`)
var routeParameter = regexp.MustCompile(`^(?::.+|\$[a-zA-Z_][a-zA-Z0-9_]*|\$?\{[^{}]+\}|\[.+\])$`)

func uiSourceMatches(item *link.UiItem, data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if item.Route == "" {
		return regexp.MustCompile("(^|[^a-zA-Z0-9_$])" + regexp.QuoteMeta(item.Name) + "([^a-zA-Z0-9_$]|$)").Match(data)
	}
	u, err := url.Parse(item.Route)
	if err != nil {
		return false
	}
	want := strings.Trim(u.Path, "/")
	matches := func(pattern string, relative bool) bool {
		parts := strings.Split(strings.Trim(pattern, "/"), "/")
		actual := strings.Split(want, "/")
		last := parts[len(parts)-1]
		optional := strings.HasPrefix(last, "[[") && strings.HasSuffix(last, "]]")
		if optional {
			last = last[1 : len(last)-1]
		}
		if !relative && catchAll.MatchString(last) {
			prefix := len(parts) - 1
			if len(actual) < prefix || !optional && (len(actual) == prefix || actual[prefix] == "") {
				return false
			}
			actual = actual[:prefix]
			parts = parts[:prefix]
		}
		if relative && len(parts) < len(actual) {
			actual = actual[len(actual)-len(parts):]
		}
		if len(parts) != len(actual) {
			return false
		}
		for i, s := range parts {
			if s == actual[i] {
				continue
			}
			if actual[i] == "" || !routeParameter.MatchString(s) {
				return false
			}
		}
		return true
	}
	for _, m := range routeLiteral.FindAllSubmatch(data, -1) {
		if matches(string(m[1]), false) {
			return true
		}
	}
	for _, m := range relativeRoute.FindAllSubmatch(data, -1) {
		if matches(string(m[1]), true) {
			return true
		}
	}
	file := strings.TrimSuffix(item.SourcePath, path.Ext(item.SourcePath))
	for _, prefix := range []string{"/pages/", "/app/", "/routes/"} {
		if _, suffix, ok := strings.Cut("/"+file, prefix); ok {
			if prefix == "/routes/" {
				suffix = strings.ReplaceAll(suffix, ".", "/")
			}
			switch path.Base(suffix) {
			case "index", "_index", "page", "+page":
				suffix = strings.TrimSuffix(path.Dir(suffix), ".")
			}
			var segments []string
			for _, part := range strings.Split(suffix, "/") {
				if strings.HasPrefix(part, "(") && strings.HasSuffix(part, ")") {
					continue
				}
				segments = append(segments, part)
			}
			if matches(strings.Join(segments, "/"), false) {
				return true
			}
		}
	}
	return false
}
