package testdefinition

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// DraftText creates an owner proposal without changing any existing index or
// runner settings. Do not offer a partial draft when it exceeds the file limits.
func DraftText(text string, files map[string][]byte) (string, error) {
	d, err := Parse(text)
	if err != nil {
		return "", err
	}
	d.Suites = slices.DeleteFunc(d.Suites, func(s Suite) bool { return len(s.Index) != 0 })
	draft, err := d.Draft(files)
	if err != nil || len(draft) == 0 {
		return "", err
	}
	var raw map[string]json.RawMessage
	var suites []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return "", err
	}
	if err := json.Unmarshal(raw["suites"], &suites); err != nil {
		return "", err
	}
	for _, suite := range suites {
		var key string
		if err := json.Unmarshal(suite["key"], &key); err != nil {
			return "", err
		}
		if len(draft[key]) != 0 {
			suite["index"], err = json.Marshal(draft[key])
			if err != nil {
				return "", err
			}
		}
	}
	raw["suites"], err = json.Marshal(suites)
	if err != nil {
		return "", err
	}
	proposal, err := json.Marshal(raw)
	if err != nil || len(proposal) > definitionLimit {
		return "", err
	}
	if _, err := Parse(string(proposal)); err != nil {
		return "", err
	}
	return string(proposal), nil
}

// Draft suggests entries for owner review. Only entries in the approved text
// participate in Select. Each suggestion belongs to one test file.
func (d Definition) Draft(files map[string][]byte) (map[string][]Entry, error) {
	draft := make(map[string][]Entry)
	graphs := make(map[string]*graph)
	for _, suite := range d.Suites {
		p, ok := plugins[suite.Plugin]
		if !ok {
			continue
		}
		g := graphs[suite.Plugin]
		if g == nil {
			g = p.build(files)
			graphs[suite.Plugin] = g
		}
		byFile := make(map[string][]string)
		for item, names := range g.testFiles {
			for _, name := range names {
				if suite.Kind == "go" && !suite.includesPackage(name, item) {
					continue
				}
				byFile[name] = append(byFile[name], item)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(byFile)) {
			sources := reachable(g.imports, []string{name})
			sources = slices.DeleteFunc(sources, p.isTest)
			if len(sources) == 0 {
				sources = []string{name}
			}
			if len(suite.MatchingPaths(append(slices.Clone(sources), name))) == 0 {
				continue
			}
			slices.Sort(sources)
			for i, source := range sources {
				if strings.ContainsAny(source, ":*?[]\\") {
					sources[i] = ":(literal)" + source
				}
			}
			names := sortedUnique(byFile[name])
			for group := range slices.Chunk(sources, pathLimit) {
				for items := range slices.Chunk(names, listLimit) {
					if len(draft[suite.Key]) >= listLimit {
						return nil, nil
					}
					entry := Entry{Paths: group, Items: items, Tests: []string{name}}
					if err := suite.checkEntry(entry); err != nil {
						return nil, fmt.Errorf("Cannot propose the test file %q: %w", name, err)
					}
					draft[suite.Key] = append(draft[suite.Key], entry)
				}
			}
		}
	}
	return draft, nil
}
