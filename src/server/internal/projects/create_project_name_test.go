package projects

import (
	"strings"
	"testing"
)

func TestNameFromProjectGoal(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ goal, want string }{
		{"  Please, I would like to add a weekly report for each project. Keep the reports short.", "Add a weekly report for each project"},
		{"We need to show which machines can run reviews! Check the dashboard too.", "Show which machines can run reviews"},
		{"Can we keep Node.js release notes together? This is for the release team.", "Keep Node.js release notes together"},
		{"  Audit   active projects\n for stale branches  ", "Audit active projects for stale branches"},
		{"Add a dark theme\r\n \r\nThe website should follow the system setting. Keep the light theme.", "Add a dark theme"},
		{"Please.", "Please"},
		{"Please run tests only for changed files so that reviews finish faster.", "Run tests only for changed files"},
		{"Review the chosen checkout before writing anything.", "Review the chosen checkout"},
		{"", ""},
		{strings.Repeat("界", 60) + ". Second sentence.", strings.Repeat("界", 24)},
	} {
		if got := nameFromProjectGoal(tt.goal); got != tt.want {
			t.Errorf("nameFromProjectGoal(%q) = %q, want %q", tt.goal, got, tt.want)
		}
	}
}
