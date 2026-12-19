package architecture

import (
	"slices"
	"sort"
	"strings"
)

// inheritRoutes copies the routes of each abstract or generic ASP.NET Core controller into the
// files of the classes that derive from it, under each route template of those classes. A class
// that cannot tell which of several bases of one name it derives from gets no copies, so that no
// route is joined to the wrong application.
func (j *joiner) inheritRoutes(inherited []endpointAt, mounts map[string][]mountAt) []endpointAt {
	bases := map[string][]int{}
	for _, item := range inherited {
		if name := item.endpoint.Mount; !slices.Contains(bases[name], item.file) {
			bases[name] = append(bases[name], item.file)
		}
	}
	names := make([]string, 0, len(bases))
	for name := range bases {
		names = append(names, name)
	}
	sort.Strings(names)
	// place is one route template of one deriving class.
	type place struct {
		file, line int
		prefix     string
	}
	var out []endpointAt
	for _, name := range names {
		places := map[place][]Mount{}
		var order []place
		for _, candidate := range mounts[name] {
			at := place{candidate.file, candidate.mount.Line, candidate.mount.Prefix}
			if _, known := places[at]; !known {
				order = append(order, at)
			}
			places[at] = append(places[at], candidate.mount)
		}
		for _, at := range order {
			base := j.inheritedBase(at.file, places[at], bases[name])
			if base < 0 {
				continue
			}
			templates := []string{at.prefix}
			if controller, own := strings.CutPrefix(at.prefix, "/"+BaseTemplate); own {
				// The class has no template of its own and takes those of the base.
				templates = templates[:0]
				for _, template := range mounts[BaseTemplateMount+strings.TrimPrefix(name, InheritedMount)] {
					if template.file == base {
						templates = append(templates, strings.ReplaceAll(template.mount.Prefix, "[controller]", controller))
					}
				}
			}
			for _, template := range templates {
				for _, item := range inherited {
					if item.file != base || item.endpoint.Mount != name {
						continue
					}
					endpoint := item.endpoint
					// The [action] token of the class's template stands for the name of each action.
					prefix := strings.ReplaceAll(template, "[action]", strings.ToLower(strings.TrimSuffix(endpoint.Symbol, "Async")))
					endpoint.Address = NormalAddress(strings.TrimSuffix(prefix, "/") + "/" + strings.TrimPrefix(endpoint.Address, "/"))
					endpoint.Mount, endpoint.Line = "", at.line
					out = append(out, endpointAt{at.file, endpoint})
				}
			}
		}
	}
	return out
}

// inheritedBase chooses, among the files that hold a base of one name, the one that a deriving
// class means: the class's own file, a file that one of its usings leads to, a file of its folder,
// a file of its package, or the only one in the repository. It returns -1 when none decides.
func (j *joiner) inheritedBase(file int, mounts []Mount, candidates []int) int {
	if slices.Contains(candidates, file) {
		return file
	}
	only := func(keep func(int) bool) int {
		found := -1
		for _, candidate := range candidates {
			if keep(candidate) {
				if found >= 0 {
					return -2
				}
				found = candidate
			}
		}
		return found
	}
	reached := map[int]bool{}
	for _, mount := range mounts {
		if mount.Import < 0 || mount.Import >= len(j.imports[file]) {
			continue
		}
		for _, target := range j.imports[file][mount.Import].Files {
			if at, ok := j.index[target]; ok {
				reached[at] = true
			}
		}
	}
	for _, keep := range []func(int) bool{
		func(candidate int) bool { return reached[candidate] },
		func(candidate int) bool {
			return j.files[candidate].facts != nil && j.files[file].facts != nil && j.siblingKey(candidate) == j.siblingKey(file)
		},
		func(candidate int) bool {
			return j.files[candidate].pkg != "" && j.files[candidate].pkg == j.files[file].pkg
		},
		func(candidate int) bool { return j.files[candidate].language == j.files[file].language },
	} {
		switch found := only(keep); {
		case found >= 0:
			return found
		case found == -2:
			// Several bases of the name are equally near: none is chosen.
			return -1
		}
	}
	return -1
}
