package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protojson"
	"gopkg.in/yaml.v3"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// maxPromptBytes leaves room for the line that names the agent, which the server adds.
const maxPromptBytes = roles.MaxInstructionsBytes - 512

const maxPurposeBytes = 512

// definitionID is the form of an identifier of a profile or a workflow. It names a folder or a file
// of a repository.
var definitionID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// profileFile is agent.yaml of a repository's profile. prompt.md beside it holds the prompt, and the
// folder's name is the identifier.
type profileFile struct {
	Version     int      `yaml:"version"`
	Name        string   `yaml:"name"`
	Purpose     string   `yaml:"purpose"`
	Work        string   `yaml:"work"`
	Tools       []string `yaml:"tools"`
	Permissions []string `yaml:"permissions"`
}

// workWords are the words of agent.yaml for the kind of work.
var workWords = map[string]webv1.AgentRole{
	"lead": webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, "team-lead": webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
	"build": webv1.AgentRole_AGENT_ROLE_BUILDER, "test": webv1.AgentRole_AGENT_ROLE_TEST_WRITER,
	"review": webv1.AgentRole_AGENT_ROLE_REVIEWER,
}

func workWord(role webv1.AgentRole) string {
	for word, r := range workWords {
		if r == role {
			return word
		}
	}
	return ""
}

// ParseProfileFiles reads a repository's profile from its two files.
func ParseProfileFiles(id string, manifest, prompt []byte) (*webv1.AgentProfile, error) {
	var f profileFile
	decoder := yaml.NewDecoder(bytes.NewReader(manifest))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, errors.New("The file agent.yaml is not a profile: " + shortReason(err.Error()))
	}
	if f.Version != FormatVersion {
		return nil, fmt.Errorf("The profile's version must be %d.", FormatVersion)
	}
	p := &webv1.AgentProfile{Id: id, Name: f.Name, Purpose: f.Purpose, Role: workWords[f.Work], Prompt: string(prompt), Tools: f.Tools, Permissions: f.Permissions}
	if problems := ProfileProblems(p); len(problems) > 0 {
		return nil, errors.New(problems[0])
	}
	return p, nil
}

// ProfileFiles writes a profile as the two files of a repository.
func ProfileFiles(p *webv1.AgentProfile) (manifest, prompt []byte, err error) {
	manifest, err = yaml.Marshal(profileFile{Version: FormatVersion, Name: p.GetName(), Purpose: p.GetPurpose(), Work: workWord(p.GetRole()),
		Tools: p.GetTools(), Permissions: p.GetPermissions()})
	return manifest, []byte(p.GetPrompt()), err
}

// ProfileProblems returns every reason why a profile cannot be saved. A profile that names a tool
// without the tool's permission can be saved. The step that needs the tool is then blocked.
func ProfileProblems(p *webv1.AgentProfile) []string {
	if p == nil {
		return []string{"The profile is empty."}
	}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if !definitionID.MatchString(p.GetId()) {
		add("The profile's identifier is missing or not valid.")
	}
	if !validLine(p.GetName(), maxNameBytes) {
		add("The profile's name is missing or not valid.")
	}
	if p.GetPurpose() != "" && !validLine(p.GetPurpose(), maxPurposeBytes) {
		add("The profile's purpose is not one line of at most %d bytes.", maxPurposeBytes)
	}
	if workWord(p.GetRole()) == "" {
		add("The profile names no kind of work.")
	}
	if strings.TrimSpace(p.GetPrompt()) == "" || len(p.GetPrompt()) > maxPromptBytes || !utf8.ValidString(p.GetPrompt()) || strings.ContainsRune(p.GetPrompt(), 0) {
		add("The profile's prompt is missing, longer than %d bytes, or not valid text.", maxPromptBytes)
	}
	for i, tool := range p.GetTools() {
		if _, ok := agentactions.Of(tool); !ok {
			add("The profile names the unknown tool %q.", tool)
		} else if slices.Contains(p.GetTools()[:i], tool) {
			add("The profile repeats the tool %q.", tool)
		}
	}
	for i, permission := range p.GetPermissions() {
		if !agentactions.Known(permission) {
			add("The profile names the unknown permission %q.", permission)
		} else if slices.Contains(p.GetPermissions()[:i], permission) {
			add("The profile repeats the permission %q.", permission)
		}
	}
	return problems
}

func marshalProfile(p *webv1.AgentProfile) ([]byte, error) {
	return protojson.MarshalOptions{UseProtoNames: true}.Marshal(p)
}

func parseProfile(body []byte) (*webv1.AgentProfile, error) {
	p := &webv1.AgentProfile{}
	if err := protojson.Unmarshal(body, p); err != nil {
		return nil, errors.New("The stored profile cannot be read.")
	}
	return p, nil
}

// allows reports whether a profile gives a tool: it names the tool and asks for its permission.
func allows(p *webv1.AgentProfile, tool string) bool {
	permission, ok := agentactions.Of(tool)
	return ok && slices.Contains(p.GetTools(), tool) && slices.Contains(p.GetPermissions(), permission)
}
