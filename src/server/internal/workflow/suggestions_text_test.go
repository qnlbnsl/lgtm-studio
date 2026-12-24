package workflow

import "testing"

// A change that only deletes characters adds no text, wherever the deleted words and signs stood.
func TestDeletedCharactersAddNoText(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ before, after, want string }{
		{"Run tests and lint.", "Run tests.", ""},
		{"Run tests, then lint.", "Run tests then lint", ""},
		{"Run every test.", "Run test.", ""},
		{"Run tests.", "Run tests and lint.", "tests and lint."},
		{"Run tests and lint.", "Run checks.", "checks."},
	} {
		if got := addedText(test.before, test.after, "A suggestion."); got != test.want {
			t.Errorf("%q to %q adds %q, want %q.", test.before, test.after, got, test.want)
		}
	}
}
