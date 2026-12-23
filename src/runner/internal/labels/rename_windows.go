package labels

import (
	"golang.org/x/sys/windows"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/winfile"
)

const otherVolume = windows.ERROR_NOT_SAME_DEVICE

func validComponent(name string) bool {
	return winfile.ValidName(name) && !platform.WindowsGitName(name)
}

// Keep both directories open and rename the non-reparse source by handle.
// Never overwrite a file that appeared between the check and the move.
func renameNoReplace(fromDir int, from string, toDir int, to string) error {
	source, err := winfile.OpenAt(windows.Handle(fromDir), from, windows.DELETE, windows.FILE_NON_DIRECTORY_FILE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(source)
	return winfile.RenameAt(source, windows.Handle(toDir), to)
}

func restoreAt(fromDir int, from string, toDir int, to string) error {
	return renameNoReplace(fromDir, from, toDir, to)
}

func unlinkAt(parent int, name string) error {
	file, err := winfile.OpenAt(windows.Handle(parent), name, windows.DELETE, windows.FILE_NON_DIRECTORY_FILE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(file)
	remove := byte(1)
	return windows.SetFileInformationByHandle(file, windows.FileDispositionInfo, &remove, 1)
}
