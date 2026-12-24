package agents

import (
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

// A census proves that a group is gone only when /proc shows every process. A /proc mounted with
// hidepid hides the processes of other accounts, so a member that runs under another account can
// survive the group's SIGKILL and be missing from the census (issue 1826). The census then refuses
// to answer, and the teardown stays unproved.
func TestGuardCensusRefusesHiddenProcesses(t *testing.T) {
	// Serial. This case changes the shared guardProcMounts setting.
	mounts := guardProcMounts
	t.Cleanup(func() { guardProcMounts = mounts })
	exempt := strconv.Itoa(unix.Getegid())
	const root = "25 1 0:24 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n"
	proc := func(options string) string {
		return "531 25 0:72 / /proc rw,nosuid,nodev,noexec,relatime shared:400 - proc proc " + options + "\n"
	}
	for _, c := range []struct {
		name, mountinfo string
		complete        bool
	}{
		{"a /proc that shows every process", root + proc("rw"), true},
		{"hidepid off", root + proc("rw,hidepid=0"), true},
		{"hidepid off by name", root + proc("rw,hidepid=off"), true},
		{"hidepid invisible", root + proc("rw,hidepid=invisible"), false},
		{"hidepid 2", root + proc("rw,hidepid=2"), false},
		{"hidepid noaccess", root + proc("rw,hidepid=noaccess"), false},
		{"hidepid ptraceable", root + proc("rw,hidepid=ptraceable"), false},
		{"hidepid with a group of this process exempt", root + proc("rw,hidepid=invisible,gid="+exempt), true},
		{"hidepid with another group exempt", root + proc("rw,hidepid=invisible,gid=4294967294"), false},
		{"a hiding /proc mounted over a showing one", root + proc("rw") + proc("rw,hidepid=2"), false},
		{"a showing /proc mounted over a hiding one", root + proc("rw,hidepid=2") + proc("rw"), true},
		{"no /proc in the mounts", root, false},
		{"a /proc that is not the proc file system", root + "531 25 0:72 / /proc rw shared:400 - tmpfs tmpfs rw\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Serial. The parent changes shared process state.
			guardProcMounts = func() ([]byte, error) { return []byte(c.mountinfo), nil }
			members, err := nativeGuardCensus(unix.Getpgrp())
			switch {
			case c.complete && (err != nil || len(members) == 0):
				t.Fatal("the census did not list this test's own group")
			case !c.complete && err == nil:
				t.Fatal("the census answered although /proc may hide a member")
			}
		})
	}
}
