package langs

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// npmResolver resolves the imports of TypeScript and JavaScript: relative paths, the packages of
// the repository's workspaces, the path aliases of tsconfig files, and packages of the registry.
type npmResolver struct {
	cache repoCache[npmState]
}

type npmPackage struct {
	folder, manifest, name      string
	private, member             bool
	main, module, types, source string
	exports, imports            any
	bin                         map[string]string
	scripts                     map[string]string
	deps                        map[string]bool
	workspaces                  []string
}

type tsAlias struct {
	prefix, suffix string
	star           bool
	// targets are paths of the repository, with "*" where the matched part goes.
	targets []string
}

type tsConfig struct {
	aliases []tsAlias
	// base is the folder that a bare import is tried against. It is set only when hasBase is true.
	base    string
	hasBase bool
}

type npmState struct {
	packages map[string]*npmPackage
	byName   map[string][]*npmPackage
	configs  map[string]*tsConfig
	facts    []architecture.PackageFact
}

// scriptExtensions are tried, in order, for an import that names no extension.
var scriptExtensions = []string{".ts", ".tsx", ".d.ts", ".js", ".jsx", ".mts", ".mjs", ".cts", ".cjs", ".json", ".vue", ".svelte"}

// extensionSwaps maps the extension that an import writes to the extensions of the source file.
var extensionSwaps = map[string][]string{
	".js":  {".ts", ".tsx", ".jsx", ".d.ts"},
	".jsx": {".tsx"},
	".mjs": {".mts", ".d.mts"},
	".cjs": {".cts", ".d.cts"},
}

// nodeBuiltins are the modules of Node.js itself.
var nodeBuiltins = map[string]bool{}

func init() {
	for _, name := range strings.Fields(`assert async_hooks buffer child_process cluster console constants crypto dgram
		diagnostics_channel dns domain events fs http http2 https inspector module net os path perf_hooks process
		punycode querystring readline repl stream string_decoder sys timers tls trace_events tty url util v8 vm wasi
		worker_threads zlib test sqlite sea`) {
		nodeBuiltins[name] = true
	}
}

// stripJSONComments removes comments and trailing commas, which tsconfig files may hold.
func stripJSONComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case c == '"':
			start := i
			for i++; i < len(data) && data[i] != '"'; i++ {
				if data[i] == '\\' {
					i++
				}
			}
			if i >= len(data) {
				i = len(data) - 1
			}
			out = append(out, data[start:i+1]...)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			out = append(out, '\n')
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
				i++
			}
			i++
		case c == ',':
			j := i + 1
			for j < len(data) && isSpace(data[j]) {
				j++
			}
			if j < len(data) && (data[j] == '}' || data[j] == ']') {
				continue
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}

func parseJSON(data []byte) map[string]any {
	if len(data) == 0 {
		return nil
	}
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	var out map[string]any
	if json.Unmarshal(data, &out) == nil {
		return out
	}
	if json.Unmarshal(stripJSONComments(data), &out) == nil {
		return out
	}
	return nil
}

func jsonText(value any) string {
	s, _ := value.(string)
	return s
}

func textMap(value any) map[string]string {
	object, _ := value.(map[string]any)
	if len(object) == 0 {
		return nil
	}
	out := map[string]string{}
	for key, entry := range object {
		if s, ok := entry.(string); ok {
			out[key] = s
		}
	}
	return out
}

func textList(value any) []string {
	list, _ := value.([]any)
	var out []string
	for _, entry := range list {
		if s, ok := entry.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// NodePackage holds the declarations shared by Architecture and preview discovery.
type NodePackage struct {
	Name, Manager string
	Scripts       map[string]string
	Dependencies  map[string]bool
}

func ReadNodePackage(data []byte) NodePackage {
	return nodePackage(parseJSON(data))
}

func nodePackage(object map[string]any) NodePackage {
	pkg := NodePackage{Name: jsonText(object["name"]), Manager: jsonText(object["packageManager"]), Scripts: textMap(object["scripts"]), Dependencies: map[string]bool{}}
	for _, field := range []string{"dependencies", "devDependencies", "peerDependencies", "optionalDependencies"} {
		if deps, ok := object[field].(map[string]any); ok {
			for name := range deps {
				pkg.Dependencies[name] = true
			}
		}
	}
	return pkg
}

// Prepare reads the manifests and the tsconfig files of the repository.
func (r *npmResolver) Prepare(repo architecture.Repository) []architecture.PackageFact {
	state := r.build(repo)
	r.cache.put(repo, state)
	return state.facts
}

func (r *npmResolver) state(repo architecture.Repository) *npmState {
	if state := r.cache.get(repo); state != nil {
		return state
	}
	state := r.build(repo)
	r.cache.put(repo, state)
	return state
}

func (r *npmResolver) build(repo architecture.Repository) (state *npmState) {
	state = &npmState{packages: map[string]*npmPackage{}, byName: map[string][]*npmPackage{}, configs: map[string]*tsConfig{}}
	defer func() { _ = recover() }()
	var manifests, configs, pnpm []string
	for _, file := range repo.Files() {
		base := file[strings.LastIndexByte(file, '/')+1:]
		if strings.Contains("/"+file, "/node_modules/") {
			continue
		}
		switch {
		case base == "package.json":
			manifests = append(manifests, file)
		case base == "pnpm-workspace.yaml":
			pnpm = append(pnpm, file)
		case base == "jsconfig.json" || strings.HasPrefix(base, "tsconfig") && strings.HasSuffix(base, ".json"):
			configs = append(configs, file)
		}
	}
	if len(manifests) > 5000 {
		manifests = manifests[:5000]
	}
	for _, file := range manifests {
		object := parseJSON(repo.ReadSmall(file))
		if object == nil {
			continue
		}
		node := nodePackage(object)
		pkg := &npmPackage{
			folder: dirOf(file), manifest: file, name: node.Name, main: jsonText(object["main"]),
			module: jsonText(object["module"]), types: jsonText(object["types"]), source: jsonText(object["source"]),
			exports: object["exports"], imports: object["imports"], scripts: node.Scripts, deps: node.Dependencies,
		}
		pkg.private, _ = object["private"].(bool)
		if pkg.types == "" {
			pkg.types = jsonText(object["typings"])
		}
		switch bin := object["bin"].(type) {
		case string:
			name := pkg.name
			if i := strings.LastIndexByte(name, '/'); i >= 0 {
				name = name[i+1:]
			}
			pkg.bin = map[string]string{name: bin}
		case map[string]any:
			pkg.bin = textMap(bin)
		}
		switch workspaces := object["workspaces"].(type) {
		case []any:
			pkg.workspaces = textList(workspaces)
		case map[string]any:
			pkg.workspaces = textList(workspaces["packages"])
		}
		state.packages[pkg.folder] = pkg
	}
	for _, file := range pnpm {
		if root := state.packages[dirOf(file)]; root != nil {
			root.workspaces = append(root.workspaces, pnpmPackages(repo.ReadSmall(file))...)
		} else if patterns := pnpmPackages(repo.ReadSmall(file)); len(patterns) > 0 {
			state.packages[dirOf(file)] = &npmPackage{folder: dirOf(file), workspaces: patterns}
		}
	}
	folders := make([]string, 0, len(state.packages))
	for folder := range state.packages {
		folders = append(folders, folder)
	}
	sort.Strings(folders)
	for _, folder := range folders {
		root := state.packages[folder]
		if len(root.workspaces) == 0 {
			continue
		}
		for _, other := range folders {
			if other == folder || !within(other, folder) {
				continue
			}
			relative := other
			if folder != "" {
				relative = other[len(folder)+1:]
			}
			if workspaceMember(root.workspaces, relative) {
				state.packages[other].member = true
			}
		}
	}
	for _, folder := range folders {
		pkg := state.packages[folder]
		if pkg.manifest == "" {
			continue
		}
		if pkg.name != "" {
			state.byName[pkg.name] = append(state.byName[pkg.name], pkg)
		}
	}
	r.readConfigs(repo, state, configs)
	for _, folder := range folders {
		pkg := state.packages[folder]
		if pkg.manifest == "" {
			continue
		}
		name := pkg.name
		if name == "" {
			name = path.Base(folder)
			if folder == "" {
				name = "root"
			}
		}
		state.facts = append(state.facts, architecture.PackageFact{
			Folder: folder, Name: name, Ecosystem: "npm", Manifest: pkg.manifest,
			WorkspaceMember: pkg.member, Entries: r.entries(repo, pkg, name),
		})
	}
	return state
}

// pnpmPackages reads the list under "packages:" of a pnpm-workspace.yaml file.
func pnpmPackages(data []byte) []string {
	var out []string
	inside := false
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, " #"); i >= 0 {
			line = line[:i]
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(trimmed, "-") {
			inside = strings.HasPrefix(trimmed, "packages:")
			continue
		}
		if inside && strings.HasPrefix(trimmed, "-") {
			item := strings.Trim(strings.TrimSpace(trimmed[1:]), `"'`)
			if item != "" && len(out) < 200 {
				out = append(out, item)
			}
		}
	}
	return out
}

// workspaceMember reports whether a folder matches the patterns of a workspace.
func workspaceMember(patterns []string, folder string) bool {
	member := false
	for _, pattern := range patterns {
		negative := strings.HasPrefix(pattern, "!")
		pattern = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(pattern, "!"), "./"), "/")
		if globMatch(strings.Split(pattern, "/"), strings.Split(folder, "/")) {
			member = !negative
		}
	}
	return member
}

// globMatch matches the segments of a path against a pattern with "*" and "**".
func globMatch(pattern, segments []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			if len(pattern) == 1 {
				return true
			}
			for skip := 0; skip <= len(segments) && skip < 12; skip++ {
				if globMatch(pattern[1:], segments[skip:]) {
					return true
				}
			}
			return false
		}
		if len(segments) == 0 {
			return false
		}
		if ok, err := path.Match(pattern[0], segments[0]); err != nil || !ok {
			return false
		}
		pattern, segments = pattern[1:], segments[1:]
	}
	return len(segments) == 0
}

// readConfigs reads the path aliases of the tsconfig files. The aliases of every tsconfig file of
// one folder apply to the files under that folder.
func (r *npmResolver) readConfigs(repo architecture.Repository, state *npmState, files []string) {
	if len(files) > 2000 {
		files = files[:2000]
	}
	parsed := map[string]map[string]any{}
	for _, file := range files {
		if object := parseJSON(repo.ReadSmall(file)); object != nil {
			parsed[file] = object
		}
	}
	var resolve func(file string, depth int) *tsConfig
	resolve = func(file string, depth int) *tsConfig {
		object := parsed[file]
		config := &tsConfig{}
		if object == nil || depth > 5 {
			return config
		}
		folder := dirOf(file)
		options, _ := object["compilerOptions"].(map[string]any)
		pathsBase := folder
		if base, ok := options["baseUrl"].(string); ok {
			if joined := cleanPath(folder, base); joined != "\x00" {
				config.base, config.hasBase = joined, true
				pathsBase = joined
			}
		}
		if paths, ok := options["paths"].(map[string]any); ok {
			for pattern, value := range paths {
				alias := tsAlias{prefix: pattern}
				if star := strings.IndexByte(pattern, '*'); star >= 0 {
					alias.prefix, alias.suffix, alias.star = pattern[:star], pattern[star+1:], true
				}
				for _, target := range textList(value) {
					if joined := cleanPath(pathsBase, target); joined != "\x00" {
						alias.targets = append(alias.targets, joined)
					}
				}
				if len(alias.targets) > 0 {
					config.aliases = append(config.aliases, alias)
				}
			}
		}
		var parents []string
		switch extends := object["extends"].(type) {
		case string:
			parents = []string{extends}
		case []any:
			parents = textList(extends)
		}
		for _, parent := range parents {
			if !strings.HasPrefix(parent, ".") {
				continue
			}
			target := cleanPath(folder, parent)
			if _, ok := parsed[target]; !ok {
				target += ".json"
			}
			inherited := resolve(target, depth+1)
			if len(config.aliases) == 0 {
				config.aliases = inherited.aliases
			}
			if !config.hasBase && inherited.hasBase {
				config.base, config.hasBase = inherited.base, true
			}
		}
		return config
	}
	sort.Strings(files)
	for _, file := range files {
		if parsed[file] == nil {
			continue
		}
		folder := dirOf(file)
		config := resolve(file, 0)
		merged := state.configs[folder]
		if merged == nil {
			merged = &tsConfig{}
			state.configs[folder] = merged
		}
		base := file[strings.LastIndexByte(file, '/')+1:]
		main := base == "tsconfig.json" || base == "jsconfig.json"
		if main {
			merged.aliases = append(append([]tsAlias{}, config.aliases...), merged.aliases...)
		} else {
			merged.aliases = append(merged.aliases, config.aliases...)
		}
		if config.hasBase && (main || !merged.hasBase) {
			merged.base, merged.hasBase = config.base, true
		}
	}
	for _, config := range state.configs {
		sort.SliceStable(config.aliases, func(a, b int) bool {
			if len(config.aliases[a].prefix) != len(config.aliases[b].prefix) {
				return len(config.aliases[a].prefix) > len(config.aliases[b].prefix)
			}
			return config.aliases[a].prefix < config.aliases[b].prefix
		})
	}
}

// websitePackages are packages whose presence says that a manifest builds a website.
var websitePackages = []string{
	"vite", "next", "react-scripts", "@sveltejs/kit", "nuxt", "astro", "gatsby", "@remix-run/dev",
	"@angular/core", "@vue/cli-service", "parcel", "@react-router/dev", "@tanstack/react-start",
}

var websiteStarts = []string{
	"src/main.tsx", "src/main.ts", "src/main.jsx", "src/main.js", "src/index.tsx", "src/index.ts",
	"src/index.jsx", "src/index.js", "app/layout.tsx", "src/app/layout.tsx", "app/root.tsx", "pages/_app.tsx",
	"pages/index.tsx", "src/pages/index.tsx", "src/routes/+layout.svelte", "src/routes/+page.svelte", "src/app.html",
	"app.vue", "index.html", "public/index.html",
}

// pageScripts finds the scripts that a page loads from its own website.
var pageScripts = regexp.MustCompile(`(?i)<script\b[^>]{0,400}?\bsrc\s*=\s*["']([^"'<>\s]{1,300})["']`)

// pageScript returns the first tracked script that the page of a website loads.
func (r *npmResolver) pageScript(repo architecture.Repository, folder string) string {
	for _, page := range []string{"index.html", "public/index.html"} {
		name := cleanPath(folder, page)
		if !repo.Has(name) {
			continue
		}
		for _, match := range pageScripts.FindAllSubmatch(repo.ReadSmall(name), 20) {
			source := string(match[1])
			if strings.Contains(source, "://") || strings.HasPrefix(source, "//") {
				continue
			}
			base := dirOf(name)
			if strings.HasPrefix(source, "/") {
				base = folder
			}
			if target := cleanPath(base, strings.TrimPrefix(source, "/")); target != "\x00" && repo.Has(target) {
				return target
			}
		}
	}
	return ""
}

// entries returns the programs that a manifest declares.
func (r *npmResolver) entries(repo architecture.Repository, pkg *npmPackage, name string) []architecture.PackageEntry {
	var out []architecture.PackageEntry
	seen := map[string]bool{}
	add := func(file, label, kind string) {
		if file == "" || seen[file] || len(out) >= 12 {
			return
		}
		seen[file] = true
		out = append(out, architecture.PackageEntry{Path: file, Name: label, Kind: kind})
	}
	bins := make([]string, 0, len(pkg.bin))
	for bin := range pkg.bin {
		bins = append(bins, bin)
	}
	sort.Strings(bins)
	for _, bin := range bins {
		add(r.sourceFile(repo, cleanPath(pkg.folder, pkg.bin[bin])), bin, "command")
	}
	website := ""
	for _, dep := range websitePackages {
		if pkg.deps[dep] {
			website = dep
			break
		}
	}
	if website == "vite" {
		// A package that only tests with Vite's tools has no page to serve.
		found := repo.Has(cleanPath(pkg.folder, "index.html"))
		for _, config := range []string{"vite.config.ts", "vite.config.js", "vite.config.mts", "vite.config.mjs"} {
			found = found || repo.Has(cleanPath(pkg.folder, config))
		}
		if !found {
			website = ""
		}
	}
	if website != "" {
		start := r.pageScript(repo, pkg.folder)
		for _, candidate := range websiteStarts {
			if start != "" {
				break
			}
			if file := cleanPath(pkg.folder, candidate); repo.Has(file) {
				start = file
			}
		}
		if start == "" {
			start = pkg.manifest
		}
		add(start, name, "website")
	}
	if pkg.deps["electron"] && pkg.main != "" {
		add(r.sourceFile(repo, cleanPath(pkg.folder, pkg.main)), name, "desktop")
	}
	for _, script := range []string{"start", "serve", "server", "dev"} {
		file := scriptTarget(repo, pkg.folder, pkg.scripts[script])
		if file == "" {
			continue
		}
		server := script != "dev"
		if facts := repo.Facts(file); facts != nil {
			for _, entry := range facts.Entries {
				if entry.Kind == "server" {
					server = true
				}
			}
		}
		if server {
			add(file, name, "server")
		}
	}
	if len(out) == 0 {
		if files := r.packageFiles(repo, pkg, "."); len(files) > 0 {
			add(files[0], name, "library")
		}
	}
	return out
}

// scriptTarget returns the file that a script of a manifest runs with Node.js or a similar program.
func scriptTarget(repo architecture.Repository, folder, command string) string {
	if command == "" || len(command) > 2000 {
		return ""
	}
	fields := strings.Fields(command)
	runner := false
	for at := 0; at < len(fields); at++ {
		field := fields[at]
		switch {
		case field == "&&" || field == "||" || field == ";" || field == "|":
			runner = false
		case !runner:
			switch field {
			case "node", "tsx", "ts-node", "ts-node-dev", "nodemon", "bun", "deno", "babel-node", "ts-node-esm":
				runner = true
			}
		case field == "run" || field == "watch":
		case field == "-r" || field == "--require" || field == "--loader" || field == "--import" || field == "-e" || field == "--env-file" || field == "--watch-path":
			at++
		case strings.HasPrefix(field, "-"):
		default:
			file := cleanPath(folder, strings.Trim(field, `"'`))
			if repo.Has(file) {
				return file
			}
			runner = false
		}
	}
	return ""
}

// Resolve says where one import leads.
func (r *npmResolver) Resolve(repo architecture.Repository, file string, imp architecture.Import) (out architecture.Resolution) {
	defer func() {
		if recover() != nil {
			out = architecture.Resolution{}
		}
	}()
	state := r.state(repo)
	spec := imp.Spec
	if i := strings.LastIndexByte(spec, '!'); i >= 0 {
		spec = spec[i+1:]
	}
	if i := strings.IndexAny(spec, "?#"); i > 0 {
		spec = spec[:i]
	}
	if spec == "" || len(spec) > 400 {
		return architecture.Resolution{}
	}
	found := func(files ...string) architecture.Resolution {
		return architecture.Resolution{Files: r.withTypes(repo, files)}
	}
	folder := dirOf(file)
	pkg := r.packageOf(state, file)
	switch {
	case spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../"):
		if target := r.file(repo, cleanPath(folder, spec)); target != "" {
			return found(target)
		}
		return architecture.Resolution{Unresolved: true}
	case strings.HasPrefix(spec, "/"):
		roots := []string{""}
		if pkg != nil && pkg.folder != "" {
			roots = []string{pkg.folder, cleanPath(pkg.folder, "public"), ""}
		}
		for _, root := range roots {
			if target := r.file(repo, cleanPath(root, spec[1:])); target != "" {
				return found(target)
			}
		}
		return architecture.Resolution{Unresolved: true}
	case strings.HasPrefix(spec, "node:"):
		return architecture.Resolution{External: "node:" + firstSegment(spec[5:])}
	case strings.HasPrefix(spec, "npm:"):
		return architecture.Resolution{External: "npm:" + packageName(strings.TrimPrefix(spec, "npm:"))}
	case strings.Contains(spec, "://"):
		if host := architecture.ExternalHost(urlHead(spec)); host != "" {
			return architecture.Resolution{External: "url:" + host}
		}
		return architecture.Resolution{}
	case strings.HasPrefix(spec, "#"):
		if pkg != nil {
			for _, target := range exportTargets(pkg.imports, spec, true) {
				if resolved := r.sourceFile(repo, cleanPath(pkg.folder, target)); resolved != "" {
					return found(resolved)
				}
			}
		}
		return architecture.Resolution{Unresolved: true}
	}
	aliased := false
	for at := folder; ; at = dirOf(at) {
		if config := state.configs[at]; config != nil {
			for _, alias := range config.aliases {
				var middle string
				switch {
				case !alias.star:
					if spec != alias.prefix {
						continue
					}
				case len(spec) >= len(alias.prefix)+len(alias.suffix) && strings.HasPrefix(spec, alias.prefix) && strings.HasSuffix(spec, alias.suffix):
					middle = spec[len(alias.prefix) : len(spec)-len(alias.suffix)]
				default:
					continue
				}
				for _, target := range alias.targets {
					if resolved := r.file(repo, strings.Replace(target, "*", middle, 1)); resolved != "" {
						return found(resolved)
					}
				}
				if alias.prefix != "" {
					aliased = true
				}
			}
		}
		if at == "" {
			break
		}
	}
	name := packageName(spec)
	if candidates := state.byName[name]; len(candidates) > 0 {
		target := nearestPackage(candidates, file)
		if files := r.packageFiles(repo, target, "."+spec[len(name):]); len(files) > 0 {
			return found(files...)
		}
		return architecture.Resolution{Unresolved: true}
	}
	if strings.HasPrefix(spec, "@/") || strings.HasPrefix(spec, "~/") {
		root := ""
		if pkg != nil {
			root = pkg.folder
		}
		for _, base := range []string{cleanPath(root, "src"), root, cleanPath(root, "app")} {
			if resolved := r.file(repo, cleanPath(base, spec[2:])); resolved != "" {
				return found(resolved)
			}
		}
		return architecture.Resolution{Unresolved: true}
	}
	for at := folder; ; at = dirOf(at) {
		if config := state.configs[at]; config != nil && config.hasBase {
			if resolved := r.file(repo, cleanPath(config.base, spec)); resolved != "" {
				return found(resolved)
			}
		}
		if at == "" {
			break
		}
	}
	if aliased {
		return architecture.Resolution{Unresolved: true}
	}
	first := firstSegment(spec)
	if nodeBuiltins[first] && (pkg == nil || !pkg.deps[first]) {
		return architecture.Resolution{External: "node:" + first}
	}
	if colon := strings.IndexByte(spec, ':'); colon > 0 && !strings.HasPrefix(spec, "@") {
		return architecture.Resolution{External: spec}
	}
	return architecture.Resolution{External: "npm:" + name}
}

func firstSegment(spec string) string {
	if i := strings.IndexByte(spec, '/'); i >= 0 {
		return spec[:i]
	}
	return spec
}

// packageName returns the name of the package of a bare import. A name with a scope keeps its scope.
func packageName(spec string) string {
	parts := strings.SplitN(spec, "/", 3)
	name := parts[0]
	if strings.HasPrefix(spec, "@") && len(parts) > 1 {
		name = parts[0] + "/" + parts[1]
	}
	if at := strings.LastIndexByte(name, '@'); at > 0 {
		name = name[:at]
	}
	return name
}

// packageOf returns the nearest package above a file.
func (r *npmResolver) packageOf(state *npmState, file string) *npmPackage {
	for at := dirOf(file); ; at = dirOf(at) {
		if pkg := state.packages[at]; pkg != nil && pkg.manifest != "" {
			return pkg
		}
		if at == "" {
			return nil
		}
	}
}

// nearestPackage picks, among packages of one name, the one that shares the longest path with a file.
func nearestPackage(candidates []*npmPackage, file string) *npmPackage {
	best, bestScore := candidates[0], -1
	for _, candidate := range candidates {
		score := 0
		for score < len(candidate.folder) && score < len(file) && candidate.folder[score] == file[score] {
			score++
		}
		if candidate.member {
			score += 1 << 20
		}
		if score > bestScore {
			best, bestScore = candidate, score
		}
	}
	return best
}

// file resolves a path without a known extension to a tracked file, or to nothing.
func (r *npmResolver) file(repo architecture.Repository, base string) string {
	if base == "\x00" {
		return ""
	}
	if base == "" {
		for _, extension := range scriptExtensions {
			if repo.Has("index" + extension) {
				return "index" + extension
			}
		}
		return ""
	}
	if repo.Has(base) {
		return base
	}
	extension := path.Ext(base)
	if swaps := extensionSwaps[extension]; swaps != nil {
		stem := base[:len(base)-len(extension)]
		for _, swap := range swaps {
			if repo.Has(stem + swap) {
				return stem + swap
			}
		}
	}
	for _, extension := range scriptExtensions {
		if repo.Has(base + extension) {
			return base + extension
		}
	}
	for _, extension := range scriptExtensions {
		if repo.Has(base + "/index" + extension) {
			return base + "/index" + extension
		}
	}
	return ""
}

// buildFolders are folders that hold the output of a build. The source of a file in one of them
// lies in "src" or beside the folder.
var buildFolders = map[string]bool{"dist": true, "build": true, "lib": true, "out": true, "esm": true, "cjs": true, "es": true}

// sourceFile resolves a path that a manifest names. A manifest often names a file that a build
// writes, which Git does not track, so the source of that file is looked for.
func (r *npmResolver) sourceFile(repo architecture.Repository, target string) string {
	if target == "\x00" || target == "" {
		return ""
	}
	if resolved := r.file(repo, target); resolved != "" {
		return resolved
	}
	stem := target
	for _, extension := range []string{".d.ts", ".d.mts", ".d.cts", ".js", ".mjs", ".cjs", ".jsx"} {
		if strings.HasSuffix(stem, extension) {
			stem = strings.TrimSuffix(stem, extension)
			break
		}
	}
	if resolved := r.file(repo, stem); resolved != "" {
		return resolved
	}
	segments := strings.Split(stem, "/")
	for at, segment := range segments {
		if !buildFolders[segment] || at == len(segments)-1 {
			continue
		}
		source := append(append(append([]string{}, segments[:at]...), "src"), segments[at+1:]...)
		if resolved := r.file(repo, strings.Join(source, "/")); resolved != "" {
			return resolved
		}
		beside := append(append([]string{}, segments[:at]...), segments[at+1:]...)
		if resolved := r.file(repo, strings.Join(beside, "/")); resolved != "" {
			return resolved
		}
	}
	return ""
}

// withTypes adds the declaration file that stands beside a file of JavaScript. The names of types
// are defined there.
func (r *npmResolver) withTypes(repo architecture.Repository, files []string) []string {
	out := files
	for _, file := range files {
		for extension, declaration := range map[string]string{".js": ".d.ts", ".mjs": ".d.mts", ".cjs": ".d.cts"} {
			if strings.HasSuffix(file, extension) {
				if beside := strings.TrimSuffix(file, extension) + declaration; repo.Has(beside) {
					out = append(out, beside)
				}
			}
		}
	}
	return out
}

// conditionOrder is the order in which the conditions of an exports map are tried.
var conditionOrder = []string{"source", "import", "default", "module", "browser", "node", "require", "development", "production", "types"}

// conditionTargets returns the paths that a value of an exports map names.
func conditionTargets(value any, depth int) []string {
	switch value := value.(type) {
	case string:
		return []string{value}
	case []any:
		// Node takes the first entry that it can load. Every entry is a candidate here, because the
		// first may name a build output that is not tracked.
		if depth > 6 {
			return nil
		}
		var out []string
		for _, entry := range value {
			if len(out) < 16 {
				out = append(out, conditionTargets(entry, depth+1)...)
			}
		}
		return out
	case map[string]any:
		if depth > 6 {
			return nil
		}
		var out []string
		for _, condition := range conditionOrder {
			if entry, ok := value[condition]; ok {
				out = append(out, conditionTargets(entry, depth+1)...)
			}
		}
		if len(out) > 0 {
			return out
		}
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if targets := conditionTargets(value[key], depth+1); len(targets) > 0 {
				return targets
			}
		}
	}
	return nil
}

// exportTargets returns the paths that an exports map, or an imports map, gives for a subpath.
func exportTargets(exports any, subpath string, imports bool) []string {
	object, isMap := exports.(map[string]any)
	subpaths := imports
	if isMap && !imports {
		for key := range object {
			if strings.HasPrefix(key, ".") {
				subpaths = true
				break
			}
		}
	}
	if !subpaths {
		if subpath == "." {
			return conditionTargets(exports, 0)
		}
		return nil
	}
	if !isMap {
		return nil
	}
	if value, ok := object[subpath]; ok {
		return conditionTargets(value, 0)
	}
	bestKey, bestMiddle := "", ""
	for key := range object {
		star := strings.IndexByte(key, '*')
		if star < 0 {
			if strings.HasSuffix(key, "/") && strings.HasPrefix(subpath, key) && len(key) > len(bestKey) {
				bestKey, bestMiddle = key, subpath[len(key):]
			}
			continue
		}
		prefix, suffix := key[:star], key[star+1:]
		if len(subpath) >= len(prefix)+len(suffix) && strings.HasPrefix(subpath, prefix) && strings.HasSuffix(subpath, suffix) &&
			(len(key) > len(bestKey) || len(key) == len(bestKey) && key < bestKey) {
			bestKey, bestMiddle = key, subpath[len(prefix):len(subpath)-len(suffix)]
		}
	}
	if bestKey == "" {
		return nil
	}
	var out []string
	for _, target := range conditionTargets(object[bestKey], 0) {
		if strings.Contains(target, "*") {
			out = append(out, strings.ReplaceAll(target, "*", bestMiddle))
		} else {
			out = append(out, target+bestMiddle)
		}
	}
	return out
}

// packageFiles returns the files of a package of the repository that a subpath names. The
// subpath starts with ".".
func (r *npmResolver) packageFiles(repo architecture.Repository, pkg *npmPackage, subpath string) []string {
	subpath = strings.TrimSuffix(subpath, "/")
	if subpath == "" {
		subpath = "."
	}
	if pkg.exports != nil {
		for _, target := range exportTargets(pkg.exports, subpath, false) {
			if resolved := r.sourceFile(repo, cleanPath(pkg.folder, target)); resolved != "" {
				return []string{resolved}
			}
		}
	}
	if subpath == "." {
		for _, field := range []string{pkg.source, pkg.module, pkg.main, pkg.types} {
			if field == "" {
				continue
			}
			if resolved := r.sourceFile(repo, cleanPath(pkg.folder, field)); resolved != "" {
				return []string{resolved}
			}
		}
		for _, candidate := range []string{"src/index", "index", "src/main", "lib/index"} {
			if resolved := r.file(repo, cleanPath(pkg.folder, candidate)); resolved != "" {
				return []string{resolved}
			}
		}
		return nil
	}
	if resolved := r.sourceFile(repo, cleanPath(pkg.folder, subpath)); resolved != "" {
		return []string{resolved}
	}
	if resolved := r.file(repo, cleanPath(pkg.folder, "src", subpath)); resolved != "" {
		return []string{resolved}
	}
	return nil
}
