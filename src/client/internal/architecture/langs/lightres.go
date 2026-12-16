package langs

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// lightResolver resolves the imports of Rust, Java, Kotlin, C#, Ruby, PHP and Swift where the
// layout of the repository answers cheaply. An import that it cannot place inside the repository
// is a package from outside.
type lightResolver struct {
	cache repoCache[lightState]
}

type lightState struct {
	// jvmNames maps "package.Name" to the files that define the name, and jvmPackages maps a
	// package to its files.
	jvmNames    map[string][]string
	jvmPackages map[string][]string
	// namespaces maps a namespace of C# to its files. parents holds every prefix of a namespace.
	namespaces map[string][]string
	parents    map[string]bool
	// crates maps the name of a crate, with underscores, to its folder.
	crates       map[string]string
	crateFolders map[string]bool
	phpNames     map[string]string
	psr4         []phpPrefix
	swiftModules map[string][]string
	rubyRoots    []string
	facts        []architecture.PackageFact
}

type phpPrefix struct{ prefix, folder string }

// maxImportFiles is the most files that one import of a whole package lists.
const maxImportFiles = 50

var (
	cargoName  = regexp.MustCompile(`(?m)^\s*name\s*=\s*"([^"]+)"`)
	pomName    = regexp.MustCompile(`<artifactId>\s*([^<\s]+)\s*</artifactId>`)
	rubyStdlib = map[string]bool{
		"json": true, "set": true, "time": true, "date": true, "fileutils": true, "net": true, "uri": true, "yaml": true,
		"erb": true, "optparse": true, "logger": true, "securerandom": true, "digest": true, "open3": true, "pathname": true,
		"tempfile": true, "tmpdir": true, "csv": true, "socket": true, "stringio": true, "bigdecimal": true, "benchmark": true,
		"English": true, "forwardable": true, "ostruct": true, "pp": true, "shellwords": true, "singleton": true, "timeout": true,
		"zlib": true, "openssl": true, "base64": true, "open-uri": true, "io": true, "etc": true, "rbconfig": true, "strscan": true,
	}
)

func (r *lightResolver) Prepare(repo architecture.Repository) []architecture.PackageFact {
	state := r.build(repo)
	r.cache.put(repo, state)
	return state.facts
}

func (r *lightResolver) state(repo architecture.Repository) *lightState {
	if state := r.cache.get(repo); state != nil {
		return state
	}
	state := r.build(repo)
	r.cache.put(repo, state)
	return state
}

func appendCapped(list []string, file string, limit int) []string {
	if len(list) >= limit {
		return list
	}
	return append(list, file)
}

func (r *lightResolver) build(repo architecture.Repository) (state *lightState) {
	state = &lightState{
		jvmNames: map[string][]string{}, jvmPackages: map[string][]string{}, namespaces: map[string][]string{},
		parents: map[string]bool{}, crates: map[string]string{}, crateFolders: map[string]bool{},
		phpNames: map[string]string{}, swiftModules: map[string][]string{},
	}
	defer func() { _ = recover() }()
	jvmManifests := map[string]string{}
	rubyManifests := map[string]string{}
	var cargo, composer, projects []string
	for _, file := range repo.Files() {
		base := file[strings.LastIndexByte(file, '/')+1:]
		switch base {
		case "Cargo.toml":
			cargo = append(cargo, file)
			continue
		case "composer.json":
			composer = append(composer, file)
			continue
		case "pom.xml":
			jvmManifests[dirOf(file)] = file
			continue
		case "build.gradle", "build.gradle.kts":
			if _, ok := jvmManifests[dirOf(file)]; !ok {
				jvmManifests[dirOf(file)] = file
			}
			continue
		case "Gemfile":
			if _, ok := rubyManifests[dirOf(file)]; !ok {
				rubyManifests[dirOf(file)] = file
			}
			continue
		}
		switch {
		case strings.HasSuffix(base, ".gemspec"):
			rubyManifests[dirOf(file)] = file
			continue
		case strings.HasSuffix(base, ".csproj") || strings.HasSuffix(base, ".fsproj"):
			projects = append(projects, file)
			continue
		}
		switch repo.Language(file) {
		case architecture.LangJava, architecture.LangKotlin:
			facts := repo.Facts(file)
			if facts == nil || facts.Package == "" {
				continue
			}
			state.jvmPackages[facts.Package] = appendCapped(state.jvmPackages[facts.Package], file, 400)
			for _, symbol := range facts.Symbols {
				if symbol.Receiver == "" {
					key := facts.Package + "." + symbol.Name
					state.jvmNames[key] = appendCapped(state.jvmNames[key], file, 4)
				}
			}
		case architecture.LangCSharp:
			facts := repo.Facts(file)
			if facts == nil || facts.Package == "" {
				continue
			}
			state.namespaces[facts.Package] = appendCapped(state.namespaces[facts.Package], file, 400)
			for name := facts.Package; ; {
				dot := strings.LastIndexByte(name, '.')
				if dot < 0 {
					break
				}
				name = name[:dot]
				if state.parents[name] {
					break
				}
				state.parents[name] = true
			}
		case architecture.LangPHP:
			facts := repo.Facts(file)
			if facts == nil || facts.Package == "" {
				continue
			}
			for _, symbol := range facts.Symbols {
				if symbol.Receiver == "" {
					state.phpNames[facts.Package+`\`+symbol.Name] = file
				}
			}
		case architecture.LangSwift:
			if at := strings.Index("/"+file, "/Sources/"); at >= 0 {
				rest := file[at+len("Sources/"):]
				if slash := strings.IndexByte(rest, '/'); slash > 0 {
					state.swiftModules[rest[:slash]] = appendCapped(state.swiftModules[rest[:slash]], file, 400)
				}
			}
		}
	}
	workspaces := map[string]bool{}
	type crate struct{ folder, manifest, name string }
	var crates []crate
	for _, file := range cargo {
		data := string(repo.ReadSmall(file))
		folder := dirOf(file)
		if strings.Contains(data, "[workspace]") {
			workspaces[folder] = true
		}
		at := strings.Index(data, "[package]")
		if at < 0 {
			continue
		}
		section := data[at+len("[package]"):]
		if end := strings.Index(section, "\n["); end >= 0 {
			section = section[:end]
		}
		match := cargoName.FindStringSubmatch(section)
		if match == nil {
			continue
		}
		crates = append(crates, crate{folder, file, match[1]})
		state.crates[strings.ReplaceAll(match[1], "-", "_")] = folder
		state.crateFolders[folder] = true
	}
	for _, c := range crates {
		member := false
		for at := c.folder; at != ""; {
			at = dirOf(at)
			if workspaces[at] {
				member = true
				break
			}
		}
		var entries []architecture.PackageEntry
		if file := cleanPath(c.folder, "src/main.rs"); repo.Has(file) {
			entries = append(entries, architecture.PackageEntry{Path: file, Name: c.name, Kind: programKind(repo, file)})
		}
		for _, file := range repo.InFolder(cleanPath(c.folder, "src/bin")) {
			if strings.HasSuffix(file, ".rs") && len(entries) < 12 {
				entries = append(entries, architecture.PackageEntry{Path: file, Name: strings.TrimSuffix(path.Base(file), ".rs"), Kind: programKind(repo, file)})
			}
		}
		if file := cleanPath(c.folder, "src/lib.rs"); len(entries) == 0 && repo.Has(file) {
			entries = append(entries, architecture.PackageEntry{Path: file, Name: c.name, Kind: "library"})
		}
		state.facts = append(state.facts, architecture.PackageFact{Folder: c.folder, Name: c.name, Ecosystem: "rust", Manifest: c.manifest, WorkspaceMember: member, Entries: entries})
	}
	folderName := func(folder string) string {
		if folder == "" {
			return "root"
		}
		return path.Base(folder)
	}
	for _, folder := range sortedKeys(jvmManifests) {
		manifest := jvmManifests[folder]
		name := folderName(folder)
		if strings.HasSuffix(manifest, "pom.xml") {
			data := string(repo.ReadSmall(manifest))
			if end := strings.Index(data, "</parent>"); end >= 0 {
				data = data[end:]
			}
			if match := pomName.FindStringSubmatch(data); match != nil {
				name = match[1]
			}
		}
		state.facts = append(state.facts, architecture.PackageFact{Folder: folder, Name: name, Ecosystem: "jvm", Manifest: manifest})
	}
	sort.Strings(projects)
	for _, file := range projects {
		folder := dirOf(file)
		name := strings.TrimSuffix(path.Base(file), path.Ext(file))
		var entries []architecture.PackageEntry
		if start := cleanPath(folder, "Program.cs"); repo.Has(start) {
			entries = append(entries, architecture.PackageEntry{Path: start, Name: name, Kind: programKind(repo, start)})
		}
		state.facts = append(state.facts, architecture.PackageFact{Folder: folder, Name: name, Ecosystem: "dotnet", Manifest: file, Entries: entries})
	}
	for _, folder := range sortedKeys(rubyManifests) {
		manifest := rubyManifests[folder]
		name := folderName(folder)
		if strings.HasSuffix(manifest, ".gemspec") {
			name = strings.TrimSuffix(path.Base(manifest), ".gemspec")
		}
		var entries []architecture.PackageEntry
		if start := cleanPath(folder, "config.ru"); repo.Has(start) {
			entries = append(entries, architecture.PackageEntry{Path: start, Name: name, Kind: "server"})
		}
		state.rubyRoots = append(state.rubyRoots, cleanPath(folder, "lib"), folder)
		state.facts = append(state.facts, architecture.PackageFact{Folder: folder, Name: name, Ecosystem: "ruby", Manifest: manifest, Entries: entries})
	}
	sort.Strings(composer)
	for _, file := range composer {
		folder := dirOf(file)
		object := parseJSON(repo.ReadSmall(file))
		if object == nil {
			continue
		}
		name := jsonText(object["name"])
		if name == "" {
			name = folderName(folder)
		}
		for _, field := range []string{"autoload", "autoload-dev"} {
			autoload, _ := object[field].(map[string]any)
			rules, _ := autoload["psr-4"].(map[string]any)
			for prefix, target := range rules {
				targets := textList(target)
				if single, ok := target.(string); ok {
					targets = []string{single}
				}
				for _, target := range targets {
					if joined := cleanPath(folder, target); joined != "\x00" && len(state.psr4) < 400 {
						state.psr4 = append(state.psr4, phpPrefix{strings.TrimSuffix(prefix, `\`), joined})
					}
				}
			}
		}
		var entries []architecture.PackageEntry
		if start := cleanPath(folder, "public/index.php"); repo.Has(start) {
			entries = append(entries, architecture.PackageEntry{Path: start, Name: name, Kind: "server"})
		}
		state.facts = append(state.facts, architecture.PackageFact{Folder: folder, Name: name, Ecosystem: "php", Manifest: file, Entries: entries})
	}
	sort.Slice(state.psr4, func(a, b int) bool {
		if len(state.psr4[a].prefix) != len(state.psr4[b].prefix) {
			return len(state.psr4[a].prefix) > len(state.psr4[b].prefix)
		}
		return state.psr4[a].prefix+state.psr4[a].folder < state.psr4[b].prefix+state.psr4[b].folder
	})
	return state
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// programKind says whether the file that starts a program starts a server.
func programKind(repo architecture.Repository, file string) string {
	if facts := repo.Facts(file); facts != nil {
		for _, entry := range facts.Entries {
			if entry.Kind == "server" {
				return "server"
			}
		}
		if len(facts.Endpoints) > 0 {
			return "server"
		}
	}
	return "command"
}

// Resolve says where one import leads.
func (r *lightResolver) Resolve(repo architecture.Repository, file string, imp architecture.Import) (out architecture.Resolution) {
	defer func() {
		if recover() != nil {
			out = architecture.Resolution{}
		}
	}()
	spec := imp.Spec
	if spec == "" || len(spec) > 300 {
		return architecture.Resolution{}
	}
	state := r.state(repo)
	switch repo.Language(file) {
	case architecture.LangRust:
		return r.rust(repo, state, file, spec)
	case architecture.LangJava, architecture.LangKotlin:
		return r.jvm(state, spec)
	case architecture.LangCSharp:
		if files := state.namespaces[spec]; len(files) > 0 {
			return architecture.Resolution{Files: capFiles(files)}
		}
		if state.parents[spec] {
			return architecture.Resolution{}
		}
		parts := strings.Split(spec, ".")
		if parts[0] == "Microsoft" && len(parts) > 1 {
			return architecture.Resolution{External: "dotnet:Microsoft." + parts[1]}
		}
		return architecture.Resolution{External: "dotnet:" + parts[0]}
	case architecture.LangRuby:
		if strings.HasPrefix(spec, ".") {
			base := cleanPath(dirOf(file), spec)
			for _, candidate := range []string{base, base + ".rb"} {
				if candidate != "\x00" && repo.Has(candidate) {
					return architecture.Resolution{Files: []string{candidate}}
				}
			}
			return architecture.Resolution{Unresolved: true}
		}
		for _, root := range append(state.rubyRoots, "lib", "") {
			if candidate := cleanPath(root, spec+".rb"); candidate != "\x00" && repo.Has(candidate) {
				return architecture.Resolution{Files: []string{candidate}}
			}
		}
		first := firstSegment(spec)
		if rubyStdlib[first] {
			return architecture.Resolution{External: "ruby:stdlib"}
		}
		return architecture.Resolution{External: "ruby:" + first}
	case architecture.LangPHP:
		return r.php(repo, state, file, spec)
	case architecture.LangSwift:
		first := firstDotted(spec)
		if files := state.swiftModules[first]; len(files) > 0 {
			return architecture.Resolution{Files: capFiles(files)}
		}
		return architecture.Resolution{External: "swift:" + first}
	}
	return architecture.Resolution{}
}

func capFiles(files []string) []string {
	if len(files) > maxImportFiles {
		return files[:maxImportFiles]
	}
	return files
}

// jvmGroup names the package from outside that an import of Java or Kotlin belongs to.
func jvmGroup(spec string) string {
	parts := strings.Split(strings.TrimSuffix(spec, ".*"), ".")
	switch parts[0] {
	case "java", "javax", "jdk", "sun":
		return "jvm:java"
	case "kotlin", "kotlinx", "android", "androidx", "jakarta", "scala":
		return "jvm:" + parts[0]
	case "com", "org", "net", "io", "dev", "edu", "gov", "me", "co":
		if len(parts) > 3 {
			return "jvm:" + strings.Join(parts[:3], ".")
		}
	}
	if len(parts) > 2 {
		return "jvm:" + strings.Join(parts[:2], ".")
	}
	return "jvm:" + parts[0]
}

func (r *lightResolver) jvm(state *lightState, spec string) architecture.Resolution {
	if strings.HasSuffix(spec, ".*") {
		if files := state.jvmPackages[strings.TrimSuffix(spec, ".*")]; len(files) > 0 {
			return architecture.Resolution{Files: capFiles(files)}
		}
		// A static import of every member of a class.
		if files := state.jvmNames[strings.TrimSuffix(spec, ".*")]; len(files) > 0 {
			return architecture.Resolution{Files: files}
		}
		return architecture.Resolution{External: jvmGroup(spec)}
	}
	name := spec
	for tries := 0; tries < 3; tries++ {
		if files := state.jvmNames[name]; len(files) > 0 {
			return architecture.Resolution{Files: files}
		}
		dot := strings.LastIndexByte(name, '.')
		if dot < 0 {
			break
		}
		name = name[:dot]
	}
	if dot := strings.LastIndexByte(spec, '.'); dot > 0 && len(state.jvmPackages[spec[:dot]]) > 0 {
		return architecture.Resolution{Unresolved: true}
	}
	return architecture.Resolution{External: jvmGroup(spec)}
}

func (r *lightResolver) php(repo architecture.Repository, state *lightState, file, spec string) architecture.Resolution {
	if strings.HasPrefix(spec, ".") {
		for _, base := range []string{dirOf(file), ""} {
			if candidate := cleanPath(base, spec); candidate != "\x00" && repo.Has(candidate) {
				return architecture.Resolution{Files: []string{candidate}}
			}
		}
		return architecture.Resolution{Unresolved: true}
	}
	spec = strings.TrimPrefix(spec, `\`)
	if target, ok := state.phpNames[spec]; ok {
		return architecture.Resolution{Files: []string{target}}
	}
	matched := false
	for _, rule := range state.psr4 {
		if spec != rule.prefix && !strings.HasPrefix(spec, rule.prefix+`\`) {
			continue
		}
		matched = rule.prefix != ""
		rest := strings.ReplaceAll(strings.TrimPrefix(strings.TrimPrefix(spec, rule.prefix), `\`), `\`, "/")
		if candidate := cleanPath(rule.folder, rest+".php"); candidate != "\x00" && repo.Has(candidate) {
			return architecture.Resolution{Files: []string{candidate}}
		}
	}
	if matched {
		return architecture.Resolution{Unresolved: true}
	}
	parts := strings.Split(spec, `\`)
	if len(parts) > 2 {
		return architecture.Resolution{External: "php:" + strings.ToLower(parts[0]+"/"+parts[1])}
	}
	return architecture.Resolution{External: "php:" + strings.ToLower(parts[0])}
}

// rustModule returns the first file that holds a module path under a folder, trying the longest
// path first, and whether any part of the path was found.
func rustModule(repo architecture.Repository, folder string, segments []string) string {
	if len(segments) > 12 {
		segments = segments[:12]
	}
	for count := len(segments); count >= 1; count-- {
		base := cleanPath(folder, strings.Join(segments[:count], "/"))
		if base == "\x00" {
			return ""
		}
		for _, candidate := range []string{base + ".rs", base + "/mod.rs"} {
			if repo.Has(candidate) {
				return candidate
			}
		}
	}
	return ""
}

// rustChildren returns the folder that holds the modules that a file declares.
func rustChildren(file string) string {
	folder := dirOf(file)
	switch stem := strings.TrimSuffix(path.Base(file), ".rs"); stem {
	case "mod", "lib", "main":
		return folder
	default:
		return cleanPath(folder, stem)
	}
}

func (r *lightResolver) rust(repo architecture.Repository, state *lightState, file, spec string) architecture.Resolution {
	found := func(target string) architecture.Resolution {
		if target == "" || target == file {
			return architecture.Resolution{}
		}
		return architecture.Resolution{Files: []string{target}}
	}
	children := rustChildren(file)
	if strings.HasPrefix(spec, "mod ") {
		if target := rustModule(repo, children, []string{strings.TrimPrefix(spec, "mod ")}); target != "" {
			return found(target)
		}
		return architecture.Resolution{Unresolved: true}
	}
	segments := strings.Split(strings.TrimPrefix(spec, "::"), "::")
	for at := range segments {
		segments[at] = strings.TrimSpace(segments[at])
	}
	// own returns the file of a module folder itself.
	own := func(folder string) string {
		for _, candidate := range []string{folder + ".rs", cleanPath(folder, "mod.rs"), cleanPath(folder, "lib.rs"), cleanPath(folder, "main.rs")} {
			if candidate != "\x00" && repo.Has(candidate) {
				return candidate
			}
		}
		return ""
	}
	switch segments[0] {
	case "crate":
		root := ""
		for at := dirOf(file); ; at = dirOf(at) {
			if state.crateFolders[at] {
				root = cleanPath(at, "src")
				break
			}
			if at == "" {
				return architecture.Resolution{}
			}
		}
		if !within(file, root) {
			return architecture.Resolution{}
		}
		if target := rustModule(repo, root, segments[1:]); target != "" {
			return found(target)
		}
		return found(own(root))
	case "self":
		if target := rustModule(repo, children, segments[1:]); target != "" {
			return found(target)
		}
		return architecture.Resolution{}
	case "super":
		folder := children
		rest := segments
		for len(rest) > 0 && rest[0] == "super" {
			if folder == "" {
				return architecture.Resolution{}
			}
			folder = dirOf(folder)
			rest = rest[1:]
		}
		if target := rustModule(repo, folder, rest); target != "" {
			return found(target)
		}
		return found(own(folder))
	case "std", "core", "alloc", "proc_macro", "test":
		return architecture.Resolution{External: "rust:std"}
	}
	if target := rustModule(repo, children, segments[:1]); target != "" {
		if deeper := rustModule(repo, children, segments); deeper != "" {
			target = deeper
		}
		return found(target)
	}
	if folder, ok := state.crates[segments[0]]; ok {
		root := cleanPath(folder, "src")
		if target := rustModule(repo, root, segments[1:]); target != "" {
			return found(target)
		}
		return found(own(root))
	}
	return architecture.Resolution{External: "rust:" + segments[0]}
}
