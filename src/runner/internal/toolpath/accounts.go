package toolpath

import (
	"bufio"
	"strconv"
	"strings"
)

// accountBook lists the local accounts and groups. A book that could not be read is
// not complete, and then no group counts as private.
type accountBook struct {
	complete bool
	users    []bookUser
	groups   []bookGroup
}

type bookUser struct {
	name     string
	uid, gid uint32
}

type bookGroup struct {
	name    string
	gid     uint32
	members []string
}

// loadAccounts reads the local accounts of this machine. Tests replace it.
var loadAccounts = loadSystemAccounts

// privateGroup returns the primary group of the account uid when no other account has
// it as its primary group or is a member of it. Names that belong to uid itself count as
// that account.
func (b accountBook) privateGroup(uid uint32) (uint32, bool) {
	if !b.complete {
		return 0, false
	}
	self := map[string]bool{}
	var gid uint32
	found := false
	for _, u := range b.users {
		if u.uid != uid {
			continue
		}
		if found && u.gid != gid {
			return 0, false
		}
		self[u.name], gid, found = true, u.gid, true
	}
	if !found {
		return 0, false
	}
	for _, u := range b.users {
		if u.uid != uid && u.gid == gid {
			return 0, false
		}
	}
	listed := false
	for _, g := range b.groups {
		if g.gid != gid {
			continue
		}
		listed = true
		for _, member := range g.members {
			if !self[member] {
				return 0, false
			}
		}
	}
	return gid, listed
}

// parsePasswd reads the format of /etc/passwd: name:password:uid:gid:...
func parsePasswd(text string) ([]bookUser, bool) {
	var users []bookUser
	for _, line := range fileLines(text) {
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			return nil, false
		}
		uid, err1 := strconv.ParseUint(fields[2], 10, 32)
		gid, err2 := strconv.ParseUint(fields[3], 10, 32)
		if err1 != nil || err2 != nil {
			return nil, false
		}
		users = append(users, bookUser{name: fields[0], uid: uint32(uid), gid: uint32(gid)})
	}
	return users, true
}

// parseGroup reads the format of /etc/group: name:password:gid:member,member
func parseGroup(text string) ([]bookGroup, bool) {
	var groups []bookGroup
	for _, line := range fileLines(text) {
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			return nil, false
		}
		gid, err := strconv.ParseUint(fields[2], 10, 32)
		if err != nil {
			return nil, false
		}
		var members []string
		for _, member := range strings.Split(fields[3], ",") {
			if member = strings.TrimSpace(member); member != "" {
				members = append(members, member)
			}
		}
		groups = append(groups, bookGroup{name: fields[0], gid: uint32(gid), members: members})
	}
	return groups, true
}

// parseDsclList reads the output of `dscl . -list <path> <key>`: one record name per line,
// followed by the key's values, separated by spaces.
func parseDsclList(text string) (map[string][]string, bool) {
	records := map[string][]string{}
	for _, line := range fileLines(text) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		records[fields[0]] = append(records[fields[0]], fields[1:]...)
	}
	return records, true
}

// fileLines returns the lines of text that are not empty and not comments.
func fileLines(text string) []string {
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 0, 4096), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}
	return lines
}

// dsclBook builds a book from the four dscl listings of macOS.
func dsclBook(userIDs, userGroups, groupIDs, groupMembers string) accountBook {
	uids, _ := parseDsclList(userIDs)
	ugids, _ := parseDsclList(userGroups)
	gids, _ := parseDsclList(groupIDs)
	members, _ := parseDsclList(groupMembers)
	book := accountBook{complete: true}
	for name, values := range uids {
		if len(values) != 1 || len(ugids[name]) != 1 {
			// An account without exactly one primary group cannot be judged.
			return accountBook{}
		}
		uid, err1 := strconv.ParseInt(values[0], 10, 64)
		gid, err2 := strconv.ParseInt(ugids[name][0], 10, 64)
		if err1 != nil || err2 != nil {
			return accountBook{}
		}
		// Negative identifiers such as nobody's -2 wrap as the kernel stores them.
		book.users = append(book.users, bookUser{name: name, uid: uint32(uid), gid: uint32(gid)})
	}
	for name, values := range gids {
		if len(values) != 1 {
			return accountBook{}
		}
		gid, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil {
			return accountBook{}
		}
		book.groups = append(book.groups, bookGroup{name: name, gid: uint32(gid), members: members[name]})
	}
	return book
}
