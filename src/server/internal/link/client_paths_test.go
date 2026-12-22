package link

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestWindowsFolderCommandsAndFacts(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	run := &linkv1.RunAction{RunId: actionRun, CheckoutPath: "C:\\repo", Commit: strings.Repeat("b", 40),
		WorkflowSha256: strings.Repeat("c", 64)}
	label := &linkv1.LabeledPath{Label: linkv1.FileLabel_FILE_LABEL_PERSONAL}
	labels := &linkv1.FileLabels{FolderId: firstRunOperation, Revision: 1, CheckoutPath: run.CheckoutPath, Paths: []*linkv1.LabeledPath{label}}
	check := func(name string, want bool) {
		t.Helper()
		run.File, label.Path = name, name
		_, cleanLabels, ok := labelsCommandAction(&linkv1.Command{Action: &linkv1.Command_FileLabels{FileLabels: labels}})
		if ok != want {
			t.Errorf("FileLabels accepted %q = %t, want %t", name, ok, want)
		} else if ok && !proto.Equal(cleanLabels.GetFileLabels(), labels) {
			t.Errorf("FileLabels changed %q", name)
		}
		_, clean, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: run}})
		if (err == nil) != want {
			t.Errorf("RunAction accepted %q = %t, want %t (error %v)", name, err == nil, want, err)
		} else if err == nil && !proto.Equal(clean.GetRunAction(), run) {
			t.Errorf("RunAction changed %q or its approval digest", name)
		}
	}
	for _, name := range []string{"dir/entry", ".github/workflows/ci.yml", "My Docs/é.txt"} {
		check(name, true)
	}
	for _, name := range []string{"dir\\..\\escape", "C:\\other", "dir/../other", "dir/./other", "dir//entry",
		".GiT/config", "git~1/config", "dir/GIT~1/config", "dir/aux", "dir/NUL.txt", "file:stream", "dir/end.", "dir/end "} {
		check(name, false)
	}
	run.File, run.WorkflowSha256 = ".github/workflows/ci.yml", ""
	if _, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: run}}); err == nil {
		t.Error("RunAction accepted a Windows workflow without approval")
	}
}
