package importscope

import "testing"

func TestExecutionScope(t *testing.T) {
	t.Parallel()
	for _, title := range []string{"Verify configured test suites", "Run all the tests", "Execute CI", "Record mockups. Run the unit tests.", "Run pnpm test"} {
		if !TestExecution(title) {
			t.Error("permitted execution", title)
		}
	}
	for _, title := range []string{"Read .lgtm/tests.json", "Discover the test suites", "Document pnpm test", "Record mockups. Do not run tests."} {
		if TestExecution(title) {
			t.Error("blocked discovery", title)
		}
	}
}
