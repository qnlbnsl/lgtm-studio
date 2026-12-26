package toolpath

import (
	"context"
	"os/exec"
	"time"
)

// loadSystemAccounts reads the local directory of macOS through dscl. A listing that
// fails leaves the book incomplete, and then no group counts as private.
func loadSystemAccounts() accountBook {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var out [4]string
	for i, args := range [][]string{
		{"/Users", "UniqueID"}, {"/Users", "PrimaryGroupID"},
		{"/Groups", "PrimaryGroupID"}, {"/Groups", "GroupMembership"},
	} {
		cmd := exec.CommandContext(ctx, "/usr/bin/dscl", ".", "-list", args[0], args[1])
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
		text, err := cmd.Output()
		if err != nil {
			return accountBook{}
		}
		out[i] = string(text)
	}
	return dsclBook(out[0], out[1], out[2], out[3])
}
