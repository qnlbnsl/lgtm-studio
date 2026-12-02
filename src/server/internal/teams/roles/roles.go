// Package roles composes the role instructions that the server gives each agent at its start.
//
// The server ships one file for each role: lead, builder, test writer, reviewer and the agent of a
// repository. A file of the same name in the folder that the server's settings name replaces the
// shipped file of that role.
// The server composes the instructions when it stores a start, stores the text with the start,
// and puts the text's SHA-256 into StartAgent. The runner fetches the text with
// GetStartInstructions and checks it against that hash.
package roles

import (
	"crypto/sha256"
	"embed"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	// MaxRoleFileBytes is the largest replacing file that the server reads.
	MaxRoleFileBytes = 24 << 10
	// MaxInstructionsBytes is the largest composed text, as link revision 4 bounds it.
	MaxInstructionsBytes = 32 << 10
	// maxNameBytes bounds the agent's name in the composed text. Names are chosen by the server.
	maxNameBytes = 128
)

// lineReplacingUnusable is the one fixed line for an unsafe or oversized replacing file.
// It names the role and never the folder, the file's path or its content.
const lineReplacingUnusable = "A replacing role file is unsafe or oversized, so the shipped instructions are used."

var errInvalidComposition = errors.New("The role instructions cannot be composed.")

//go:embed shipped/*.md
var shipped embed.FS

// Instructions are the composed role instructions of one start.
type Instructions struct {
	Role   webv1.AgentRole
	Text   string
	SHA256 [sha256.Size]byte
}

// Hash returns a copy of the SHA-256 for StartAgent.instructions_sha256.
func (i Instructions) Hash() []byte {
	return append([]byte(nil), i.SHA256[:]...)
}

// Library composes instructions from the shipped files and an optional replacing folder.
// It reads a replacing file again at every composition, so a changed file reaches the next start.
type Library struct {
	folder string
	log    *slog.Logger
}

// New returns a library. An empty folder means that every role uses its shipped file.
func New(folder string, log *slog.Logger) *Library {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Library{folder: folder, log: log}
}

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

// Compose returns the instructions of a role for the agent of the given name.
// The text is one fixed line that names the agent, then the role's file.
func (l *Library) Compose(role webv1.AgentRole, name string) (Instructions, error) {
	file, ok := fileName(role)
	if !ok || name == "" || len(name) > maxNameBytes || !utf8.ValidString(name) ||
		strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return Instructions{}, errInvalidComposition
	}
	body, err := shipped.ReadFile("shipped/" + file)
	if err != nil {
		return Instructions{}, err
	}
	if replacing, ok := l.replacing(file, role); ok {
		body = replacing
	}
	text := "LGTM Studio calls you " + name + ".\n\n" + string(body)
	if len(text) > MaxInstructionsBytes || !validText(text) {
		return Instructions{}, errInvalidComposition
	}
	return Instructions{Role: role, Text: text, SHA256: sha256.Sum256([]byte(text))}, nil
}

// replacing reads the role's file from the replacing folder. A missing file returns false
// quietly. An unsafe or oversized file returns false and logs one fixed line.
func (l *Library) replacing(file string, role webv1.AgentRole) ([]byte, bool) {
	if l == nil || l.folder == "" {
		return nil, false
	}
	body, err := readRegularFile(filepath.Join(l.folder, file))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			l.log.Warn(lineReplacingUnusable, "role", strings.TrimSuffix(file, ".md"))
		}
		return nil, false
	}
	return body, true
}

var errUnusableFile = errors.New("The replacing role file is unusable.")

// readRegularFile opens a file without following a link in its place, and reads it only when it
// is a regular file of at most MaxRoleFileBytes of UTF-8 text without a NUL.
func readRegularFile(path string) ([]byte, error) {
	// O_NONBLOCK keeps a named pipe in the file's place from blocking the open.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fs.ErrNotExist
		}
		return nil, errUnusableFile
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxRoleFileBytes {
		return nil, errUnusableFile
	}
	// The file may grow after the check, so the read is bounded too.
	body, err := io.ReadAll(io.LimitReader(file, MaxRoleFileBytes+1))
	if err != nil || len(body) > MaxRoleFileBytes || !validText(string(body)) {
		return nil, errUnusableFile
	}
	return body, nil
}

func validText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}
