package registryhome

import (
	"encoding/json"
	"strings"
)

const ClaudeProfile = ".claude/.credentials.json"

// ClaudeSession distinguishes a cleared profile from an unreadable one. The
// harness can clear the OAuth object while leaving a valid JSON file behind.
type ClaudeSession struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresAt    int64  `json:"expiresAt"`
}

func ReadClaudeSession(profile []byte) (ClaudeSession, bool) {
	var doc *struct {
		OAuth ClaudeSession `json:"claudeAiOauth"`
	}
	if json.Unmarshal(profile, &doc) != nil || doc == nil {
		return ClaudeSession{}, false
	}
	return doc.OAuth, true
}

func (s ClaudeSession) HasAccess() bool {
	return strings.TrimSpace(s.AccessToken) != ""
}
