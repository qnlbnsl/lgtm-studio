package testruns

import (
	"strings"
	"testing"
)

// TestParseDefinition proves rules 24, 25 and 30: a valid file reads with its defaults, and each
// broken rule refuses the file with a sentence.
func TestParseDefinition(t *testing.T) {
	t.Parallel()
	definition, err := ParseDefinition(`{"suites":[{"key":"go-unit","kind":"go","go":{"packages":["./..."]},
		"needs":{"tools":["go>=1.22"],"memory_gigabytes":4}}]}`)
	if err != nil {
		t.Fatalf("A valid definition was refused: %v", err)
	}
	suite := definition.Suites[0]
	if len(suite.OS) != 1 || suite.OS[0] != "linux" || suite.Network != "any" {
		t.Fatalf("The defaults are os %v and network %q, want linux and any.", suite.OS, suite.Network)
	}
	if len(suite.Needs.Tools) != 1 || suite.Needs.Tools[0].Name != "go" || suite.Needs.Tools[0].Version != "1.22" {
		t.Fatalf("The tool need is %+v.", suite.Needs.Tools)
	}

	refused := map[string]string{
		"a budget at the top":   `{"suites":[{"key":"a","kind":"go"}],"budget":10}`,
		"a budget in a suite":   `{"suites":[{"key":"a","kind":"go","budget":10}]}`,
		"an unknown key":        `{"suites":[{"key":"a","kind":"go","shell":"sh"}]}`,
		"a key used twice":      `{"suites":[{"key":"a","kind":"go"},{"key":"a","kind":"go"}]}`,
		"a reserved variable":   `{"suites":[{"key":"a","kind":"go","env":{"LGTM_TOKEN":"x"}}]}`,
		"PATH":                  `{"suites":[{"key":"a","kind":"go","env":{"PATH":"/bin"}}]}`,
		"a run without {item}":  `{"suites":[{"key":"a","kind":"command","command":{"list":"ls","run":"t"}}]}`,
		"whole beside list":     `{"suites":[{"key":"a","kind":"command","command":{"whole":"t","list":"ls","run":"t {item}"}}]}`,
		"an unknown system":     `{"suites":[{"key":"a","kind":"go","os":["windows"]}]}`,
		"no suites":             `{"suites":[]}`,
		"trailing data":         `{"suites":[{"key":"a","kind":"go"}]} {}`,
		"an uppercase key":      `{"suites":[{"key":"Unit","kind":"go"}]}`,
		"postgres named PATH":   `{"suites":[{"key":"a","kind":"go","services":{"postgres":{"variable":"PATH"}}}]}`,
		"a bad tool version":    `{"suites":[{"key":"a","kind":"go","needs":{"tools":["go>=one"]}}]}`,
		"a definition too long": `{"suites":[{"key":"a","kind":"go","prepare":["` + strings.Repeat("x", 17<<10) + `"]}]}`,
	}
	for name, text := range refused {
		if _, err := ParseDefinition(text); err == nil {
			t.Errorf("A definition with %s was accepted.", name)
		}
	}
	if _, err := ParseDefinition(`{"suites":[{"key":"e2e","kind":"command","os":["linux","macos"],
		"services":{"postgres":{"variable":"LGTM_TEST_DATABASE"}},"network":"loopback",
		"command":{"list":"./list","run":"./run {item}"}}]}`); err != nil {
		t.Fatalf("A command suite with postgres in an LGTM_ variable was refused: %v", err)
	}
}

// TestRunnerFit proves rule 37: the system, the architecture, each tool with its version, the
// memory and the processors decide, and a leg without a fit names the closest runner's needs.
func TestRunnerFit(t *testing.T) {
	t.Parallel()
	suite := Suite{Key: "a", OS: []string{"linux"}, Needs: Needs{
		Arch: []string{"amd64"}, Tools: []ToolNeed{{Name: "go", Version: "1.22"}}, MemoryGigabytes: 8, Processors: 4,
	}}
	fits := runner{OS: "linux", Arch: "amd64", Tools: map[string]string{"go": "go1.22.3"}, MemoryBytes: 16 << 30, Processors: 8}
	if unmet := unmetNeeds(suite, "linux", fits); len(unmet) != 0 {
		t.Fatalf("A fitting runner lacks %v.", unmet)
	}
	old := fits
	old.Tools = map[string]string{"go": "go1.21.9"}
	if unmet := unmetNeeds(suite, "linux", old); len(unmet) != 1 || unmet[0].Value != "go>=1.22" {
		t.Fatalf("An old tool gives %v.", unmet)
	}
	small := runner{OS: "linux", Arch: "arm64", Tools: map[string]string{}, MemoryBytes: 2 << 30, Processors: 2}
	closest := closestUnmet(suite, "linux", []runner{small, old})
	if len(closest) != 1 || closest[0].Value != "go>=1.22" {
		t.Fatalf("The closest runner's needs are %v.", closest)
	}
	if none := closestUnmet(suite, "macos", nil); len(none) != 1 || none[0].Value != "macos" {
		t.Fatalf("Without runners, the needs are %v.", none)
	}
	if compareVersions("v20.11.0", "20.9") <= 0 || compareVersions("1.2", "1.2.0") != 0 || compareVersions("none", "1") >= 0 {
		t.Fatal("Versions compare wrongly.")
	}
}
