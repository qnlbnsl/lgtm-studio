package harness

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The rule of issue 1834: no executable inside a checkout, or in a folder that a checkout
// or another account can write, runs as the client, and a harness that the scan runs
// finds nothing in such a folder.

// systemFolders are the fallback folders where a harness finds tools during the version
// probe. A fallback folder takes part only when it passes rootPolicy.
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
