package testruns

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// DefinitionDigest names one exact definition. It is empty without a definition.
func DefinitionDigest(definition string) string {
	if definition == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(definition))
	return hex.EncodeToString(sum[:])
}

// ImportSuites shows every suite of a staged definition with what it runs, and the digest that
// Finish has to confirm. The components are the ones with a tests cell in Extras.
func ImportSuites(definition string, components []string, discovery *web.ImportDiscovery) ([]*web.ImportTestSuite, string, error) {
	if definition == "" {
		return nil, "", nil
	}
	d, err := ParseDefinition(definition)
	if err != nil {
		return nil, "", err
	}
	var raw struct {
		Suites []json.RawMessage `json:"suites"`
	}
	if err := json.Unmarshal([]byte(definition), &raw); err != nil {
		return nil, "", err
	}
	digest := DefinitionDigest(definition)
	owners := offeredOwners(discovery, digest, components)
	shown := make([]*web.ImportTestSuite, 0, len(d.Suites))
	for i, suite := range d.Suites {
		commands, err := suiteCommands(suite, raw.Suites[i])
		if err != nil {
			return nil, "", err
		}
		var settings bytes.Buffer
		if err := json.Indent(&settings, raw.Suites[i], "", "  "); err != nil {
			return nil, "", err
		}
		s := &web.ImportTestSuite{
			Key: suite.Key, Components: owners[suite.Key], Prepare: suite.Prepare, Commands: commands,
			Needs: suiteNeeds(suite), Loopback: suite.Network == "loopback", Platforms: suite.OS, Settings: settings.String(),
		}
		for _, name := range slices.Sorted(maps.Keys(suite.Env)) {
			s.Environment = append(s.Environment, name+"="+suite.Env[name])
		}
		shown = append(shown, s)
	}
	return shown, digest, nil
}

func suiteCommands(suite Suite, entry json.RawMessage) ([]string, error) {
	var raw struct {
		Go struct {
			Race  bool     `json:"race"`
			Tags  []string `json:"tags"`
			Flags []string `json:"flags"`
		} `json:"go"`
		Command struct {
			Whole string `json:"whole"`
			List  string `json:"list"`
			Run   string `json:"run"`
		} `json:"command"`
	}
	if err := json.Unmarshal(entry, &raw); err != nil {
		return nil, err
	}
	switch suite.Kind {
	case "command":
		if raw.Command.Whole != "" {
			return []string{raw.Command.Whole}, nil
		}
		return []string{raw.Command.List, raw.Command.Run}, nil
	case "playwright":
		return []string{"playwright test"}, nil
	case "pytest":
		return []string{"pytest"}, nil
	}
	// The runner compiles each package and passes the flags to its test program.
	words := []string{"go", "test"}
	if raw.Go.Race {
		words = append(words, "-race")
	}
	if len(raw.Go.Tags) > 0 {
		words = append(words, "-tags="+strings.Join(raw.Go.Tags, ","))
	}
	packages := suite.GoPackages
	if len(packages) == 0 {
		packages = []string{"./..."}
	}
	for _, word := range slices.Concat(packages, raw.Go.Flags) {
		words = append(words, shellWord(word))
	}
	return []string{strings.Join(words, " ")}, nil
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./=:,@%+-]+$`)

func shellWord(word string) string {
	if plainWord.MatchString(word) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func suiteNeeds(suite Suite) []string {
	var needs []string
	for _, tool := range suite.Needs.Tools {
		needs = append(needs, tool.Text())
	}
	if suite.Postgres != "" {
		needs = append(needs, "PostgreSQL ("+suite.Postgres+")")
	}
	if suite.Needs.MemoryGigabytes > 0 {
		needs = append(needs, fmt.Sprintf("%d GB", suite.Needs.MemoryGigabytes))
	}
	if suite.Needs.Processors > 0 {
		needs = append(needs, fmt.Sprintf("%d CPU", suite.Needs.Processors))
	}
	return append(needs, suite.Needs.Arch...)
}
