package langs

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// fakeRepo is a Repository that holds its files in memory.
type fakeRepo struct {
	files map[string]string
	paths []string
	facts map[string]*architecture.FileFacts
}

func newRepo(files map[string]string) *fakeRepo {
	repo := &fakeRepo{files: files, facts: map[string]*architecture.FileFacts{}}
	for name := range files {
		repo.paths = append(repo.paths, name)
	}
	sort.Strings(repo.paths)
	for _, name := range repo.paths {
		language := architecture.LanguageOf(name)
		if analyzer := architecture.AnalyzerFor(language); analyzer != nil {
			repo.facts[name] = analyzer.Analyze(name, language, []byte(files[name]))
		}
	}
	return repo
}

func (r *fakeRepo) Has(name string) bool { _, ok := r.files[name]; return ok }
func (r *fakeRepo) Files() []string      { return r.paths }
func (r *fakeRepo) InFolder(folder string) []string {
	var out []string
	for _, name := range r.paths {
		dir := path.Dir(name)
		if dir == "." {
			dir = ""
		}
		if dir == folder {
			out = append(out, name)
		}
	}
	return out
}
func (r *fakeRepo) ReadSmall(name string) []byte {
	text, ok := r.files[name]
	if !ok {
		return nil
	}
	return []byte(text)
}
func (r *fakeRepo) Facts(name string) *architecture.FileFacts { return r.facts[name] }
func (r *fakeRepo) Language(name string) string               { return architecture.LanguageOf(name) }

// analyze runs the registered analyzer of a path over a text.
func analyze(t *testing.T, name, text string) *architecture.FileFacts {
	t.Helper()
	language := architecture.LanguageOf(name)
	analyzer := architecture.AnalyzerFor(language)
	if analyzer == nil {
		t.Fatalf("no analyzer answers for %s (%s)", name, language)
	}
	facts := analyzer.Analyze(name, language, []byte(text))
	if facts == nil {
		t.Fatalf("the analyzer of %s returned nil", name)
	}
	return facts
}

// realFile reads a file of this repository by its path from the root, or skips the test.
func realFile(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", filepath.FromSlash(name)))
	if err != nil {
		t.Skipf("%s is not in this checkout: %v", name, err)
	}
	return content
}

func importOf(facts *architecture.FileFacts, spec string) *architecture.Import {
	for at := range facts.Imports {
		if facts.Imports[at].Spec == spec {
			return &facts.Imports[at]
		}
	}
	return nil
}

func importIndex(facts *architecture.FileFacts, spec string) int {
	for at := range facts.Imports {
		if facts.Imports[at].Spec == spec {
			return at
		}
	}
	return -1
}

func wantImport(t *testing.T, facts *architecture.FileFacts, spec, alias string, names ...string) {
	t.Helper()
	imp := importOf(facts, spec)
	if imp == nil {
		t.Errorf("the import %q is missing; the imports are %v", spec, specs(facts))
		return
	}
	if imp.Alias != alias {
		t.Errorf("the import %q has the alias %q, want %q", spec, imp.Alias, alias)
	}
	if len(names) == 0 && len(imp.Names) == 0 {
		return
	}
	if !slices.Equal(imp.Names, names) {
		t.Errorf("the import %q binds %v, want %v", spec, imp.Names, names)
	}
}

func specs(facts *architecture.FileFacts) []string {
	var out []string
	for _, imp := range facts.Imports {
		out = append(out, imp.Spec)
	}
	return out
}

func symbolOf(facts *architecture.FileFacts, name string) *architecture.Symbol {
	for at := range facts.Symbols {
		if facts.Symbols[at].Name == name {
			return &facts.Symbols[at]
		}
	}
	return nil
}

func wantSymbol(t *testing.T, facts *architecture.FileFacts, name, kind string, exported bool) *architecture.Symbol {
	t.Helper()
	symbol := symbolOf(facts, name)
	if symbol == nil {
		var names []string
		for _, have := range facts.Symbols {
			names = append(names, have.Kind+" "+have.Name)
		}
		t.Errorf("the definition %q is missing; the definitions are %v", name, names)
		return &architecture.Symbol{}
	}
	if symbol.Kind != kind || symbol.Exported != exported {
		t.Errorf("the definition %q is a %s (exported %v), want a %s (exported %v)", name, symbol.Kind, symbol.Exported, kind, exported)
	}
	if symbol.Line <= 0 || symbol.EndLine < symbol.Line {
		t.Errorf("the definition %q runs from line %d to line %d", name, symbol.Line, symbol.EndLine)
	}
	return symbol
}

func endpointOf(facts *architecture.FileFacts, kind, method, address string) *architecture.Endpoint {
	for at := range facts.Endpoints {
		if e := &facts.Endpoints[at]; e.Kind == kind && e.Method == method && e.Address == address {
			return e
		}
	}
	return nil
}

func wantEndpoint(t *testing.T, facts *architecture.FileFacts, kind, method, address string) *architecture.Endpoint {
	t.Helper()
	endpoint := endpointOf(facts, kind, method, address)
	if endpoint == nil {
		var have []string
		for _, e := range facts.Endpoints {
			have = append(have, e.Kind+" "+e.Method+" "+e.Address)
		}
		t.Errorf("the endpoint %s %s %s is missing; the endpoints are %q", kind, method, address, have)
		return &architecture.Endpoint{}
	}
	return endpoint
}

func callOf(facts *architecture.FileFacts, kind, method, address string) *architecture.RemoteCall {
	for at := range facts.RemoteCalls {
		if c := &facts.RemoteCalls[at]; c.Kind == kind && c.Method == method && c.Address == address {
			return c
		}
	}
	return nil
}

func wantCall(t *testing.T, facts *architecture.FileFacts, kind, method, address string) *architecture.RemoteCall {
	t.Helper()
	call := callOf(facts, kind, method, address)
	if call == nil {
		var have []string
		for _, c := range facts.RemoteCalls {
			have = append(have, c.Kind+" "+c.Method+" "+c.Address+" @"+c.Host)
		}
		t.Errorf("the remote call %s %s %s is missing; the calls are %q", kind, method, address, have)
		return &architecture.RemoteCall{}
	}
	return call
}

func wantKeys(t *testing.T, what string, have []string, want ...string) {
	t.Helper()
	for _, key := range want {
		if !slices.Contains(have, key) {
			t.Errorf("%s has the keys %v, want %q among them", what, have, key)
		}
	}
}

func storeOf(facts *architecture.FileFacts, kind, name string, write bool) *architecture.StoreUse {
	for at := range facts.StoreUses {
		if s := &facts.StoreUses[at]; s.Kind == kind && s.Name == name && s.Write == write {
			return s
		}
	}
	return nil
}

func wantStore(t *testing.T, facts *architecture.FileFacts, kind, name string, write bool) {
	t.Helper()
	if storeOf(facts, kind, name, write) == nil {
		var have []string
		for _, s := range facts.StoreUses {
			word := "read"
			if s.Write {
				word = "write"
			}
			have = append(have, s.Kind+" "+s.Name+" "+word)
		}
		t.Errorf("the store use %s %s (write %v) is missing; the store uses are %q", kind, name, write, have)
	}
}

func wantExternal(t *testing.T, facts *architecture.FileFacts, kind, name string) {
	t.Helper()
	for _, external := range facts.Externals {
		if external.Kind == kind && external.Name == name {
			return
		}
	}
	t.Errorf("the external %s %s is missing; the externals are %v", kind, name, facts.Externals)
}

func wantEntry(t *testing.T, facts *architecture.FileFacts, kind string) *architecture.Entry {
	t.Helper()
	for at := range facts.Entries {
		if facts.Entries[at].Kind == kind {
			return &facts.Entries[at]
		}
	}
	t.Errorf("no entry of the kind %s; the entries are %v", kind, facts.Entries)
	return &architecture.Entry{}
}

func wantScreen(t *testing.T, facts *architecture.FileFacts, route, symbol string) {
	t.Helper()
	for _, screen := range facts.Screens {
		if screen.Route == route && screen.Symbol == symbol {
			if screen.Label == "" || screen.Line <= 0 {
				t.Errorf("the screen %q %s has the label %q and the line %d", route, symbol, screen.Label, screen.Line)
			}
			return
		}
	}
	t.Errorf("the screen %q of %s is missing; the screens are %v", route, symbol, facts.Screens)
}

func wantHint(t *testing.T, facts *architecture.FileFacts, hint string) {
	t.Helper()
	if !slices.Contains(facts.Hints, hint) {
		t.Errorf("the hints are %v, want %q among them", facts.Hints, hint)
	}
}

func wantMount(t *testing.T, facts *architecture.FileFacts, name, prefix string, imp int) {
	t.Helper()
	for _, mount := range facts.Mounts {
		if mount.Name == name && mount.Prefix == prefix {
			if mount.Import != imp {
				t.Errorf("the mount of %s under %s names the import %d, want %d", name, prefix, mount.Import, imp)
			}
			return
		}
	}
	t.Errorf("the mount of %s under %s is missing; the mounts are %v", name, prefix, facts.Mounts)
}

// wantUse checks that a definition uses a name of an import.
func wantUse(t *testing.T, facts *architecture.FileFacts, symbol, spec, name string) {
	t.Helper()
	imp := importIndex(facts, spec)
	for _, use := range facts.Uses {
		holder := ""
		if use.Symbol >= 0 && use.Symbol < len(facts.Symbols) {
			holder = facts.Symbols[use.Symbol].Name
		}
		if use.Import == imp && use.Name == name && holder == symbol {
			return
		}
	}
	t.Errorf("%q does not use %q of the import %q; the uses are %v", symbol, name, spec, facts.Uses)
}

// checkFacts checks what must hold for the facts of every file.
func checkFacts(t *testing.T, name string, facts *architecture.FileFacts) {
	t.Helper()
	if facts == nil {
		t.Errorf("%s: the facts are nil", name)
		return
	}
	if len(facts.Symbols) > architecture.MaxSymbols || len(facts.Imports) > architecture.MaxImports || len(facts.Uses) > architecture.MaxUses ||
		len(facts.Endpoints) > architecture.MaxEndpoints || len(facts.RemoteCalls) > architecture.MaxRemoteCalls || len(facts.StoreUses) > architecture.MaxStoreUses {
		t.Errorf("%s: a list is longer than its limit", name)
	}
	// FirstSentence cuts a long sentence at the limit and adds a mark of three bytes.
	const longest = architecture.MaxDocBytes + 3
	if len(facts.Doc) > longest {
		t.Errorf("%s: the sentence of the file has %d bytes", name, len(facts.Doc))
	}
	for _, symbol := range facts.Symbols {
		if symbol.Name == "" || symbol.Line <= 0 || symbol.EndLine < symbol.Line || len(symbol.Doc) > longest {
			t.Errorf("%s: the definition %+v is not well formed", name, symbol)
		}
	}
	for _, use := range facts.Uses {
		if use.Import < 0 || use.Import >= len(facts.Imports) || use.Symbol < -1 || use.Symbol >= len(facts.Symbols) {
			t.Errorf("%s: the use %+v names an import or a definition that does not exist", name, use)
		}
	}
	for _, mount := range facts.Mounts {
		if mount.Import < -1 || mount.Import >= len(facts.Imports) {
			t.Errorf("%s: the mount %+v names an import that does not exist", name, mount)
		}
	}
	for _, imp := range facts.Imports {
		if imp.Spec == "" || !validText(imp.Spec) {
			t.Errorf("%s: the import %+q is not well formed", name, imp.Spec)
		}
	}
}
