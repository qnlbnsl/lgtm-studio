package architecture

import (
	"path"
	"slices"
	"sort"
	"testing"
)

// fakeRepository is a checkout that exists only as a map from path to content.
type fakeRepository struct {
	files map[string]string
	facts map[string]*FileFacts
}

func (r *fakeRepository) Has(name string) bool { _, ok := r.files[name]; return ok }

func (r *fakeRepository) Files() []string {
	out := make([]string, 0, len(r.files))
	for name := range r.files {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (r *fakeRepository) InFolder(folder string) []string {
	var out []string
	for _, name := range r.Files() {
		if folderOf(name) == folder {
			out = append(out, name)
		}
	}
	return out
}

func (r *fakeRepository) ReadSmall(name string) []byte {
	content, ok := r.files[name]
	if !ok {
		return nil
	}
	return []byte(content)
}

func (r *fakeRepository) Facts(name string) *FileFacts { return r.facts[name] }

func (r *fakeRepository) Language(name string) string { return LanguageOf(name) }

func TestParseGoModReadsRequirementsAndLocalReplacements(t *testing.T) {
	t.Parallel()
	module := parseGoMod("services/shop", []byte(`module example.com/shop // the shop

go 1.24

require github.com/acme/single v1.0.0

require (
	connectrpc.com/connect v1.18.1
	github.com/jackc/pgx/v5 v5.7.2 // indirect
)

replace example.com/money => ../money

replace example.com/far => github.com/acme/far v1.2.3
`))
	if module == nil || module.name != "example.com/shop" || module.folder != "services/shop" {
		t.Fatalf("module = %+v", module)
	}
	for _, want := range []string{"github.com/acme/single", "connectrpc.com/connect", "github.com/jackc/pgx/v5"} {
		if !slices.Contains(module.requires, want) {
			t.Errorf("the requirements %v lack %q", module.requires, want)
		}
	}
	if module.replaces["example.com/money"] != "services/money" {
		t.Errorf("the replacements are %v", module.replaces)
	}
	if _, ok := module.replaces["example.com/far"]; ok {
		t.Error("a replacement by another module is no folder of the checkout")
	}
	if parseGoMod("", []byte("go 1.24\n")) != nil {
		t.Error("a file without a module line is a module")
	}
}

func TestGoResolverLeadsImportsToFilesAndPackages(t *testing.T) {
	t.Parallel()
	repo := &fakeRepository{
		files: map[string]string{
			"go.mod":                       "module example.com/shop\n\nrequire (\n\tgithub.com/jackc/pgx/v5 v5.7.2\n\tgolang.org/x/sync v0.10.0\n)\n\nreplace example.com/money => ./third/money\n",
			"cmd/shopd/main.go":            "",
			"internal/store/store.go":      "",
			"internal/store/tx.go":         "",
			"internal/store/store_test.go": "",
			"internal/store/schema.sql":    "",
			"third/money/money.go":         "",
			"tools/go.mod":                 "module example.com/shop/tools\n",
			"tools/lint/lint.go":           "",
			"root.go":                      "",
		},
		facts: map[string]*FileFacts{
			"cmd/shopd/main.go": {Package: "main", Entries: []Entry{{Kind: "program", Line: 3}}},
		},
	}
	analyzer := &goAnalyzer{}
	packages := analyzer.Prepare(repo)
	if len(packages) != 2 {
		t.Fatalf("packages = %+v", packages)
	}
	root := packages[0]
	if root.Folder != "" || root.Name != "example.com/shop" || root.Ecosystem != "go" || root.Manifest != "go.mod" {
		t.Errorf("the root module is %+v", root)
	}
	if len(root.Entries) != 1 || root.Entries[0].Path != "cmd/shopd/main.go" || root.Entries[0].Name != "shopd" {
		t.Errorf("the programs of the root module are %+v", root.Entries)
	}
	if packages[1].Folder != "tools" || packages[1].Manifest != path.Join("tools", "go.mod") {
		t.Errorf("the nested module is %+v", packages[1])
	}

	resolve := func(from, spec string) Resolution {
		return analyzer.Resolve(repo, from, Import{Spec: spec})
	}
	local := resolve("cmd/shopd/main.go", "example.com/shop/internal/store")
	if !slices.Equal(local.Files, []string{"internal/store/store.go", "internal/store/tx.go"}) || local.External != "" || local.Unresolved {
		t.Errorf("the package store leads to %+v, want its two files that are no tests", local)
	}
	if own := resolve("cmd/shopd/main.go", "example.com/shop"); !slices.Equal(own.Files, []string{"root.go"}) {
		t.Errorf("the root package leads to %+v", own)
	}
	if nested := resolve("cmd/shopd/main.go", "example.com/shop/tools/lint"); !slices.Equal(nested.Files, []string{"tools/lint/lint.go"}) {
		t.Errorf("a package of the nested module leads to %+v", nested)
	}
	if replaced := resolve("cmd/shopd/main.go", "example.com/money"); !slices.Equal(replaced.Files, []string{"third/money/money.go"}) {
		t.Errorf("the replaced module leads to %+v", replaced)
	}
	if missing := resolve("cmd/shopd/main.go", "example.com/shop/internal/gone"); !missing.Unresolved || len(missing.Files) != 0 {
		t.Errorf("a package that is not there leads to %+v", missing)
	}
	if standard := resolve("cmd/shopd/main.go", "net/http"); standard.External != "" || standard.Unresolved || len(standard.Files) != 0 {
		t.Errorf("the standard library leads to %+v", standard)
	}
	if required := resolve("cmd/shopd/main.go", "github.com/jackc/pgx/v5/pgxpool"); required.External != "go:github.com/jackc/pgx/v5" {
		t.Errorf("a package of a required module leads to %+v", required)
	}
	if required := resolve("cmd/shopd/main.go", "golang.org/x/sync/errgroup"); required.External != "go:golang.org/x/sync" {
		t.Errorf("a package of a required module leads to %+v", required)
	}
	if unknown := resolve("cmd/shopd/main.go", "github.com/acme/other/deep/pkg"); unknown.External != "go:github.com/acme/other" {
		t.Errorf("a package of an unknown module leads to %+v", unknown)
	}
	if c := resolve("cmd/shopd/main.go", "C"); c.External != "" || c.Unresolved {
		t.Errorf("the import of C leads to %+v", c)
	}
}

func TestProgramKindReadsTheNameOfAProgram(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"lgtm-server": "server", "lgtm-client": "client", "shop-agent": "client", "api": "server", "webserver": "server",
		"worker": "worker", "shopctl": "", "seed": "", "shopd": "", "web": "website", "desktop": "desktop", "shop-cli": "command",
	} {
		if got := programKind(name); got != want {
			t.Errorf("programKind(%q) = %q, want %q", name, got, want)
		}
	}
}
