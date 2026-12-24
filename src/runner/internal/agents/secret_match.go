package agents

import (
	"github.com/qnlbnsl/lgtm-studio/src/internal/screening"
	"iter"
)

// SecretSpan preserves the shared matcher used by the keeper and link filters.
func SecretSpan(text string, secrets iter.Seq[string], final bool) (int, bool) {
	return screening.SecretSpan(text, secrets, final)
}

// ContainsSpelling preserves the existing escaped-spelling checks.
func ContainsSpelling(text string, secrets iter.Seq[string]) bool {
	return screening.ContainsSpelling(text, secrets)
}
