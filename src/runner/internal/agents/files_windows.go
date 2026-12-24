package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

func runnerFileInfo(file *os.File) (windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	if file == nil {
		return info, os.ErrInvalid
	}
	defer runtime.KeepAlive(file)
	err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info)
	if err == nil && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		err = os.ErrInvalid
	}
	return info, err
}

func runnerFileID(info windows.ByHandleFileInformation) adapterFileIdentity {
	return adapterFileIdentity{Device: uint64(info.VolumeSerialNumber), Inode: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}
}

func runnerDirectoryID(dir *os.File) (uint64, uint64, bool) {
	info, err := runnerFileInfo(dir)
	id := runnerFileID(info)
	return id.Device, id.Inode, err == nil && id.Inode != 0 && info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
}

func openRunnerCheckout(path string) (*os.File, error) {
	if !platform.TrustedPath(path) {
		return nil, os.ErrPermission
	}
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if _, _, ok := runnerDirectoryID(dir); !ok {
		dir.Close()
		return nil, os.ErrInvalid
	}
	return dir, nil
}

func isPrivateHarnessFolder(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && platform.PrivatePath(path, info)
}

// Root confines traversal, and checking the final entry against the
// opened handle rejects a link even if its target lies inside the root.
func openRunnerData(root *os.Root, name string) (*os.File, error) {
	named, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !os.SameFile(named, info) || !info.Mode().IsRegular() {
		file.Close()
		return nil, os.ErrInvalid
	}
	return file, nil
}

// An unverified Windows profile cannot supply a registry sign-in.
func registryDataFile(*os.File) (int64, bool, error) { return 0, false, errIsolationUnavailable }

func privateAdapterDirectory(path string) bool { return isPrivateHarnessFolder(path) }
func publishedAdapterDirectory(path string) bool {
	return privateAdapterDirectory(path) && platform.TrustedPath(path)
}

func publishedAdapterPath(path string, size int64) bool {
	file, err := openGuardPrivateFile(path, os.O_RDONLY)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	return err == nil && info.Size() == size && info.Mode().Perm()&0200 == 0
}

func verifyAdapterMember(path string, member adapterMember) (adapterFileIdentity, bool) {
	file, err := openGuardPrivateFile(path, os.O_RDONLY)
	if err != nil {
		return adapterFileIdentity{}, false
	}
	defer file.Close()
	info, err := runnerFileInfo(file)
	if err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return adapterFileIdentity{}, false
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, member.size+1))
	id := runnerFileID(info)
	return id, err == nil && n == member.size && id.Inode != 0 && [32]byte(hash.Sum(nil)) == member.digest
}

func signInProgramDigest(path string) ([32]byte, bool) {
	if !strings.EqualFold(filepath.Ext(path), ".exe") || !platform.TrustedPath(path) {
		return [32]byte{}, false
	}
	file, err := platform.Open(path, os.O_RDONLY, 0)
	if err != nil {
		return [32]byte{}, false
	}
	defer file.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	return [32]byte(hash.Sum(nil)), err == nil
}

func openVerifiedProgram(path, digest string) (*os.File, bool) {
	if !strings.EqualFold(filepath.Ext(path), ".exe") || !platform.TrustedPath(path) {
		return nil, false
	}
	file, err := platform.Open(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, false
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil || hex.EncodeToString(hash.Sum(nil)) != digest {
		file.Close()
		return nil, false
	}
	return file, true
}

func openGuardPrivateFile(path string, flags int) (*os.File, error) {
	file, err := platform.Open(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	raw, rawErr := runnerFileInfo(file)
	if err != nil || rawErr != nil || raw.NumberOfLinks != 1 || !platform.Private(file, info) {
		file.Close()
		return nil, errGuardJournal
	}
	return file, nil
}

// An exclusive LockFileEx range also excludes a second handle in this
// process. The lease handle stays open, without delete sharing, throughout.
func validGuardLease(path string, lease *os.File) bool {
	other, err := openGuardPrivateFile(path+".lease", os.O_RDWR)
	if err != nil {
		return false
	}
	defer other.Close()
	held, err := lease.Stat()
	named, namedErr := other.Stat()
	if err != nil || namedErr != nil || !os.SameFile(held, named) || !errors.Is(platform.Lock(other), platform.ErrLocked) {
		return false
	}
	// Only the handle holding the exclusive lock can write its byte.
	_, err = lease.WriteAt([]byte{0}, 0)
	return err == nil
}

// Windows cannot create an isolated chat or prove ownership of scratch
// recorded by a Unix worker. Leave any such directory untouched.
func removeGlobalScratch(string, guardJournal) {}
