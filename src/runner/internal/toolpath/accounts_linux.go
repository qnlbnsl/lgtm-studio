package toolpath

import "os"

// loadSystemAccounts reads /etc/passwd and /etc/group. Accounts that only a directory
// service knows are not seen, so a group can count as private although such an account
// belongs to it; the decision of 2026-11-30 names these two files.
func loadSystemAccounts() accountBook {
	passwd, err1 := os.ReadFile("/etc/passwd")
	group, err2 := os.ReadFile("/etc/group")
	if err1 != nil || err2 != nil {
		return accountBook{}
	}
	users, ok1 := parsePasswd(string(passwd))
	groups, ok2 := parseGroup(string(group))
	if !ok1 || !ok2 {
		return accountBook{}
	}
	return accountBook{complete: true, users: users, groups: groups}
}
