package agentfiles

import (
	"errors"
	"strings"
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Rule 10: a document that sets a reserved key is refused, and the refusal names the key's path.
func TestReservedKeysAreRefusedByPath(t *testing.T) {
	t.Parallel()
	cases := []struct{ harness, document, path string }{
		{HarnessClaude, `{"model":"x"}`, "model"},
		{HarnessClaude, `{"syncClaudeAiSkills":true}`, "syncClaudeAiSkills"},
		{HarnessClaude, `{"syncClaudeAiPlugins":true}`, "syncClaudeAiPlugins"},
		{HarnessClaude, `{"permissions":{"allow":[],"defaultMode":"plan"}}`, "permissions.defaultMode"},
		{HarnessClaude, `{"mcpServers":{"lgtm":{"command":"x"}}}`, "mcpServers.lgtm"},
		{HarnessClaude, `{"env":{"FINE":"1","ANTHROPIC_API_KEY":"x"}}`, "env.ANTHROPIC_API_KEY"},
		{HarnessClaude, `{"env":{"PATH":"/bin"}}`, "env.PATH"},
		{HarnessCodex, "model = \"x\"\n", "model"},
		{HarnessCodex, "[mcp_servers.lgtm]\ncommand = \"x\"\n", "mcp_servers.lgtm"},
		{HarnessCodex, "[sandbox_workspace_write]\nnetwork_access = true\n", "sandbox_workspace_write"},
		{HarnessAntigravity, `{"model":{"name":"x"}}`, "model"},
		{HarnessAntigravity, `{"mcpServers":{"unmanaged":{}}}`, "mcpServers"},
		{HarnessAntigravity, `{"permissions":{"allow":["*"]}}`, "permissions"},
		{HarnessAntigravity, `{"modelProvider":"gemini"}`, "modelProvider"},
		{HarnessCursor, `{"mcpServers":{"LGTM-mine":{}}}`, "mcpServers.LGTM-mine"},
		{HarnessCursor, `{"approvalMode":"x"}`, "approvalMode"},
	}
	for _, c := range cases {
		_, err := validateDocument(c.harness, c.document, nil)
		var refusal *ValidationError
		if !errors.As(err, &refusal) || err.Error() != "Reserved by LGTM Studio: "+c.path {
			t.Errorf("%s %s: got %v, want the path %s.", c.harness, c.document, err, c.path)
		}
	}
	for _, c := range []struct{ harness, document string }{
		{HarnessClaude, `{"hooks":{"Stop":[]},"permissions":{"allow":["Bash(ls)"]},"env":{"MY_TOOL":"1"},"mcpServers":{"docs":{"command":"d"}}}`},
		{HarnessCodex, "[mcp_servers.docs]\ncommand = \"d\"\n"},
		{HarnessAntigravity, `{"theme":"dark"}`},
		{HarnessCursor, `{"mcpServers":{"docs":{}}}`},
		{HarnessClaude, ""},
	} {
		if _, err := validateDocument(c.harness, c.document, nil); err != nil {
			t.Errorf("%s %s was refused: %v", c.harness, c.document, err)
		}
	}
}

// Rules 4, 5, 5a, 5b and 15c: shapes, bounds and the place of a secret's reference.
func TestDocumentsAndReferencesAreChecked(t *testing.T) {
	t.Parallel()
	known := map[string]bool{"API_TOKEN": true}
	refused := []struct{ harness, document, part string }{
		{HarnessClaude, `[1]`, "JSON object"},
		{HarnessClaude, `{"a":1} {"b":2}`, "not valid JSON"},
		{HarnessCodex, "a = [", "not valid TOML"},
		{HarnessClaude, `{"x":"` + strings.Repeat("a", MaxDocumentBytes) + `"}`, "16,384"},
		{HarnessClaude, `{"mcpServers":[]}`, "object of tool servers"},
		{HarnessClaude, `{"apiUrl":"${secret:API_TOKEN}"}`, "apiUrl"},
		{HarnessClaude, `{"mcpServers":{"a":{"args":["${secret:API_TOKEN}"]}}}`, "mcpServers.a.args.0"},
		{HarnessClaude, `{"mcpServers":{"a":{"headers":{"Authorization":"Bearer ${secret:API_TOKEN}"}}}}`, "mcpServers.a.headers.Authorization"},
		{HarnessClaude, `{"mcpServers":{"a":{"env":{"T":"${secret:MISSING}"}}}}`, "No secret"},
		{HarnessCodex, "[mcp_servers.a.env]\nT = \"${secret:API_TOKEN}\"\n", "mcp_servers.a.env.T"},
	}
	for _, c := range refused {
		_, err := validateDocument(c.harness, c.document, known)
		if err == nil || !strings.Contains(err.Error(), c.part) {
			t.Errorf("%s %.60s: got %v, want a refusal naming %q.", c.harness, c.document, err, c.part)
		}
	}
	if _, err := validateDocument(HarnessClaude, `{"mcpServers":{"a":{"env":{"T":"${secret:API_TOKEN}"},"headers":{"H":"${secret:API_TOKEN}"}}}}`, known); err != nil {
		t.Fatalf("A reference in its place was refused: %v", err)
	}
}

// Rule 6: the bounds of a skill.
func TestSkillsAreChecked(t *testing.T) {
	t.Parallel()
	good := func() *lgtmv1.Skill {
		return &lgtmv1.Skill{Name: "lint-go", Text: "---\nname: lint-go\ndescription: \"Lints Go.\"\n---\nRun it.\n",
			Files: []*lgtmv1.SkillFile{{Path: "scripts/run.sh", Content: []byte("x"), Program: true}, {Path: "references/a.md"}}}
	}
	withNestedReference := good()
	withNestedReference.Files = append(withNestedReference.Files, &lgtmv1.SkillFile{Path: "references/SKILL.md/guide.txt"})
	if err := validateSkill(withNestedReference); err != nil {
		t.Fatalf("A good skill was refused: %v", err)
	}
	cases := map[string]func(*lgtmv1.Skill){
		"capital name":     func(s *lgtmv1.Skill) { s.Name = "Lint" },
		"other name":       func(s *lgtmv1.Skill) { s.Text = strings.Replace(s.Text, "name: lint-go", "name: other", 1) },
		"no description":   func(s *lgtmv1.Skill) { s.Text = "---\nname: lint-go\n---\n" },
		"no front matter":  func(s *lgtmv1.Skill) { s.Text = "name: lint-go\n" },
		"dot element":      func(s *lgtmv1.Skill) { s.Files[0].Path = "scripts/.hidden" },
		"parent element":   func(s *lgtmv1.Skill) { s.Files[0].Path = "../x" },
		"SKILL.md":         func(s *lgtmv1.Skill) { s.Files[0].Path = "SKILL.md" },
		"SKILL.md folder":  func(s *lgtmv1.Skill) { s.Files[0].Path = "SKILL.md/guide.txt" },
		"skill.md folder":  func(s *lgtmv1.Skill) { s.Files[0].Path = "skill.md/guide.txt" },
		"Skill.MD file":    func(s *lgtmv1.Skill) { s.Files[0].Path = "Skill.MD" },
		"absolute":         func(s *lgtmv1.Skill) { s.Files[0].Path = "/x" },
		"twice":            func(s *lgtmv1.Skill) { s.Files[1].Path = s.Files[0].Path },
		"file and folder":  func(s *lgtmv1.Skill) { s.Files[1].Path = "scripts" },
		"large file":       func(s *lgtmv1.Skill) { s.Files[0].Content = make([]byte, MaxSkillFileBytes+1) },
		"too many files":   func(s *lgtmv1.Skill) { s.Files = make([]*lgtmv1.SkillFile, MaxSkillFiles+1) },
		"large skill text": func(s *lgtmv1.Skill) { s.Text += strings.Repeat("a", MaxSkillTextBytes) },
		"large in all": func(s *lgtmv1.Skill) {
			s.Files = nil
			for i := 0; i < 5; i++ {
				s.Files = append(s.Files, &lgtmv1.SkillFile{Path: "f" + string(rune('a'+i)), Content: make([]byte, MaxSkillFileBytes)})
			}
		},
	}
	for name, change := range cases {
		skill := good()
		change(skill)
		if err := validateSkill(skill); err == nil {
			t.Errorf("The skill with %s was accepted.", name)
		}
	}
}
