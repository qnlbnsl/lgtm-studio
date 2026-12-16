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

// ClaudeDelivery keeps registry caches and settings out of the credential
// filter. Only the isolated renewal process needs the rotating grant.
func (d Document) ClaudeDelivery(renew bool) ([]byte, bool) {
	var profile struct {
		OAuth map[string]json.RawMessage `json:"claudeAiOauth"`
	}
	if d.Agent != "claude-acp" || json.Unmarshal(d.Files[ClaudeProfile], &profile) != nil {
		return nil, false
	}
	for key := range profile.OAuth {
		switch key {
		case "accessToken", "expiresAt", "scopes", "subscriptionType", "rateLimitTier":
			continue
		case "refreshToken", "refreshTokenExpiresAt":
			if renew {
				continue
			}
		}
		delete(profile.OAuth, key)
	}
	data, err := json.Marshal(profile)
	session, ok := ReadClaudeSession(data)
	if err != nil || !ok || !session.HasAccess() || renew && session.RefreshToken == "" {
		return nil, false
	}
	d.Files = map[string][]byte{ClaudeProfile: data}
	out, err := json.Marshal(d)
	return out, err == nil && len(out) <= Limit
}
