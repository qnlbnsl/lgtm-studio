package projectfolder

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var starterName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
var device = regexp.MustCompile(`(?i)^(con|nul|aux|prn|com[0-9]|lpt[0-9])(\.|$)`)

// ValidStarter checks a whole portable tree, including intermediate directory
// names. A path can never be both a file and a parent.
func ValidStarter(files map[string]string) bool {
	if len(files) == 0 {
		return true
	}
	if len(files) > 24 || strings.TrimSpace(files[".gitignore"]) == "" {
		return false
	}
	names := map[string]string{}
	total := 0
	for path, content := range files {
		total += len(content)
		if total > 32768 || len(path) > 512 || strings.ContainsRune(content, 0) || !utf8.ValidString(content) {
			return false
		}
		parts := strings.Split(path, "/")
		if len(parts) > 16 {
			return false
		}
		for i, name := range parts {
			if (!starterName.MatchString(name) && !(name == ".gitignore" && i == len(parts)-1)) || strings.HasSuffix(name, ".") || device.MatchString(name) {
				return false
			}
			current := strings.Join(parts[:i+1], "/")
			key := strings.ToLower(current)
			if old := names[key]; old != "" && old != current {
				return false
			}
			if _, file := files[current]; file && i < len(parts)-1 {
				return false
			}
			names[key] = current
		}
	}
	return true
}
