package agentfiles

import (
	"crypto/sha256"
	"encoding/binary"
	"sort"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/managedfiles"
)

// Composition is the combined content of the levels above one agent: the global level, its
// repository's level and its project's level (rules 12 to 14).
type Composition struct {
	Text      string
	Documents map[string]map[string]any
	Skills    map[string]*lgtmv1.Skill
}

// combine combines levels in order, the global level first. A nil level is left out. The global
// level's documents start from the shipped documents for a harness the owner never saved.
func combine(levels ...*lgtmv1.Level) (Composition, error) {
	c := Composition{Documents: map[string]map[string]any{}, Skills: map[string]*lgtmv1.Skill{}}
	for _, harness := range Harnesses {
		c.Documents[harness] = map[string]any{}
	}
	for i, level := range levels {
		if level == nil {
			continue
		}
		global := i == 0
		if global || level.GetTextMode() == lgtmv1.LevelMode_LEVEL_MODE_REPLACE {
			c.Text = level.GetText()
		} else {
			c.Text = joinText(c.Text, level.GetText())
		}
		for _, harness := range Harnesses {
			document := documentOf(level, harness)
			if document == nil {
				continue
			}
			table, err := parseDocument(harness, document.GetText())
			if err != nil {
				return Composition{}, err
			}
			// Older levels may contain keys the profile never installed. Keep the saved
			// documents intact, but exclude those keys from Setup and the file revision.
			if harness == HarnessAntigravity {
				for key := range table {
					if !managedfiles.AntigravitySetting(key) {
						delete(table, key)
					}
				}
			}
			if global || document.GetMode() == lgtmv1.LevelMode_LEVEL_MODE_REPLACE {
				c.Documents[harness] = table
			} else {
				c.Documents[harness] = merge(c.Documents[harness], table)
			}
		}
		for _, skill := range level.GetSkills() {
			c.Skills[skill.GetName()] = skill
		}
	}
	return c, nil
}

// joinText puts a lower level's text after the text above, with a blank line between them. An
// empty part and its blank line are left out (rule 12).
func joinText(above, own string) string {
	switch {
	case own == "":
		return above
	case above == "":
		return own
	}
	return above + "\n\n" + own
}

// documentOf returns the level's document of a harness, or nil when the level has none.
func documentOf(level *lgtmv1.Level, harness string) *lgtmv1.HarnessDocument {
	for _, document := range level.GetDocuments() {
		if document.GetHarness() == harness {
			return document
		}
	}
	return nil
}

// merge returns the lower document merged over the upper one: two tables merge key by key,
// recursively, and any other value of the lower document replaces the value above, an array
// included (rule 13). Neither input changes.
func merge(upper, lower map[string]any) map[string]any {
	out := make(map[string]any, len(upper)+len(lower))
	for k, v := range upper {
		out[k] = v
	}
	for k, v := range lower {
		upperTable, upperIsTable := out[k].(map[string]any)
		lowerTable, lowerIsTable := v.(map[string]any)
		if upperIsTable && lowerIsTable {
			out[k] = merge(upperTable, lowerTable)
			continue
		}
		out[k] = v
	}
	return out
}

// SecretReference is one secret that a start's harness reads from its environment.
type SecretReference struct {
	Variable string
	Name     string
}

// files returns the agent files of a start of the harness, sorted by path, and the secrets that
// they name (rules 18 to 20 and 15d). A harness without documents gets no files.
func (c Composition) files(harness string) ([]*linkv1.AgentFile, []SecretReference) {
	if !validHarness(harness) {
		return nil, nil
	}
	document := c.Documents[harness]
	refs := references(harness, document)
	document = replaceReferences(harness, document)
	var files []*linkv1.AgentFile
	add := func(path string, content []byte, program bool) {
		files = append(files, &linkv1.AgentFile{Path: path, Content: content, Program: program})
	}
	split := func() (map[string]any, any, bool) {
		rest := make(map[string]any, len(document))
		for k, v := range document {
			rest[k] = v
		}
		servers, ok := rest["mcpServers"]
		delete(rest, "mcpServers")
		if table, isTable := servers.(map[string]any); ok && isTable && len(table) == 0 {
			ok = false
		}
		return rest, servers, ok
	}
	skillsFolder := "skills/"
	switch harness {
	case HarnessClaude, HarnessCursor:
		settings, servers, hasServers := split()
		name := "settings.json"
		if harness == HarnessCursor {
			name = "cli-config.json"
		}
		add(name, marshalJSON(settings), false)
		if hasServers {
			add("mcp.json", marshalJSON(map[string]any{"mcpServers": servers}), false)
		}
	case HarnessCodex:
		config := make(map[string]any, len(document)+1)
		for k, v := range document {
			config[k] = v
		}
		config["cli_auth_credentials_store"] = "file"
		add("config.toml", []byte(writeTOML(config)), false)
	case HarnessAntigravity:
		add(antigravitySettingsPath, marshalJSON(document), false)
		skillsFolder = ".gemini/config/skills/"
	}
	if readsSkills(harness) {
		for _, skill := range c.Skills {
			folder := skillsFolder + skill.GetName() + "/"
			add(folder+"SKILL.md", []byte(skill.GetText()), false)
			for _, file := range skill.GetFiles() {
				add(folder+file.GetPath(), file.GetContent(), file.GetProgram())
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	seen := map[string]bool{}
	var secrets []SecretReference
	for _, name := range refs {
		if !seen[name] {
			seen[name] = true
			secrets = append(secrets, SecretReference{Variable: secretVariable(name), Name: name})
		}
	}
	return files, secrets
}

// replaceReferences returns the document with each reference to a secret replaced by the form
// that the harness reads from its environment (rule 15d). The input does not change.
func replaceReferences(harness string, document map[string]any) map[string]any {
	key := serversKey(harness)
	servers, ok := document[key].(map[string]any)
	if !ok {
		return document
	}
	out := merge(document, nil)
	replaced := make(map[string]any, len(servers))
	for name, value := range servers {
		server, ok := value.(map[string]any)
		if !ok {
			replaced[name] = value
			continue
		}
		server = merge(server, nil)
		for _, part := range []string{"env", "headers"} {
			values, ok := server[part].(map[string]any)
			if !ok {
				continue
			}
			values = merge(values, nil)
			for k, v := range values {
				if s, ok := v.(string); ok {
					if m := secretReference.FindStringSubmatch(s); m != nil {
						values[k] = secretForm(harness, secretVariable(m[1]))
					}
				}
			}
			server[part] = values
		}
		replaced[name] = server
	}
	out[key] = replaced
	return out
}

// filesSize is the number of bytes of the files' contents.
func filesSize(files []*linkv1.AgentFile) int {
	total := 0
	for _, file := range files {
		total += len(file.GetContent())
	}
	return total
}

// FilesHash is the SHA-256 of "Contract changes": for each file in the order of its path, the
// path's length as a 4-byte big-endian number, the path, one byte that is 1 for a program, the
// content's length as a 4-byte big-endian number, and the content.
func FilesHash(files []*linkv1.AgentFile) []byte {
	sorted := append([]*linkv1.AgentFile(nil), files...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].GetPath() < sorted[j].GetPath() })
	h := sha256.New()
	var length [4]byte
	for _, file := range sorted {
		binary.BigEndian.PutUint32(length[:], uint32(len(file.GetPath())))
		h.Write(length[:])
		h.Write([]byte(file.GetPath()))
		if file.GetProgram() {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		binary.BigEndian.PutUint32(length[:], uint32(len(file.GetContent())))
		h.Write(length[:])
		h.Write(file.GetContent())
	}
	return h.Sum(nil)
}

// pages splits the files, in the order of their paths, into pages of whole files whose contents
// are at most MaxPageBytes together (rule 23).
func pages(files []*linkv1.AgentFile) [][]*linkv1.AgentFile {
	var out [][]*linkv1.AgentFile
	var page []*linkv1.AgentFile
	size := 0
	for _, file := range files {
		n := len(file.GetContent())
		if len(page) > 0 && size+n > MaxPageBytes {
			out = append(out, page)
			page, size = nil, 0
		}
		page = append(page, file)
		size += n
	}
	if len(page) > 0 || len(out) == 0 {
		out = append(out, page)
	}
	return out
}

// compositionHash identifies the guardrail text and the files of a composition, so that the
// server can tell whether an agent's latest start differs from a composition made now (rule 38).
func compositionHash(text string, filesHash []byte, secrets []SecretReference) []byte {
	h := sha256.New()
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(text)))
	h.Write(length[:])
	h.Write([]byte(text))
	h.Write(filesHash)
	for _, secret := range secrets {
		binary.BigEndian.PutUint64(length[:], uint64(len(secret.Name)))
		h.Write(length[:])
		h.Write([]byte(secret.Name))
	}
	return h.Sum(nil)
}
