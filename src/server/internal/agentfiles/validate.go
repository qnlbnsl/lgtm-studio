package agentfiles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The harnesses that have documents, in the order that a level lists them.
const (
	HarnessClaude      = "claude"
	HarnessCodex       = "codex"
	HarnessAntigravity = "antigravity"
	HarnessCursor      = "cursor"
)

// Harnesses lists every harness with a document.
var Harnesses = []string{HarnessClaude, HarnessCodex, HarnessAntigravity, HarnessCursor}

// The bounds of rules 3, 4 to 6, 22 and 39.
const (
	MaxTextBytes        = 12 << 10
	MaxDocumentBytes    = 16 << 10
	MaxSkillTextBytes   = 96 << 10
	MaxSkillFiles       = 32
	MaxSkillPathBytes   = 256
	MaxSkillFileBytes   = 64 << 10
	MaxSkillBytes       = 256 << 10
	MaxSkills           = 16
	MaxCompositionBytes = 1 << 20
	MaxPageBytes        = 256 << 10
	MaxRoleTextBytes    = 24 << 10
	MaxSkillNameBytes   = 64
)

// ValidationError is a refusal of a save, with a sentence that names the part or the key. It
// becomes `invalid_argument`.
type ValidationError struct{ sentence string }

func (e *ValidationError) Error() string { return e.sentence }

func invalid(format string, args ...any) error {
	return &ValidationError{sentence: fmt.Sprintf(format, args...)}
}

var (
	skillName   = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	pathElement = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	// secretReference is the whole value that names a secret of tool servers (rule 15c).
	secretReference = regexp.MustCompile(`^\$\{secret:([A-Z0-9_]{1,64})\}$`)
	secretName      = regexp.MustCompile(`^[A-Z0-9_]{1,64}$`)
)

// validHarness reports whether the harness has a document.
func validHarness(harness string) bool {
	for _, h := range Harnesses {
		if h == harness {
			return true
		}
	}
	return false
}

// validateText checks a guardrail text (rule 3).
func validateText(text string) error {
	if len(text) > MaxTextBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return invalid("The guardrail text must be UTF-8 of at most 12,288 bytes.")
	}
	return nil
}

// parseDocument reads the document of a harness into a table. An empty document is an empty
// table. A JSON document keeps its numbers as written.
func parseDocument(harness, text string) (map[string]any, error) {
	if len(text) > MaxDocumentBytes || !utf8.ValidString(text) {
		return nil, invalid("The document must be UTF-8 of at most 16,384 bytes.")
	}
	return decodeDocument(harness, text)
}

// decodeDocument reads text that has already passed the caller's byte and encoding checks.
func decodeDocument(harness, text string) (map[string]any, error) {
	if strings.TrimSpace(text) == "" {
		return map[string]any{}, nil
	}
	if harness == HarnessCodex {
		table, err := parseTOML(text)
		if err != nil {
			return nil, &ValidationError{sentence: err.Error()}
		}
		return table, nil
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, invalid("The document is not valid JSON.")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, invalid("The document is not valid JSON.")
	}
	table, ok := value.(map[string]any)
	if !ok {
		return nil, invalid("The document must be a JSON object.")
	}
	return table, nil
}

// serversKey names the key of a document that holds its tool servers, or "" for none.
func serversKey(harness string) string {
	switch harness {
	case HarnessClaude, HarnessCursor:
		return "mcpServers"
	case HarnessCodex:
		return "mcp_servers"
	}
	return ""
}

// validateDocument parses a document and checks its shape, its reserved keys (rule 10) and its
// references to secrets (rule 15c). The known secrets are the names that exist; nil skips the
// check of existence.
func validateDocument(harness, text string, known map[string]bool) (map[string]any, error) {
	if !validHarness(harness) {
		return nil, invalid("The harness has no document.")
	}
	table, err := parseDocument(harness, text)
	if err != nil {
		return nil, err
	}
	if key := serversKey(harness); key != "" {
		if servers, ok := table[key]; ok {
			list, isTable := servers.(map[string]any)
			if !isTable {
				return nil, invalid("The key %s must hold an object of tool servers.", key)
			}
			for name, server := range list {
				if _, ok := server.(map[string]any); !ok {
					return nil, invalid("The tool server %s.%s must be an object.", key, name)
				}
			}
		}
	}
	if path, ok := reservedKey(harness, table); ok {
		return nil, invalid("Reserved by LGTM Studio: %s", path)
	}
	if err := checkReferences(harness, table, known); err != nil {
		return nil, err
	}
	return table, nil
}

// checkReferences refuses a reference to a secret anywhere but the whole value of a key under
// env or headers of a tool server, a reference in a harness without a form for it, and a
// reference to a secret that does not exist.
func checkReferences(harness string, table map[string]any, known map[string]bool) error {
	var walk func(path []string, value any) error
	walk = func(path []string, value any) error {
		switch v := value.(type) {
		case map[string]any:
			for _, k := range sortedKeys(v) {
				if err := walk(append(path, k), v[k]); err != nil {
					return err
				}
			}
		case []any:
			for i, e := range v {
				if err := walk(append(path, fmt.Sprint(i)), e); err != nil {
					return err
				}
			}
		case tomlArrayOfTables:
			return walk(path, []any(v))
		case string:
			if !strings.Contains(v, "${secret:") {
				return nil
			}
			name := secretReference.FindStringSubmatch(v)
			where := strings.Join(path, ".")
			placed := len(path) == 4 && path[0] == serversKey(harness) && (path[2] == "env" || path[2] == "headers")
			if name == nil || !placed || secretForm(harness, "X") == "" {
				return invalid("A secret may be named only as the whole value of a key under env or headers of a tool server: %s", where)
			}
			if known != nil && !known[name[1]] {
				return invalid("No secret has the name that %s names.", where)
			}
		}
		return nil
	}
	return walk(nil, table)
}

// references lists the secrets that a document names, by name.
func references(harness string, table map[string]any) []string {
	var names []string
	servers, _ := table[serversKey(harness)].(map[string]any)
	for _, name := range sortedKeys(servers) {
		server, _ := servers[name].(map[string]any)
		for _, part := range []string{"env", "headers"} {
			values, _ := server[part].(map[string]any)
			for _, k := range sortedKeys(values) {
				if s, ok := values[k].(string); ok {
					if m := secretReference.FindStringSubmatch(s); m != nil {
						names = append(names, m[1])
					}
				}
			}
		}
	}
	return names
}

// validateSkill checks a skill of rule 6.
func validateSkill(skill *lgtmv1.Skill) error {
	if !skillName.MatchString(skill.GetName()) {
		return invalid("A skill's name must be 1 to 64 lowercase letters, digits and dashes.")
	}
	seen := make(map[lgtmv1.AgentRole]bool)
	for _, role := range skill.GetRoles() {
		if role < lgtmv1.AgentRole_AGENT_ROLE_PROJECT_LEAD || role > lgtmv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT || seen[role] {
			return invalid("Select each worker role at most once and use only known roles.")
		}
		seen[role] = true
	}
	text := skill.GetText()
	if len(text) > MaxSkillTextBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return invalid("SKILL.md must be UTF-8 of at most 98,304 bytes.")
	}
	name, description, ok := frontMatter(text)
	if !ok || name != skill.GetName() || strings.TrimSpace(description) == "" {
		return invalid("SKILL.md must start with front matter whose name is the skill's name and whose description is not empty.")
	}
	if len(skill.GetFiles()) > MaxSkillFiles {
		return invalid("A skill holds at most 32 files beside SKILL.md.")
	}
	total := len(text)
	paths := map[string]bool{}
	for _, file := range skill.GetFiles() {
		path := file.GetPath()
		if !validSkillPath(path) {
			return invalid("A skill's file path must be at most 256 bytes of letters, digits, dots, dashes and underscores, and no element may begin with a dot. The first element must differ from SKILL.md even when case is ignored.")
		}
		if len(file.GetContent()) > MaxSkillFileBytes {
			return invalid("A skill's file is at most 65,536 bytes: %s", path)
		}
		if paths[path] {
			return invalid("A skill names a file twice: %s", path)
		}
		paths[path] = true
		total += len(file.GetContent())
	}
	// A file may not stand where another file needs a folder.
	for path := range paths {
		for i := 0; i < len(path); i++ {
			if path[i] == '/' && paths[path[:i]] {
				return invalid("A skill's file is also a folder of another file: %s", path[:i])
			}
		}
	}
	if total > MaxSkillBytes {
		return invalid("A skill is at most 262,144 bytes in all.")
	}
	return nil
}

func validSkillPath(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	if path == "" || len(path) > MaxSkillPathBytes || strings.EqualFold(first, "SKILL.md") {
		return false
	}
	for _, element := range strings.Split(path, "/") {
		if !pathElement.MatchString(element) || element[0] == '.' {
			return false
		}
	}
	return true
}

// frontMatter reads the name and the description of the front matter that starts SKILL.md.
func frontMatter(text string) (name, description string, ok bool) {
	text = strings.TrimPrefix(text, "\uFEFF")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) < 2 || strings.TrimRight(lines[0], " \t") != "---" {
		return "", "", false
	}
	for i, line := range lines[1:] {
		if strings.TrimRight(line, " \t") == "---" {
			return name, description, true
		}
		key, value, found := strings.Cut(line, ":")
		if !found || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		value = unquoteScalar(strings.TrimSpace(value))
		switch strings.TrimSpace(key) {
		case "name":
			name = value
		case "description":
			description = value
			if value == "" || value == ">" || value == "|" || value == ">-" || value == "|-" || value == "|+" || value == ">+" {
				description = ""
				for _, part := range lines[i+2:] {
					if strings.TrimSpace(part) == "" {
						continue
					}
					if strings.HasPrefix(part, " ") {
						description = strings.TrimSpace(part)
					}
					break
				}
			}
		}
	}
	return "", "", false
}

func unquoteScalar(value string) string {
	if len(value) >= 2 && (value[0] == '"' && value[len(value)-1] == '"' || value[0] == '\'' && value[len(value)-1] == '\'') {
		return value[1 : len(value)-1]
	}
	return value
}

// validateRoleText checks a replacing text of a role (rule 39).
func validateRoleText(text string) error {
	if text == "" || len(text) > MaxRoleTextBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return invalid("A role's text must be 1 to 24,576 bytes of UTF-8.")
	}
	return nil
}

// validateSecret checks the name and the value of a secret of tool servers (rule 15b).
func validateSecret(name, value string) error {
	if !secretName.MatchString(name) {
		return invalid("A secret's name must be 1 to 64 capital letters, digits and underscores.")
	}
	if value == "" || len(value) > 4096 || strings.ContainsRune(value, 0) || !utf8.ValidString(value) {
		return invalid("A secret's value must be 1 to 4,096 bytes.")
	}
	return nil
}

// marshalJSON writes a JSON document with two spaces of indentation and its keys in order.
func marshalJSON(value any) []byte {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
	return b.Bytes()
}
