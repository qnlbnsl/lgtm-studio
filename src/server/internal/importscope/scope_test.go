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

func TestPreviewFolderFromSelection(t *testing.T) {
	t.Parallel()
	p := Permission{Policy: "prepare", Components: []string{"Root", "clients/web", "../outside", "."}, inventory: PinnedInventory(
		`{"head":"start","components":[{"name":"clients","subpaths":[{"name":"clients/web","packageManifests":["clients/web/package.json"],"workspaceLockfiles":["clients/yarn.lock"]}]}]}`, "start")}
	if p.Refusal("Root") != "" || p.Scope("Root").Folder != "." || p.Refusal(".") == "" || p.Refusal("../outside") == "" {
		t.Fatal("invalid checkout root selection")
	}
	if got := p.Scope("clients/web"); got.Folder != "clients/web" || len(got.Lockfiles) != 1 || got.Lockfiles[0] != "clients/yarn.lock" {
		t.Fatal(got)
	}
}
