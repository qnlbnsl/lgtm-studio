package chats

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	messageLimit = 32768
	readUpLimit  = 16384
)

var identifier = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func scopeName(scope webv1.ChatScope, repositoryID, projectID string) string {
	switch {
	case scope == webv1.ChatScope_CHAT_SCOPE_GLOBAL && repositoryID == "" && projectID == "":
		return "global"
	case scope == webv1.ChatScope_CHAT_SCOPE_REPOSITORY && identifier.MatchString(repositoryID) && projectID == "":
		return "repository"
	case scope == webv1.ChatScope_CHAT_SCOPE_PROJECT && repositoryID == "" && identifier.MatchString(projectID):
		return "project"
	}
	return ""
}

func validText(text string, limit int) bool {
	return len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func validMessage(text string) bool {
	return validText(text, messageLimit) && strings.TrimSpace(text) != ""
}

func validTitle(title string) bool {
	return validText(title, 400) && strings.TrimSpace(title) != "" && utf8.RuneCountInString(title) <= 100 && strings.IndexFunc(title, unicode.IsControl) < 0
}

var reviewLabel = regexp.MustCompile(`^[0-9a-f-]{36}/[1-9][0-9]{0,9}/[0-9a-f]{40}([0-9a-f]{24})?/[0-9a-f]{40}([0-9a-f]{24})?$`)

func validChoices(m *webv1.CreateChatRequest) bool {
	if m.PullReview != "" && (m.Scope != webv1.ChatScope_CHAT_SCOPE_GLOBAL || m.SkillsLevel != "" || !reviewLabel.MatchString(m.PullReview)) {
		return false
	}
	if m.StudioWorkspace {
		if m.Scope != webv1.ChatScope_CHAT_SCOPE_REPOSITORY || m.SkillsLevel != "" || m.PullReview != "" || (m.Harness != "codex" && m.Harness != "claude") {
			return false
		}
	} else if m.Scope != webv1.ChatScope_CHAT_SCOPE_GLOBAL {
		return m.SkillsLevel == "" && m.RunnerId == "" && m.SignInId == "" && m.ModelId == "" && m.EffortId == "" && m.Harness == ""
	}
	if level := m.SkillsLevel; level != "" && level != "global" {
		prefix, id, ok := strings.Cut(level, ":")
		if !ok || (prefix != "p" && prefix != "r") || !identifier.MatchString(id) {
			return false
		}
	}
	if !identifier.MatchString(m.RunnerId) || !identifier.MatchString(m.SignInId) || m.Harness == "" {
		return false
	}
	for _, choice := range []string{m.Harness, m.ModelId, m.EffortId} {
		if !validText(choice, 256) || strings.IndexFunc(choice, unicode.IsControl) >= 0 || strings.TrimSpace(choice) != choice {
			return false
		}
	}
	return true
}
