package agentfiles

import (
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// fixedDocuments are LGTM Studio's own keys of each harness, which the page shows read-only beside
// each document and Setup shows beside a start's files (rule 15a). They win over every level
// (rule 15). The client applies them: the inline settings and the session's options of Claude Code,
// the keys of CODEX_CONFIG, and the keys that part 7 writes for Gemini and Cursor. The tool server
// lgtm of a start with tools carries the start's own token, which no page shows.
var fixedDocuments = map[string]string{
	HarnessClaude: `{
  "autoMemoryEnabled": false,
  "disableClaudeAiConnectors": true,
  "disableRemoteControl": true,
  "remoteControlAtStartup": false,
  "settingSources": ["user"],
  "strictMcpConfig": true,
  "mcpServers": {
    "lgtm": "the tools of LGTM Studio, for a start with tools"
  }
}
`,
	HarnessCodex: `cli_auth_credentials_store = "file"
notify = []
project_doc_max_bytes = 0

[mcp_servers.lgtm]
tool_timeout_sec = 720
`,
	HarnessGemini: `{
  "context": {
    "fileName": "lgtm-role.md"
  },
  "extensions": "turned off",
  "general": {
    "defaultApprovalMode": "plan",
    "disableAutoUpdate": true
  },
  "mcp": {
    "allowed": ["lgtm"]
  },
  "security": {
    "auth": {
      "selectedType": "oauth-personal"
    }
  }
}
`,
	HarnessCursor: `{
  "approvalMode": "the agent's permission level",
  "attribution": {
    "attributeCommitsToAgent": false,
    "attributePRsToAgent": false
  },
  "editor": "LGTM Studio's editor settings",
  "permissions": "the agent's permission level",
  "version": 1,
  "mcpServers": {
    "lgtm-<a name of each agent>": "the tools of LGTM Studio, for a start with tools"
  }
}
`,
}

// shippedGlobal holds the documents of the global level before the owner saves one. The usage
// statistics of Gemini and Cursor are turned off there, and the owner sees and may change them on
// any level (rule 15). Cursor's setting is recorded by part 7's preflight; until it is, Cursor's
// shipped document is empty.
var shippedGlobal = map[string]string{
	HarnessGemini: "{\n  \"privacy\": {\n    \"usageStatisticsEnabled\": false\n  }\n}\n",
}

// fixedLevelDocuments returns LGTM Studio's own keys of every harness for Level.fixed.
func fixedLevelDocuments() []*lgtmv1.HarnessDocument {
	documents := make([]*lgtmv1.HarnessDocument, 0, len(Harnesses))
	for _, harness := range Harnesses {
		documents = append(documents, &lgtmv1.HarnessDocument{Harness: harness, Text: fixedDocuments[harness]})
	}
	return documents
}

// fixedStartFiles returns LGTM Studio's own keys of one harness for the Setup of a start.
func fixedStartFiles(harness string) []*lgtmv1.StartFile {
	text, ok := fixedDocuments[harness]
	if !ok {
		return nil
	}
	return []*lgtmv1.StartFile{{Path: fixedPath(harness), Text: text}}
}

// fixedPath names where a harness takes LGTM Studio's own keys.
func fixedPath(harness string) string {
	switch harness {
	case HarnessClaude:
		return "session/new"
	case HarnessCodex:
		return "CODEX_CONFIG"
	case HarnessGemini:
		return ".gemini/settings.json"
	case HarnessCursor:
		return "cli-config.json"
	}
	return ""
}

// secretForm returns the text by which a harness reads a variable from its environment inside a
// tool server's env or headers (rule 15d), or "" when the harness has no such form. The builder of
// s2-guard-client-files records the form of each pinned release in a fixture. Codex starts a tool
// server with an empty environment and does not expand a reference, so it has none.
func secretForm(harness, variable string) string {
	switch harness {
	case HarnessClaude, HarnessGemini:
		return "${" + variable + "}"
	case HarnessCursor:
		return "${env:" + variable + "}"
	}
	return ""
}

// secretVariable names the environment variable that carries a secret. The guard's
// agent_environment refuses every name with the prefix LGTM_ (rule 15e).
func secretVariable(name string) string { return "LGTM_SECRET_" + name }

// readsSkills reports whether the harness's pinned release reads skills from its folder. Part 7's
// preflight records it for Gemini and Cursor; until then their starts get no skills.
func readsSkills(harness string) bool {
	return harness == HarnessClaude || harness == HarnessCodex
}

// shippedLevel is the global level before the owner saves it: revision 0 with the shipped
// documents.
func shippedLevel() *lgtmv1.Level {
	level := &lgtmv1.Level{}
	for _, harness := range Harnesses {
		if text, ok := shippedGlobal[harness]; ok {
			level.Documents = append(level.Documents, &lgtmv1.HarnessDocument{Harness: harness, Text: text})
		}
	}
	return level
}
