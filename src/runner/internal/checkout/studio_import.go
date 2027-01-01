package checkout

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previewpackages"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
	"google.golang.org/protobuf/proto"
)

const setupPath = ".lgtm/studio.json"
const importBranch = "lgtm-studio-import"

// Portable data, including the sample site's command, but no accounts, server addresses or machine IDs.
type setupDocument struct {
	ActionTriggers []*web.StudioActionTrigger `json:"actionTriggers,omitempty"`

	// An empty object confirms that the writer checked self-contained pages.
	Loads    previewFiles      `json:"loads,omitzero"`
	Objects  map[string]string `json:"objects,omitempty"`
	Deferred []string          `json:"deferred,omitempty"`
	Index    json.RawMessage   `json:"assets,omitempty"`
	Version  int               `json:"version"`
	Summary  string            `json:"summary"`
	Source   string            `json:"source"`
	Design   string            `json:"design,omitempty"`
	Screens  []string          `json:"screens,omitempty"`
}

func validSetup(d setupDocument) bool {
	if !studioevents.Valid(d.ActionTriggers) || len(d.Deferred) > 6 || len(d.Index) > importlimits.IndexBytes {
		return false
	}
	for _, part := range d.Deferred {
		switch part {
		case "guide", "architecture", "interface", "dependencies", "tests", "design":
		default:
			return false
		}
	}
	if d.Version != 1 || strings.TrimSpace(d.Summary) == "" || len(d.Summary) > 16384 || !utf8.ValidString(d.Summary) || strings.ContainsRune(d.Summary, 0) || !validObjectName(d.Source) || len(d.Screens) > importlimits.Screens {
		return false
	}
	if d.Design != "" && (!designName(d.Design) || !assetName(d.Design)) {
		return false
	}
	for _, file := range d.Screens {
		if !screenName(file) || !assetName(file) {
			return false
		}
	}
	return true
}
func assetName(name string) bool {
	return len(name) <= 240 && ValidPath(name) == nil && !strings.ContainsAny(name, "\\\n\r\t") && utf8.ValidString(name)
}
func designName(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".fig" || ext == ".pen"
}
func screenName(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".html" || ext == ".htm"
}

// SetupAt reads a verified import even when the local branch moved or its
// worktree was removed. The opened checkout, index and refs stay untouched.
func (c *Checkout) SetupAt(ctx context.Context, commit string) (*web.RepositoryInventory, error) {
	if !validObjectName(commit) {
		return nil, notFound()
	}
	// Only a conclusive miss retires the pending result. A failed Git
	// invocation leaves it available for another read.
	raw, code, err := gitRun(ctx, c.git, c.Path, nil, 128, "--no-replace-objects", "rev-parse", "--verify", "--quiet", "--end-of-options", commit+"^{commit}")
	if err != nil || code != 0 && code != 1 {
		return &web.RepositoryInventory{Head: commit, Invalid: true, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE}, nil
	}
	if code == 1 || strings.TrimSpace(string(raw)) != commit {
		return nil, notFound()
	}
	inv := &web.RepositoryInventory{Head: commit}
	c.readSetup(ctx, inv)
	return inv, nil
}

// ImportTestDefinition never follows working-tree files or runs a command from the repository.
func (c *Checkout) ImportTestDefinition(ctx context.Context, head string) *string {
	if !validObjectName(head) {
		return nil
	}
	text, err := testsource.ReadDefinition(ctx, c.git, c.Path, head)
	if err != nil || text == nil || strings.ContainsRune(*text, 0) {
		return nil
	}
	return text
}

// Do not read local credentials, arbitrary JSON, or an untracked replacement.
// View only a bounded document from the selected commit.
func (c *Checkout) readSetup(ctx context.Context, inv *web.RepositoryInventory) {
	inv.SetupRead = c.readCommittedSetup(ctx, inv, new(setupDocument))
	// Older servers only understand Invalid. Never offer a new import on a
	// failed or unsupported read during a rolling upgrade.
	inv.Invalid = inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID &&
		inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING
}

func (c *Checkout) readCommittedSetup(ctx context.Context, inv *web.RepositoryInventory, doc *setupDocument) web.RepositorySetupRead {
	const (
		unreadable = web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE
		invalid    = web.RepositorySetupRead_REPOSITORY_SETUP_READ_INVALID
	)
	if inv.Head == "" {
		return web.RepositorySetupRead_REPOSITORY_SETUP_READ_NO_COMMIT
	}
	if !validObjectName(inv.Head) {
		return unreadable
	}

	// Only a successful, empty tree lookup proves absence. Inspect each
	// component so a symlink or submodule at .lgtm cannot look empty.
	tree := inv.Head
	for _, name := range strings.Split(setupPath, "/") {
		entry, code, err := gitRun(ctx, c.git, c.Path, nil, 512, "--no-replace-objects", "--literal-pathspecs", "ls-tree", "-z", "--full-tree", tree, "--", name)
		if err != nil || code != 0 {
			return unreadable
		}
		if len(entry) == 0 {
			return web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING
		}
		meta, file, ok := strings.Cut(string(entry), "\t")
		fields := strings.Fields(meta)
		if !ok || file != name+"\x00" || len(fields) != 3 || !validObjectName(fields[2]) {
			return unreadable
		}
		if name == ".lgtm" {
			if fields[0] != "040000" || fields[1] != "tree" {
				return invalid
			}
		} else if (fields[0] != "100644" && fields[0] != "100755") || fields[1] != "blob" {
			return invalid
		}
		tree = fields[2]
	}
	b, code, err := gitRun(ctx, c.git, c.Path, nil, setupLimit, "--no-replace-objects", "cat-file", "blob", tree)
	if err != nil || code != 0 {
		return unreadable
	}
	var header struct {
		Version int `json:"version"`
	}
	if len(b) > setupLimit || !utf8.Valid(b) || json.Unmarshal(b, &header) != nil {
		return invalid
	}
	if header.Version > 1 {
		return web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNSUPPORTED
	}
	var d setupDocument
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&d) != nil || !validSetup(d) {
		return invalid
	}
	*doc = d
	inv.ActionTriggers, inv.SetupObject = d.ActionTriggers, tree
	inv.Summary, inv.Source, inv.Design, inv.Screens = d.Summary, d.Source, d.Design, d.Screens
	return c.verifyMemory(ctx, inv, d)
}

func (c *Checkout) CommitSetup(ctx context.Context, req *link.CommitSetup) (*link.GitCommitReply, error) {
	if req.LocalTargetBranch != "" || req.LocalImportCommit != "" {
		return c.advanceLocalImport(ctx, req)
	}
	edit := req.TriggerBranch != ""
	d := setupDocument{ActionTriggers: req.ActionTriggers, Version: 1, Summary: req.Summary, Source: req.Head, Design: req.Design, Screens: req.Screens}
	// A manual setup targets the main checkout. An automatic one must
	// name a worktree branch. Apply the same no-symlink rule to both.
	guard := *c
	guard.ReadOnly = true
	automatic := req.ImportBranch != ""
	if automatic == c.ReadOnly || edit && automatic || !edit && !validSetup(d) || guard.writableAt(setupPath) != nil {
		return nil, readOnly()
	}
	release, ok := c.BeginGitRemote()
	if !ok {
		return nil, gitFailed()
	}
	defer release()
	var pending *link.GitChange
	if automatic || edit {
		branch := req.ImportBranch
		if edit {
			branch = req.TriggerBranch
		}
		status, err := c.Status(ctx, &link.GitStatus{})
		if err != nil {
			return nil, err
		}
		if automatic && len(status.Changes) == 1 && status.Changes[0].Path == setupPath {
			// A cancelled commit can leave just the generated setup. Defer
			// acceptance until we can compare the exact bytes below.
			change := status.Changes[0]
			switch change.Index + change.Worktree {
			case "??", "A ":
				if req.PreviousSetupSource == "" {
					pending = change
				}
			case " M", "M ":
				if req.PreviousSetupSource != "" && (req.RequireGuide || importdestination.IsLocalBranch(branch)) {
					pending = change
				}
			}
		}
		if status.GetBranch() != branch || status.Truncated || status.Merge != nil || len(status.Changes) != 0 && pending == nil {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The import branch changed. Scan again.")
		}
	}
	if head, ok := c.resolveCommit(ctx, "HEAD"); !ok || head != req.Head {
		return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The checkout changed. Scan again.")
	}
	if automatic && req.PreviousSetupSource != "" {
		prior := &web.RepositoryInventory{Head: req.Head}
		c.readSetup(ctx, prior)
		if prior.Invalid || prior.Source != req.PreviousSetupSource {
			return nil, readOnly()
		}
		if len(d.ActionTriggers) == 0 {
			d.ActionTriggers = prior.ActionTriggers
		}
	}
	if edit {
		prior := &web.RepositoryInventory{Head: req.Head}
		if c.readCommittedSetup(ctx, prior, &d) != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID {
			return nil, readOnly()
		}
		d.ActionTriggers = req.ActionTriggers
		if !validSetup(d) {
			return nil, readOnly()
		}
	}
	for _, file := range append(slices.Clone(req.Screens), req.Design) {
		if file == "" {
			continue
		}
		mode, err := c.gitRead(ctx, "--literal-pathspecs", "ls-tree", "-z", req.Head, "--", file)
		if err != nil || !bytes.HasPrefix(mode, []byte("100")) || !bytes.HasSuffix(mode, []byte("\t"+file+"\x00")) {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_OTHER, "Choose a tracked design or screen and a shorter summary.")
		}
	}
	if !edit && (req.RequireGuide || len(req.AssetPaths) > 0 || len(req.Screens) > 0 || req.Design != "") {
		paths := append(slices.Clone(req.AssetPaths), req.Screens...)
		if req.Design != "" {
			paths = append(paths, req.Design)
		}
		slices.Sort(paths)
		paths = slices.Compact(paths)
		if req.RequireGuide {
			paths = append(paths, guideFile)
		}
		objects, ok := c.importObjects(ctx, req.Head, paths)
		if !ok {
			return nil, readOnly()
		}
		for _, p := range paths {
			if objects[p] == "" {
				return nil, readOnly()
			}
		}
		files, err := c.previewFiles(ctx, req.Head, paths, objects)
		if err != nil {
			return nil, err
		}
		d.Loads = files
		d.Objects = objects
		d.Index = req.AssetIndex
		d.Deferred = req.DeferredParts
		check := &web.RepositoryInventory{Head: req.Head}
		if !validSetup(d) || c.verifyMemory(ctx, check, d) != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID || req.RequireGuide && check.RepositoryGuide == "" {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_OTHER, "Commit a nonempty repository guide of at most 16 KiB and verify the recorded paths.")
		}
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil || len(data) >= setupLimit {
		return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_OTHER, "Choose a tracked design or screen and a shorter summary.")
	}
	data = append(data, '\n')
	if info, err := c.root.Lstat(".lgtm"); err == nil && !info.IsDir() {
		return nil, readOnly()
	} else if os.IsNotExist(err) {
		if err = c.root.Mkdir(".lgtm", 0755); err != nil {
			return nil, gitFailed()
		}
	}
	// An import may upgrade its own committed basic document only in a clean worktree.
	if pending == nil && (edit || automatic && req.PreviousSetupSource != "" && (req.RequireGuide || importdestination.IsLocalBranch(req.ImportBranch))) {
		// Git status can miss an assume-unchanged entry. Check the actual
		// file against the selected commit before replacing it atomically.
		info, err := c.root.Lstat(setupPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() > setupLimit {
			return nil, readOnly()
		}
		expected, code, err := gitRun(ctx, c.git, c.Path, nil, setupLimit, "cat-file", "blob", req.Head+":"+setupPath)
		if err != nil || code != 0 {
			return nil, gitFailed()
		}
		actual, err := c.root.ReadFile(setupPath)
		if err != nil || !bytes.Equal(actual, expected) {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The basic setup changed. Scan again.")
		}
		if err := c.replace(setupPath, data, 0644, expected); err != nil {
			return nil, err
		}
	}
	// Create exclusively. A retry after a failed commit may use the exact same file.
	prior, err := c.root.Lstat(setupPath)
	if err == nil {
		if !prior.Mode().IsRegular() || prior.Size() != int64(len(data)) || pending != nil && prior.Mode().Perm()&0111 != 0 {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_EXISTS, "The Studio setup already exists.")
		}
		got, err := c.root.ReadFile(setupPath)
		if err != nil || !bytes.Equal(got, data) {
			return nil, readOnly()
		}
		if pending != nil && (pending.Index == "M" || pending.Index == "A") {
			staged, code, err := gitRun(ctx, c.git, c.Path, nil, setupLimit, "--no-replace-objects", "cat-file", "blob", ":"+setupPath)
			if err != nil || code != 0 || !bytes.Equal(staged, data) {
				return nil, readOnly()
			}
		}
	} else if os.IsNotExist(err) && pending == nil {
		f, err := c.root.OpenFile(setupPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return nil, gitFailed()
		}
		_, err = f.Write(data)
		closed := f.Close()
		if err != nil || closed != nil {
			return nil, gitFailed()
		}
	} else {
		return nil, readOnly()
	}
	// Keep ordinary changes to the main checkout prohibited. This private
	// handle can commit only the setup document.
	writer := *c
	writer.ReadOnly = false
	return writer.Commit(ctx, &link.GitCommit{Message: "Import repository setup into LGTM Studio", OnlyPaths: []string{setupPath}, Identity: req.Identity})
}

// The import exception may only publish one new regular file on top of the
// existing branch tip. Never include other local commits or a merge.
func (c *Checkout) SetupCommit(ctx context.Context, head, parent string) bool {
	if !validObjectName(head) || !validObjectName(parent) {
		return false
	}
	line, err := c.gitRead(ctx, "rev-list", "--parents", "-1", head)
	if err != nil || strings.TrimSpace(string(line)) != head+" "+parent {
		return false
	}
	delta, err := c.gitRead(ctx, "diff-tree", "--no-commit-id", "--raw", "-r", "--no-renames", "-z", parent, head)
	if err != nil || bytes.Count(delta, []byte{0}) != 2 || !bytes.HasPrefix(delta, []byte(":000000 100644 ")) || !bytes.HasSuffix(delta, []byte(" A\x00"+setupPath+"\x00")) {
		return false
	}
	inv := &web.RepositoryInventory{Head: head}
	c.readSetup(ctx, inv)
	return inv.Source == parent && inv.Summary != ""
}

var sourceExtensions = map[string]bool{".go": true, ".ts": true, ".tsx": true, ".jsx": true, ".js": true, ".mjs": true, ".rs": true, ".java": true, ".py": true, ".c": true, ".h": true, ".cpp": true, ".cs": true, ".rb": true, ".swift": true, ".php": true, ".vue": true, ".svelte": true, ".kt": true, ".dart": true, ".css": true, ".html": true, ".proto": true, ".ex": true}
var importLine = regexp.MustCompile(`(?m)^\s*(?:import\s+(?:[^'"\n]*?\s+from\s+)?|export\s+[^\n]*?\s+from\s+|from\s+|(?:const|let|var)\s+\w+\s*=\s*require\(|#include\s*|(?:\w+\s+)?)["']([A-Za-z0-9_./@-]+)["']|^\s*(?:from|import)\s+([A-Za-z_][A-Za-z0-9_.]*)`)

// SetupInventory checks repository chat entry without opening source files,
// discovering components or loading a test definition.
func (c *Checkout) SetupInventory(ctx context.Context) (*web.RepositoryInventory, error) {
	status, err := c.Status(ctx, &link.GitStatus{})
	if err != nil {
		return nil, err
	}
	inv := &web.RepositoryInventory{Head: status.Head, Branch: status.GetBranch(), Changed: len(status.Changes) > 0 || status.Truncated}
	if u := status.Upstream; u != nil {
		inv.Upstream = &web.GitUpstream{Remote: u.Remote, Ref: u.Ref}
	}
	c.readSetup(ctx, inv)
	if err := c.studioWorkflows(ctx, inv); err != nil {
		return nil, err
	}
	inv.IsolatedSetup = true
	inv.TargetedImport = true
	remotes, remoteErr := c.gitRead(ctx, "remote")
	inv.LocalImportDelivery = remoteErr == nil && len(remotes) == 0
	if !inv.LocalImportDelivery && inv.Branch != "" && inv.Branch != importdestination.Branch {
		fetch, fe := c.gitRead(ctx, "remote", "get-url", "--all", "origin")
		push, pe := c.gitRead(ctx, "remote", "get-url", "--push", "--all", "origin")
		name := importdestination.Repository(strings.TrimSuffix(string(fetch), "\n"))
		if fe == nil && pe == nil && name != "" && name == importdestination.Repository(strings.TrimSuffix(string(push), "\n")) {
			inv.ImportGithubRepository = name
		}
	}
	inv.ImportTip, _ = c.resolveCommit(ctx, "refs/heads/"+importBranch)
	if inv.ImportTip != "" && inv.ImportTip != inv.Head && inv.Summary != "" {
		inv.TargetedImport = MergedImportTip(inv.ImportTip, inv.Head, func(args ...string) (string, error) {
			b, e := c.gitRead(ctx, append([]string{"--no-replace-objects"}, args...)...)
			return strings.TrimSuffix(string(b), "\n"), e
		})
	}
	return inv, nil
}

const (
	scanPathBudget = 8 << 20
	// The counts and the dependencies each read at most this many files and bytes. A larger repository gets partial results.
	scanFileLimit  = 20000
	scanByteBudget = 128 << 20
	// A larger file is not read.
	scanFileBytes = 256 << 10
)

func (c *Checkout) RepositoryScan(ctx context.Context) (*web.RepositoryInventory, error) {
	return c.scanRepository(ctx, false, scanPathBudget)
}

func (c *Checkout) scanRepository(ctx context.Context, committed bool, remaining int) (*web.RepositoryInventory, error) {
	source := scanSource{checkout: c}
	if committed {
		source.testFiles = map[string]bool{}
	}
	inv, err := c.SetupInventory(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(inv.Settings, ".lgtm/tests.json") && validObjectName(inv.Head) {
		inv.TestMarkers, _ = testsource.ImportMarkers(ctx, c.git, c.Path, inv.Head)
	}
	// Index tracked paths only. Never execute a build, parse a user script, or read ignored files.
	firstTestOmitted, firstScreenOmitted := map[string]string{}, map[string]string{}
	groups := map[string]*web.ArchitectureComponent{}
	packages := previewpackages.Files{}
	sources := map[string]string{}
	var files []string
	// Only retained paths and their terminators spend the path budget.
	// Keep checking the tail for groups with omitted files. Root files,
	// for example, can appear on either side of a large directory.
	err = source.indexPaths(ctx, inv.Head, committed, func(file string) bool {
		if !assetName(file) {
			return false
		}
		if len(file)+1 > remaining {
			remaining = 0
			inv.Partial = true
			if g := groups[importpaths.Group(file)]; g != nil && !(g.TestsPartial && g.ScreensPartial) && importSourceFile(file) {
				unread := unreadCounts(file)
				if unread.testsPartial && !g.TestsPartial {
					g.TestsPartial = true
					firstTestOmitted[g.Name] = file
				}
				if unread.screensPartial && !g.ScreensPartial {
					g.ScreensPartial = true
					firstScreenOmitted[g.Name] = file
				}
			}
			return false
		}
		remaining -= len(file) + 1
		if file == setupPath || studioDefinition(file) || file == ".lgtm/tests.json" || file == "AGENTS.md" {
			inv.Settings = append(inv.Settings, file)
		}
		if designName(file) && len(inv.Designs) < 24 {
			inv.Designs = append(inv.Designs, file)
		}
		if screenName(file) && len(inv.Mockups) < 32 {
			inv.Mockups = append(inv.Mockups, file)
		}
		base := path.Base(file)
		manifest := committed && packageDeclaration(base)
		if committed && (manifest || packageMarker(base)) {
			packages[file] = nil
		}
		if !importSourceFile(file) {
			return manifest || file == "go.mod"
		}
		group := importpaths.Group(file)
		g := groups[group]
		if g == nil {
			if len(groups) >= 80 || len(group) > 100 {
				inv.Partial = true
				return false
			}
			g = &web.ArchitectureComponent{Name: group}
			groups[group] = g
			inv.Components = append(inv.Components, g)
		}
		if len(g.Examples) < 4 {
			g.Examples = append(g.Examples, file)
		}
		inv.Files++
		g.Files++
		files = append(files, file)
		sources[file] = group
		sources[strings.TrimSuffix(file, path.Ext(file))] = group
		sources[path.Dir(file)] = group
		return true
	})
	if err != nil {
		return nil, err
	}
	var module string
	if b := source.sample("go.mod", 16384); b != nil {
		fields := strings.Fields(string(b))
		if len(fields) > 1 && fields[0] == "module" {
			module = fields[1] + "/"
		}
	}
	folders := productFolders(inv, files, sources)
	views := source.countTestsAndScreens(ctx, inv, groups, files, sources, folders)
	budget, readable := scanByteBudget, 0
	for ; readable < len(files) && readable < scanFileLimit; readable++ {
		size := source.size(files[readable])
		if size > scanFileBytes {
			continue
		}
		if size > int64(budget) {
			break
		}
		budget -= int(size)
	}
	inv.Partial = inv.Partial || readable < len(files)
	type sourceFacts struct {
		read    bool
		lines   uint32
		targets []string
	}
	facts := make([]sourceFacts, readable)
	sideBySide(readable, func(i int) {
		if ctx.Err() != nil {
			return
		}
		b := source.sample(files[i], scanFileBytes)
		if b == nil {
			return
		}
		f := sourceFacts{read: true, lines: uint32(bytes.Count(b, []byte("\n")))}
		if len(b) > 0 && b[len(b)-1] != '\n' {
			f.lines++
		}
		for _, match := range importLine.FindAllSubmatch(b, 256) {
			target := string(match[1])
			if target == "" {
				target = strings.ReplaceAll(string(match[2]), ".", "/")
			}
			f.targets = append(f.targets, target)
		}
		facts[i] = f
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for i, f := range facts {
		if !f.read {
			inv.Partial = true
			continue
		}
		file := files[i]
		g := groups[sources[file]]
		g.Lines += f.lines
		for _, target := range f.targets {
			if strings.HasPrefix(target, ".") {
				target = path.Join(path.Dir(file), target)
			} else if module != "" && strings.HasPrefix(target, module) {
				target = strings.TrimPrefix(target, module)
			}
			dep := sources[target]
			if dep == "" {
				dep = sources[strings.TrimSuffix(target, path.Ext(target))]
			}
			if dep != "" && dep != g.Name && !slices.Contains(g.Dependencies, dep) {
				g.Dependencies = append(g.Dependencies, dep)
			}
		}
	}
	// A long asset index follows the reply as bytes, so it takes no room from the components.
	index := inv.AssetIndex
	if len(index) > importlimits.InlineBytes {
		inv.AssetIndex = nil
	}
	defer func() { inv.AssetIndex = index }()
	for proto.Size(inv) > 58<<10 && len(inv.Components) > 0 {
		inv.Partial = true
		inv.Components = inv.Components[:len(inv.Components)-1]
	}
	// Only the components retained by the original size trim receive package data.
	if committed {
		for file := range packages {
			packages[file] = source.blobs[file]
		}
		addPreviewPackages(inv, packages, files, sources, views, folders)
	}
	// The bounded reply keeps whole components before optional subdivisions.
	for _, name := range slices.Sorted(maps.Keys(folders)) {
		group := importpaths.Group(name + "/")
		g := groups[group]
		if g == nil || !slices.Contains(inv.Components, g) {
			continue
		}
		folder := folders[name]
		// A folder's entries are contiguous. Only folders containing the
		// first omitted candidate can straddle the path limit.
		folder.TestsPartial = folder.TestsPartial || strings.HasPrefix(firstTestOmitted[group], name+"/")
		folder.ScreensPartial = folder.ScreensPartial || strings.HasPrefix(firstScreenOmitted[group], name+"/")
		g.Subpaths = append(g.Subpaths, folder)
		if proto.Size(inv) > 58<<10 {
			g.Subpaths = g.Subpaths[:len(g.Subpaths)-1]
			inv.Partial = true
			break
		}
	}
	// The totals follow the components that the reply keeps.
	inv.Tests, inv.ScreenFiles = 0, 0
	for _, g := range inv.Components {
		inv.Tests += g.Tests
		inv.ScreenFiles += g.Screens
	}
	if committed {
		source.discoveryFacts(inv, packages, files, views)
	}
	return inv, nil
}
func (c *Checkout) sampleSource(name string, limit int64) []byte {
	info, err := c.root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil
	}
	f, err := c.root.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit || bytes.IndexByte(b, 0) >= 0 {
		return nil
	}
	return b
}

// MergedImportTip recognizes a previously delivered setup. An arbitrary
// ancestor, an unrelated branch, or a changed setup must never be taken over.
// An import published as one commit leaves two such tips: the local branch, and the
// published commit, which has a second parent after GitHub squashed the last one.
func MergedImportTip(tip, base string, read func(...string) (string, error)) bool {
	if !validObjectName(tip) || !validObjectName(base) {
		return false
	}
	_, err := read("merge-base", "--is-ancestor", tip, base)
	if err != nil && !deliveredContent(tip, base, read) {
		return false
	}
	line, err := read("rev-list", "--parents", "-1", tip)
	fields := strings.Fields(line)
	if err != nil || len(fields) != 2 && len(fields) != 3 || fields[0] != tip || !validObjectName(fields[1]) {
		return false
	}
	data, err := read("cat-file", "blob", tip+":"+setupPath)
	var d setupDocument
	if err != nil || len(data) > setupLimit || json.Unmarshal([]byte(data), &d) != nil || !validSetup(d) {
		return false
	}
	if !validObjectName(d.Objects[guideFile]) {
		return false
	}
	current, err := read("cat-file", "blob", base+":"+setupPath)
	if err != nil || current != data {
		return false
	}
	if len(fields) == 3 || d.Source != fields[1] {
		_, ok := ImportHistory(fields[len(fields)-1], tip, read)
		return ok
	}
	delta, err := read("diff-tree", "--no-commit-id", "--raw", "-r", "--no-renames", "-z", fields[1], tip)
	if err != nil || strings.Count(delta, "\x00") != 2 {
		return false
	}
	return strings.HasPrefix(delta, ":000000 100644 ") && strings.HasSuffix(delta, " A\x00"+setupPath+"\x00") ||
		strings.HasPrefix(delta, ":100644 100644 ") && strings.HasSuffix(delta, " M\x00"+setupPath+"\x00")
}

// deliveredContent finds a commit in the history of the base that has the setup of the tip and every
// path of the import as the tip has it. Other paths may differ, because the base can move on before
// GitHub squashes or rebases an import.
func deliveredContent(tip, base string, read func(...string) (string, error)) bool {
	setup, err := read("rev-parse", "--verify", tip+":"+setupPath)
	if err != nil || !validObjectName(setup) {
		return false
	}
	history, err := read("rev-list", base, "--", setupPath)
	if err != nil {
		return false
	}
	for commit := range strings.FieldsSeq(history) {
		if same, err := read("rev-parse", "--verify", commit+":"+setupPath); err != nil || same != setup {
			continue
		}
		start, err := read("merge-base", tip, commit)
		if err != nil {
			continue
		}
		if _, ok := ImportHistory(start, tip, read); !ok {
			continue
		}
		changed, err := changedPaths(start, tip, read)
		if err != nil {
			continue
		}
		differs, err := changedPaths(commit, tip, read)
		if err == nil && !slices.ContainsFunc(changed, func(name string) bool { return slices.Contains(differs, name) }) {
			return true
		}
	}
	return false
}

func changedPaths(from, to string, read func(...string) (string, error)) ([]string, error) {
	out, err := read("diff", "--no-ext-diff", "--no-textconv", "--name-only", "--no-renames", "-z", from, to, "--")
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), err
}

// studioDefinition reports whether a file is an agent profile or a workflow of the repository.
func studioDefinition(file string) bool {
	agents, _ := path.Match(".lgtm/agents/*/agent.yaml", file)
	workflows, _ := path.Match(".lgtm/workflows/*.json", file)
	return agents || workflows
}
