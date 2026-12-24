package link

import (
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
)

// CommandFileLabels sends every label on files of a repository to a machine that holds a folder of
// it. Stage 2, part 9, sprint J.
const CommandFileLabels CommandKind = "file_labels"

// The bounds of FileLabels. Stage 2, part 9, sprint J.
const (
	labelsPathLimit   = 2000
	labelsPathBytes   = 4096
	labelsFolderBytes = 128
)

// labelsCommandAction rebuilds FileLabels from its declared fields: a folder, a revision above 0,
// the folder's absolute and clean path on the machine, and at most 2,000 relative paths, each with
// the label Personal or Scratch. It reports false for every other command.
func labelsCommandAction(command *linkv1.Command) (string, *linkv1.Command, bool) {
	action, ok := command.GetAction().(*linkv1.Command_FileLabels)
	if !ok || action.FileLabels == nil {
		return "", nil, false
	}
	labels := action.FileLabels
	checkout := labels.GetCheckoutPath()
	if !validRequiredReportText(labels.GetFolderId(), labelsFolderBytes) || labels.GetRevision() == 0 ||
		len(labels.GetPaths()) > labelsPathLimit || !validResolvedPath(checkout) {
		return "", nil, false
	}
	clean := &linkv1.FileLabels{FolderId: labels.GetFolderId(), Revision: labels.GetRevision(), CheckoutPath: checkout,
		Paths: make([]*linkv1.LabeledPath, 0, len(labels.GetPaths())), FolderTarget: foldertarget.Copy(labels.GetFolderTarget())}
	for _, labelled := range labels.GetPaths() {
		switch labelled.GetLabel() {
		case linkv1.FileLabel_FILE_LABEL_PERSONAL, linkv1.FileLabel_FILE_LABEL_SCRATCH:
		default:
			return "", nil, false
		}
		if !validLabelledPath(labelled.GetPath()) || runnerpath.Windows(checkout) && !validWindowsRepositoryFile(labelled.GetPath()) {
			return "", nil, false
		}
		clean.Paths = append(clean.Paths, &linkv1.LabeledPath{Path: labelled.GetPath(), Label: labelled.GetLabel()})
	}
	return string(CommandFileLabels), &linkv1.Command{Action: &linkv1.Command_FileLabels{FileLabels: clean}}, true
}

// validLabelledPath accepts a path relative to a repository's root: elements joined by `/`, none
// empty, `.`, `..` or `.git`.
func validLabelledPath(path string) bool {
	if !validRequiredReportText(path, labelsPathBytes) {
		return false
	}
	for element := range strings.SplitSeq(path, "/") {
		if element == "" || element == "." || element == ".." || element == ".git" {
			return false
		}
	}
	return true
}

// Repository-relative file names use Git's forward slashes on every runner.
// On Windows a backslash is a separator and .git has case-insensitive aliases.
func validWindowsRepositoryFile(value string) bool {
	for part := range strings.SplitSeq(value, "/") {
		if !platform.WindowsName(part) || platform.WindowsGitName(part) {
			return false
		}
	}
	return true
}
