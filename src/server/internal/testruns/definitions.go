package testruns

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of a test definition, rules 24 and 25.
const (
	definitionLimit   = 16 << 10
	suiteLimit        = 16
	prepareLimit      = 8
	prepareBytes      = 1 << 10
	pathLimit         = 64
	envLimit          = 32
	envValueBytes     = 4096
	listLimit         = 64
	commandTextBytes  = 4 << 10
	variableNameBytes = 64
)

// Definition is a valid test definition: the file `.lgtm/tests.json` of a repository.
type Definition struct {
	Suites []Suite
}

// Suite is one entry of a definition.
type Suite struct {
	Key  string
	Kind string
	// OS lists the legs of the suite: linux, macos, or both.
	OS       []string
	Needs    Needs
	Postgres string
	Prepare  []string
	Paths    []string
	Env      map[string]string
	Network  string
}

// Needs is what a runner must have to run a leg of a suite (rule 37).
type Needs struct {
	Arch            []string
	Tools           []ToolNeed
	MemoryGigabytes uint32
	Processors      uint32
}

// ToolNeed is a tool by name, with an optional lowest version.
type ToolNeed struct {
	Name    string
	Version string
}

// Text is the need as the file writes it.
func (t ToolNeed) Text() string {
	if t.Version == "" {
		return t.Name
	}
	return t.Name + ">=" + t.Version
}

type rawDefinition struct {
	Suites []json.RawMessage `json:"suites"`
}

type rawSuite struct {
	Key      string            `json:"key"`
	Kind     string            `json:"kind"`
	OS       []string          `json:"os"`
	Needs    *rawNeeds         `json:"needs"`
	Services *rawServices      `json:"services"`
	Prepare  []string          `json:"prepare"`
	Paths    []string          `json:"paths"`
	Env      map[string]string `json:"env"`
	Network  string            `json:"network"`
	Go       *rawGo            `json:"go"`
	Command  *rawCommand       `json:"command"`
}

type rawNeeds struct {
	Arch            []string `json:"arch"`
	Tools           []string `json:"tools"`
	MemoryGigabytes *uint32  `json:"memory_gigabytes"`
	Processors      *uint32  `json:"processors"`
}

type rawServices struct {
	Postgres *rawPostgres `json:"postgres"`
}

type rawPostgres struct {
	Variable string `json:"variable"`
}

type rawGo struct {
	Packages []string `json:"packages"`
	Race     *bool    `json:"race"`
	Tags     []string `json:"tags"`
	Flags    []string `json:"flags"`
}

type rawCommand struct {
	Whole *string `json:"whole"`
	List  *string `json:"list"`
	Run   *string `json:"run"`
}

var (
	toolNeed     = regexp.MustCompile(`^([a-z0-9-]{1,32})(>=([0-9]+(\.[0-9]+)*))?$`)
	variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	goTag        = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

// refusedEnvironmentPrefixes start the names that a suite may not set, as the client's
// agent_environment refuses them.
var refusedEnvironmentPrefixes = []string{"LGTM_", "CLAUDE_", "CODEX_", "ANTHROPIC_", "OPENAI_"}

// ParseDefinition reads a test definition and checks every rule of rules 24, 25 and 30. The error
// is a sentence that the owner reads beside a proposal.
func ParseDefinition(text string) (Definition, error) {
	if text == "" || len(text) > definitionLimit {
		return Definition{}, errors.New("The file must hold 1 byte to 16 KiB.")
	}
	if !utf8.ValidString(text) {
		return Definition{}, errors.New("The file is not valid UTF-8 text.")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &top); err != nil || top == nil {
		return Definition{}, errors.New("The file is not a JSON object.")
	}
	for key := range top {
		switch key {
		case "suites":
		case "budget":
			return Definition{}, errors.New("A budget is set by the owner on the server, not in the file.")
		default:
			return Definition{}, fmt.Errorf("The key %q is not a key of a test definition.", key)
		}
	}
	var raw rawDefinition
	if err := strictDecode([]byte(text), &raw); err != nil {
		return Definition{}, errors.New("The file does not follow the shape of a test definition.")
	}
	if len(raw.Suites) == 0 || len(raw.Suites) > suiteLimit {
		return Definition{}, errors.New("The file must list 1 to 16 suites.")
	}
	definition := Definition{Suites: make([]Suite, 0, len(raw.Suites))}
	seen := map[string]bool{}
	for i, message := range raw.Suites {
		suite, err := parseSuite(message)
		if err != nil {
			return Definition{}, fmt.Errorf("Suite %d: %w", i+1, err)
		}
		if seen[suite.Key] {
			return Definition{}, fmt.Errorf("Suite %d: the key %q is used twice.", i+1, suite.Key)
		}
		seen[suite.Key] = true
		definition.Suites = append(definition.Suites, suite)
	}
	return definition, nil
}

// suiteKeys are the keys of a suite, rule 25.
var suiteKeys = map[string]bool{
	"key": true, "kind": true, "os": true, "needs": true, "services": true, "prepare": true, "paths": true,
	"env": true, "network": true, "go": true, "command": true,
}

func parseSuite(message json.RawMessage) (Suite, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(message, &keys); err != nil || keys == nil {
		return Suite{}, errors.New("a suite must be a JSON object.")
	}
	for key := range keys {
		if key == "budget" {
			return Suite{}, errors.New("a budget is set by the owner on the server, not in the file.")
		}
		if !suiteKeys[key] {
			return Suite{}, fmt.Errorf("the key %q is not a key of a suite.", key)
		}
	}
	var raw rawSuite
	if err := strictDecode(message, &raw); err != nil {
		return Suite{}, errors.New("the suite does not follow the shape of a suite.")
	}
	suite := Suite{Key: raw.Key, Kind: raw.Kind, Network: raw.Network}
	if !link.TestSuiteKey.MatchString(raw.Key) {
		return Suite{}, errors.New("the key must be 1 to 32 lowercase letters, digits and dashes, starting with a letter.")
	}
	switch raw.Kind {
	case "go":
		if raw.Command != nil {
			return Suite{}, errors.New("a suite of the kind go has no command object.")
		}
		if err := checkGo(raw.Go); err != nil {
			return Suite{}, err
		}
	case "command":
		if raw.Go != nil {
			return Suite{}, errors.New("a suite of the kind command has no go object.")
		}
		if err := checkCommand(raw.Command); err != nil {
			return Suite{}, err
		}
	case "playwright", "pytest":
		if _, goSettings := keys["go"]; goSettings {
			return Suite{}, fmt.Errorf("a suite of the kind %s has no go object.", raw.Kind)
		}
		if _, commandSettings := keys["command"]; commandSettings {
			return Suite{}, fmt.Errorf("a suite of the kind %s has no command object.", raw.Kind)
		}
	default:
		return Suite{}, errors.New("the kind must be go, command, playwright or pytest.")
	}
	if _, present := keys["os"]; !present {
		suite.OS = []string{"linux"}
	} else {
		if len(raw.OS) == 0 {
			return Suite{}, errors.New("os must list linux, macos, or both.")
		}
		for _, os := range raw.OS {
			if (os != "linux" && os != "macos") || slices.Contains(suite.OS, os) {
				return Suite{}, errors.New("os must list linux, macos, or both, each once.")
			}
			suite.OS = append(suite.OS, os)
		}
	}
	if raw.Needs != nil {
		needs, err := parseNeeds(raw.Needs)
		if err != nil {
			return Suite{}, err
		}
		suite.Needs = needs
	}
	if raw.Services != nil {
		if raw.Services.Postgres == nil {
			return Suite{}, errors.New("services must name postgres.")
		}
		name := raw.Services.Postgres.Variable
		if len(name) > variableNameBytes || !variableName.MatchString(name) || name == "PATH" || name == "HOME" {
			return Suite{}, errors.New("the variable of postgres must be a portable variable name other than PATH and HOME.")
		}
		suite.Postgres = name
	}
	if len(raw.Prepare) > prepareLimit {
		return Suite{}, errors.New("prepare holds at most 8 commands.")
	}
	for _, command := range raw.Prepare {
		if !validText(command, prepareBytes) {
			return Suite{}, errors.New("each command of prepare must be 1 byte to 1 KiB of text.")
		}
	}
	suite.Prepare = raw.Prepare
	if len(raw.Paths) > pathLimit {
		return Suite{}, errors.New("paths holds at most 64 patterns.")
	}
	for _, pattern := range raw.Paths {
		if !validText(pattern, 1024) || strings.ContainsAny(pattern, "\r\n") {
			return Suite{}, errors.New("each pattern of paths must be 1 byte to 1 KiB of text on one line.")
		}
	}
	suite.Paths = raw.Paths
	if len(raw.Env) > envLimit {
		return Suite{}, errors.New("env holds at most 32 variables.")
	}
	for name, value := range raw.Env {
		if refusedEnvironmentName(name) {
			return Suite{}, fmt.Errorf("env may not set %q.", name)
		}
		if len(value) > envValueBytes || strings.ContainsRune(value, 0) {
			return Suite{}, fmt.Errorf("the value of %q in env must be at most 4,096 bytes without a NUL byte.", name)
		}
	}
	suite.Env = raw.Env
	switch raw.Network {
	case "":
		suite.Network = "any"
	case "any", "loopback":
	default:
		return Suite{}, errors.New("network must be any or loopback.")
	}
	return suite, nil
}

func parseNeeds(raw *rawNeeds) (Needs, error) {
	var needs Needs
	for _, arch := range raw.Arch {
		if (arch != "amd64" && arch != "arm64") || slices.Contains(needs.Arch, arch) {
			return Needs{}, errors.New("needs.arch must list amd64, arm64, or both, each once.")
		}
		needs.Arch = append(needs.Arch, arch)
	}
	if len(raw.Tools) > 32 {
		return Needs{}, errors.New("needs.tools holds at most 32 tools.")
	}
	for _, tool := range raw.Tools {
		match := toolNeed.FindStringSubmatch(tool)
		if match == nil || len(tool) > 96 {
			return Needs{}, fmt.Errorf("the tool %q must be a name with an optional >= and a dotted version.", tool)
		}
		needs.Tools = append(needs.Tools, ToolNeed{Name: match[1], Version: match[3]})
	}
	if raw.MemoryGigabytes != nil {
		needs.MemoryGigabytes = *raw.MemoryGigabytes
	}
	if raw.Processors != nil {
		needs.Processors = *raw.Processors
	}
	return needs, nil
}

func checkGo(raw *rawGo) error {
	if raw == nil {
		return nil
	}
	if len(raw.Packages) > listLimit || len(raw.Tags) > listLimit || len(raw.Flags) > listLimit {
		return errors.New("go holds at most 64 packages, tags and flags.")
	}
	for _, pattern := range raw.Packages {
		if !validText(pattern, 1024) || strings.ContainsAny(pattern, " \r\n") {
			return errors.New("each package of go must be a pattern without spaces.")
		}
	}
	for _, tag := range raw.Tags {
		if !goTag.MatchString(tag) {
			return errors.New("each tag of go must be 1 to 64 letters, digits, dots, dashes or underscores.")
		}
	}
	for _, flag := range raw.Flags {
		if !validText(flag, 1024) || !strings.HasPrefix(flag, "-") {
			return errors.New("each flag of go must start with a dash.")
		}
	}
	return nil
}

func checkCommand(raw *rawCommand) error {
	if raw == nil {
		return errors.New("a suite of the kind command needs a command object.")
	}
	whole := raw.Whole != nil
	listed := raw.List != nil || raw.Run != nil
	switch {
	case whole == listed:
		return errors.New("command holds either whole, or list and run.")
	case whole:
		if !validText(*raw.Whole, commandTextBytes) {
			return errors.New("whole must be 1 byte to 4 KiB of text.")
		}
	default:
		if raw.List == nil || raw.Run == nil || !validText(*raw.List, commandTextBytes) || !validText(*raw.Run, commandTextBytes) {
			return errors.New("list and run must each be 1 byte to 4 KiB of text.")
		}
		if !strings.Contains(*raw.Run, "{item}") {
			return errors.New("run must hold {item}.")
		}
	}
	return nil
}

// strictDecode decodes one JSON value and refuses an unknown key or trailing data.
func strictDecode(data []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data")
	}
	return nil
}

func validText(text string, limit int) bool {
	return text != "" && len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// refusedEnvironmentName reports whether a suite may not set the variable, under the client's rule
// of agent_environment: PATH, HOME, a name that is not portable, or a refused prefix.
func refusedEnvironmentName(name string) bool {
	if name == "" || name == "PATH" || name == "HOME" || len(name) > variableNameBytes || !variableName.MatchString(name) {
		return true
	}
	for _, prefix := range refusedEnvironmentPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// approvedDefinition is the definition that the owner approved for a repository.
type approvedDefinition struct {
	Text   string
	SHA256 []byte
}

// readApproved returns the approved definition of a repository, and false when it has none.
func readApproved(ctx context.Context, q machines.Querier, repositoryID string) (approvedDefinition, bool, error) {
	var approved approvedDefinition
	err := q.QueryRow(ctx, `SELECT definition, sha256 FROM test_definitions WHERE repository_id = $1`,
		repositoryID).Scan(&approved.Text, &approved.SHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		return approvedDefinition{}, false, nil
	}
	return approved, err == nil, err
}

// proposeDefinition stores the file of a source as a proposal of the repository, once for each
// digest, when it differs from the approved definition (rule 27). It reports whether the file
// differs.
func proposeDefinition(ctx context.Context, tx *store.Tx, repositoryID, runID, text string, approved []byte) (bool, error) {
	sum := sha256.Sum256([]byte(text))
	if bytes.Equal(sum[:], approved) {
		return false, nil
	}
	id, err := store.NewID()
	if err != nil {
		return false, err
	}
	var problem *string
	if _, err := ParseDefinition(text); err != nil {
		sentence := err.Error()
		problem = &sentence
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO test_proposals (id, repository_id, definition, sha256, error, run_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (repository_id, sha256) DO NOTHING`, id, repositoryID, text, sum[:], problem, runID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Record(store.ChangeRef{Topic: bellTopic, Key: id, Change: store.Saved}); err != nil {
			return false, err
		}
	}
	return true, nil
}
