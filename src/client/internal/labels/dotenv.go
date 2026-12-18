package labels

import "strings"

// PrivateEnvironmentName matches a single filename, independently of Git and owner labels.
// Only the two conventional templates are public. A suffix on a template makes it private again.
func PrivateEnvironmentName(name string) bool {
	name = strings.ToLower(name)
	return name == ".env" || strings.HasPrefix(name, ".env.") && name != ".env.example" && name != ".env.sample"
}
