package importpaths

import (
	"path"
	"strings"
)

// File returns the path of a file from the root of its repository, in the one spelling that Git uses.
// It reports false for a name that can stand for another file: one that leaves the repository or goes
// up in it, that starts elsewhere, that holds a backslash, or that begins or ends with white space.
// A returned name gives itself again, because a stored name is checked once more before each use.
func File(name string) (string, bool) {
	if strings.ContainsAny(name, "\\\x00") {
		return "", false
	}
	for element := range strings.SplitSeq(name, "/") {
		if element == ".." {
			return "", false
		}
	}
	name = path.Clean(name)
	if name == "." || path.IsAbs(name) || strings.TrimSpace(name) != name || onDrive(name) {
		return "", false
	}
	return name, true
}

// onDrive reports a path of a Windows drive, such as C:/src. A file can be named 1:1.md or a:b.md.
func onDrive(name string) bool {
	return len(name) > 1 && name[1] == ':' && (len(name) == 2 || name[2] == '/') &&
		(name[0] >= 'a' && name[0] <= 'z' || name[0] >= 'A' && name[0] <= 'Z')
}

// PreviewFolder accepts only a canonical repository folder. The scanner's
// synthetic Root group is translated to "." before the command is sent.
func PreviewFolder(name string) bool {
	if name == "." {
		return true
	}
	if clean, ok := File(name); !ok || clean != name || len(name) > 4096 || strings.ContainsAny(name, ":\r\n\t") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// ContractSource marks a contract whose imports or generated bindings override
// the path heuristic. The graph must honor the evidence gathered by the runner.
const ContractSource = "contract_source"

// DocumentationRoot reports whether the first folder holds written documentation.
func DocumentationRoot(root string) bool {
	switch strings.ToLower(root) {
	case "doc", "docs", "documentation":
		return true
	}
	return false
}

// InDraftFolder applies the same path rule to contracts and their generated bindings.
// Below a source root, names like plans and docs can be packages.
func InDraftFolder(name string) bool {
	dir := strings.ToLower(path.Dir(name))
	root, _, _ := strings.Cut(dir, "/")
	if DocumentationRoot(root) {
		return true
	}
	switch root {
	case "plans", "planning", "draft", "drafts":
		return true
	}
	for part := range strings.SplitSeq(dir, "/") {
		switch part {
		case ".plans", ".planning", ".drafts":
			return true
		}
	}
	return false
}

// DocumentationSource identifies likely contract drafts and the assets of written specifications.
func DocumentationSource(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	if ext == ".proto" {
		return InDraftFolder(name)
	}
	root, _, _ := strings.Cut(name, "/")
	if !DocumentationRoot(root) {
		return false
	}
	dir := "/" + strings.ToLower(path.Dir(name)) + "/"
	if !strings.Contains(dir, "/spec/") && !strings.Contains(dir, "/specs/") {
		return false
	}
	switch ext {
	case ".html", ".css":
		return true
	case ".htm", ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx":
		return strings.Contains(dir, "/mockups/")
	}
	return false
}
