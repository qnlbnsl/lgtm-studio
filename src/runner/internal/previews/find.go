package previews

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture/langs"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previewpackages"
)

type product struct {
	candidate    *web.PreviewCandidate
	folder       string // Empty for the recorded site, which needs no package preparation.
	dependencies map[string]bool
}

type discovery struct {
	root         *os.Root
	files, bytes int
}

func (d *discovery) read(name string) []byte {
	if d.files <= 0 || d.bytes <= 0 || !importpaths.PreviewFolder(name) {
		return nil
	}
	d.files--
	file := filepath.FromSlash(name)
	info, err := d.root.Lstat(file)
	if err != nil || info.Size() > 256<<10 || info.Size() > int64(d.bytes) {
		return nil
	}
	data, err := devenv.ReadManifest(d.root, file)
	d.bytes -= len(data)
	if err != nil || len(data) > 256<<10 {
		return nil
	}
	return data
}

// Find reads declarations only. No package manager or configuration code runs.
func Find(ctx context.Context, dir string) []*web.PreviewCandidate {
	var result []*web.PreviewCandidate
	for _, p := range discover(ctx, dir) {
		result = append(result, p.candidate)
	}
	return result
}

func discover(ctx context.Context, dir string) []product {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		return nil
	}
	d := discovery{root: root, files: 1024, bytes: 8 << 20}
	var products []product
	if info, err := root.Lstat(".lgtm"); err == nil && info.IsDir() {
		if site := checkout.PreviewSite(d.read(".lgtm/studio.json")); site != nil {
			digest := sha256.Sum256([]byte(fmt.Sprintf("site %d %s", site.Port, site.Command)))
			products = append(products, product{candidate: &web.PreviewCandidate{
				Name: "Preview site", Command: site.Command, Port: site.Port, ScriptDigest: fmt.Sprintf("%x", digest),
			}})
		}
	}
	products = append(products, d.packages(ctx)...)
	return products[:min(len(products), 64)]
}

func (d *discovery) packages(ctx context.Context) []product {
	files := previewpackages.Files{"package.json": d.read("package.json"), "pnpm-workspace.yaml": d.read("pnpm-workspace.yaml")}
	pkg := langs.ReadNodePackage(files["package.json"])
	manager, _, _ := strings.Cut(pkg.Manager, "@")
	if manager == "" {
		for _, name := range previewpackages.NodeLocks {
			if info, err := d.root.Lstat(name); err == nil && info.Mode().IsRegular() {
				manager = lockManager(name)
				break
			}
		}
	}
	patterns := files.NodeWorkspace(".", false)
	if yaml := files["pnpm-workspace.yaml"]; len(yaml) > 0 && (manager == "" || manager == "pnpm") {
		manager = "pnpm"
		patterns = files.NodeWorkspace(".", true)
	}
	if manager == "" {
		manager = "npm"
	}
	if !slices.Contains([]string{"npm", "pnpm", "bun", "yarn"}, manager) {
		return nil
	}
	var products []product
	names := map[string]int{}
	add := func(folder string, pkg langs.NodePackage) {
		name := pkg.Name
		if name == "" {
			if folder == "." {
				name = "Website"
			} else {
				return
			}
		}
		names[name]++
		if len(name) > 64 || strings.Contains(name, "...") || !packageName.MatchString(name) || toolName.MatchString(name) || toolName.MatchString(folder) {
			return
		}
		for _, script := range []string{"dev", "start", "serve"} {
			port := d.port(folder, pkg, pkg.Scripts[script])
			if port == 0 {
				continue
			}
			command := packageCommand(manager, folder, name, script)
			// A package script can change while the displayed command stays the same.
			scripts := []string{folder, command, pkg.Scripts["pre"+script], pkg.Scripts[script], pkg.Scripts["post"+script]}
			digest := sha256.Sum256([]byte(fmt.Sprintf("%q", scripts)))
			candidate := &web.PreviewCandidate{Name: name, Command: command, Port: port, ScriptDigest: fmt.Sprintf("%x", digest)}
			products = append(products, product{candidate, folder, pkg.Dependencies})
			break
		}
	}
	add(".", pkg)
	d.workspace(ctx, patterns, add)
	products = slices.DeleteFunc(products, func(p product) bool { return names[p.candidate.Name] != 1 })
	slices.SortFunc(products, func(a, b product) int {
		return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(a.folder, b.folder))
	})
	return products
}

func lockManager(lock string) string {
	switch lock {
	case "package-lock.json":
		return "npm"
	case "pnpm-lock.yaml":
		return "pnpm"
	case "yarn.lock":
		return "yarn"
	case "bun.lock", "bun.lockb":
		return "bun"
	}
	return ""
}

// Only validated names and fixed script keys enter a shell command.
func packageCommand(manager, folder, name, script string) string {
	if folder == "." {
		if manager == "pnpm" {
			return "pnpm " + script
		}
		return manager + " run " + script
	}
	switch manager {
	case "npm":
		return "npm --workspace " + name + " run " + script
	case "yarn":
		return "yarn workspace " + name + " run " + script
	default:
		return manager + " --filter " + name + " " + script
	}
}

func (d *discovery) workspace(ctx context.Context, patterns []string, add func(string, langs.NodePackage)) {
	// Read directories in breadth-first order. Limit the directory entries too,
	// including in a checkout with millions of unrelated files or a recursive glob.
	if len(patterns) == 0 || len(patterns) > 256 {
		return
	}
	for _, pattern := range patterns {
		if len(pattern) > 512 {
			return
		}
	}
	queue := []string{"."}
	remaining := 16384
	for len(queue) > 0 && remaining > 0 && d.files > 0 && ctx.Err() == nil {
		folder := queue[0]
		queue = queue[1:]
		f, err := d.root.OpenFile(filepath.FromSlash(folder), os.O_RDONLY|platform.Nonblock, 0)
		if err != nil {
			continue
		}
		entries, _ := f.ReadDir(remaining)
		f.Close()
		remaining -= len(entries)
		slices.SortFunc(entries, func(a, b os.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
		for _, entry := range entries {
			if d.files <= 0 || d.bytes <= 0 || ctx.Err() != nil {
				return
			}
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules" {
				continue
			}
			child := path.Join(folder, entry.Name())
			if !importpaths.PreviewFolder(child) || strings.Count(child, "/") >= 12 {
				continue
			}
			if previewpackages.Matches(patterns, child) {
				add(child, langs.ReadNodePackage(d.read(path.Join(child, "package.json"))))
			}
			if below(patterns, child) {
				queue = append(queue, child)
			}
		}
	}
}

// Only descend where a workspace pattern could still match.
func below(patterns []string, folder string) bool {
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "!") {
			continue
		}
		rest := strings.TrimPrefix(pattern, "./")
		for part := range strings.SplitSeq(folder, "/") {
			var segment string
			segment, rest, _ = strings.Cut(rest, "/")
			if segment == "**" {
				return true
			}
			if match, _ := path.Match(segment, part); !match {
				rest = ""
				break
			}
		}
		if rest != "" {
			return true
		}
	}
	return false
}

func (p product) rank() int {
	name := strings.ToLower(path.Base(p.candidate.Name))
	switch name {
	case "docs", "documentation", "example", "examples", "demo", "playground", "admin":
		return 3
	case "app", "web", "website", "frontend", "client", "ui", "main", "site":
		return 0
	}
	if p.folder == "." {
		return 1
	}
	return 2
}

var (
	packageName = regexp.MustCompile(`^(@[a-zA-Z0-9_][a-zA-Z0-9._-]*/)?[a-zA-Z0-9_][a-zA-Z0-9._-]*$`)
	toolName    = regexp.MustCompile(`(?i)(^|[./_-])(tests?|e2e|stories|storybook|build|fixtures?|benchmarks?)([./_-]|$)`)
	portFlag    = regexp.MustCompile(`(?:^|\s)(?:--port[=\s]+|-p[=\s]*|PORT=)["']?([0-9]+)["']?(?:\s|$)`)
	configPort  = regexp.MustCompile(`\b(?:server|devServer)\s*:\s*\{[^{}]*?\bport\s*:\s*(\d+)\b`)
	listenPort  = regexp.MustCompile(`\.listen\(\s*(?:process\.env\.PORT\s*(?:\|\||\?\?)\s*)?(\d+)\b`)
)

func portNumber(s string) uint32 {
	n, _ := strconv.ParseUint(s, 10, 32)
	if n > 65535 {
		return 0
	}
	return uint32(n)
}

// Match the executable and its serving subcommand. A development dependency
// alone cannot distinguish a test or build command from a product.
var webServers = map[string]struct {
	port   uint32
	config string
}{
	"vite": {5173, "vite"}, "vite dev": {5173, "vite"}, "vite serve": {5173, "vite"},
	"next": {3000, ""}, "next dev": {3000, ""}, "next start": {3000, ""},
	"nuxt": {3000, "nuxt"}, "nuxt dev": {3000, "nuxt"}, "nuxt start": {3000, "nuxt"}, "nuxi dev": {3000, "nuxt"},
	"astro dev": {4321, "astro"}, "svelte-kit dev": {5173, "vite"},
	"remix dev": {3000, ""}, "remix vite:dev": {5173, "vite"}, "react-router dev": {5173, "vite"},
	"ng serve": {4200, ""}, "react-scripts start": {3000, ""}, "expo start": {8081, ""},
	"vue-cli-service serve": {8080, "vue"}, "gatsby develop": {8000, ""}, "webpack serve": {8080, "webpack"},
}

func (d *discovery) port(folder string, pkg langs.NodePackage, script string) uint32 {
	if len(script) > 2048 || strings.ContainsAny(script, ";&|\r\n") {
		return 0
	}
	args := strings.Fields(script)
	for len(args) > 0 && (args[0] == "cross-env" || args[0] == "env" || args[0] == "npx" || strings.Contains(args[0], "=")) {
		args = args[1:]
	}
	if len(args) == 0 {
		return 0
	}
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	var port uint32
	var config string
	bin := path.Base(args[0])
	switch bin {
	case "node", "tsx", "nodemon":
		if sub == "" || strings.HasPrefix(sub, "-") || !importpaths.PreviewFolder(strings.TrimPrefix(sub, "./")) || toolName.MatchString(sub) {
			return 0
		}
		source := string(d.read(path.Join(folder, sub)))
		if !strings.Contains(source, ".listen(") || !(strings.Contains(source, "createServer(") || pkg.Dependencies["express"] || pkg.Dependencies["fastify"]) {
			return 0
		}
		if match := listenPort.FindStringSubmatch(source); match != nil {
			port = portNumber(match[1])
		}
	default:
		key := bin
		if sub != "" && !strings.HasPrefix(sub, "-") {
			key += " " + sub
		}
		framework, ok := webServers[key]
		if !ok || bin == "expo" && !slices.Contains(args, "--web") {
			return 0
		}
		port, config = framework.port, framework.config
	}
	if match := portFlag.FindStringSubmatch(script); match != nil {
		return portNumber(match[1])
	}
	if config != "" {
		for _, ext := range []string{"ts", "js", "mjs", "mts", "cjs", "cts"} {
			if data := d.read(path.Join(folder, config+".config."+ext)); data != nil {
				if match := configPort.FindSubmatch(data); match != nil {
					return portNumber(string(match[1]))
				}
				break
			}
		}
	}
	return port
}

// Match the exact command the owner saw. Never substitute the new first result.
// A saved repository definition can be an arbitrary command without a package.
func foundPackages(ctx context.Context, dir string, run *link.RunPreview) ([]string, []string, error) {
	for _, p := range discover(ctx, dir) {
		if p.candidate.Command != run.Command {
			continue
		}
		if run.GetFoundScript() != "" && run.GetFoundScript() != p.candidate.ScriptDigest {
			continue
		}
		if p.folder == "" {
			if run.GetFoundScript() != "" && run.Port != p.candidate.Port {
				return nil, nil, errInputs
			}
			return nil, nil, nil
		}
		manifest := path.Join(p.folder, "package.json")
		files, err := packageInputs(dir, p.folder, "package.json")
		if err != nil {
			return nil, nil, err
		}
		if files.Has(path.Join(p.folder, "node_modules")) {
			return nil, nil, nil
		}
		if lock := files.SharedFor(manifest); lock != "" {
			if !strings.HasPrefix(run.Command, lockManager(path.Base(lock))+" ") {
				return nil, nil, errInputs
			}
			if files.Has(path.Join(path.Dir(lock), "node_modules")) && p.installedAtRoot(dir, path.Dir(lock)) {
				return nil, nil, nil
			}
			return []string{manifest}, []string{lock}, nil
		}
		for _, lock := range previewpackages.NodeLocks {
			if files.Has(path.Join(p.folder, lock)) {
				if !strings.HasPrefix(run.Command, lockManager(lock)+" ") {
					return nil, nil, errInputs
				}
				return []string{manifest}, nil, nil
			}
		}
		if len(p.dependencies) > 0 {
			return nil, nil, errInputs
		}
		return nil, nil, nil
	}
	if run.GetFoundScript() != "" {
		return nil, nil, errInputs
	}
	return nil, nil, nil
}

// npm and Yarn can install a member's packages at the workspace root.
// Running npm ci again would first remove the existing installation.
func (p product) installedAtRoot(dir, folder string) bool {
	if len(p.dependencies) == 0 || len(p.dependencies) > 512 {
		return false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	for dep := range p.dependencies {
		if !packageName.MatchString(dep) {
			return false
		}
		name := path.Join(folder, "node_modules", dep, "package.json")
		if info, err := root.Stat(filepath.FromSlash(name)); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}
