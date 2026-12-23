package harness

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
)

// The tests of the decision of 2026-11-30 on issue 1834: a private group of the user,
// the group admin below Homebrew's prefix on macOS, and package managers that are Git
// work trees themselves.

// groupWritable makes a group-writable folder and returns it with its group.
func groupWritable(t *testing.T, dir string) uint32 {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	return info.Sys().(*syscall.Stat_t).Gid
}

// withAccounts makes the scan read book instead of the machine's accounts.
func withAccounts(t *testing.T, book accountBook) {
	t.Helper()
	old := loadAccounts
	loadAccounts = func() accountBook { return book }
	t.Cleanup(func() { loadAccounts = old })
}

// bookOf returns a complete book in which the user of this test has the primary group gid.
func bookOf(gid uint32, users []bookUser, groups []bookGroup) accountBook {
	self := bookUser{name: "self", uid: uint32(os.Geteuid()), gid: gid}
	return accountBook{complete: true, users: append([]bookUser{self}, users...), groups: groups}
}

func TestScanAcceptsFolderOfPrivateGroup(t *testing.T) {
	// Serial. This case changes the shared loadAccounts setting.
	cases := []struct {
		name    string
		book    func(gid uint32) accountBook
		trusted bool
	}{
		{"private group", func(gid uint32) accountBook {
			return bookOf(gid, nil, []bookGroup{{name: "self", gid: gid}})
		}, true},
		{"the user listed as member of its own group", func(gid uint32) accountBook {
			return bookOf(gid, nil, []bookGroup{{name: "self", gid: gid, members: []string{"self"}}})
		}, true},
		{"another account has the group as primary", func(gid uint32) accountBook {
			return bookOf(gid, []bookUser{{name: "other", uid: 4242, gid: gid}}, []bookGroup{{name: "self", gid: gid}})
		}, false},
		{"another account is a member", func(gid uint32) accountBook {
			return bookOf(gid, nil, []bookGroup{{name: "self", gid: gid, members: []string{"other"}}})
		}, false},
		{"the group is not listed", func(gid uint32) accountBook {
			return bookOf(gid, nil, nil)
		}, false},
		{"the book could not be read", func(uint32) accountBook { return accountBook{} }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Serial. This case changes the shared loadAccounts setting.
			dir := filepath.Join(t.TempDir(), "versions", "1.0")
			gid := groupWritable(t, dir)
			withAccounts(t, c.book(gid))
			claude := writeFake(t, dir, "claude", `: > "$0.ran"
`+standinVersion)
			got := Scan(context.Background(), ScanOptions{SearchPath: []string{dir}, Home: t.TempDir()})
			f := find(t, got, Claude)
			if c.trusted && (!f.Installed || f.Version != "2.1.325") {
				t.Errorf("claude is %+v, want installed from the folder of the private group", f)
			}
			if !c.trusted && (f.Installed || f.Problem != ProblemUntrusted || exists(claude+".ran")) {
				t.Errorf("claude is %+v, want not run and %q", f, ProblemUntrusted)
			}
		})
	}
}

func TestPrivateGroupOfAccountBook(t *testing.T) {
	t.Parallel()
	users, ok := parsePasswd(`# a comment
root:x:0:0:root:/root:/bin/sh
alice:x:1000:1000::/home/alice:/bin/sh
bob:x:1001:1001::/home/bob:/bin/sh
carol:x:1002:100::/home/carol:/bin/sh
dave:x:1003:100::/home/dave:/bin/sh
erin:x:1004:1004::/home/erin:/bin/sh
`)
	if !ok {
		t.Fatal("the passwd fixture did not parse")
	}
	groups, ok := parseGroup(`root:x:0:
alice:x:1000:
bob:x:1001:mallory
users:x:100:
erin:x:1004:erin
docker:x:998:alice,bob
`)
	if !ok {
		t.Fatal("the group fixture did not parse")
	}
	book := accountBook{complete: true, users: users, groups: groups}
	want := map[uint32]bool{1000: true, 1001: false, 1002: false, 1003: false, 1004: true, 4242: false}
	for uid, private := range want {
		gid, got := book.privateGroup(uid)
		if got != private {
			t.Errorf("the group of uid %d is private %v (gid %d), want %v", uid, got, gid, private)
		}
	}
	if _, ok := parsePasswd("broken line\n"); ok {
		t.Error("a broken passwd line parsed")
	}
	if _, ok := parseGroup("g:x:notanumber:\n"); ok {
		t.Error("a broken group line parsed")
	}

	mac := dsclBook(
		"root 0\nnobody -2\nqn 501\n_www 70\n",
		"root 0\nnobody -2\nqn 20\n_www 70\n",
		"staff 20\nadmin 80\nwheel 0\n_www 70\n",
		"staff root\nadmin root qn\n",
	)
	if !mac.complete {
		t.Fatal("the dscl fixture did not parse")
	}
	if _, ok := mac.privateGroup(501); ok {
		t.Error("staff counts as private although root is a member")
	}
	if _, ok := mac.privateGroup(70); !ok {
		t.Error("the group of _www does not count as private")
	}
	if dsclBook("qn 501\n", "", "staff 20\n", "").complete {
		t.Error("a dscl book with an account without a primary group counts as complete")
	}
}

func TestLoadSystemAccountsKnowsThisUser(t *testing.T) {
	t.Parallel()
	book := loadSystemAccounts()
	if !book.complete {
		t.Skip("this machine has no readable local account files")
	}
	uid := uint32(os.Geteuid())
	if !slices.ContainsFunc(book.users, func(u bookUser) bool { return u.uid == uid }) {
		t.Skip("the user of this test is not a local account")
	}
	if !slices.ContainsFunc(book.groups, func(g bookGroup) bool { return g.gid == 0 }) {
		t.Error("the local group 0 is missing from the book")
	}
}

func TestGroupRuleAcceptsGroupOnlyBelowPrefix(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(root, "homebrew")
	inside := filepath.Join(prefix, "bin")
	gid := groupWritable(t, inside)
	outside := filepath.Join(root, "elsewhere", "bin")
	groupWritable(t, outside)
	policy := trustPolicy{
		owners:     func(uid uint32) bool { return uid == 0 || uid == uint32(os.Geteuid()) },
		sticky:     true,
		groupRules: []groupRule{{gid: gid, prefix: prefix}},
	}
	insideHarness := writeFake(t, inside, "codex", "echo 'codex-cli 0.98.0'")
	outsideHarness := writeFake(t, outside, "codex", "echo 'codex-cli 0.98.0'")
	if !walkTrusted(insideHarness, policy) {
		t.Error("a folder writable by the group of the rule below its prefix is refused")
	}
	if walkTrusted(outsideHarness, policy) {
		t.Error("a folder writable by the group of the rule outside its prefix is trusted")
	}
	other := policy
	other.groupRules = []groupRule{{gid: gid + 1, prefix: prefix}}
	if walkTrusted(insideHarness, other) {
		t.Error("a folder writable by another group than the rule's is trusted")
	}
}

func TestPlatformGroupRules(t *testing.T) {
	t.Parallel()
	if got := platformGroupRules("darwin"); !slices.Equal(got, []groupRule{{gid: 80, prefix: "/opt/homebrew"}}) {
		t.Errorf("the rules of macOS are %+v, want the group admin below /opt/homebrew", got)
	}
	if got := platformGroupRules("linux"); len(got) != 0 {
		t.Errorf("the rules of Linux are %+v, want none", got)
	}
	policy := servicePolicy(runtime.GOOS, "/nonexistent-home", accountBook{})
	for _, prefix := range []string{"/opt/homebrew", "/usr/local/Homebrew", filepath.Join("/home", "linuxbrew", ".linuxbrew"), "/nonexistent-home/.nvm"} {
		if !slices.Contains(policy.gitExempt, prefix) {
			t.Errorf("the package manager prefix %s is not exempt from the check of Git work trees", prefix)
		}
	}
	if policy.privateGroup != nil {
		t.Error("an incomplete book gave a private group")
	}
}

func TestScanAcceptsNvmCheckout(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	nvm := filepath.Join(home, ".nvm")
	if err := os.MkdirAll(filepath.Join(nvm, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(nvm, "versions", "node", "v22.0.0", "bin")
	claude := writeFake(t, bin, "claude", standinVersion)
	got := Scan(context.Background(), ScanOptions{SearchPath: []string{bin}, Home: home})
	if f := find(t, got, Claude); !f.Installed || f.Version != "2.1.325" || f.Path != claude {
		t.Errorf("claude is %+v, want installed from nvm's checkout", f)
	}

	// The exemption covers the prefix and below, not a checkout above it.
	if err := os.Mkdir(filepath.Join(home, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	got = Scan(context.Background(), ScanOptions{SearchPath: []string{bin}, Home: home})
	if f := find(t, got, Claude); f.Installed || f.Problem != ProblemUntrusted {
		t.Errorf("claude is %+v, want %q in a home that is a checkout", f, ProblemUntrusted)
	}
}

func TestGitExemptPrefixOnly(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(root, "Homebrew")
	sibling := filepath.Join(root, "checkout")
	for _, dir := range []string{prefix, sibling} {
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	policy := trustPolicy{
		owners:    func(uid uint32) bool { return uid == 0 || uid == uint32(os.Geteuid()) },
		sticky:    true,
		gitExempt: []string{prefix},
	}
	if !walkTrusted(writeFake(t, filepath.Join(prefix, "bin"), "codex", "true"), policy) {
		t.Error("a folder below an exempt package manager prefix is refused")
	}
	if walkTrusted(writeFake(t, filepath.Join(sibling, "bin"), "codex", "true"), policy) {
		t.Error("a checkout beside the exempt prefix is trusted")
	}
	// A folder whose name only begins with the prefix's text is not below the prefix.
	longer := filepath.Join(root, "Homebrew-other")
	if err := os.MkdirAll(filepath.Join(longer, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if walkTrusted(writeFake(t, filepath.Join(longer, "bin"), "codex", "true"), policy) {
		t.Error("a checkout whose name begins with the prefix's text is trusted")
	}
}
