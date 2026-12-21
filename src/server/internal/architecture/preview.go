package architecture

import (
	"path"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Bound the watch payload independently of the machine. A poll without a
// preview (including after a client restart) keeps the last good sample.
func (j *jobRow) keepPreview(status *link.ArchitectureScanStatus) {
	p := status.Preview
	if status.JobId != j.id || len(p.GetFiles()) == 0 || len(p.Files) > 12 || proto.Size(p) > 8192 {
		return
	}
	for _, f := range p.Files {
		if f.GetPath() == "" || len(f.Path) > 256 || len(f.Imports) > 2 {
			return
		}
		for _, name := range f.Imports {
			if name == "" || len(name) > 160 {
				return
			}
		}
	}
	if raw, err := proto.Marshal(p); err == nil {
		j.preview = raw
	}
}

// Count the scan's declared packages across every area. Lockfiles distinguish
// package managers that share a manifest format.
func scanInventory(scan *link.ArchitectureScan) (uint32, []string) {
	ecosystems := map[string]string{"go": "Go", "python": "Python", "rust": "Cargo", "jvm": "JVM", ".net": ".NET", "dotnet": ".NET", "ruby": "Ruby", "php": "Composer", "npm": "Node.js"}
	manifests := map[string]string{
		"go.mod": "Go", "package.json": "Node.js", "package-lock.json": "npm", "pnpm-lock.yaml": "pnpm", "yarn.lock": "Yarn", "bun.lock": "Bun", "bun.lockb": "Bun",
		"cargo.toml": "Cargo", "pyproject.toml": "Python", "uv.lock": "uv", "poetry.lock": "Poetry", "pom.xml": "Maven", "build.gradle": "Gradle", "build.gradle.kts": "Gradle",
		"dockerfile": "Docker", "compose.yaml": "Docker Compose", "compose.yml": "Docker Compose", "docker-compose.yml": "Docker Compose", "docker-compose.yaml": "Docker Compose",
	}
	tools := map[string]bool{}
	for _, pkg := range scan.GetPackages() {
		tools[ecosystems[pkg.Ecosystem]] = true
	}
	for _, file := range scan.GetFiles() {
		tools[manifests[strings.ToLower(path.Base(file.Path))]] = true
	}
	var names []string
	for name := range tools {
		if name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return uint32(len(scan.GetPackages())), names
}
