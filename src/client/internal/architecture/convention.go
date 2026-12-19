package architecture

import "strings"

// ConventionalAddress puts an area, a controller and an action of ASP.NET Core into a pattern of
// conventional routing, such as "{area:exists}/{controller=Home}/{action=Index}/{id?}", whose
// parts may come in any order. A required parameter stays a variable part. From the first part
// that a request may leave out, such as {id?}, {id=1} or {*rest}, the address answers everything
// below it. It reports false for a pattern without a controller or an action, for a pattern whose
// parts mix text and tokens, and for an area that the pattern does not take, or the reverse.
func ConventionalAddress(pattern, area, controller, action string) (string, bool) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(pattern), "/"), "/")
	var out []string
	seenController, seenAction, seenArea, subtree := false, false, false, false
	for _, part := range parts {
		if part == "" {
			return "", false
		}
		if !strings.ContainsAny(part, "{}") {
			if !subtree {
				out = append(out, part)
			}
			continue
		}
		if !strings.HasPrefix(part, "{") || !strings.HasSuffix(part, "}") || strings.Count(part, "{") != 1 {
			return "", false
		}
		inner := part[1 : len(part)-1]
		name := inner
		if cut := strings.IndexAny(name, "=:?"); cut >= 0 {
			name = name[:cut]
		}
		optional := strings.HasPrefix(inner, "*") || strings.HasSuffix(inner, "?") || strings.Contains(inner, "=")
		if subtree && (name == "controller" || name == "action" || name == "area") {
			// A name after a part that a request may leave out: a pattern of another shape.
			return "", false
		}
		switch name {
		case "controller":
			seenController = true
			out = append(out, strings.ToLower(controller))
		case "action":
			seenAction = true
			out = append(out, strings.ToLower(action))
		case "area":
			seenArea = true
			out = append(out, strings.ToLower(area))
		default:
			if optional {
				subtree = true
			} else if !subtree {
				out = append(out, "{"+strings.TrimLeft(name, "*")+"}")
			}
		}
	}
	if !seenController || !seenAction || seenArea != (area != "") {
		return "", false
	}
	address := NormalAddress("/" + strings.Join(out, "/"))
	if subtree && address != "/" {
		address += "/"
	}
	return address, true
}

// conventionalRoutes puts an action of a controller without attribute routes into each pattern of
// conventional routing that reaches it: the patterns of the controller's own project, or, when that
// project names none, those of every project of the same language. A pattern reaches the action
// when it takes an area exactly when the controller has one.
func (j *joiner) conventionalRoutes(at int, endpoint Endpoint, patterns []mountAt) []Endpoint {
	parts := strings.Split(strings.Trim(endpoint.Address, "/"), "/")
	area := ""
	if endpoint.Mount == ConventionalAreaMount {
		if len(parts) != 3 {
			return nil
		}
		area, parts = parts[0], parts[1:]
	}
	if len(parts) != 2 {
		return nil
	}
	var near, far []string
	for _, candidate := range patterns {
		if candidate.mount.Import != MountAnywhere || j.files[candidate.file].language != j.files[at].language {
			continue
		}
		if j.files[candidate.file].pkg == j.files[at].pkg {
			near = append(near, candidate.mount.Prefix)
		} else {
			far = append(far, candidate.mount.Prefix)
		}
	}
	if len(near) == 0 {
		near = far
	}
	var out []Endpoint
	seen := map[string]bool{}
	for _, pattern := range near {
		address, ok := ConventionalAddress(pattern, area, parts[0], parts[1])
		if !ok || seen[address] {
			continue
		}
		seen[address] = true
		one := endpoint
		one.Address, one.Mount = address, ""
		out = append(out, one)
	}
	return out
}
