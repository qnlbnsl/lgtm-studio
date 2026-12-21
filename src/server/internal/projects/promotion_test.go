package projects

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPromotionPromptPreservesApprovedGoalAndSteps(t *testing.T) {
	t.Parallel()
	const ending = "  Approved goal.\n\nFirst phase steps.  "
	for _, size := range []int{len(ending), maxProjectGoalBytes - 300, maxProjectGoalBytes} {
		prompt := strings.Repeat("x", size-len(ending)) + ending
		got := PromotionPrompt(prompt, strings.Repeat("源", 20000), "An earlier proposal")
		if !strings.HasSuffix(got, prompt) || !utf8.ValidString(got) || len(got) > maxProjectGoalBytes {
			t.Fatalf("damaged prompt at %d bytes, got %d bytes", size, len(got))
		}
		if size == len(ending) && !strings.Contains(got, "read_promoted_chat") {
			t.Fatal("missing access to the rest of the conversation")
		}
	}
}
