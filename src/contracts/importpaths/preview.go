package importpaths

import (
	"path"
	"strings"
)

// PreviewFrame describes the folders mounted beneath a preview's frame key.
// The runner checks the same paths that the server makes available.
type PreviewFrame struct {
	Folder string
	Root   string
	Mount  string
}

func FrameFor(entry string) PreviewFrame {
	dir := path.Dir(entry)
	parent := path.Dir(dir)
	switch {
	case dir == "design/mockups/screens" || dir == "design/mockups/components":
		return PreviewFrame{dir, ".", dir + "/"}
	case strings.HasPrefix(parent+"/", "design/screens/") || strings.HasPrefix(parent+"/", "design/mockups/"):
		return PreviewFrame{dir, parent, "screen/"}
	default:
		return PreviewFrame{dir, dir, ""}
	}
}

// Shared permits styles beside a screen folder. Bundles can also load
// scripts, pictures and fonts from their designated asset folders.
func (f PreviewFrame) Shared(name string) bool {
	switch f.Mount {
	case "":
		return false
	case "screen/":
		return strings.HasSuffix(name, ".css") && (path.Dir(name) == "." || path.Dir(name) == "assets")
	}
	if path.Dir(name) == "design/mockups" && strings.HasSuffix(name, ".css") {
		return true
	}
	if strings.Contains("/"+name, "/.") {
		return false
	}
	return strings.HasPrefix(name, "design/mockups/assets/") && bundleAsset(name) ||
		strings.HasPrefix(name, "third_party/") && bundleFont(name)
}

// Resolve returns the repository path and whether the frame serves it.
// A stylesheet loaded from the shared folder keeps that folder as its base.
func (f PreviewFrame) Resolve(from, ref string) (string, bool) {
	name := strings.TrimPrefix(path.Clean(ref), "/")
	if !path.IsAbs(ref) {
		base := strings.TrimPrefix(from, f.Root+"/")
		if local, ok := strings.CutPrefix(from, f.Folder+"/"); ok {
			base = f.Mount + local
		}
		name = path.Join(path.Dir(base), ref)
		if name == ".." || strings.HasPrefix(name, "../") {
			return path.Join(path.Dir(from), ref), false
		}
	}
	if local, ok := strings.CutPrefix(name, f.Mount); ok {
		return path.Join(f.Folder, local), true
	}
	return path.Join(f.Root, name), f.Shared(name)
}

func bundleFont(name string) bool {
	switch path.Ext(name) {
	case ".woff", ".woff2", ".ttf", ".otf":
		return true
	}
	return false
}

func bundleAsset(name string) bool {
	switch path.Ext(name) {
	case ".js", ".mjs", ".css", ".png", ".jpeg", ".jpg", ".svg", ".webp", ".avif", ".gif", ".ico":
		return true
	}
	return bundleFont(name)
}
