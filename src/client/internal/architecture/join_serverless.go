package architecture

import (
	"path"
	"strings"
)

// maxServerlessDepth bounds a chain of inclusions of Serverless Framework files.
const maxServerlessDepth = 8

// serverlessSelection is a part of a YAML file that a configuration reaches: the map of functions
// at a key path, or the one function at a key path.
type serverlessSelection struct {
	file     int
	key      string
	function bool
}

// serverlessRoutes gives the routes of the functions that each configuration of the Serverless
// Framework declares, in its own file or in the files that it includes with ${file(...)}. A
// configuration that another configuration includes is read only through it, as the framework
// does. Each route is placed at the export of its handler's file, relative to the folder of the
// configuration, or stays in the file that declares it when no such file is tracked.
func (j *joiner) serverlessRoutes(found []endpointAt) []endpointAt {
	byFile := map[int][]Endpoint{}
	for _, item := range found {
		byFile[item.file] = append(byFile[item.file], item.endpoint)
	}
	type include struct {
		at    string
		mount Mount
	}
	includes := map[int][]include{}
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
				includes[at] = append(includes[at], include{strings.TrimPrefix(mount.Name, ServerlessInclude), mount})
			}
		}
	}
	if len(configs) == 0 {
		return nil
	}

	type reachedRoute struct {
		file     int
		endpoint Endpoint
	}
	var resolve func(selection serverlessSelection, depth int, chain map[int]bool, out *[]reachedRoute, reached map[int]bool)
	resolve = func(selection serverlessSelection, depth int, chain map[int]bool, out *[]reachedRoute, reached map[int]bool) {
		for _, endpoint := range byFile[selection.file] {
			at := strings.TrimPrefix(endpoint.Mount, ServerlessFunction)
			if selection.function && at == selection.key || !selection.function && at != "" && serverlessParent(at) == selection.key {
				*out = append(*out, reachedRoute{selection.file, endpoint})
			}
		}
		if depth >= maxServerlessDepth {
			return
		}
		for _, one := range includes[selection.file] {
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
			target := j.serverlessTarget(selection.file, one.mount.Prefix)
			if target < 0 || chain[target] {
				// A file outside the checkout, a file that is not tracked, or a cycle.
				continue
			}
			next.file = target
			reached[target] = true
			chain[target] = true
			resolve(next, depth+1, chain, out, reached)
			delete(chain, target)
		}
	}

	routes := make([][]reachedRoute, len(configs))
	included := map[int]bool{}
	for at, config := range configs {
		reached := map[int]bool{}
		resolve(serverlessSelection{file: config, key: "functions"}, 0, map[int]bool{config: true}, &routes[at], reached)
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
