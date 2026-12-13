package link

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestWindowsFolderCommandsAndFacts(t *testing.T) {
	root, repo := "D:\\My Projects", "D:\\My Projects\\repo"
	if !validRepositoryRoot(&root) || !ValidCreationRoot(root, "repo", false) || !ValidCloneParent(root, "repo") {
		t.Fatal("a native repository root was refused")
	}
	if _, clean, err := commandAction(&linkv1.Command{Action: &linkv1.Command_LookAtFolder{LookAtFolder: &linkv1.LookAtFolder{
		OperationId: firstRunOperation, Path: repo,
	}}}); err != nil || clean.GetLookAtFolder().GetPath() != repo {
		t.Fatal("failed to preserve a Windows path")
	}
	facts := &linkv1.FolderFacts{ResolvedPath: repo, Name: "repo", MainBranch: "main"}
	if !validFolderFacts(facts) || !validRepositoryMadeFacts(facts) {
		t.Fatal("refused valid repository facts")
	}
	facts.Name = "mismatch"
	if validFolderFacts(facts) {
		t.Fatal("accepted a mismatched name")
	}
	scan := &linkv1.FolderScanned{OperationId: firstRunOperation, CommandId: firstRunCommand, Pages: 1, ResolvedPath: root,
		Repositories: []*linkv1.ScannedRepository{{Path: repo, Name: "repo"}}}
	if !validFolderScanned(scan) {
		t.Fatal("valid scan was refused")
	}
	for _, bad := range []string{"..", "bad\\name", "name:stream", "NUL", "COM1.txt", "bad.", "bad "} {
		if ValidCreationRoot(root, bad, false) || ValidCloneParent(root, bad) {
			t.Errorf("accepted child %q", bad)
		}
	}
}

func TestWindowsRelativeRepositoryFiles(t *testing.T) {
	run := &linkv1.RunAction{RunId: actionRun, CheckoutPath: "C:\\repo", Commit: strings.Repeat("b", 40)}
	label := &linkv1.LabeledPath{Label: linkv1.FileLabel_FILE_LABEL_PERSONAL}
	labels := &linkv1.FileLabels{FolderId: firstRunOperation, Revision: 1, CheckoutPath: run.CheckoutPath, Paths: []*linkv1.LabeledPath{label}}
	for _, name := range []string{"dir/entry", "dir\\..\\escape", "C:\\other", "dir/../other", ".GiT/config", "git~1/config", "dir/aux", "file:stream"} {
		run.File, label.Path = name, name
		_, _, ok := labelsCommandAction(&linkv1.Command{Action: &linkv1.Command_FileLabels{FileLabels: labels}})
		_, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: run}})
		if want := name == "dir/entry"; ok != want || (err == nil) != want {
			t.Errorf("wrong decision for %q", name)
		}
	}
}
