// Package projectfolder names the private folder of a project without a repository. The server does
// not know where a machine keeps its state, so it sends a name in place of a path. The machine
// resolves the name to a folder in its own state, and makes the folder at the first use.
package projectfolder

import (
	"regexp"
	"strings"
)

const prefix = "studio-project:"

var projectID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Name returns the name of the private folder of a project.
func Name(project string) string { return prefix + project }

// Project returns the project of a folder's name, and false for a path.
func Project(name string) (string, bool) {
	id, ok := strings.CutPrefix(name, prefix)
	return id, ok && projectID.MatchString(id)
}
