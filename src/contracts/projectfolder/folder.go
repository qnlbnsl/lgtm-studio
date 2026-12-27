// Package projectfolder names the private folder of a project without a repository, or of an agent
// that gets no checkout. The server does
// not know where a machine keeps its state, so it sends a name in place of a path. The machine
// resolves the name to a folder in its own state, and makes the folder at the first use.
package projectfolder

import (
	"crypto/sha1"
	"fmt"
	"regexp"
	"strings"
)

const prefix = "studio-project:"

var projectID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// MainBranch is the branch of the private folder that the project's own branch starts from.
const MainBranch = "main"

// emptyTree is the tree of a commit without files.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// FirstCommit returns the first commit of every private folder, as Git stores it, and its name. It
// is always the same, so the server names the folder's root commit before the machine makes the
// folder.
func FirstCommit() (body []byte, name string) {
	body = []byte("tree " + emptyTree + "\nauthor LGTM Studio <studio@invalid> 0 +0000\ncommitter LGTM Studio <studio@invalid> 0 +0000\n\nStart the folder\n")
	sum := sha1.New()
	fmt.Fprintf(sum, "commit %d\x00", len(body))
	sum.Write(body)
	return body, fmt.Sprintf("%x", sum.Sum(nil))
}

// Name returns the name of the private folder of a project or an agent.
func Name(owner string) string { return prefix + owner }

// Project returns the project or the agent of a folder's name, and false for a path.
func Project(name string) (string, bool) {
	id, ok := strings.CutPrefix(name, prefix)
	return id, ok && projectID.MatchString(id)
}
