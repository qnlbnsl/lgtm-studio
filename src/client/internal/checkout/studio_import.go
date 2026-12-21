package checkout

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/testsource"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"google.golang.org/protobuf/proto"
)

const setupPath = ".lgtm/studio.json"

// Portable data, never a command, an account, a server address or a machine ID.
type setupDocument struct {
	Objects  map[string]string `json:"objects,omitempty"`
	Deferred []string          `json:"deferred,omitempty"`
	Index    json.RawMessage   `json:"assets,omitempty"`
	Basic    bool              `json:"basic,omitempty"`
	Version  int               `json:"version"`
	Summary  string            `json:"summary"`
	Source   string            `json:"source"`
	Design   string            `json:"design,omitempty"`
	Screens  []string          `json:"screens,omitempty"`
}

func validSetup(d setupDocument) bool {
	if len(d.Deferred) > 6 || len(d.Index) > 384<<10 {
		return false
	}
	for _, part := range d.Deferred {
		switch part {
		case "guide", "architecture", "interface", "dependencies", "tests", "design":
		default:
			return false
		}
	}
	if d.Version != 1 || strings.TrimSpace(d.Summary) == "" || len(d.Summary) > 16384 || !utf8.ValidString(d.Summary) || strings.ContainsRune(d.Summary, 0) || !validObjectName(d.Source) || len(d.Screens) > 64 {
		return false
	}
	if d.Basic && (d.Design != "" || len(d.Screens) != 0 || d.Summary != basicSummary) {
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
	inv.SetupRead = c.readCommittedSetup(ctx, inv)
	// Older servers only understand Invalid. Never offer a new import on a
	// failed or unsupported read during a rolling upgrade.
	inv.Invalid = inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID &&
		inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING
}

func (c *Checkout) readCommittedSetup(ctx context.Context, inv *web.RepositoryInventory) web.RepositorySetupRead {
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
		entry, code, err := gitRun(ctx, c.git, c.Path, nil, 512, "--literal-pathspecs", "ls-tree", "-z", "--full-tree", tree, "--", name)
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
	b, code, err := gitRun(ctx, c.git, c.Path, nil, setupLimit, "cat-file", "blob", tree)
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
	inv.BasicSetup = d.Basic
	inv.Summary, inv.Source, inv.Design, inv.Screens = d.Summary, d.Source, d.Design, d.Screens
	if !c.verifyMemory(ctx, inv, d) {
		return invalid
	}
	return web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID
}

func (c *Checkout) CommitSetup(ctx context.Context, req *link.CommitSetup) (*link.GitCommitReply, error) {
	if req.LocalTargetBranch != "" || req.LocalImportCommit != "" || req.BasicOnly {
		return c.advanceLocalImport(ctx, req)
	}
	if req.BasicBaseBranch != "" {
		return c.basicImport(ctx, req)
	}
	d := setupDocument{Version: 1, Summary: req.Summary, Source: req.Head, Design: req.Design, Screens: req.Screens}
	// A manual setup targets the main checkout. An automatic one must
	// name a worktree branch. Apply the same no-symlink rule to both.
	guard := *c
	guard.ReadOnly = true
	automatic := req.ImportBranch != ""
	if automatic == c.ReadOnly || !validSetup(d) || guard.writableAt(setupPath) != nil {
		return nil, readOnly()
	}
	release, ok := c.BeginGitRemote()
	if !ok {
		return nil, gitFailed()
	}
	defer release()
	if automatic {
		status, err := c.Status(ctx, &link.GitStatus{})
		if err != nil {
			return nil, err
		}
		if status.GetBranch() != req.ImportBranch || status.Truncated || len(status.Changes) != 0 {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The import branch changed. Scan again.")
		}
	}
	if head, ok := c.resolveCommit(ctx, "HEAD"); !ok || head != req.Head {
		return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The checkout changed. Scan again.")
	}
	for _, file := range append(slices.Clone(d.Screens), d.Design) {
		if file == "" {
			continue
		}
		mode, err := c.gitRead(ctx, "--literal-pathspecs", "ls-tree", "-z", req.Head, "--", file)
		if err != nil || !bytes.HasPrefix(mode, []byte("100")) || !bytes.HasSuffix(mode, []byte("\t"+file+"\x00")) {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_OTHER, "Choose a tracked design or screen and a shorter summary.")
		}
	}
	if automatic && (req.RequireGuide || len(req.AssetPaths) > 0) {
		paths := slices.Clone(req.AssetPaths)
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
		d.Objects = objects
		d.Index = req.AssetIndex
		d.Deferred = req.DeferredParts
		check := &web.RepositoryInventory{Head: req.Head}
		if !validSetup(d) || !c.verifyMemory(ctx, check, d) || req.RequireGuide && check.RepositoryGuide == "" {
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
	if automatic && req.ImportBranch == importBranch {
		prior := &web.RepositoryInventory{Head: req.Head}
		c.readSetup(ctx, prior)
		if prior.BasicSetup || req.PreviousSetupSource != "" && prior.Source == req.PreviousSetupSource && prior.Summary != "" && !prior.Invalid {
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
			if err := c.replace(setupPath, data, 0644); err != nil {
				return nil, err
			}
		}
	}
	// Create exclusively. A retry after a failed commit may use the exact same file.
	prior, err := c.root.Lstat(setupPath)
	if err == nil {
		if !prior.Mode().IsRegular() || prior.Size() != int64(len(data)) {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_EXISTS, "The Studio setup already exists.")
		}
		got, err := c.root.ReadFile(setupPath)
		if err != nil || !bytes.Equal(got, data) {
			return nil, readOnly()
		}
	} else if os.IsNotExist(err) {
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

// A test case is counted by a bounded line pattern in a file that is named like a test file.
// This is an estimate input, not a test discovery, and it runs no code.
var testCase = regexp.MustCompile(`(?m)^\s*(?:func\s+Test\w|def\s+test_|async\s+def\s+test_|fn\s+test_|#\[(?:tokio::)?test\]|@Test\b|(?:it|test)(?:\.(?:only|skip|concurrent))?\s*\(|(?:it|test)\.each\b)`)

func testFileName(file string) bool {
	base := path.Base(file)
	l := strings.ToLower(base)
	return strings.HasSuffix(l, "_test.go") || strings.Contains(l, ".test.") || strings.Contains(l, ".spec.") ||
		strings.HasPrefix(l, "test_") || strings.HasSuffix(l, "_test.py") || strings.HasSuffix(base, "Test.java") ||
		strings.HasSuffix(base, "Tests.cs") || strings.HasSuffix(base, "Test.kt") || strings.HasSuffix(l, "_test.rb") || strings.HasSuffix(l, "_spec.rb") ||
		strings.Contains("/"+file, "/tests/") || strings.Contains("/"+file, "/__tests__/")
}

// A screen is a page or a view file of a user interface framework, found by its folder and extension.
func screenFile(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".tsx", ".jsx", ".vue", ".svelte", ".html", ".dart", ".swift", ".kt":
	default:
		return false
	}
	if testFileName(file) || strings.HasSuffix(strings.ToLower(file), ".stories.tsx") {
		return false
	}
	for _, dir := range strings.Split(path.Dir(file), "/") {
		switch strings.ToLower(dir) {
		case "screens", "pages", "views", "routes":
			return true
		}
	}
	return false
}

func groupName(file string) string {
	parts := strings.Split(file, "/")
	if len(parts) == 1 {
		return "Root"
	}
	if len(parts) >= 3 && slices.Contains([]string{"src", "packages", "apps", "libs", "services", "crates", "cmd", "internal"}, parts[0]) {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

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
	if inv.ImportTip != "" && inv.ImportTip != inv.Head && inv.Summary != "" && !inv.BasicSetup {
		inv.TargetedImport = MergedImportTip(inv.ImportTip, inv.Head, func(args ...string) (string, error) {
			b, e := c.gitRead(ctx, append([]string{"--no-replace-objects"}, args...)...)
			return strings.TrimSuffix(string(b), "\n"), e
		})
	}
	return inv, nil
}

func (c *Checkout) RepositoryScan(ctx context.Context) (*web.RepositoryInventory, error) {
	inv, err := c.SetupInventory(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(inv.Settings, ".lgtm/tests.json") && validObjectName(inv.Head) {
		inv.TestMarkers, _ = testsource.ImportMarkers(ctx, c.git, c.Path, inv.Head)
	}
	// Index tracked paths only. Never execute a build, parse a user script, or read ignored files.
	const limit = 8 << 20
	paths, code, err := gitRun(ctx, c.git, c.Path, nil, limit, "ls-files", "-z", "--cached")
	if err != nil || code != 0 {
		return nil, gitFailed()
	}
	if len(paths) >= limit {
		inv.Partial = true
		paths = paths[:max(0, bytes.LastIndexByte(paths, 0))]
	}
	groups := map[string]*web.ArchitectureComponent{}
	sources := map[string]string{}
	var files []string
	for _, file := range strings.Split(string(paths), "\x00") {
		if file == "" || !assetName(file) {
			continue
		}
		if file == setupPath || file == ".lgtm/build-loop.json" || file == ".lgtm/tests.json" || file == "AGENTS.md" {
			inv.Settings = append(inv.Settings, file)
		}
		if designName(file) && len(inv.Designs) < 24 {
			inv.Designs = append(inv.Designs, file)
		}
		if screenName(file) && len(inv.Mockups) < 32 {
			inv.Mockups = append(inv.Mockups, file)
		}
		if !sourceExtensions[strings.ToLower(path.Ext(file))] || strings.HasPrefix(file, "third_party/") || strings.Contains("/"+file, "/vendor/") || strings.Contains("/"+file, "/node_modules/") || strings.Contains(file, "/gen/") || strings.Contains(file, ".min.") {
			continue
		}
		group := groupName(file)
		g := groups[group]
		if g == nil {
			if len(groups) >= 80 || len(group) > 100 {
				inv.Partial = true
				continue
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
		if screenFile(file) {
			g.Screens++
			inv.ScreenFiles++
		}
		files = append(files, file)
		sources[file] = group
		sources[strings.TrimSuffix(file, path.Ext(file))] = group
		sources[path.Dir(file)] = group
	}
	var module string
	if b := c.sampleSource("go.mod", 16384); b != nil {
		fields := strings.Fields(string(b))
		if len(fields) > 1 && fields[0] == "module" {
			module = fields[1] + "/"
		}
	}
	budget := 32 << 20
	for i, file := range files {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if i >= 6000 || budget <= 0 {
			inv.Partial = true
			break
		}
		b := c.sampleSource(file, 256<<10)
		if b == nil {
			inv.Partial = true
			continue
		}
		budget -= len(b)
		g := groups[sources[file]]
		if len(b) > 0 {
			g.Lines += uint32(bytes.Count(b, []byte("\n")))
			if b[len(b)-1] != '\n' {
				g.Lines++
			}
		}
		if testFileName(file) {
			n := uint32(len(testCase.FindAllIndex(b, 5000)))
			g.Tests += n
			inv.Tests += n
		}
		for _, match := range importLine.FindAllSubmatch(b, 256) {
			target := string(match[1])
			if target == "" {
				target = strings.ReplaceAll(string(match[2]), ".", "/")
			}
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
	for proto.Size(inv) > 58<<10 && len(inv.Components) > 0 {
		inv.Partial = true
		inv.Components = inv.Components[:len(inv.Components)-1]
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
func MergedImportTip(tip, base string, read func(...string) (string, error)) bool {
	if !validObjectName(tip) || !validObjectName(base) {
		return false
	}
	if _, err := read("merge-base", "--is-ancestor", tip, base); err != nil {
		return false
	}
	line, err := read("rev-list", "--parents", "-1", tip)
	fields := strings.Fields(line)
	if err != nil || len(fields) != 2 || fields[0] != tip || !validObjectName(fields[1]) {
		return false
	}
	data, err := read("cat-file", "blob", tip+":"+setupPath)
	var d setupDocument
	if err != nil || len(data) > setupLimit || json.Unmarshal([]byte(data), &d) != nil || !validSetup(d) || d.Source != fields[1] {
		return false
	}
	if d.Basic {
		want, err := BasicSetupJSON(fields[1])
		if err != nil || data != want {
			return false
		}
	} else if !validObjectName(d.Objects[guideFile]) {
		return false
	}
	current, err := read("cat-file", "blob", base+":"+setupPath)
	if err != nil || current != data {
		return false
	}
	delta, err := read("diff-tree", "--no-commit-id", "--raw", "-r", "--no-renames", "-z", fields[1], tip)
	if err != nil || strings.Count(delta, "\x00") != 2 {
		return false
	}
	return strings.HasPrefix(delta, ":000000 100644 ") && strings.HasSuffix(delta, " A\x00"+setupPath+"\x00") ||
		!d.Basic && strings.HasPrefix(delta, ":100644 100644 ") && strings.HasSuffix(delta, " M\x00"+setupPath+"\x00")
}
