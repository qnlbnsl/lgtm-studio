package agentfiles

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func level(text string, mode lgtmv1.LevelMode, documents ...*lgtmv1.HarnessDocument) *lgtmv1.Level {
	return &lgtmv1.Level{Text: text, TextMode: mode, Documents: documents}
}

func doc(harness, text string, mode lgtmv1.LevelMode) *lgtmv1.HarnessDocument {
	return &lgtmv1.HarnessDocument{Harness: harness, Text: text, Mode: mode}
}

func fileText(t *testing.T, files []*linkv1.AgentFile, path string) string {
	t.Helper()
	for _, file := range files {
		if file.GetPath() == path {
			return string(file.GetContent())
		}
	}
	t.Fatalf("The files have no %s: %v", path, paths(files))
	return ""
}

func paths(files []*linkv1.AgentFile) []string {
	var out []string
	for _, file := range files {
		out = append(out, file.GetPath())
	}
	return out
}

// Rules 12 and 13: the text adds with a blank line or replaces, and documents merge key by key
// with an array of a lower level replacing the one above. The repository combines with the global
// level first, and the project with that result.
func TestLevelsCombineInOrder(t *testing.T) {
	t.Parallel()
	add, replace := lgtmv1.LevelMode_LEVEL_MODE_ADD, lgtmv1.LevelMode_LEVEL_MODE_REPLACE
	global := level("Global rule.", 0,
		doc(HarnessClaude, `{"permissions":{"allow":["Bash(ls)"],"deny":["Bash(rm)"]},"hooks":{"Stop":[]}}`, 0),
		doc(HarnessCodex, "[mcp_servers.docs]\ncommand = \"docs\"\n", 0))
	repository := level("Repository rule.", add,
		doc(HarnessClaude, `{"permissions":{"allow":["Bash(git status)"]}}`, add),
		doc(HarnessCodex, "[mcp_servers.repo]\ncommand = \"repo\"\n", replace))
	project := level("Project rule.", add, doc(HarnessClaude, `{"includeCoAuthoredBy":false}`, add))

	c, err := combine(global, repository, project)
	if err != nil {
		t.Fatal(err)
	}
	if c.Text != "Global rule.\n\nRepository rule.\n\nProject rule." {
		t.Fatalf("The text is %q.", c.Text)
	}
	files, _ := c.files(HarnessClaude)
	settings := fileText(t, files, "settings.json")
	for _, want := range []string{`"Bash(git status)"`, `"deny"`, `"Bash(rm)"`, `"includeCoAuthoredBy": false`, `"hooks"`} {
		if !strings.Contains(settings, want) {
			t.Errorf("settings.json lacks %s:\n%s", want, settings)
		}
	}
	if strings.Contains(settings, `"Bash(ls)"`) {
		t.Errorf("An array of a lower level did not replace the array above:\n%s", settings)
	}
	files, _ = c.files(HarnessCodex)
	config := fileText(t, files, "config.toml")
	if strings.Contains(config, "docs") || !strings.Contains(config, "[mcp_servers.repo]") ||
		!strings.Contains(config, `cli_auth_credentials_store = "file"`) {
		t.Fatalf("The repository's Codex document with Replace is not used alone:\n%s", config)
	}

	replaced, err := combine(global, repository, level("Only the project.", replace))
	if err != nil {
		t.Fatal(err)
	}
	if replaced.Text != "Only the project." {
		t.Fatalf("Replace kept the text above: %q", replaced.Text)
	}
	empty, _ := combine(level("", 0), level("", add), level("Own.", add))
	if empty.Text != "Own." {
		t.Fatalf("An empty part kept its blank line: %q", empty.Text)
	}
}

// Rules 14, 18 and 19: a lower level's skill replaces the one above with all its files, a program
// keeps its mark, tool servers go into mcp.json, and an empty document gives settings.json {}.
func TestFilesOfEachHarness(t *testing.T) {
	t.Parallel()
	skill := func(name, text string, files ...*lgtmv1.SkillFile) *lgtmv1.Skill {
		return &lgtmv1.Skill{Name: name, Text: "---\nname: " + name + "\ndescription: " + text + "\n---\n" + text, Files: files}
	}
	global := &lgtmv1.Level{Skills: []*lgtmv1.Skill{skill("lint", "global", &lgtmv1.SkillFile{Path: "old.md", Content: []byte("old")})}}
	project := &lgtmv1.Level{
		TextMode: lgtmv1.LevelMode_LEVEL_MODE_ADD,
		Skills: []*lgtmv1.Skill{skill("lint", "project",
			&lgtmv1.SkillFile{Path: "scripts/run.sh", Content: []byte("#!/bin/sh\n"), Program: true})},
	}
	c, err := combine(global, nil, project)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := c.files(HarnessClaude)
	if got := strings.Join(paths(files), " "); got != "settings.json skills/lint/SKILL.md skills/lint/scripts/run.sh" {
		t.Fatalf("The Claude Code files are %s.", got)
	}
	if fileText(t, files, "settings.json") != "{}\n" {
		t.Fatalf("An empty document did not give {}.")
	}
	if !files[2].GetProgram() || files[1].GetProgram() {
		t.Fatalf("The mark of a program was lost.")
	}
	if !strings.Contains(fileText(t, files, "skills/lint/SKILL.md"), "project") {
		t.Fatalf("The project's skill did not replace the global one.")
	}

	withServers, _ := combine(level("", 0, doc(HarnessClaude, `{"mcpServers":{"docs":{"command":"docs"}},"hooks":{}}`, 0)))
	files, _ = withServers.files(HarnessClaude)
	if strings.Contains(fileText(t, files, "settings.json"), "mcpServers") ||
		!strings.Contains(fileText(t, files, "mcp.json"), `"docs"`) {
		t.Fatalf("The tool servers did not move into mcp.json: %v", paths(files))
	}
	files, secrets := c.files(HarnessAntigravity)
	if got := strings.Join(paths(files), " "); got != ".gemini/antigravity-cli/settings.json .gemini/config/skills/lint/SKILL.md .gemini/config/skills/lint/scripts/run.sh" {
		t.Fatalf("The Antigravity files are %s.", got)
	}
	if len(secrets) != 0 || fileText(t, files, ".gemini/antigravity-cli/settings.json") != "{}\n" {
		t.Fatal("An empty Antigravity document must produce empty settings without secrets.")
	}
}

// Rule 15d: a reference becomes the form of the harness, and the start lists the secret once.
func TestSecretReferencesTakeTheHarnessForm(t *testing.T) {
	t.Parallel()
	document := `{"mcpServers":{"a":{"env":{"TOKEN":"${secret:API_TOKEN}"}},"b":{"headers":{"Authorization":"${secret:API_TOKEN}"}}}}`
	c, err := combine(level("", 0, doc(HarnessClaude, document, 0), doc(HarnessCursor, document, 0)))
	if err != nil {
		t.Fatal(err)
	}
	files, secrets := c.files(HarnessClaude)
	mcp := fileText(t, files, "mcp.json")
	if strings.Contains(mcp, "secret:") || !strings.Contains(mcp, `"${LGTM_SECRET_API_TOKEN}"`) {
		t.Fatalf("The reference was not replaced:\n%s", mcp)
	}
	if len(secrets) != 1 || secrets[0] != (SecretReference{Variable: "LGTM_SECRET_API_TOKEN", Name: "API_TOKEN"}) {
		t.Fatalf("The secrets are %v.", secrets)
	}
	files, _ = c.files(HarnessCursor)
	if !strings.Contains(fileText(t, files, "mcp.json"), `"${env:LGTM_SECRET_API_TOKEN}"`) {
		t.Fatalf("Cursor's form is wrong:\n%s", fileText(t, files, "mcp.json"))
	}
}

// The hash of "Contract changes", computed by hand for two files.
func TestFilesHashFollowsTheContract(t *testing.T) {
	t.Parallel()
	files := []*linkv1.AgentFile{
		{Path: "skills/x/run", Content: []byte("go"), Program: true},
		{Path: "a", Content: []byte("bc")},
	}
	var manual bytes.Buffer
	manual.Write([]byte{0, 0, 0, 1, 'a', 0, 0, 0, 0, 2, 'b', 'c'})
	manual.Write([]byte{0, 0, 0, 12})
	manual.WriteString("skills/x/run")
	manual.Write([]byte{1, 0, 0, 0, 2, 'g', 'o'})
	want := sha256.Sum256(manual.Bytes())
	if got := FilesHash(files); !bytes.Equal(got, want[:]) {
		t.Fatalf("The hash is %s, want %s.", hex.EncodeToString(got), hex.EncodeToString(want[:]))
	}
}

// Rule 23 and check H15: 600 KiB of files arrive in three pages of whole files.
func TestPagesHoldWholeFiles(t *testing.T) {
	t.Parallel()
	var files []*linkv1.AgentFile
	for i := 0; i < 10; i++ {
		size := MaxSkillFileBytes
		if i == 9 {
			size = 600<<10 - 9*MaxSkillFileBytes
		}
		files = append(files, &linkv1.AgentFile{Path: string(rune('a' + i)), Content: make([]byte, size)})
	}
	split := pages(files)
	if len(split) != 3 {
		t.Fatalf("600 KiB took %d pages, want 3.", len(split))
	}
	count := 0
	for _, page := range split {
		if filesSize(page) > MaxPageBytes {
			t.Fatalf("A page holds %d bytes.", filesSize(page))
		}
		count += len(page)
	}
	if count != 10 || len(pages(nil)) != 1 {
		t.Fatalf("The pages lost a file or an empty start has no page.")
	}
}

// The writer of TOML gives back a document that reads as the same table.
func TestTOMLReadsAndWritesBack(t *testing.T) {
	t.Parallel()
	source := `# A comment
title = "x \"quoted\""
"key with space" = 'literal'
numbers = [1, 0x1f, 1_000, -3]
float = 1.5e3
when = 1979-05-27T07:32:00Z
inline = { a = 1, b.c = "d" }
multi = """
line one
line two"""

[mcp_servers.docs]
command = "docs"
args = ["--a", "--b"]
env = { TOKEN = "x" }

[[profiles_list]]
name = "one"

[[profiles_list]]
name = "two"
`
	table, err := parseTOML(source)
	if err != nil {
		t.Fatal(err)
	}
	written := writeTOML(table)
	again, err := parseTOML(written)
	if err != nil {
		t.Fatalf("The written document does not read:\n%s\n%v", written, err)
	}
	if writeTOML(again) != written {
		t.Fatalf("The document changed when read again:\n%s\n---\n%s", written, writeTOML(again))
	}
	for _, want := range []string{`title = "x \"quoted\""`, `"key with space" = "literal"`, "[mcp_servers.docs]",
		"[[profiles_list]]", "when = 1979-05-27T07:32:00Z", `multi = "line one\nline two"`, "numbers = [1, 31, 1000, -3]"} {
		if !strings.Contains(written, want) {
			t.Errorf("The written document lacks %s:\n%s", want, written)
		}
	}
	for _, bad := range []string{"a = 1\na = 2", "[a]\n[a]", "a = ", "a = [1, 2", "a = 'x\n'", "a = 01", "a = { b = 1 }\n[a]",
		"[t]\nx.y = 1\n[t.x]\n", "a = \"\\q\""} {
		if _, err := parseTOML(bad); err == nil {
			t.Errorf("The document %q was read.", bad)
		}
	}
}
