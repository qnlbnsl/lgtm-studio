//go:build !windows

package toolpath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// walkTrusted reports whether the absolute path name, and every folder that the kernel
// passes through to reach it, may be trusted under policy. It follows symbolic links one
// component at a time, so the folders of a link's target are checked as well. Each entry
// on the way, links included, must have an owner that the policy accepts. Each folder on
// the way must hold no entry named .git, unless the policy exempts it, so it is not inside
// a Git work tree. No entry may be writable by others, except a folder with the sticky bit
// where the policy allows it: only the owner of an entry or root can then rename or remove
// that entry. No entry may be writable by its group, unless the policy accepts that group.
func walkTrusted(name string, policy trustPolicy) bool {
	if !filepath.IsAbs(name) || strings.ContainsRune(name, 0) {
		return false
	}
	dir := "/"
	if info, err := os.Lstat(dir); err != nil || !trustedEntry(dir, info, policy) {
		return false
	}
	pending := strings.Split(name, "/")
	links := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			// The parent of a folder on the way was checked before the folder.
			dir = filepath.Dir(dir)
			continue
		}
		next := filepath.Join(dir, part)
		info, err := os.Lstat(next)
		if err != nil {
			return false
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			links++
			target, err := os.Readlink(next)
			if err != nil || links > maxTrustLinks || !ownedEntry(info, policy.owners) {
				return false
			}
			if filepath.IsAbs(target) {
				dir = "/"
			}
			pending = append(strings.Split(target, "/"), pending...)
			continue
		}
		if !trustedEntry(next, info, policy) {
			return false
		}
		if !info.IsDir() && hasComponents(pending) {
			return false
		}
		dir = next
	}
	return true
}

// hasComponents reports whether a rest of a path names any further entry.
func hasComponents(parts []string) bool {
	for _, part := range parts {
		if part != "" && part != "." {
			return true
		}
	}
	return false
}

func ownedEntry(info fs.FileInfo, owners func(uint32) bool) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && owners(stat.Uid)
}

func trustedEntry(path string, info fs.FileInfo, policy trustPolicy) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !policy.owners(stat.Uid) {
		return false
	}
	mode := info.Mode()
	stickyFolder := info.IsDir() && policy.sticky && mode&fs.ModeSticky != 0
	if mode.Perm()&0o002 != 0 && !stickyFolder {
		return false
	}
	if mode.Perm()&0o020 != 0 && !stickyFolder && !policy.acceptsGroup(path, stat.Gid) {
		return false
	}
	if !info.IsDir() || below(path, policy.gitExempt) {
		return true
	}
	_, err := os.Lstat(filepath.Join(path, ".git"))
	return errors.Is(err, fs.ErrNotExist)
}
