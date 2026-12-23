package projects

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestWindowsReportedCreationPath(t *testing.T) {
	t.Parallel()
	const parent = "D:\\My Projects\\code"
	const repo = parent + "\\checkout"
	if got, ok := cleanParentFolder(parent); !ok || got != parent {
		t.Fatal("folder setup changed the parent")
	}
	if !reportedCreationPath(repo, parent, "checkout") || !reportedCreationPath(repo, "~/My Projects/code", "checkout") ||
		reportedCreationPath(repo, "C:\\My Projects\\code", "checkout") || reportedCreationPath(repo, parent, "wrong") ||
		reportedCreationPath(parent+"\\..\\checkout", parent, "checkout") {
		t.Fatal("incorrect creation evidence")
	}
	facts := &linkv1.FolderFacts{ResolvedPath: repo, Name: "checkout", MainBranch: "main", CheckedOutBranch: new("main"), Clean: true}
	if saved := creationFolderFacts(facts, "checkout", parent); saved.GetResolvedPath() != repo {
		t.Fatal("creation facts lost the native spelling")
	}
}
