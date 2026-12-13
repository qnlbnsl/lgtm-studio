package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows has neither Unix FIFOs nor O_DIRECTORY. Root.OpenFile confines the
// lookup and callers check the resulting handle before using it.
const Nonblock = 0
const Directory = 0

// PrivateDescriptor protects the new object from inherited grants. Children
// inherit the same grants. Never create an exposed file and tighten it later.
func PrivateDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
}

func Mkdir(path string) error {
	if !localPath(path) {
		return os.ErrInvalid
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sd, err := PrivateDescriptor()
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := windows.CreateDirectory(name, &sa); err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return nil
}

// Open never follows the final reparse point. No disposition truncates a
// pre-existing file before the handle is checked.
func Open(path string, flags int, perm os.FileMode) (*os.File, error) {
	if flags & ^(os.O_CREATE|os.O_EXCL|os.O_RDWR|os.O_WRONLY|os.O_APPEND) != 0 {
		return nil, os.ErrInvalid
	}
	access := uint32(windows.GENERIC_READ)
	if flags&os.O_RDWR != 0 {
		access |= windows.GENERIC_WRITE
	}
	if flags&os.O_WRONLY != 0 {
		access = windows.GENERIC_WRITE | windows.READ_CONTROL | windows.FILE_READ_ATTRIBUTES
	}
	if flags&os.O_APPEND != 0 {
		access = access&^windows.GENERIC_WRITE | windows.FILE_APPEND_DATA
	}
	how := uint32(windows.OPEN_EXISTING)
	var sa *windows.SecurityAttributes
	if flags&os.O_CREATE != 0 {
		how = windows.OPEN_ALWAYS
		if flags&os.O_EXCL != 0 {
			how = windows.CREATE_NEW
		}
		sd, err := PrivateDescriptor()
		if err != nil {
			return nil, err
		}
		sa = &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	}
	f, err := openHandle(path, access, how, sa)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrInvalid}
	}
	return f, nil
}

func localPath(path string) bool {
	vol := filepath.VolumeName(path)
	if len(vol) != 2 || vol[1] != ':' || !filepath.IsAbs(path) || strings.Contains(path[2:], ":") || filepath.Clean(path) != path {
		return false
	}
	for _, name := range strings.Split(path[3:], string(filepath.Separator)) {
		if name != "" && (!filepath.IsLocal(name) || strings.TrimRight(name, ". ") != name) {
			return false
		}
	}
	root, err := windows.UTF16PtrFromString(path[:3])
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_FIXED
}

func openHandle(path string, access, how uint32, sa *windows.SecurityAttributes) (*os.File, error) {
	if !localPath(path) {
		return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrInvalid}
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, sa, how, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var attrs windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &attrs)
	if err == nil && attrs.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		err = syscall.ELOOP
	}
	if err != nil {
		windows.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// TrustedPath rejects reparse points, untrusted owners and access that
// could replace the object through any ancestor. A drive root can permit
// creating new directories without permitting replacement of existing ones.
func TrustedPath(path string) bool {
	return trustedPath(path, false)
}

// TrustedParent allows the creation of sibling names, never replacement
// of the current directory or its existing children.
func TrustedParent(path string) bool { return trustedPath(path, true) }

func trustedPath(path string, parent bool) bool {
	if !localPath(path) {
		return false
	}
	dir := path[:3]
	for _, component := range strings.Split(path[2:], string(filepath.Separator)) {
		dir = filepath.Join(dir, component)
		f, err := openHandle(dir, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, windows.OPEN_EXISTING, nil)
		if err != nil {
			return false
		}
		ok := checkAccess(f, false, parent || dir != path)
		f.Close()
		if !ok {
			return false
		}
	}
	return true
}

func Owned(f *os.File, info os.FileInfo) bool {
	defer runtime.KeepAlive(f)
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && e == nil && owner != nil && owner.Equals(user.User.Sid)
}

func Private(f *os.File, info os.FileInfo) bool {
	return checkAccess(f, true, false)
}

func PrivatePath(path string, info os.FileInfo) bool {
	f, err := openHandle(path, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, windows.OPEN_EXISTING, nil)
	if err != nil {
		return false
	}
	defer f.Close()
	actual, err := f.Stat()
	return err == nil && os.SameFile(info, actual) && Private(f, actual)
}

func privileged(sid *windows.SID) bool {
	return sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) ||
		sid.String() == "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464" // TrustedInstaller
}

const fileDeleteChild = 0x0040

func checkAccess(f *os.File, private, ancestor bool) bool {
	defer runtime.KeepAlive(f)
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || e != nil || owner == nil || (!owner.Equals(user.User.Sid) && (private || !privileged(owner))) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}
	forbidden := windows.ACCESS_MASK(windows.GENERIC_WRITE | windows.GENERIC_ALL | windows.DELETE | windows.WRITE_DAC | windows.WRITE_OWNER | fileDeleteChild | windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_EA)
	if !ancestor {
		forbidden |= windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA
	}
	if private {
		forbidden = ^windows.ACCESS_MASK(0)
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil {
			return false
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return false
		}
		if !private && ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if ace.Mask&forbidden != 0 && !sid.Equals(user.User.Sid) && !privileged(sid) {
			return false
		}
	}
	return true
}

func Lock(f *os.File) error {
	defer runtime.KeepAlive(f)
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrLocked
	}
	return err
}
func Unlock(f *os.File) error {
	defer runtime.KeepAlive(f)
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{})
}
