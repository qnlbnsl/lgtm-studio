// Package winfile performs Windows file operations relative to held directory handles.
package winfile

import (
	"io/fs"
	"path/filepath"
	"strings"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ValidName permits one unambiguous name, with no device, stream, or parent syntax.
func ValidName(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	return utf8.ValidString(name) && !strings.ContainsFunc(name, func(r rune) bool { return r < 32 }) &&
		!strings.ContainsAny(name, "/\\:*?\"<>|") &&
		!strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ") &&
		filepath.IsLocal(name) && (base == "" || filepath.IsLocal(strings.TrimRight(base, " ")))
}

// OpenAt opens an existing entry without following any kind of reparse point.
// The returned handle is synchronous. The caller closes it.
func OpenAt(parent windows.Handle, name string, access, options uint32) (windows.Handle, error) {
	return open(parent, name, access, options, windows.FILE_OPEN,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil)
}

// CreateAt creates a new entry exclusively, sharing it only for reads.
func CreateAt(parent windows.Handle, name string, access, options uint32, sd *windows.SECURITY_DESCRIPTOR) (windows.Handle, error) {
	return open(parent, name, access, options, windows.FILE_CREATE, windows.FILE_SHARE_READ, sd)
}

func open(parent windows.Handle, name string, access, options, disposition, share uint32, sd *windows.SECURITY_DESCRIPTOR) (windows.Handle, error) {
	if parent == 0 || !ValidName(name) {
		return 0, fs.ErrInvalid
	}
	entry, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: parent, ObjectName: entry, Attributes: windows.OBJ_CASE_INSENSITIVE,
		SecurityDescriptor: sd,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var result windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&result, access|windows.SYNCHRONIZE|windows.FILE_READ_ATTRIBUTES, &attrs, &status,
		nil, 0, share, disposition, options|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return 0, fileError(err)
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(result, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(result)
		if err != nil {
			return 0, err
		}
		return 0, fs.ErrPermission
	}
	return result, nil
}

func fileError(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}

// RenameAt publishes an open file or directory without replacing an existing name.
// source must have DELETE access.
func RenameAt(source, parent windows.Handle, name string) error {
	if parent == 0 || !ValidName(name) {
		return fs.ErrInvalid
	}
	// FILE_RENAME_INFORMATION uses a byte count and an inline UTF-16 name.
	var rename struct {
		replace uint32
		root    windows.Handle
		length  uint32
		name    [256]uint16
	}
	encoded, err := windows.UTF16FromString(name)
	if err != nil || len(encoded) > len(rename.name) {
		return fs.ErrInvalid
	}
	rename.root = parent
	rename.length = uint32(copy(rename.name[:], encoded[:len(encoded)-1]) * 2)
	var status windows.IO_STATUS_BLOCK
	return fileError(windows.NtSetInformationFile(source, &status, (*byte)(unsafe.Pointer(&rename)),
		uint32(unsafe.Sizeof(rename)), windows.FileRenameInformation))
}
