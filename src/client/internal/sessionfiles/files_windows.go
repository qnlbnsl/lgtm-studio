package sessionfiles

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/windows"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/winfile"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/sessionbackup"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

// Resolve only one component at a time against a held directory, rejecting
// junctions and all other reparse points including the last component.
func directory(parent *os.File, name string, create bool) (*os.File, error) {
	const access = windows.FILE_LIST_DIRECTORY | windows.FILE_TRAVERSE
	root := windows.Handle(parent.Fd())
	handle, err := winfile.OpenAt(root, name, access, windows.FILE_DIRECTORY_FILE)
	if create && errors.Is(err, os.ErrNotExist) {
		sd, sdErr := platform.PrivateDescriptor()
		if sdErr != nil {
			return nil, sdErr
		}
		handle, err = winfile.CreateAt(root, name, access, windows.FILE_DIRECTORY_FILE, sd)
		if errors.Is(err, os.ErrExist) {
			handle, err = winfile.OpenAt(root, name, access, windows.FILE_DIRECTORY_FILE)
		}
	}
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), name), nil
}

func readFile(parent *os.File, name string) ([]byte, error) {
	handle, err := winfile.OpenAt(windows.Handle(parent.Fd()), name, windows.FILE_GENERIC_READ, windows.FILE_NON_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), name)
	defer file.Close()
	var before, after windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(handle, &before) != nil || before.NumberOfLinks != 1 ||
		before.FileSizeHigh != 0 || before.FileSizeLow == 0 || before.FileSizeLow > sessionbackup.MaxBytes {
		return nil, errFile
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(before.FileSizeLow)))
	if err != nil || len(data) != int(before.FileSizeLow) ||
		windows.GetFileInformationByHandle(handle, &after) != nil || after.NumberOfLinks != 1 ||
		after.FileSizeHigh != 0 || after.FileSizeLow != before.FileSizeLow || after.LastWriteTime != before.LastWriteTime {
		return nil, errFile
	}
	return data, nil
}

// Windows does not support flushing a read-only directory handle. Restores
// write through the file and flush its contents before publishing the name.
func syncDirectory(*os.File) error { return nil }

func writeNew(dir *os.File, temp, name string, data []byte) error {
	sd, err := platform.PrivateDescriptor()
	if err != nil {
		return err
	}
	root := windows.Handle(dir.Fd())
	handle, err := winfile.CreateAt(root, temp, windows.FILE_GENERIC_WRITE|windows.DELETE,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_WRITE_THROUGH, sd)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(handle), temp)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if err == nil {
		err = winfile.RenameAt(handle, root, name)
	}
	if err != nil {
		// Remove only the file we created, using the same handle.
		remove := byte(1)
		_ = windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, &remove, 1)
	}
	return errors.Join(err, file.Close())
}
