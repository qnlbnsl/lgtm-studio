package architecture

import (
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// processInfo is one program of the repository that runs on its own.
type processInfo struct {
	id, name, kind string
	entry          string
	line           int
	folder         string
	// primary is true for a program of the product. A tool, an example and a mock are secondary:
	// they do not make the code that they share with a product program shared.
	primary bool
	seeds   []int
	reach   map[int]bool
}

var processKinds = map[string]bool{"website": true, "server": true, "client": true, "command": true, "worker": true, "desktop": true, "library": true}

var (
	scriptSource = regexp.MustCompile(`(?is)<script\b[^>]*\bsrc\s*=\s*["']([^"'#?]+)["']`)
	cmdFolder    = regexp.MustCompile(`^(.*)/(?:cmd|cmds|apps|bin)(?:/[^/]+)?$`)
)

// processCandidate is a program before the scan knows what it reaches.
type processCandidate struct {
	entry, name, kind string
	folder            string
	// held is true when a manifest gave the folder, so the path of the entry does not decide it.
	held bool
	// byFile is true for a script that is known by its own name and not by its folder.
	byFile bool
}

// eligibleEntry reports whether a file may start a process: code or tooling that is no test, no
// fixture and no copy of another project.
func (j *joiner) eligibleEntry(at int) bool {
	file := j.files[at]
	if file.category != catCode && file.category != catTooling {
		return false
	}
	for _, hint := range file.hints {
		if hint == hintFixture {
			return false
		}
	}
	return true
}

// scriptFolders are the folders whose programs are tools of the people who build the product.
var scriptFolders = map[string]bool{"scripts": true, "script": true, "tools": true, "bin": true, "hack": true, "deploy": true}

// underScripts reports whether a folder is a folder of scripts and tools, or lies below one.
func underScripts(folder string) bool {
	for _, part := range strings.Split(strings.ToLower(folder), "/") {
		if scriptFolders[part] {
			return true
		}
	}
	return false
}

// packageManifests are the files that declare a package of a language other than Go.
var packageManifests = map[string]bool{
	"package.json": true, "pyproject.toml": true, "requirements.txt": true, "setup.py": true, "setup.cfg": true, "pipfile": true,
	"cargo.toml": true, "gemfile": true, "composer.json": true, "pom.xml": true, "build.gradle": true, "build.gradle.kts": true,
	"deno.json": true, "mix.exs": true,
}

// manifestBeside reports whether a folder directly holds the manifest of a package.
func (j *joiner) manifestBeside(folder string) bool {
	for _, name := range j.folders[folder] {
		if packageManifests[strings.ToLower(path.Base(name))] {
			return true
		}
	}
	return false
}

// pageScript returns the first tracked script that a page loads. A source that starts with a
// slash is read from the folder of the website, and any other from the folder of the page.
func (j *joiner) pageScript(at int, site string) string {
	name := j.files[at].rec.Path
	for _, match := range scriptSource.FindAllStringSubmatch(string(j.ReadSmall(name)), 20) {
		source := match[1]
		if strings.Contains(source, "://") || strings.HasPrefix(source, "//") {
			continue
		}
		target := path.Join(folderOf(name), source)
		if strings.HasPrefix(source, "/") {
			target = path.Join(site, source)
		}
		if _, tracked := j.index[target]; tracked {
			return target
		}
	}
	return ""
}

// buildProcesses finds the programs of the repository and gives each file its process.
func (j *joiner) buildProcesses(found []PackageFact) {
	var candidates []processCandidate
	taken := map[string]bool{}
	goFolders := map[string]bool{}
	add := func(candidate processCandidate) {
		at, tracked := j.index[candidate.entry]
		if !tracked || taken[candidate.entry] || !j.eligibleEntry(at) {
			return
		}
		// A program of the product is a program that a newcomer would name: no library, and
		// nothing below a folder of scripts and tools. Such a file stays an entry point.
		where := folderOf(candidate.entry)
		if candidate.held {
			where = candidate.folder
		}
		if candidate.kind == "library" || underScripts(where) {
			return
		}
		// A page starts in the script that it loads, so the script is the entry of its program.
		if j.files[at].language == LangHTML {
			if script := j.pageScript(at, candidate.folder); script != "" && !taken[script] && j.eligibleEntry(j.index[script]) {
				taken[candidate.entry] = true
				candidate.entry, at = script, j.index[script]
			}
		}
		if j.files[at].language == LangGo {
			if goFolders[folderOf(candidate.entry)] {
				return
			}
			goFolders[folderOf(candidate.entry)] = true
		}
		taken[candidate.entry] = true
		candidates = append(candidates, candidate)
	}
	for _, fact := range found {
		folder := strings.TrimSuffix(fact.Folder, "/")
		if folder == "." {
			folder = ""
		}
		for _, entry := range fact.Entries {
			candidate := processCandidate{entry: entry.Path, name: entry.Name, kind: entry.Kind, folder: folder, held: fact.Ecosystem != "go"}
			if !candidate.held {
				candidate.folder = folderOf(entry.Path)
			}
			add(candidate)
		}
	}
	// A page named index.html that loads a script of the checkout is a website.
	websiteFolders := map[string]bool{}
	for _, candidate := range candidates {
		if candidate.kind == "website" {
			websiteFolders[candidate.folder] = true
		}
	}
	for at, file := range j.files {
		if path.Base(file.rec.Path) != "index.html" || !j.eligibleEntry(at) {
			continue
		}
		folder := folderOf(file.rec.Path)
		site := folder
		switch path.Base(folder) {
		case "public", "static", "www":
			site = folderOf(folder)
		}
		if websiteFolders[site] {
			continue
		}
		entry := j.pageScript(at, site)
		manifest := false
		for _, name := range j.folders[site] {
			if path.Base(name) == "package.json" {
				manifest = true
			}
		}
		if entry == "" && !manifest {
			continue
		}
		if taken[entry] {
			continue
		}
		websiteFolders[site] = true
		entry = file.rec.Path
		add(processCandidate{entry: entry, name: baseName(site, "website"), kind: "website", folder: site, held: true})
	}
	// A file that says that it starts a program, and that no manifest named. A file that another
	// file imports is a part of that file's program and starts none of its own.
	imported := map[int]bool{}
	for at := range j.files {
		for _, resolution := range j.imports[at] {
			for _, target := range resolution.Files {
				if next := j.index[target]; next != at {
					imported[next] = true
				}
			}
		}
	}
	for at, file := range j.files {
		if file.facts == nil || file.category != catCode && file.category != catTooling {
			continue
		}
		// A loose script is no program of the product. A file of another language than Go starts a
		// process only as the start file of a package, with the manifest of the package beside it.
		if file.language != LangGo && (imported[at] || !j.manifestBeside(folderOf(file.rec.Path))) {
			continue
		}
		for _, entry := range file.facts.Entries {
			if entry.Kind != "program" {
				continue
			}
			name, named := entry.Label, false
			if name == "" {
				name = strings.TrimSuffix(path.Base(file.rec.Path), path.Ext(file.rec.Path))
				named = true
				if file.language == LangGo || name == "main" || name == "__main__" || name == "index" {
					name, named = baseName(folderOf(file.rec.Path), name), false
				}
			}
			add(processCandidate{entry: file.rec.Path, name: name, folder: folderOf(file.rec.Path), byFile: named || entry.Label != "" && file.language != LangGo})
			break
		}
	}
	sort.SliceStable(candidates, func(a, b int) bool { return candidates[a].entry < candidates[b].entry })

	// The folder of a program below cmd is the folder above cmd, when no other program claims it.
	claims := map[string]int{}
	wide := make([]string, len(candidates))
	for i, candidate := range candidates {
		wide[i] = candidate.folder
		if candidate.held {
			claims[candidate.folder]++
			continue
		}
		if match := cmdFolder.FindStringSubmatch(candidate.folder); match != nil && match[1] != "" {
			wide[i] = match[1]
		}
		claims[wide[i]]++
	}
	ids := map[string]bool{}
	for i, candidate := range candidates {
		at := j.index[candidate.entry]
		file := j.files[at]
		process := &processInfo{entry: candidate.entry, line: 1, name: candidate.name, kind: candidate.kind, folder: candidate.folder, reach: map[int]bool{}}
		if claims[wide[i]] == 1 {
			process.folder = wide[i]
		}
		if process.name == "" {
			process.name = baseName(folderOf(candidate.entry), "program")
		}
		if file.facts != nil {
			for _, entry := range file.facts.Entries {
				if entry.Kind == "program" && entry.Line > 0 {
					process.line = entry.Line
					break
				}
			}
		}
		process.primary = file.category == catCode
		if !slices.Contains(file.hints, hintEntry) {
			file.hints = append(file.hints, hintEntry)
			sort.Strings(file.hints)
		}
		for _, hint := range file.hints {
			switch hint {
			case hintExample, hintMock, hintDeprecated, hintExperiment, hintScript:
				process.primary = false
			}
		}
		// The identifier is the last folder of the entry, and more of its path when that is taken.
		parts := strings.Split(folderOf(candidate.entry), "/")
		if candidate.held && candidate.folder != "" {
			parts = strings.Split(candidate.folder, "/")
		}
		for len(parts) > 1 {
			switch parts[len(parts)-1] {
			case "src", "cmd", "app", "lib", "main", "bin":
				parts = parts[:len(parts)-1]
				continue
			}
			break
		}
		id := ""
		if candidate.byFile {
			if own := slug(candidate.name); own != "" && !ids[own] {
				id = own
			}
		}
		for take := 1; (id == "" || ids[id]) && take <= len(parts); take++ {
			id = slug(strings.Join(parts[len(parts)-take:], "-"))
		}
		if id == "" {
			id = slug(process.name)
		}
		if id == "" {
			id = "program"
		}
		for suffix := 2; ids[id]; suffix++ {
			base := strings.TrimRight(id, "0123456789")
			id = strings.TrimSuffix(base, "-") + "-" + strconv.Itoa(suffix)
		}
		ids[id] = true
		process.id = id

		// The program starts in every file of the entry's package.
		process.seeds = []int{at}
		if file.facts != nil && file.language == LangGo {
			for _, sibling := range j.siblings[j.siblingKey(at)] {
				if sibling != at && j.files[sibling].category != catTest {
					process.seeds = append(process.seeds, sibling)
				}
			}
		}
		j.processes = append(j.processes, process)
	}

	// What each program reaches through imports.
	serves := make([]bool, len(j.processes))
	for number, process := range j.processes {
		queue := append([]int(nil), process.seeds...)
		for _, seed := range queue {
			process.reach[seed] = true
		}
		for len(queue) > 0 {
			at := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			if facts := j.files[at].facts; facts != nil {
				for _, entry := range facts.Entries {
					if entry.Kind == "server" {
						serves[number] = true
					}
				}
			}
			for _, resolution := range j.imports[at] {
				for _, target := range resolution.Files {
					next := j.index[target]
					if !process.reach[next] {
						process.reach[next] = true
						queue = append(queue, next)
					}
				}
			}
		}
	}
	for number, process := range j.processes {
		if processKinds[process.kind] {
			continue
		}
		process.kind = programKind(process.name)
		if process.kind == "" {
			process.kind = programKind(path.Base(process.folder))
		}
		if process.kind == "" {
			switch j.files[j.index[process.entry]].language {
			case LangHTML, LangTSX, LangJSX, LangVue, LangSvelte:
				process.kind = "website"
			default:
				process.kind = "command"
				if serves[number] {
					process.kind = "server"
				}
			}
		}
	}

	// A file belongs to the one program of the product that reaches it. A file that no program
	// reaches belongs to the program whose folder holds it.
	byFolder := map[string][]*processInfo{}
	for _, process := range j.processes {
		byFolder[process.folder] = append(byFolder[process.folder], process)
	}
	for at, file := range j.files {
		var primary, secondary []*processInfo
		for _, process := range j.processes {
			if !process.reach[at] {
				continue
			}
			if process.primary {
				primary = append(primary, process)
			} else {
				secondary = append(secondary, process)
			}
		}
		switch {
		case len(primary) == 1:
			file.process = primary[0].id
		case len(primary) > 1:
		case len(secondary) == 1:
			file.process = secondary[0].id
		case len(secondary) > 1:
		default:
			for folder := folderOf(file.rec.Path); ; folder = folderOf(folder) {
				if owners := byFolder[folder]; len(owners) > 0 {
					var first []*processInfo
					for _, owner := range owners {
						if owner.primary {
							first = append(first, owner)
						}
					}
					if len(first) == 0 {
						first = owners
					}
					if len(first) == 1 {
						file.process = first[0].id
					}
					break
				}
				if folder == "" {
					break
				}
			}
		}
	}
}

// collectEntries lists the places where a process starts or work enters, and the screens.
func (j *joiner) collectEntries() ([]*linkv1.ArchitectureScanEntryPoint, []*linkv1.ArchitectureScanScreen) {
	var entries []*linkv1.ArchitectureScanEntryPoint
	var screens []*linkv1.ArchitectureScanScreen
	seen := map[string]bool{}
	holds := map[string]bool{}
	labels := map[string]string{}
	for _, process := range j.processes {
		labels[process.entry] = process.name
	}
	for _, file := range j.files {
		if file.facts == nil || file.category == catTest || file.category == catVendored {
			continue
		}
		for _, entry := range file.facts.Entries {
			key := entry.Kind + "\x00" + file.rec.Path + "\x00" + strconv.Itoa(entry.Line)
			if seen[key] || entry.Kind == "" {
				continue
			}
			seen[key] = true
			if entry.Kind == "program" {
				holds[file.rec.Path] = true
			}
			label := entry.Label
			if label == "" {
				label = labels[file.rec.Path]
			}
			if label == "" {
				label = baseName(folderOf(file.rec.Path), strings.TrimSuffix(path.Base(file.rec.Path), path.Ext(file.rec.Path)))
			}
			entries = append(entries, &linkv1.ArchitectureScanEntryPoint{Kind: entry.Kind, Path: file.rec.Path, Line: uint32(max(entry.Line, 0)), Symbol: entry.Symbol, Label: label})
		}
		for _, screen := range file.facts.Screens {
			screens = append(screens, &linkv1.ArchitectureScanScreen{Path: file.rec.Path, Line: uint32(max(screen.Line, 0)), Symbol: screen.Symbol, Route: screen.Route, Label: screen.Label})
		}
	}
	// A program that a manifest or a page names, and whose file does not say so itself.
	for _, process := range j.processes {
		if holds[process.entry] {
			continue
		}
		holds[process.entry] = true
		entries = append(entries, &linkv1.ArchitectureScanEntryPoint{Kind: "program", Path: process.entry, Line: uint32(process.line), Label: process.name})
	}
	sort.SliceStable(entries, func(a, b int) bool {
		if entries[a].Path != entries[b].Path {
			return entries[a].Path < entries[b].Path
		}
		if entries[a].Line != entries[b].Line {
			return entries[a].Line < entries[b].Line
		}
		return entries[a].Kind < entries[b].Kind
	})
	sort.SliceStable(screens, func(a, b int) bool {
		if screens[a].Path != screens[b].Path {
			return screens[a].Path < screens[b].Path
		}
		return screens[a].Line < screens[b].Line
	})
	return entries, screens
}
