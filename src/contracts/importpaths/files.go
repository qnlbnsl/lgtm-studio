package importpaths

import (
	"path"
	"strings"
)

// File returns the path of a file from the root of its repository, in the one spelling that Git uses.
// It reports false for a name that can stand for another file: one that leaves the repository or goes
// up in it, that starts elsewhere, that holds a backslash, or that begins or ends with white space.
func File(name string) (string, bool) {
	if name == "" || strings.TrimSpace(name) != name || path.IsAbs(name) || len(name) > 1 && name[1] == ':' ||
		strings.ContainsAny(name, "\\\x00") {
		return "", false
	}
	for element := range strings.SplitSeq(name, "/") {
		if element == ".." {
			return "", false
		}
	}
	name = path.Clean(name)
	return name, name != "."
}
