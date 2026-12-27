package projects

import (
	"strings"
	"testing"
)

func TestProjectBranchNames(t *testing.T) {
	t.Parallel()
	const id = "019ae900-0000-7aba-8000-0000001a2b3c"
	for _, tc := range []struct{ name, want string }{
		{"Build the import page now", "lgtm/build-the-import-page-1a2b3c"},
		{"Fix it", "lgtm/fix-it-1a2b3c"},
		{"Write the 2nd release_notes, today", "lgtm/write-the-2nd-release-notes-1a2b3c"},
		{"Reconcile extraordinarily longwinded subsystems", "lgtm/reconcile-extraordinarily-longwinded-sub-1a2b3c"},
		{"Fix...it!!!", "lgtm/fix-it-1a2b3c"},
		{"Review the chosen checkout before writing", "lgtm/review-the-chosen-checkout-1a2b3c"},
		{"C++ & Go: fast! now", "lgtm/c-go-fast-1a2b3c"},
		{"Abcdefghij Klmnopqrst Uvwxyz0123 456789abcd", "lgtm/abcdefghij-klmnopqrst-uvwxyz0123-456789a-1a2b3c"},
		// A cut that ends on a dash drops the dash.
		{strings.Repeat("a", 39) + " bbb", "lgtm/" + strings.Repeat("a", 39) + "-1a2b3c"},
		// Characters other than ASCII letters and digits leave nothing.
		{"界 é !!", "lgtm/project-1a2b3c"},
		{"", "lgtm/project-1a2b3c"},
	} {
		if got := projectBranch(tc.name, id); got != tc.want {
			t.Errorf("The branch of the name %q is %q, and it must be %q.", tc.name, got, tc.want)
		}
		if !validBranchName(projectBranch(tc.name, id)) {
			t.Errorf("The branch of the name %q must be a valid branch name.", tc.name)
		}
	}
}

func TestProjectBranchNameRules(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{"main", "release/1.2", "lgtm/a-1", strings.Repeat("b", 255)} {
		if !validBranchName(valid) {
			t.Errorf("The branch name %q must be valid.", valid)
		}
	}
	for _, invalid := range []string{"", "a..b", "-x", "x.lock", "x y", "a//b", "/a", "a/", "a.", "HEAD", "@", "a@{b", "a:b",
		".hidden/x", "a\x00b", strings.Repeat("b", 256)} {
		if validBranchName(invalid) {
			t.Errorf("The branch name %q must be invalid.", invalid)
		}
	}
}
