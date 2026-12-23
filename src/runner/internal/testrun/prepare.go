package testrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
)

// The limits of a test definition, from rules 24 and 25 of the design of the testing client.
const (
	definitionLimit   = 16 << 10
	suiteLimit        = 16
	prepareLimit      = 8
	prepareTextLimit  = 1 << 10
	pathPatternLimit  = 64
	suiteEnvLimit     = 32
	suiteEnvValueMax  = config.MaxAgentEnvironmentValueBytes
	toolNameLimit     = 32
	toolVersionLimit  = 64
	itemLimit         = 1 << 10
	commandTextLimit  = 4 << 10
	listOfStringsMax  = 64
	defaultPrepareMax = 30 * time.Minute
)

// The kinds of a suite that this runner runs. Sprint 3 adds playwright and pytest.
const (
	kindGo      = "go"
	kindCommand = "command"
)

// The operating systems of a leg, as the contract spells them.
const (
	osLinux = "linux"
	osMacOS = "macos"
)

var (
	suiteKeyPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	toolNamePattern  = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	toolNeedPattern  = regexp.MustCompile(`^([a-z0-9-]{1,32})(?:>=([0-9]+(?:\.[0-9]+)*))?$`)
	errNoSuchSuite   = errors.New("testrun: the definition has no such suite")
	errDefinitionBad = errors.New("testrun: the test definition is not valid")
)

// Definition is the file .lgtm/tests.json of a repository (rule 24).
type Definition struct {
	Suites []Suite `json:"suites"`
}

// Suite is one entry of a test definition (rule 25).
type Suite struct {
	Key      string            `json:"key"`
	Kind     string            `json:"kind"`
	OS       []string          `json:"os,omitempty"`
	Needs    *Needs            `json:"needs,omitempty"`
	Services *Services         `json:"services,omitempty"`
	Prepare  []string          `json:"prepare,omitempty"`
	Paths    []string          `json:"paths,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Network  string            `json:"network,omitempty"`
	Go       *GoSuite          `json:"go,omitempty"`
	Command  *CommandSuite     `json:"command,omitempty"`
}

// Needs names what a runner must have to run a suite.
type Needs struct {
	Arch            []string `json:"arch,omitempty"`
	Tools           []string `json:"tools,omitempty"`
	MemoryGigabytes uint32   `json:"memory_gigabytes,omitempty"`
	Processors      uint32   `json:"processors,omitempty"`
}

// Services names the services that a suite gets for its part.
type Services struct {
	Postgres *PostgresService `json:"postgres,omitempty"`
}

// PostgresService names the variable that receives the address of the part's database.
type PostgresService struct {
	Variable string `json:"variable"`
}

// GoSuite holds the settings of a suite of the kind go. Flags are given to every test program
// that runs an item, after the runner's own flags.
type GoSuite struct {
	Packages []string `json:"packages,omitempty"`
	Race     bool     `json:"race,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Flags    []string `json:"flags,omitempty"`
}

// CommandSuite holds the settings of a suite of the kind command: whole runs the suite as one item,
// or list prints one item on each line and run runs one item, with {item} replaced.
type CommandSuite struct {
	Whole string `json:"whole,omitempty"`
	List  string `json:"list,omitempty"`
	Run   string `json:"run,omitempty"`
}

// ParseDefinition reads and checks a test definition. Every key that the design does not name
// makes the file invalid, among them a key budget (rule 30).
func ParseDefinition(text string) (*Definition, error) {
	if len(text) > definitionLimit || !utf8.ValidString(text) {
		return nil, fmt.Errorf("%w: the file is larger than 16 KiB or is not text", errDefinitionBad)
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	var definition Definition
	if err := decoder.Decode(&definition); err != nil {
		return nil, fmt.Errorf("%w: %v", errDefinitionBad, err)
	}
	if decoder.More() {
		return nil, fmt.Errorf("%w: the file holds more than one object", errDefinitionBad)
	}
	if err := definition.check(); err != nil {
		return nil, fmt.Errorf("%w: %v", errDefinitionBad, err)
	}
	return &definition, nil
}

func (d *Definition) check() error {
	if len(d.Suites) < 1 || len(d.Suites) > suiteLimit {
		return errors.New("suites must hold 1 to 16 suites")
	}
	seen := make(map[string]bool, len(d.Suites))
	for i := range d.Suites {
		suite := &d.Suites[i]
		if !suiteKeyPattern.MatchString(suite.Key) {
			return fmt.Errorf("suite %d has no valid key", i+1)
		}
		if seen[suite.Key] {
			return fmt.Errorf("the key %s is used twice", suite.Key)
		}
		seen[suite.Key] = true
		if err := suite.check(); err != nil {
			return fmt.Errorf("suite %s: %v", suite.Key, err)
		}
	}
	return nil
}

func (s *Suite) check() error {
	switch s.Kind {
	case kindGo:
		if s.Command != nil {
			return errors.New("a suite of the kind go has no object command")
		}
	case kindCommand:
		if s.Go != nil {
			return errors.New("a suite of the kind command has no object go")
		}
		c := s.Command
		switch {
		case c == nil:
			return errors.New("a suite of the kind command needs the object command")
		case c.Whole != "" && (c.List != "" || c.Run != ""):
			return errors.New("command holds whole, or list and run, not both")
		case c.Whole == "" && (c.List == "" || c.Run == ""):
			return errors.New("command needs whole, or list and run")
		case c.Run != "" && !strings.Contains(c.Run, "{item}"):
			return errors.New("run must hold {item}")
		}
		for _, text := range []string{c.Whole, c.List, c.Run} {
			if !validText(text, commandTextLimit) {
				return errors.New("a command is larger than 4 KiB or is not text")
			}
		}
	default:
		return fmt.Errorf("the kind %q is not known", s.Kind)
	}
	for _, os := range s.OS {
		if os != osLinux && os != osMacOS {
			return fmt.Errorf("the operating system %q is not linux or macos", os)
		}
	}
	if n := s.Needs; n != nil {
		for _, arch := range n.Arch {
			if arch != "amd64" && arch != "arm64" {
				return fmt.Errorf("the processor type %q is not amd64 or arm64", arch)
			}
		}
		if len(n.Tools) > listOfStringsMax {
			return errors.New("needs names too many tools")
		}
		for _, tool := range n.Tools {
			if !toolNeedPattern.MatchString(tool) || len(tool) > toolNameLimit+2+toolVersionLimit {
				return fmt.Errorf("the tool %q is not a name with an optional >= and a version", tool)
			}
		}
	}
	if svc := s.Services; svc != nil && svc.Postgres != nil {
		// The database's variable may start with LGTM_, as this repository's own does (rule 11).
		if !validVariableName(svc.Postgres.Variable) {
			return errors.New("the variable of postgres is not a valid name")
		}
	}
	if len(s.Prepare) > prepareLimit {
		return errors.New("prepare holds more than 8 commands")
	}
	for _, text := range s.Prepare {
		if text == "" || !validText(text, prepareTextLimit) {
			return errors.New("a command of prepare is empty, larger than 1 KiB or not text")
		}
	}
	if len(s.Paths) > pathPatternLimit {
		return errors.New("paths holds more than 64 patterns")
	}
	for _, pattern := range s.Paths {
		if pattern == "" || !validText(pattern, itemLimit) {
			return errors.New("a pattern of paths is empty or not text")
		}
	}
	if len(s.Env) > suiteEnvLimit {
		return errors.New("env holds more than 32 variables")
	}
	for name, value := range s.Env {
		if config.RefusedAgentEnvironmentName(name) {
			return fmt.Errorf("env may not set %q", name)
		}
		if !validText(value, suiteEnvValueMax) {
			return fmt.Errorf("the value of %q is too long or not text", name)
		}
	}
	switch s.Network {
	case "", "any", "loopback":
	default:
		return fmt.Errorf("the network %q is not any or loopback", s.Network)
	}
	if g := s.Go; g != nil {
		for _, list := range [][]string{g.Packages, g.Tags, g.Flags} {
			if len(list) > listOfStringsMax {
				return errors.New("a list of go holds too many entries")
			}
			for _, entry := range list {
				if entry == "" || !validText(entry, itemLimit) {
					return errors.New("an entry of go is empty or not text")
				}
			}
		}
		for _, pkg := range g.Packages {
			if strings.HasPrefix(pkg, "-") {
				return errors.New("a package may not start with a dash")
			}
		}
	}
	return nil
}

// suite returns the named suite.
func (d *Definition) suite(key string) (*Suite, error) {
	for i := range d.Suites {
		if d.Suites[i].Key == key {
			return &d.Suites[i], nil
		}
	}
	return nil, errNoSuchSuite
}

// legs returns the operating systems of a suite, linux by default.
func (s *Suite) legs() []string {
	if len(s.OS) == 0 {
		return []string{osLinux}
	}
	return s.OS
}

// loopback says whether the suite restricts test connections to loopback.
func (s *Suite) loopback() bool { return s.Network == "loopback" }

// toolNeeds returns the tools that the suite needs and its kind needs, by name, with the version
// that each needs or "".
func (s *Suite) toolNeeds() map[string]string {
	needs := make(map[string]string)
	if s.Kind == kindGo {
		needs["go"] = ""
	}
	if s.Needs != nil {
		for _, tool := range s.Needs.Tools {
			match := toolNeedPattern.FindStringSubmatch(tool)
			if match != nil {
				needs[match[1]] = match[2]
			}
		}
	}
	return needs
}

func validText(text string, limit int) bool {
	return len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func validVariableName(name string) bool {
	if name == "" || name == "PATH" || name == "HOME" {
		return false
	}
	for i, r := range name {
		letter := r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// runPrepare runs the commands of a suite's prepare in order in the source folder. It returns the
// output of the command that failed.
func runPrepare(ctx context.Context, launch *launcher, suite *Suite, dir string, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultPrepareMax)
	defer cancel()
	for _, text := range suite.Prepare {
		result := launch.run(ctx, process{argv: []string{"sh", "-c", text}, dir: dir, env: env})
		if ctx.Err() != nil {
			return result.output, ctx.Err()
		}
		if result.failed() {
			var out bytes.Buffer
			fmt.Fprintf(&out, "$ %s\n%s", text, result.failureOutput())
			if result.err != nil {
				fmt.Fprintf(&out, "\n%v", result.err)
			}
			return out.String(), errPrepareFailed
		}
	}
	return "", nil
}

var errPrepareFailed = errors.New("testrun: a command of prepare failed")

// compareVersions compares two dotted versions number by number. A missing number counts as 0.
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		var x, y int
		if i < len(as) {
			x = leadingNumber(as[i])
		}
		if i < len(bs) {
			y = leadingNumber(bs[i])
		}
		if x != y {
			return x - y
		}
	}
	return 0
}

func leadingNumber(text string) int {
	n := 0
	for _, r := range text {
		if r < '0' || r > '9' || n > 1<<24 {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// missingTools checks the checkout's selected versions first. Other tools
// still come from the runner's last scan.
func missingTools(suite *Suite, defaults, selected map[string]string) []string {
	var missing []string
	for name, version := range suite.toolNeeds() {
		have, ok := selected[name]
		if !ok {
			have, ok = defaults[name]
		}
		if !ok || version != "" && (have == "" || compareVersions(have, version) < 0) {
			if version != "" {
				name += ">=" + version
				if have != "" {
					name += " (found " + have + ")"
				}
			}
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}
