package actions

import "testing"

// An expression that a block of YAML spreads over several lines is evaluated, with its line breaks
// read as spaces, in a run's name, its concurrency group and its cancel-in-progress.
func TestExpressionsSpanLineBreaks(t *testing.T) {
	t.Parallel()
	values := map[string]any{
		"github": map[string]any{"event_name": "workflow_dispatch", "ref": "refs/heads/main", "ref_name": "main"},
		"inputs": map[string]any{"mode": "quick"},
	}
	for _, c := range []struct{ text, want string }{
		{"${{ github.event_name == 'workflow_dispatch'\n    && format('Manual {0} on {1}',\n      inputs.mode, github.ref_name)\n    || 'Push' }}", "Manual quick on main"},
		{"${{\r\n\tgithub.event_name == 'push'\r\n\t&& 'Push'\r\n\t|| 'Other' }}", "Other"},
		{"ci-${{ github.ref\n }}-${{\ninputs.mode }}", "ci-refs/heads/main-quick"},
		{"${{ github.ref_name != 'main'\n  }}", "false"},
		{"Build ${{ inputs.mode }}", "Build quick"},
	} {
		if got := interpolateWorkflow(c.text, values); got != c.want {
			t.Errorf("interpolateWorkflow(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}
