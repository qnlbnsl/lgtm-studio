//go:build !windows

package runner

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func runnerDirectoryID(dir *os.File) (uint64, uint64, bool) {
	var stat unix.Stat_t
	if dir == nil || unix.Fstat(int(dir.Fd()), &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		return 0, 0, false
	}
	return uint64(stat.Dev), stat.Ino, true
}

func openRunnerData(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}

func registryDataFile(f *os.File) (int64, bool, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return 0, false, err
	}
	return st.Size, st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink == 1 && int(st.Uid) == os.Geteuid() && st.Mode&0111 == 0, nil
}

func publishedAdapterPath(path string, size int64) bool {
	var stat unix.Stat_t
	return unix.Lstat(path, &stat) == nil && publishedAdapterMember(stat, size)
}

func isPrivateHarnessFolder(path string) bool {
	var stat unix.Stat_t
	return unix.Lstat(path, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFDIR &&
		stat.Mode&0o777 == 0o700 && int(stat.Uid) == os.Geteuid()
}

func privateAdapterDirectory(path string) bool {
	var stat unix.Stat_t
	return unix.Lstat(path, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFDIR &&
		stat.Mode&0o077 == 0 && int(stat.Uid) == os.Geteuid()
}

// A published entry is a directory of the owner that only the owner can read and search.
func publishedAdapterDirectory(path string) bool {
	var stat unix.Stat_t
	return unix.Lstat(path, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFDIR &&
		stat.Mode&0o7777 == 0o500 && int(stat.Uid) == os.Geteuid()
}

// verifyAdapterMember hashes one published member through a descriptor that matches its name.
func verifyAdapterMember(path string, member adapterMember) (adapterFileIdentity, bool) {
	var named unix.Stat_t
	if unix.Lstat(path, &named) != nil || !publishedAdapterMember(named, member.size) {
		return adapterFileIdentity{}, false
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return adapterFileIdentity{}, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || opened.Dev != named.Dev || opened.Ino != named.Ino ||
		!publishedAdapterMember(opened, member.size) {
		return adapterFileIdentity{}, false
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, member.size+1))
	if err != nil || n != member.size || [sha256.Size]byte(hash.Sum(nil)) != member.digest {
		return adapterFileIdentity{}, false
	}
	return adapterFileIdentity{Device: uint64(opened.Dev), Inode: opened.Ino}, true
}

// A published member is a single-link regular file of the owner, readable and executable only by it.
func publishedAdapterMember(stat unix.Stat_t, size int64) bool {
	return stat.Mode&unix.S_IFMT == unix.S_IFREG && stat.Mode&0o7777 == 0o500 &&
		int(stat.Uid) == os.Geteuid() && stat.Nlink == 1 && stat.Size == size
}

// openVerifiedProgram opens a program whose bytes match digest, and keeps it open while it runs,
// so that a replacement of the same name is another file.
func openVerifiedProgram(path, digest string) (*os.File, bool) {
	want, err := hex.DecodeString(digest)
	if err != nil || len(want) != sha256.Size {
		return nil, false
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false
	}
	file := os.NewFile(uintptr(fd), path)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0o022 != 0 ||
		(stat.Uid != 0 && int(stat.Uid) != os.Geteuid()) {
		_ = file.Close()
		return nil, false
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil || subtle.ConstantTimeCompare(hash.Sum(nil), want) != 1 {
		_ = file.Close()
		return nil, false
	}
	var named unix.Stat_t
	if unix.Lstat(path, &named) != nil || named.Dev != stat.Dev || named.Ino != stat.Ino {
		_ = file.Close()
		return nil, false
	}
	return file, true
}

// signInProgramDigest hashes an executable regular file that only its owner, this user or the
// system, can change. The guard refuses any other.
func signInProgramDigest(path string) ([32]byte, bool) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return [32]byte{}, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0o111 == 0 ||
		stat.Mode&0o022 != 0 || stat.Uid != 0 && int(stat.Uid) != os.Geteuid() {
		return [32]byte{}, false
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return [32]byte{}, false
	}
	return [32]byte(hash.Sum(nil)), true
}

// Only the client removes the empty directory after proving the group gone.
// A keeper handover continues to use the original descriptor.
func removeGlobalScratch(state string, record guardJournal) {
	path := globalScratchPath(state, record.AgentID, record.GlobalChatID)
	if record.CheckoutPath != path || !isPrivateHarnessFolder(filepath.Dir(path)) {
		return
	}
	var st unix.Stat_t
	if unix.Lstat(path, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR &&
		st.Ino == record.Inode && uint64(st.Dev) == record.Device {
		_ = unix.Rmdir(path)
	}
}
