package mockups

import "testing"

// The owner's feedback reaches the agent with the identifier of the comment that keeps it, so that
// the agent can answer under it with reply_on_mockup. This follows the decision of 2026-12-02 on the
// first open point of item s2-rest-H-2.
func TestFeedbackMessageNamesTheComment(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		comment int64
		text    string
		want    string
	}{
		{"Home", 7, "Make the button larger.", "Feedback on Home (comment 7): Make the button larger."},
		{"the design", 12, "Calmer colours.", "Feedback on the design (comment 12): Calmer colours."},
	} {
		if got := feedbackMessage(c.name, c.comment, c.text); got != c.want {
			t.Errorf("feedbackMessage(%q, %d, %q) = %q, want %q", c.name, c.comment, c.text, got, c.want)
		}
	}
}
