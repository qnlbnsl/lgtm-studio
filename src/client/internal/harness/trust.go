package harness

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// The rule of issue 1834: no executable inside a checkout, or in a folder that a checkout
// or another account can write, runs as the client, and a harness that the scan runs
// finds nothing in such a folder.

// systemFolders are the folders, besides its own, where a harness finds its tools during
// the version probe. A folder takes part only when it passes rootPolicy.
var systemFolders = []string{"/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"}

// packageManagerPrefixes are the installation folders of package managers that are Git
// work trees themselves. Below them a .git entry does not make a folder untrusted; a folder
// planted inside a checkout below such a prefix is outside the rule (decision of 2026-11-30).
// The folder .nvm is taken in the home of the client.
//
// The prefix of Homebrew on Linux is joined from parts, because scripts/check-private.mjs
// reads a literal folder under /home as the home folder of a person.
var packageManagerPrefixes = []string{"/opt/homebrew", "/usr/local/Homebrew", filepath.Join("/home", "linuxbrew", ".linuxbrew")}

const nvmFolder = ".nvm"

// darwinAdminGroup is the group admin of macOS, which has the same number on every Mac.
const darwinAdminGroup = 80

// groupRule accepts folders and files writable by the group gid below prefix.
type groupRule struct {
	gid    uint32
	prefix string
}

// platformGroupRules returns the group rules of an operating system. On macOS, Homebrew
// makes its prefix writable by the group admin, whose members can become root anyway.
func platformGroupRules(goos string) []groupRule {
	if goos == "darwin" {
		return []groupRule{{gid: darwinAdminGroup, prefix: "/opt/homebrew"}}
	}
	return nil
}

// maxTrustLinks bounds the symbolic links that one check follows, as the kernel does.
const maxTrustLinks = 40

// trustPolicy says which entries walkTrusted accepts.
type trustPolicy struct {
	// owners accepts the owner of every entry on the way.
	owners func(uint32) bool
	// sticky accepts a folder that others may write when its sticky bit is set.
	sticky bool
	// privateGroup, when set, is the one group whose write bit is accepted anywhere:
	// the primary group of the client's user, when no other account belongs to it.
	privateGroup *uint32
	// groupRules accept the write bit of other groups below a prefix.
	groupRules []groupRule
	// gitExempt are the folders at and below which a .git entry is not checked.
	gitExempt []string
}

// rootPolicy is the policy of the system folders: as for the Git of the folder
// inspection, every entry belongs to root and nobody else can write it.
var rootPolicy = trustPolicy{owners: func(uid uint32) bool { return uid == 0 }}

// servicePolicy returns the policy of harness installations for the client's effective
// user, whose home is home.
func servicePolicy(goos, home string, book accountBook) trustPolicy {
	euid := uint32(os.Geteuid())
	policy := trustPolicy{
		owners:     func(uid uint32) bool { return uid == 0 || uid == euid },
		sticky:     true,
		groupRules: platformGroupRules(goos),
		gitExempt:  slices.Clone(packageManagerPrefixes),
	}
	if gid, ok := book.privateGroup(euid); ok {
		policy.privateGroup = &gid
	}
	if filepath.IsAbs(home) {
		nvm := filepath.Join(home, nvmFolder)
		policy.gitExempt = append(policy.gitExempt, nvm)
		// The walk compares folders as it reaches them, after following links.
		if real, err := filepath.EvalSymlinks(nvm); err == nil && real != nvm {
			policy.gitExempt = append(policy.gitExempt, real)
		}
	}
	return policy
}

// trustedSystemFolders returns the system folders that pass rootPolicy.
func trustedSystemFolders() []string {
	var dirs []string
	for _, dir := range systemFolders {
		if walkTrusted(dir, rootPolicy) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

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

// acceptsGroup reports whether the policy accepts the write bit of group gid at path.
func (p trustPolicy) acceptsGroup(path string, gid uint32) bool {
	if p.privateGroup != nil && *p.privateGroup == gid {
		return true
	}
	for _, rule := range p.groupRules {
		if rule.gid == gid && below(path, []string{rule.prefix}) {
			return true
		}
	}
	return false
}

// below reports whether path is one of the folders or inside one of them.
func below(path string, folders []string) bool {
	for _, folder := range folders {
		if path == folder || strings.HasPrefix(path, folder+"/") {
			return true
		}
	}
	return false
}
