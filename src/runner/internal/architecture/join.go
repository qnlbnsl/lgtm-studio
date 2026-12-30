package architecture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"sync"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Limits of the joined result, from the comments of ArchitectureScan.
const (
	maxReferences     = 600
	maxImportFiles    = 100
	maxStoreAccesses  = 400
	maxExternalUses   = 60
	maxGapPaths       = 20
	maxSymbolDocBytes = 200
	maxSmallFileBytes = 256 << 10
)

// joinLock lets one scan link at a time. A Resolver keeps what Prepare read until the last
// Resolve of the scan, so two scans must not share one.
var joinLock sync.Mutex

// joiner holds the second step of a scan: it joins the facts of all files.
type joiner struct {
	files    []*scanFile
	inv      *inventory
	root     *os.Root
	open     opener
	bounds   limits
	timedOut bool

	paths     []string
	index     map[string]int
	folders   map[string][]string
	resolvers map[string]Resolver
	// imports holds where each import of each file leads.
	imports [][]Resolution
	// names and methods find a definition of a file by its name.
	names   []map[string]int
	methods []map[string]bool
	// siblings lists the files of each package: the files of one folder that declare one package name.
	siblings map[string][]int
	// definedIn and methodIn find the files that define a name anywhere in the checkout.
	definedIn map[string][]int
	methodIn  map[string][]int
	reached   []map[int]bool

	packages  []*linkv1.ArchitectureScanPackage
	processes []*processInfo
	gaps      []*linkv1.ArchitectureScanGap
	failures  []string
}

// The Repository of a scan.

// Has implements Repository.
func (j *joiner) Has(name string) bool { _, ok := j.index[name]; return ok }

// Files implements Repository.
func (j *joiner) Files() []string { return j.paths }

// InFolder implements Repository. The root folder is the empty string.
func (j *joiner) InFolder(folder string) []string {
	folder = strings.TrimSuffix(folder, "/")
	if folder == "." {
		folder = ""
	}
	return j.folders[folder]
}

// ReadSmall implements Repository.
func (j *joiner) ReadSmall(name string) []byte {
	at, ok := j.index[name]
	if !ok {
		return nil
	}
	file := j.files[at]
	if file.category == catPrivate || file.rec.Kind != entryRegular || file.rec.Size > maxSmallFileBytes {
		return nil
	}
	handle, err := j.open(j.root, name)
	if err != nil {
		return nil
	}
	defer handle.Close()
	if info, err := handle.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	content, err := io.ReadAll(io.LimitReader(handle, maxSmallFileBytes+1))
	if err != nil || len(content) > maxSmallFileBytes {
		return nil
	}
	return content
}

// Facts implements Repository.
func (j *joiner) Facts(name string) *FileFacts {
	if at, ok := j.index[name]; ok {
		return j.files[at].facts
	}
	return nil
}

// Language implements Repository.
func (j *joiner) Language(name string) string {
	if at, ok := j.index[name]; ok {
		return j.files[at].language
	}
	return ""
}

// join links the facts of all files into one scan.
func (j *joiner) join(ctx context.Context) *linkv1.ArchitectureScan {
	joinLock.Lock()
	defer joinLock.Unlock()

	resolveContracts(j.files)
	j.prepare()
	found := j.runResolvers()
	j.resolveImports()
	j.assignPackages(found)
	j.buildProcesses(found)
	if ctx.Err() != nil {
		return nil
	}
	scan := &linkv1.ArchitectureScan{
		Revision: j.inv.Revision, Branch: j.inv.Branch, Dirty: j.inv.Dirty, DirtyPaths: j.inv.DirtyPaths,
		Fingerprint: j.inv.Fingerprint, Packages: j.packages,
	}
	scan.Files = j.buildFiles()
	if ctx.Err() != nil {
		return nil
	}
	scan.Endpoints, scan.RemoteCalls = j.linkEndpoints()
	scan.Stores = j.collectStores()
	scan.Externals = j.collectExternals()
	scan.EntryPoints, scan.Screens = j.collectEntries()
	for _, process := range j.processes {
		scan.Processes = append(scan.Processes, &linkv1.ArchitectureScanProcess{
			Id: process.id, Name: process.name, Kind: process.kind, EntryPath: process.entry,
			EntryLine: uint32(process.line), Folder: rootName(process.folder),
		})
	}
	j.collectGaps(scan)
	scan.Gaps = j.gaps
	for _, file := range scan.Files {
		if file.Skipped == skipBudget {
			scan.Partial = true
			break
		}
	}
	scan.Partial = scan.Partial || j.timedOut || j.inv.Cut
	return scan
}

// rootName writes a folder for the scan: the root of the checkout is a dot.
func rootName(folder string) string {
	if folder == "" {
		return "."
	}
	return folder
}

// prepare builds the look-up tables and settles the category, the hints and the first sentence of
// each file from its facts.
func (j *joiner) prepare() {
	j.paths = make([]string, len(j.files))
	j.index = make(map[string]int, len(j.files))
	j.folders = map[string][]string{}
	j.names = make([]map[string]int, len(j.files))
	j.methods = make([]map[string]bool, len(j.files))
	j.siblings = map[string][]int{}
	j.definedIn = map[string][]int{}
	j.methodIn = map[string][]int{}
	j.reached = make([]map[int]bool, len(j.files))
	for i, file := range j.files {
		j.paths[i] = file.rec.Path
		j.index[file.rec.Path] = i
		folder := folderOf(file.rec.Path)
		j.folders[folder] = append(j.folders[folder], file.rec.Path)

		generated := file.generated
		hints := map[string]bool{}
		for _, hint := range file.hints {
			hints[hint] = true
		}
		if file.facts != nil {
			for _, hint := range file.facts.Hints {
				switch hint {
				case hintGenerated:
					generated = true
				case hintDeprecated, hintExperiment, hintExample, hintFixture, hintMock, hintMigration, hintScript:
					hints[hint] = true
				}
			}
			if len(file.facts.Entries) > 0 && file.category != catTest {
				hints[hintEntry] = true
			}
			if file.facts.Doc != "" {
				file.doc = file.facts.Doc
			}
		}
		if generated && (file.category == catCode || file.category == catConfiguration || file.category == catTooling || file.category == catTest) {
			file.category = catGenerated
		}
		file.hints = file.hints[:0]
		for hint := range hints {
			file.hints = append(file.hints, hint)
		}
		sort.Strings(file.hints)
		file.doc = cutDoc(file.doc, MaxDocBytes)

		if file.facts == nil {
			continue
		}
		names, methods := map[string]int{}, map[string]bool{}
		for at, symbol := range file.facts.Symbols {
			if symbol.Kind == "method" {
				if !methods[symbol.Name] {
					methods[symbol.Name] = true
					j.methodIn[symbol.Name] = append(j.methodIn[symbol.Name], i)
				}
				continue
			}
			if _, seen := names[symbol.Name]; !seen {
				names[symbol.Name] = at
				j.definedIn[symbol.Name] = append(j.definedIn[symbol.Name], i)
			}
		}
		j.names[i], j.methods[i] = names, methods
		key := folder + "\x00" + file.language + "\x00" + file.facts.Package
		j.siblings[key] = append(j.siblings[key], i)
	}
}

// siblingKey names the package of a file among the files of its folder.
func (j *joiner) siblingKey(at int) string {
	file := j.files[at]
	return folderOf(file.rec.Path) + "\x00" + file.language + "\x00" + file.facts.Package
}

// runResolvers finds the resolver of each language and lets each read the checkout once.
func (j *joiner) runResolvers() []PackageFact {
	j.resolvers = map[string]Resolver{}
	seen := map[string]Resolver{}
	var order []string
	for _, language := range Languages() {
		resolver, ok := AnalyzerFor(language).(Resolver)
		if !ok {
			continue
		}
		kind := fmt.Sprintf("%T", resolver)
		if _, again := seen[kind]; !again {
			seen[kind] = resolver
			order = append(order, kind)
		}
		j.resolvers[language] = seen[kind]
	}
	var found []PackageFact
	for _, kind := range order {
		func() {
			defer func() {
				if recover() != nil {
					j.failures = append(j.failures, kind)
					for language, resolver := range j.resolvers {
						if resolver == seen[kind] {
							delete(j.resolvers, language)
						}
					}
				}
			}()
			found = append(found, seen[kind].Prepare(j)...)
		}()
	}
	return found
}

// resolveImports asks the resolver of each file's language where each of its imports leads.
func (j *joiner) resolveImports() {
	j.imports = make([][]Resolution, len(j.files))
	for at, file := range j.files {
		if file.facts == nil || len(file.facts.Imports) == 0 {
			continue
		}
		resolver := j.resolvers[file.language]
		resolutions := make([]Resolution, len(file.facts.Imports))
		if resolver != nil {
			for i, imp := range file.facts.Imports {
				resolutions[i] = j.resolveOne(resolver, file, imp)
			}
		}
		j.imports[at] = resolutions
	}
}

func (j *joiner) resolveOne(resolver Resolver, file *scanFile, imp Import) (resolution Resolution) {
	defer func() {
		if recover() != nil {
			resolution = Resolution{}
		}
	}()
	resolution = resolver.Resolve(j, file.rec.Path, imp)
	if len(resolution.Files) > 0 {
		kept := make([]string, 0, len(resolution.Files))
		seen := map[string]bool{}
		for _, target := range resolution.Files {
			// A symbolic link is listed and never read, so no import leads to it.
			if at, tracked := j.index[target]; tracked && target != file.rec.Path && !seen[target] && j.files[at].rec.Kind == entryRegular {
				seen[target] = true
				kept = append(kept, target)
			}
		}
		sort.Strings(kept)
		if len(kept) > maxImportFiles {
			kept = kept[:maxImportFiles]
		}
		resolution.Files = kept
	}
	return resolution
}

// ecosystemOf names the ecosystem whose packages hold the files of a language.
func ecosystemOf(language string) string {
	switch language {
	case LangGo:
		return "go"
	case LangTypeScript, LangTSX, LangJavaScript, LangJSX, LangVue, LangSvelte, LangCSS, LangHTML:
		return "npm"
	case LangPython:
		return "python"
	case LangRust:
		return "rust"
	case LangJava, LangKotlin:
		return "jvm"
	case LangCSharp:
		return "dotnet"
	case LangRuby:
		return "ruby"
	case LangPHP:
		return "php"
	}
	return ""
}

// assignPackages writes the packages that the manifests declare, and gives each file the nearest
// package of its language's ecosystem.
func (j *joiner) assignPackages(found []PackageFact) {
	sort.SliceStable(found, func(a, b int) bool {
		if found[a].Folder != found[b].Folder {
			return found[a].Folder < found[b].Folder
		}
		return found[a].Ecosystem < found[b].Ecosystem
	})
	// byFolder finds the identifier of the package of an ecosystem in a folder.
	byFolder := map[string]map[string]string{}
	for _, fact := range found {
		folder := strings.TrimSuffix(fact.Folder, "/")
		if folder == "." {
			folder = ""
		}
		if byFolder[folder] == nil {
			byFolder[folder] = map[string]string{}
		}
		if _, again := byFolder[folder][fact.Ecosystem]; again {
			continue
		}
		id := rootName(folder)
		if len(byFolder[folder]) > 0 {
			// Two manifests of different ecosystems share the folder. The second is told apart.
			id += "#" + fact.Ecosystem
		}
		byFolder[folder][fact.Ecosystem] = id
		j.packages = append(j.packages, &linkv1.ArchitectureScanPackage{
			Id: id, Name: fact.Name, Ecosystem: fact.Ecosystem, Manifest: fact.Manifest, WorkspaceMember: fact.WorkspaceMember,
		})
	}
	if len(byFolder) == 0 {
		return
	}
	memo := map[string]string{}
	for _, file := range j.files {
		ecosystem := ecosystemOf(file.language)
		folder := folderOf(file.rec.Path)
		key := ecosystem + "\x00" + folder
		if id, ok := memo[key]; ok {
			file.pkg = id
			continue
		}
		id, any := "", ""
		for at := folder; ; at = folderOf(at) {
			if held := byFolder[at]; held != nil {
				if own, ok := held[ecosystem]; ok {
					id = own
					break
				}
				if any == "" {
					names := make([]string, 0, len(held))
					for name := range held {
						names = append(names, name)
					}
					sort.Strings(names)
					any = held[names[0]]
				}
			}
			if at == "" {
				break
			}
		}
		if id == "" {
			id = any
		}
		memo[key] = id
		file.pkg = id
	}
}

// importedFiles returns the files that the imports of a file lead to.
func (j *joiner) importedFiles(at int) map[int]bool {
	if j.reached[at] != nil {
		return j.reached[at]
	}
	set := map[int]bool{}
	for _, resolution := range j.imports[at] {
		for _, target := range resolution.Files {
			set[j.index[target]] = true
		}
	}
	j.reached[at] = set
	return set
}

// buildFiles writes the record of every tracked file, with its definitions, imports and uses.
func (j *joiner) buildFiles() []*linkv1.ArchitectureScanFile {
	out := make([]*linkv1.ArchitectureScanFile, len(j.files))
	for at, file := range j.files {
		record := &linkv1.ArchitectureScanFile{
			Path: file.rec.Path, Category: file.category, Language: file.language, Bytes: uint64(max(file.rec.Size, 0)),
			Lines: file.lines, Hash: file.rec.Hash, Doc: file.doc, Skipped: file.skipped, Hints: file.hints,
			Process: file.process, Package: file.pkg,
		}
		if len(record.Hints) == 0 {
			record.Hints = nil
		}
		if file.failed && record.Skipped == "" {
			record.Skipped = skipUnreadable
		}
		record.Signature = signatureOf(file)
		if facts := file.facts; facts != nil {
			for _, symbol := range facts.Symbols {
				record.Symbols = append(record.Symbols, &linkv1.ArchitectureScanSymbol{
					Name: symbol.Name, Kind: symbol.Kind, Line: uint32(max(symbol.Line, 0)), EndLine: uint32(max(symbol.EndLine, symbol.Line, 0)),
					Exported: symbol.Exported, Doc: cutDoc(symbol.Doc, maxSymbolDocBytes), Receiver: symbol.Receiver,
				})
			}
			for i, imp := range facts.Imports {
				resolution := j.imports[at][i]
				record.Imports = append(record.Imports, &linkv1.ArchitectureScanImport{
					Spec: imp.Spec, Line: uint32(max(imp.Line, 0)), Files: resolution.Files, External: resolution.External,
					Unresolved: resolution.Unresolved && len(resolution.Files) == 0,
				})
			}
			record.References = j.references(at)
		}
		out[at] = record
	}
	return out
}

// signatureOf hashes what a description of a file depends on: its first sentence, the names that
// other files can use and the addresses that it answers. An edit inside a function keeps it. A
// file without facts has the hash of its content.
func signatureOf(file *scanFile) string {
	if file.facts == nil {
		return file.rec.Hash
	}
	sum := sha256.New()
	io.WriteString(sum, file.facts.Doc+"\x00"+file.facts.Package+"\x00")
	for _, symbol := range file.facts.Symbols {
		if symbol.Exported {
			io.WriteString(sum, symbol.Kind+" "+symbol.Receiver+" "+symbol.Name+"\x00")
		}
	}
	for _, endpoint := range file.facts.Endpoints {
		if endpoint.Address != "" {
			io.WriteString(sum, endpoint.Kind+" "+endpoint.Method+" "+endpoint.Address+"\x00")
		}
	}
	for _, screen := range file.facts.Screens {
		io.WriteString(sum, "screen "+screen.Route+" "+screen.Symbol+"\x00")
	}
	return hex.EncodeToString(sum.Sum(nil)[:16])
}

// references turns the uses of one file into uses of definitions of other files.
func (j *joiner) references(at int) []*linkv1.ArchitectureScanReference {
	file := j.files[at]
	facts := file.facts
	if len(facts.Uses) == 0 {
		return nil
	}
	type key struct {
		symbol, file int
		name         string
	}
	seen := map[key]bool{}
	var out []*linkv1.ArchitectureScanReference
	// A file that is no test can never use a definition of a test file, so a name that only test
	// files define leads nowhere for it.
	callerIsTest := file.category == catTest
	usable := func(candidate int) bool { return callerIsTest || j.files[candidate].category != catTest }
	for _, use := range facts.Uses {
		if len(out) >= maxReferences {
			break
		}
		target, name, byName := -1, use.Name, false
		switch {
		case use.Import >= 0 && use.Import < len(j.imports[at]):
			targets := j.imports[at][use.Import].Files
			if len(targets) == 0 {
				continue
			}
			for _, candidate := range targets {
				index := j.index[candidate]
				if j.names[index] == nil {
					continue
				}
				if _, defined := j.names[index][name]; defined && name != "" && usable(index) {
					target = index
					break
				}
			}
			if target < 0 && len(targets) == 1 && usable(j.index[targets[0]]) {
				target = j.index[targets[0]]
			}
		case use.Import == UseSamePackage && name != "":
			for _, sibling := range j.siblings[j.siblingKey(at)] {
				if sibling == at || !usable(sibling) {
					continue
				}
				if _, defined := j.names[sibling][name]; defined {
					// A definition outside the tests comes before one in a test file.
					if target < 0 || j.files[target].category == catTest && j.files[sibling].category != catTest {
						target = sibling
					}
					if j.files[sibling].category != catTest {
						break
					}
				}
			}
			if target < 0 && len(j.definedIn[name]) > 0 && len(j.imports[at]) > 0 {
				imported := j.importedFiles(at)
				for _, candidate := range j.definedIn[name] {
					if imported[candidate] && usable(candidate) {
						target = candidate
						break
					}
				}
			}
		case use.Import == UseMethodByName && name != "":
			if j.methods[at][name] {
				continue
			}
			found := 0
			for _, sibling := range j.siblings[j.siblingKey(at)] {
				if sibling != at && j.methods[sibling][name] && usable(sibling) {
					found++
					target = sibling
				}
			}
			if found == 0 && len(j.methodIn[name]) > 0 && len(j.imports[at]) > 0 {
				imported := j.importedFiles(at)
				for _, candidate := range j.methodIn[name] {
					if imported[candidate] && usable(candidate) {
						found++
						target = candidate
					}
				}
			}
			if found != 1 {
				continue
			}
			byName = true
		}
		if target < 0 || target == at {
			continue
		}
		k := key{use.Symbol, target, name}
		if seen[k] {
			continue
		}
		seen[k] = true
		reference := &linkv1.ArchitectureScanReference{Line: uint32(max(use.Line, 0)), File: j.paths[target], Name: name, ByName: byName}
		if use.Symbol >= 0 && use.Symbol < len(facts.Symbols) {
			from := uint32(use.Symbol)
			reference.FromSymbol = &from
		}
		out = append(out, reference)
	}
	return out
}

// gap adds one thing that the scan could not cover.
func (j *joiner) gap(kind, sentence string, paths []string) {
	if len(paths) == 0 {
		return
	}
	count := len(paths)
	sort.Strings(paths)
	if len(paths) > maxGapPaths {
		paths = paths[:maxGapPaths]
	}
	j.gaps = append(j.gaps, &linkv1.ArchitectureScanGap{Kind: kind, Sentence: sentence, Count: uint32(count), Paths: paths})
}

func plural(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", count, many)
}

// collectGaps says in sentences what the scan could not cover.
func (j *joiner) collectGaps(scan *linkv1.ArchitectureScan) {
	var tooLarge, unreadable, links, budget, failed, binary []string
	unsupported := map[string][]string{}
	var unresolved []string
	for at, file := range scan.Files {
		source := j.files[at]
		switch file.Skipped {
		case skipTooLarge:
			tooLarge = append(tooLarge, file.Path)
		case skipUnreadable:
			switch {
			case source.failed:
				failed = append(failed, file.Path)
			case source.rec.Kind == entrySymlink:
				links = append(links, file.Path)
			default:
				unreadable = append(unreadable, file.Path)
			}
		case skipBudget:
			budget = append(budget, file.Path)
		case skipBinary:
			if file.Category != catAsset {
				binary = append(binary, file.Path)
			}
		case skipUnsupported:
			if file.Category == catCode || file.Category == catTooling {
				unsupported[file.Language] = append(unsupported[file.Language], file.Path)
			}
		}
		for _, imp := range file.Imports {
			if imp.Unresolved {
				unresolved = append(unresolved, file.Path)
				break
			}
		}
	}
	if j.inv.Cut {
		j.gaps = append(j.gaps, &linkv1.ArchitectureScanGap{Kind: "listing", Count: 1,
			Sentence: fmt.Sprintf("The repository tracks more than %d files, and the scan lists only the first %d in path order.", maxListedFiles, maxListedFiles)})
	}
	j.gap("listing", plural(len(j.inv.Submodules), "folder is a submodule of another repository, and the scan did not enter it.", "folders are submodules of other repositories, and the scan did not enter them."), j.inv.Submodules)
	j.gap("listing", plural(len(j.inv.Missing), "tracked file is missing from the working tree and is not listed.", "tracked files are missing from the working tree and are not listed."), j.inv.Missing)
	j.gap("too_large", fmt.Sprintf("%s larger than the limit of %d bytes for one file, and counted without being read.", plural(len(tooLarge), "file is", "files are"), j.bounds.fileBytes), tooLarge)
	j.gap("unread", plural(len(unreadable), "file could not be read.", "files could not be read."), unreadable)
	j.gap("unread", plural(len(links), "symbolic link is listed and was not followed.", "symbolic links are listed and were not followed."), links)
	j.gap("unread", plural(len(binary), "file holds binary content and was not parsed.", "files hold binary content and were not parsed."), binary)
	j.gap("unread", plural(len(failed), "file broke its analyzer and is listed without its definitions.", "files broke their analyzer and are listed without their definitions."), failed)
	if j.timedOut {
		j.gaps = append(j.gaps, &linkv1.ArchitectureScanGap{Kind: "time", Count: uint32(len(budget)),
			Sentence: fmt.Sprintf("The scan stopped reading after its limit of %d seconds, and %s not read.", j.bounds.seconds, plural(len(budget), "file was", "files were"))})
	}
	j.gap("budget", fmt.Sprintf("%s not read, because the scan reached its limit of %d files or %d bytes.", plural(len(budget), "file was", "files were"), j.bounds.files, j.bounds.totalBytes), budget)
	j.gap("unresolved_import", plural(len(unresolved), "file imports something of the repository that the scan could not find.", "files import something of the repository that the scan could not find."), unresolved)
	languages := make([]string, 0, len(unsupported))
	for language := range unsupported {
		languages = append(languages, language)
	}
	sort.Slice(languages, func(a, b int) bool {
		if len(unsupported[languages[a]]) != len(unsupported[languages[b]]) {
			return len(unsupported[languages[a]]) > len(unsupported[languages[b]])
		}
		return languages[a] < languages[b]
	})
	for _, language := range languages {
		paths := unsupported[language]
		j.gap("unsupported_language", fmt.Sprintf("%s written in %s, and the scan has no analyzer for that language.", plural(len(paths), "source file is", "source files are"), language), paths)
	}
	for range j.failures {
		j.gaps = append(j.gaps, &linkv1.ArchitectureScanGap{Kind: "unresolved_import", Count: 1,
			Sentence: "The resolver of one language broke, and the imports of that language lead nowhere."})
	}
}

// slug makes a short identifier of a name: lower case, with dashes for everything else.
func slug(name string) string {
	var out strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			out.WriteRune(r)
			dash = false
		} else if !dash && out.Len() > 0 {
			out.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(out.String(), "-")
}

// baseName returns the last element of a folder, or the fallback for the root.
func baseName(folder, fallback string) string {
	if folder == "" || folder == "." {
		return fallback
	}
	return path.Base(folder)
}
