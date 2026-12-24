// Package roles composes the role instructions that the server gives each agent at its start.
//
// The server ships one file for each role: lead, builder, test writer, reviewer and the agent of a
// repository. The owner can save text that replaces a role's shipped file.
// The server composes the instructions when it stores a start, stores the text with the start,
// and puts the text's SHA-256 into StartAgent. The runner fetches the text with
// GetStartInstructions and checks it against that hash.
package roles

import (
	"crypto/sha256"
	"embed"
	"errors"
	"strings"
	"unicode/utf8"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
)

const (
	// MaxInstructionsBytes is the largest text of a role or a profile with its step. It leaves room for
	// one full guardrail text and the blank line before it in MaxComposedBytes.
	MaxInstructionsBytes = MaxComposedBytes - 12<<10 - 2
	// maxNameBytes bounds the agent's name in the composed text. Names are chosen by the server.
	maxNameBytes = 128
)

var errInvalidComposition = errors.New("The role instructions cannot be composed.")

//go:embed shipped/*.md
var shipped embed.FS

// Instructions are the composed role instructions of one start.
type Instructions struct {
	Role webv1.AgentRole
	Text string
	// RoleText is the text of the role alone.
	RoleText string
	SHA256   [sha256.Size]byte
	// Changes are the owner's applied changes that the start is due, and ChangesLeftOut says that
	// the instructions had no room for them.
	Changes        []changes.Applied
	ChangesLeftOut bool
}

// Hash returns a copy of the SHA-256 for StartAgent.instructions_sha256.
func (i Instructions) Hash() []byte {
	return append([]byte(nil), i.SHA256[:]...)
}

// Library composes instructions from the shipped files and the stored role texts.
type Library struct {
	// setup is the part of agent files. With it, a start composes the owner's text of its role,
	// and carries the guardrail text and the agent files of its project. Stage 2, part 10.
	setup StartSetup
}

// UseStartSetup installs the part of agent files for every start that the library composes. It is
// set before the server serves.
func (l *Library) UseStartSetup(setup StartSetup) { l.setup = setup }

// fileName returns the file of a role, or false for a role that has no instructions.
func fileName(role webv1.AgentRole) (string, bool) {
	switch role {
	case webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD:
		return "lead.md", true
	case webv1.AgentRole_AGENT_ROLE_BUILDER:
		return "builder.md", true
	case webv1.AgentRole_AGENT_ROLE_TEST_WRITER:
		return "test-writer.md", true
	case webv1.AgentRole_AGENT_ROLE_REVIEWER:
		return "reviewer.md", true
	case webv1.AgentRole_AGENT_ROLE_TEAM_LEAD:
		return "team-lead.md", true
	case webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT:
		// The repository agent is stored as a lead, and its start composes its own file.
		return "repository.md", true
	default:
		return "", false
	}
}

// profileOf returns the identifier of the agent profile that a start of the role follows, by which
// an applied change names its agents.
func profileOf(role webv1.AgentRole, importLead bool) string {
	switch {
	case role == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD && importLead:
		return "import-lead"
	case role == webv1.AgentRole_AGENT_ROLE_EXPLORER:
		return "import-explorer"
	}
	file, _ := fileName(role)
	return strings.TrimSuffix(file, ".md")
}

// Compose returns the instructions of a role for the agent of the given name.
// The text is one fixed line that names the agent, then the role's file.
func (l *Library) Compose(role webv1.AgentRole, name string) (Instructions, error) {
	return l.compose(role, name, false)
}

func (l *Library) compose(role webv1.AgentRole, name string, importing bool) (Instructions, error) {
	file, ok := fileName(role)
	// Team leads also have ImportLead for tool access. Only the project
	// lead coordinates the entire import.
	if importing && role == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD {
		file = "import-lead.md"
	}
	if !ok {
		return Instructions{}, errInvalidComposition
	}
	body, err := shipped.ReadFile("shipped/" + file)
	if err != nil {
		return Instructions{}, err
	}
	return composeText(role, name, string(body))
}

func composeText(role webv1.AgentRole, name, body string) (Instructions, error) {
	if name == "" || len(name) > maxNameBytes || !utf8.ValidString(name) ||
		strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return Instructions{}, errInvalidComposition
	}
	text := "LGTM Studio calls you " + name + ".\n\n" + body
	if len(text) > MaxInstructionsBytes || !validText(text) {
		return Instructions{}, errInvalidComposition
	}
	return Instructions{Role: role, Text: text, SHA256: sha256.Sum256([]byte(text))}, nil
}

func validText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// DiscoveryTask supplies the same scope to the import lead and the scout.
func DiscoveryTask(part string) (string, bool) {
	switch part {
	case "products":
		return "Identify active products, entry points, instructions, shared code and retired examples.", true
	case "dependencies":
		return "Identify tools, lockfiles, versions and missing prerequisites.", true
	case "interface":
		return "Find actual screens, components, design sources and sample data.", true
	case "tests":
		return "Discover suites, commands, platforms and prerequisites without running them.", true
	default:
		return "", false
	}
}
