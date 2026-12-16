package architecture

import (
	"path"
	"sort"
	"strings"
)

// goModule is one Go module of the checkout: a folder with a go.mod file.
type goModule struct {
	folder string
	name   string
	// requires are the modules that the go.mod file requires, longest first.
	requires []string
	// replaces map a module path to a folder of the checkout that replaces it.
	replaces map[string]string
}

// goModules is what the resolver of Go knows about one checkout.
type goModules struct {
	// byFolder finds a module by its folder. The root folder is the empty string.
	byFolder map[string]*goModule
	// ordered holds the modules with the longest module path first.
	ordered []*goModule
	memo    map[string]Resolution
}

// parseGoMod reads the module path, the requirements and the local replacements of a go.mod file.
func parseGoMod(folder string, content []byte) *goModule {
	module := &goModule{folder: folder, replaces: map[string]string{}}
	block := ""
	for _, raw := range strings.Split(string(content), "\n") {
		line := raw
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if block != "" {
			if line == ")" {
				block = ""
				continue
			}
			line = block + " " + line
		} else if strings.HasSuffix(line, "(") {
			block = strings.TrimSpace(strings.TrimSuffix(line, "("))
			continue
		}
		fields := strings.Fields(line)
		switch {
		case fields[0] == "module" && len(fields) >= 2:
			module.name = strings.Trim(fields[1], `"`)
		case fields[0] == "require" && len(fields) >= 3:
			module.requires = append(module.requires, strings.Trim(fields[1], `"`))
		case fields[0] == "replace" && len(fields) >= 4:
			arrow := -1
			for i, field := range fields {
				if field == "=>" {
					arrow = i
				}
			}
			if arrow < 2 || arrow+1 >= len(fields) {
				continue
			}
			target := strings.Trim(fields[arrow+1], `"`)
			if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || target == "." {
				cleaned := path.Clean(path.Join(folder, target))
				if cleaned == "." {
					cleaned = ""
				}
				if !strings.HasPrefix(cleaned, "..") {
					module.replaces[strings.Trim(fields[1], `"`)] = cleaned
				}
			}
		}
	}
	sort.Slice(module.requires, func(i, j int) bool {
		if len(module.requires[i]) != len(module.requires[j]) {
			return len(module.requires[i]) > len(module.requires[j])
		}
		return module.requires[i] < module.requires[j]
	})
	if module.name == "" {
		return nil
	}
	return module
}

// folderOf returns the folder of a path, with the empty string for the root.
func folderOf(name string) string {
	folder := path.Dir(name)
	if folder == "." || folder == "/" {
		return ""
	}
	return folder
}

// Prepare implements Resolver. It reads every go.mod file and lists the programs of each module:
// the packages named main that hold a function main.
func (a *goAnalyzer) Prepare(repo Repository) []PackageFact {
	modules := &goModules{byFolder: map[string]*goModule{}, memo: map[string]Resolution{}}
	a.modules = modules
	workspace := map[string]bool{}
	for _, name := range repo.Files() {
		base := path.Base(name)
		if base == "go.work" {
			for _, line := range strings.Split(string(repo.ReadSmall(name)), "\n") {
				fields := strings.Fields(line)
				for _, field := range fields {
					if strings.HasPrefix(field, "./") || field == "." {
						member := path.Clean(path.Join(folderOf(name), field))
						if member == "." {
							member = ""
						}
						workspace[member] = true
					}
				}
			}
		}
		if base != "go.mod" {
			continue
		}
		content := repo.ReadSmall(name)
		if content == nil {
			continue
		}
		if module := parseGoMod(folderOf(name), content); module != nil {
			modules.byFolder[module.folder] = module
			modules.ordered = append(modules.ordered, module)
		}
	}
	sort.Slice(modules.ordered, func(i, j int) bool {
		if len(modules.ordered[i].name) != len(modules.ordered[j].name) {
			return len(modules.ordered[i].name) > len(modules.ordered[j].name)
		}
		return modules.ordered[i].folder < modules.ordered[j].folder
	})

	facts := map[string]*PackageFact{}
	for _, module := range modules.byFolder {
		facts[module.folder] = &PackageFact{Folder: module.folder, Name: module.name, Ecosystem: "go", Manifest: path.Join(module.folder, "go.mod"), WorkspaceMember: workspace[module.folder]}
	}
	for _, name := range repo.Files() {
		if repo.Language(name) != LangGo || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file := repo.Facts(name)
		if file == nil || file.Package != "main" {
			continue
		}
		for _, entry := range file.Entries {
			if entry.Kind != "program" {
				continue
			}
			module := modules.moduleOf(name)
			if module == nil {
				break
			}
			folder := folderOf(name)
			program := path.Base(folder)
			if folder == module.folder || folder == "" {
				program = path.Base(module.name)
			}
			facts[module.folder].Entries = append(facts[module.folder].Entries, PackageEntry{Path: name, Name: program, Kind: programKind(program)})
			break
		}
	}
	out := make([]PackageFact, 0, len(facts))
	for _, fact := range facts {
		out = append(out, *fact)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Folder < out[j].Folder })
	return out
}

// programKind guesses the kind of a program from its name. The empty string means that the name
// does not tell.
func programKind(name string) string {
	lower := strings.ToLower(name)
	words := strings.FieldsFunc(lower, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' })
	has := func(options ...string) bool {
		for _, word := range words {
			for _, option := range options {
				if word == option {
					return true
				}
			}
		}
		return false
	}
	switch {
	case has("desktop", "electron", "tauri"):
		return "desktop"
	case has("web", "website", "frontend", "ui", "site", "webapp", "dashboard"):
		return "website"
	case has("server", "api", "backend", "daemon", "gateway", "service", "httpd", "proxy") || strings.HasSuffix(lower, "server"):
		return "server"
	case has("client", "agent", "node", "runner"):
		return "client"
	case has("worker", "workers", "job", "jobs", "consumer", "cron", "scheduler", "queue"):
		return "worker"
	case has("cli", "ctl", "tool", "cmd", "command"):
		return "command"
	}
	return ""
}

// moduleOf returns the module that holds a file: the one of its nearest folder with a go.mod file.
func (m *goModules) moduleOf(name string) *goModule {
	folder := folderOf(name)
	for {
		if module, ok := m.byFolder[folder]; ok {
			return module
		}
		if folder == "" {
			return nil
		}
		folder = folderOf(folder)
	}
}

// Resolve implements Resolver. An import of a module of the checkout leads to the files of its
// package. An import of the standard library leads nowhere. Every other import names a package
// outside the repository.
func (a *goAnalyzer) Resolve(repo Repository, name string, imp Import) Resolution {
	modules := a.modules
	if modules == nil || imp.Spec == "" || imp.Spec == "C" {
		return Resolution{}
	}
	own := modules.moduleOf(name)
	key := imp.Spec
	if own != nil {
		key = own.folder + "\x00" + imp.Spec
	}
	if cached, ok := modules.memo[key]; ok {
		return cached
	}
	resolution := modules.resolve(repo, own, imp.Spec)
	modules.memo[key] = resolution
	return resolution
}

func (m *goModules) resolve(repo Repository, own *goModule, spec string) Resolution {
	folder, local := "", false
	if own != nil {
		for replaced, target := range own.replaces {
			if spec == replaced || strings.HasPrefix(spec, replaced+"/") {
				folder, local = path.Join(target, strings.TrimPrefix(strings.TrimPrefix(spec, replaced), "/")), true
			}
		}
	}
	if !local {
		for _, module := range m.ordered {
			if spec == module.name || strings.HasPrefix(spec, module.name+"/") {
				folder, local = path.Join(module.folder, strings.TrimPrefix(strings.TrimPrefix(spec, module.name), "/")), true
				break
			}
		}
	}
	if local {
		if folder == "." || folder == "/" {
			folder = ""
		}
		var files []string
		for _, file := range repo.InFolder(folder) {
			if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
				files = append(files, file)
			}
		}
		if len(files) == 0 {
			return Resolution{Unresolved: true}
		}
		return Resolution{Files: files}
	}
	first, _, _ := strings.Cut(spec, "/")
	if !strings.Contains(first, ".") {
		// The standard library.
		return Resolution{}
	}
	if own != nil {
		for _, required := range own.requires {
			if spec == required || strings.HasPrefix(spec, required+"/") {
				return Resolution{External: "go:" + required}
			}
		}
	}
	parts := strings.Split(spec, "/")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	return Resolution{External: "go:" + strings.Join(parts, "/")}
}
