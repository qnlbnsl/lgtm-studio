package chats

import (
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestChatValidation(t *testing.T) {
	t.Parallel()
	const id = "0190a000-0000-7000-8000-000000000001"
	if !validTitle(strings.Repeat("界", 100)) || validTitle(strings.Repeat("x", 101)) || validTitle("   ") || validTitle("one\ntwo") {
		t.Fatal("The title must be one nonblank line of at most 100 characters.")
	}
	if !validMessage(strings.Repeat("é", 16384)) || validMessage(strings.Repeat("é", 16385)) || validMessage("a\x00b") {
		t.Fatal("The message limit must count decoded bytes.")
	}
	global := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, RunnerId: id, SignInId: id, Harness: "codex"}
	if !validChoices(global) {
		t.Fatal("The global selection was rejected.")
	}
	global.SignInId = ""
	if validChoices(global) {
		t.Fatal("No managed sign-in was selected.")
	}
	global.Scope = webv1.ChatScope_CHAT_SCOPE_PROJECT
	if validChoices(global) {
		t.Fatal("The project chat overrode its lead's settings.")
	}
}
