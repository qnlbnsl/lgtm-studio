package architecture

import (
	"path"
	"strings"
)

// maxServerlessDepth bounds a chain of inclusions of Serverless Framework files.
const maxServerlessDepth = 8

// maxServerlessNodes bounds the values that the inclusions of one configuration may copy, so that
// aliases of aliases cannot make the work grow without end.
const maxServerlessNodes = 100000

// serverlessSelection is a part of a YAML file that a configuration reaches: the map of functions
// at a key path, or the one function at a key path.
type serverlessSelection struct {
	file     int
	key      string
	function bool
}

// serverlessInclusion is an inclusion ${file(...)} of a file and the key path where it stands.
type serverlessInclusion struct {
	at    string
	mount Mount
}

// serverlessRoute is a route that a configuration reaches, with the file that declares it.
type serverlessRoute struct {
	file     int
	endpoint Endpoint
}

// serverlessResolver follows the inclusions of Serverless Framework files.
type serverlessResolver struct {
	j        *joiner
	maxDepth int
	byFile   map[int][]Endpoint
	includes map[int][]serverlessInclusion
	deferred map[int][]Mount
	// read returns the YAML of a file, or nil when the file cannot be read.
	read func(file int) *yamlNode
	// nodes counts the values that the inclusions of the current configuration copied.
	nodes int
}

// serverlessMatches reports whether a function at a key path belongs to a selection.
func serverlessMatches(selection serverlessSelection, at string) bool {
	if selection.function {
		return at == selection.key
	}
	return at != "" && serverlessParent(at) == selection.key
}

// resolve gives the routes of a selection and of the files that it includes.
func (r *serverlessResolver) resolve(selection serverlessSelection, depth int, chain, reached map[int]bool, out *[]serverlessRoute) {
	for _, endpoint := range r.byFile[selection.file] {
		if serverlessMatches(selection, strings.TrimPrefix(endpoint.Mount, ServerlessFunction)) {
			*out = append(*out, serverlessRoute{selection.file, endpoint})
		}
	}
	for _, mount := range r.deferred[selection.file] {
		if at := strings.TrimPrefix(mount.Name, ServerlessDeferred); serverlessMatches(selection, at) {
			for _, endpoint := range r.deferredRoutes(selection.file, at, mount.Line, depth, chain, reached) {
				*out = append(*out, serverlessRoute{selection.file, endpoint})
			}
		}
	}
	if depth >= r.maxDepth {
		return
	}
	for _, one := range r.includes[selection.file] {
		next := serverlessSelection{key: one.mount.On}
		switch {
		case one.at == selection.key:
			// The selection itself, or an item of its list, is the included file's part.
			next.function = selection.function
		case !selection.function && serverlessParent(one.at) == selection.key:
			// One function of the map is the included file's part.
			next.function = true
		default:
			continue
		}
		target := r.j.serverlessTarget(selection.file, one.mount.Prefix)
		if target < 0 || chain[target] {
			// A file outside the checkout, a file that is not tracked, or a cycle.
			continue
		}
		next.file = target
		reached[target] = true
		chain[target] = true
		r.resolve(next, depth+1, chain, reached, out)
		delete(chain, target)
	}
}

// deferredRoutes reads again a function whose handler or events hold an inclusion, puts the
// included values in place and gives its routes, at the line of the function.
func (r *serverlessResolver) deferredRoutes(file int, keyPath string, line, depth int, chain, reached map[int]bool) []Endpoint {
	if r.read == nil {
		return nil
	}
	fn := yamlAt(r.read(file), keyPath)
	if fn == nil {
		return nil
	}
	// Only the handler and the events are read, so no other included file is opened.
	fn = &yamlNode{line: fn.line, keys: []string{"handler", "events"}, values: []*yamlNode{
		r.expand(fn.get("handler"), file, depth, chain, reached),
		r.expand(fn.get("events"), file, depth, chain, reached),
	}}
	if !serverlessFunctionLike(fn) {
		return nil
	}
	routes := serverlessFunctionRoutes(fn, "")
	for at := range routes {
		routes[at].Line = line
	}
	return routes
}

// expand copies a value with each inclusion ${file(...)} in it replaced by the value that it names,
// relative to the file that holds it. An inclusion of a file outside the checkout, of a file in
// the chain that leads to it, or past the bound on depth gives nothing.
func (r *serverlessResolver) expand(node *yamlNode, from, depth int, chain, reached map[int]bool) *yamlNode {
	if node == nil || r.nodes >= maxServerlessNodes {
		return nil
	}
	r.nodes++
	if target, key, ok := serverlessFileRef(node.text); ok {
		if depth >= r.maxDepth || r.read == nil {
			return nil
		}
		at := r.j.serverlessTarget(from, target)
		if at < 0 || chain[at] {
			return nil
		}
		selected := r.read(at)
		for _, part := range strings.Split(key, ".") {
			if part != "" {
				selected = selected.get(part)
			}
		}
		reached[at] = true
		chain[at] = true
		defer delete(chain, at)
		return r.expand(selected, at, depth+1, chain, reached)
	}
	out := &yamlNode{line: node.line, text: node.text, keys: node.keys}
	for _, value := range node.values {
		out.values = append(out.values, r.expand(value, from, depth, chain, reached))
	}
	for _, item := range node.items {
		if expanded := r.expand(item, from, depth, chain, reached); expanded != nil {
			out.items = append(out.items, expanded)
		}
	}
	for at := range out.values {
		if out.values[at] == nil {
			out.values[at] = &yamlNode{line: node.line}
		}
	}
	return out
}

// yamlAt returns the value at a key path, where a list stands for the maps that it holds.
func yamlAt(node *yamlNode, keyPath string) *yamlNode {
	if keyPath == "" {
		return node
	}
	for _, part := range strings.Split(keyPath, ".") {
		if node == nil {
			return nil
		}
		if len(node.items) > 0 {
			var found *yamlNode
			for _, item := range node.items {
				if value := item.get(part); value != nil {
					found = value
					break
				}
			}
			node = found
			continue
		}
		node = node.get(part)
	}
	return node
}

// serverlessRoutes gives the routes of the functions that each configuration of the Serverless
// Framework declares, in its own file or in the files that it includes with ${file(...)}. A
// configuration that another configuration includes is read only through it, as the framework
// does. Each route is placed at the export of its handler's file, relative to the folder of the
// configuration, or stays in the file that declares it when no such file is tracked.
func (j *joiner) serverlessRoutes(found []endpointAt) []endpointAt {
	docs := map[int]*yamlNode{}
	read := func(file int) *yamlNode {
		if doc, ok := docs[file]; ok {
			return doc
		}
		var doc *yamlNode
		if content := j.ReadSmall(j.paths[file]); content != nil {
			doc = parseYAML(content)
		}
		docs[file] = doc
		return doc
	}
	return j.serverlessRoutesWithin(found, maxServerlessDepth, read)
}

// serverlessRoutesWithin is serverlessRoutes with a bound on the depth of inclusions and a reader
// of files, which a test may choose.
func (j *joiner) serverlessRoutesWithin(found []endpointAt, maxDepth int, read func(int) *yamlNode) []endpointAt {
	r := &serverlessResolver{j: j, maxDepth: maxDepth, read: read,
		byFile: map[int][]Endpoint{}, includes: map[int][]serverlessInclusion{}, deferred: map[int][]Mount{}}
	for _, item := range found {
		r.byFile[item.file] = append(r.byFile[item.file], item.endpoint)
	}
	var configs []int
	for at, file := range j.files {
		if file.facts == nil {
			continue
		}
		for _, mount := range file.facts.Mounts {
			switch {
			case mount.Name == ServerlessConfig:
				configs = append(configs, at)
			case strings.HasPrefix(mount.Name, ServerlessInclude):
				r.includes[at] = append(r.includes[at], serverlessInclusion{strings.TrimPrefix(mount.Name, ServerlessInclude), mount})
			case strings.HasPrefix(mount.Name, ServerlessDeferred):
				r.deferred[at] = append(r.deferred[at], mount)
			}
		}
	}
	if len(configs) == 0 {
		return nil
	}

	routes := make([][]serverlessRoute, len(configs))
	included := map[int]bool{}
	for at, config := range configs {
		reached := map[int]bool{}
		r.nodes = 0
		r.resolve(serverlessSelection{file: config, key: "functions"}, 0, map[int]bool{config: true}, reached, &routes[at])
		for file := range reached {
			if file != config {
				included[file] = true
			}
		}
	}
	var out []endpointAt
	for at, config := range configs {
		if included[config] {
			continue
		}
		for _, route := range routes[at] {
			endpoint := route.endpoint
			endpoint.Mount = ""
			placed := endpointAt{config, endpoint}
			if strings.HasPrefix(endpoint.Owner, "./") {
				placed = j.atHandlerFile(placed)
			}
			if placed.file == config && route.file != config {
				// No handler file is tracked: the route stays where the included file declares it.
				placed = endpointAt{route.file, endpoint}
			}
			placed.endpoint.Owner = ""
			out = append(out, placed)
		}
	}
	return out
}

// serverlessParent returns the key path that holds the last key of a key path.
func serverlessParent(keyPath string) string {
	if cut := strings.LastIndexByte(keyPath, '.'); cut >= 0 {
		return keyPath[:cut]
	}
	return ""
}

// serverlessTarget returns the file that an inclusion names, relative to the folder of the file
// that includes it. It returns -1 for a path that is absolute, holds a variable or leaves the
// checkout, and for a file that is not tracked, is private, is a symbolic link or has no facts.
func (j *joiner) serverlessTarget(from int, target string) int {
	target = strings.ReplaceAll(strings.TrimSpace(target), `\`, "/")
	if target == "" || strings.Contains(target, "${") || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "~") ||
		len(target) > 1 && target[1] == ':' {
		return -1
	}
	joined := path.Join(path.Dir(j.paths[from]), target)
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return -1
	}
	at, ok := j.index[joined]
	if !ok {
		return -1
	}
	file := j.files[at]
	if file.category == catPrivate || file.rec.Kind != entryRegular || file.facts == nil {
		return -1
	}
	return at
}
