package langs

import (
	"slices"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// workspaceFiles is a small repository laid out as this repository is: a workspace of pnpm with a
// contract package that exports generated files by a pattern, a mock server and a website.
func workspaceFiles() map[string]string {
	return map[string]string{
		"package.json":        `{"name": "studio", "private": true, "workspaces": ["tools/*"]}`,
		"pnpm-workspace.yaml": "packages:\n  - packages/*\n  - 'src/*'\n  - '!src/desktop'\n",

		"src/contracts/package.json":                  `{"name": "@lgtm/api", "type": "module", "exports": {"./*": "./gen/lgtm/v1/*_pb.js"}}`,
		"src/contracts/gen/lgtm/v1/checkouts_pb.js":   "export const FileService = {};\n",
		"src/contracts/gen/lgtm/v1/checkouts_pb.d.ts": "export declare const FileService: unknown;\n",
		"src/contracts/gen/lgtm/v1/session_pb.js":     "export const SessionService = {};\n",

		"src/mock-server/package.json":  `{"name": "@lgtm/mock-server", "exports": {"./engine": "./src/engine.ts", ".": {"types": "./dist/index.d.ts", "import": "./src/index.ts"}}, "scripts": {"start": "node src/serve.ts"}, "dependencies": {"@lgtm/api": "workspace:*"}}`,
		"src/mock-server/src/engine.ts": "export function createEngine() {}\n",
		"src/mock-server/src/index.ts":  "export * from './engine.ts';\n",
		"src/mock-server/src/serve.ts":  "import { createServer } from 'node:http';\ncreateServer(() => {}).listen(4304);\n",

		"src/frontend/package.json": `{"name": "@lgtm/frontend", "scripts": {"dev": "vite", "build": "vite build"}, "dependencies": {"preact": "^10"}, "devDependencies": {"vite": "^6", "@lgtm/api": "workspace:*"}, "imports": {"#texts": "./src/texts/index.ts"}}`,
		"src/frontend/tsconfig.json": `{
  // The compiler options of the website.
  "compilerOptions": {
    "baseUrl": ".",
    /* Aliases of the website. */
    "paths": {
      "@/*": ["src/*"],
      "~lib": ["src/lib/index.ts"],
    },
  },
}`,
		"src/frontend/index.html":               "<script type=\"module\" src=\"/src/main.tsx\"></script>\n",
		"src/frontend/vite.config.ts":           "export default {};\n",
		"src/frontend/src/main.tsx":             "import { App } from './app.js';\n",
		"src/frontend/src/app.tsx":              "export function App() { return <div/>; }\n",
		"src/frontend/src/texts/index.ts":       "export const t = 1;\n",
		"src/frontend/src/texts/en.json":        "{}\n",
		"src/frontend/src/lib/index.ts":         "export const notify = 1;\n",
		"src/frontend/src/lib/time.mts":         "export const now = 1;\n",
		"src/frontend/src/lib/legacy.cjs":       "module.exports = {};\n",
		"src/frontend/src/server/api.ts":        "export const api = 1;\n",
		"src/frontend/src/server/address.ts":    "export const SAMPLE = 1;\n",
		"src/frontend/src/screens/map.tsx":      "export function MapTab() { return <div/>; }\n",
		"src/frontend/src/screens/Card.svelte":  "<script>export let x;</script>\n",
		"src/frontend/src/css/architecture.css": "body {}\n",
		"src/frontend/src/types.d.ts":           "export type Id = string;\n",
		"src/frontend/public/logo.svg":          "<svg/>\n",
		"src/desktop/package.json":              `{"name": "@lgtm/desktop", "main": "main.js", "dependencies": {"electron": "^33"}}`,
		"src/desktop/main.js":                   "require('electron');\n",
		"packages/cli/package.json":             `{"name": "lgtm-cli", "bin": {"lgtm": "./dist/cli.js"}, "main": "./dist/index.js", "module": "./src/index.ts"}`,
		"packages/cli/src/cli.ts":               "#!/usr/bin/env node\nimport './index.js';\n",
		"packages/cli/src/index.ts":             "export const run = 1;\n",
		"tools/lint/package.json":               `{"name": "lint-tool", "main": "index.js"}`,
		"tools/lint/index.js":                   "module.exports = {};\n",
		"outside/vendored/package.json":         `{"name": "vendored-thing"}`,
		"outside/vendored/index.js":             "module.exports = {};\n",
	}
}

func TestNpmResolverResolvesImports(t *testing.T) {
	t.Parallel()
	repo := newRepo(workspaceFiles())
	npm.Prepare(repo)
	cases := []struct {
		name, from, spec string
		files            []string
		external         string
		unresolved       bool
	}{
		{"a pattern of exports with the declaration beside it", "src/frontend/src/server/api.ts", "@lgtm/api/checkouts",
			[]string{"src/contracts/gen/lgtm/v1/checkouts_pb.js", "src/contracts/gen/lgtm/v1/checkouts_pb.d.ts"}, "", false},
		{"a pattern of exports without a declaration", "src/frontend/src/server/api.ts", "@lgtm/api/session", []string{"src/contracts/gen/lgtm/v1/session_pb.js"}, "", false},
		{"a pattern of exports that names no file", "src/frontend/src/server/api.ts", "@lgtm/api/missing", nil, "", true},
		{"a named export of a workspace package", "src/frontend/src/server/api.ts", "@lgtm/mock-server/engine", []string{"src/mock-server/src/engine.ts"}, "", false},
		{"the root export under a condition", "src/frontend/src/server/api.ts", "@lgtm/mock-server", []string{"src/mock-server/src/index.ts"}, "", false},
		{"main that names a build output", "src/frontend/src/main.tsx", "lgtm-cli", []string{"packages/cli/src/index.ts"}, "", false},
		{"main of a workspace of package.json", "src/frontend/src/main.tsx", "lint-tool", []string{"tools/lint/index.js"}, "", false},
		{"a relative import written with .js for .tsx", "src/frontend/src/main.tsx", "./app.js", []string{"src/frontend/src/app.tsx"}, "", false},
		{"a relative import without an extension", "src/frontend/src/server/api.ts", "./address", []string{"src/frontend/src/server/address.ts"}, "", false},
		{"a relative import with its extension", "src/mock-server/src/index.ts", "./engine.ts", []string{"src/mock-server/src/engine.ts"}, "", false},
		{"a folder with an index", "src/frontend/src/server/api.ts", "../texts", []string{"src/frontend/src/texts/index.ts"}, "", false},
		{"a folder with an index, written with a slash", "src/frontend/src/server/api.ts", "../lib/", []string{"src/frontend/src/lib/index.ts"}, "", false},
		{".mjs written for .mts", "src/frontend/src/main.tsx", "./lib/time.mjs", []string{"src/frontend/src/lib/time.mts"}, "", false},
		{"a CommonJS file", "src/frontend/src/main.tsx", "./lib/legacy", []string{"src/frontend/src/lib/legacy.cjs"}, "", false},
		{"a JSON file", "src/frontend/src/main.tsx", "./texts/en.json", []string{"src/frontend/src/texts/en.json"}, "", false},
		{"a style sheet", "src/frontend/src/main.tsx", "./css/architecture.css", []string{"src/frontend/src/css/architecture.css"}, "", false},
		{"a style sheet with a query", "src/frontend/src/main.tsx", "./css/architecture.css?inline", []string{"src/frontend/src/css/architecture.css"}, "", false},
		{"a declaration file", "src/frontend/src/main.tsx", "./types", []string{"src/frontend/src/types.d.ts"}, "", false},
		{"a component of Svelte", "src/frontend/src/main.tsx", "./screens/Card.svelte", []string{"src/frontend/src/screens/Card.svelte"}, "", false},
		{"a relative import that names nothing", "src/frontend/src/main.tsx", "./nothing", nil, "", true},
		{"a relative import that leaves the repository", "package.json", "../../etc/passwd", nil, "", true},
		{"an alias of tsconfig with a star", "src/frontend/src/screens/map.tsx", "@/server/api", []string{"src/frontend/src/server/api.ts"}, "", false},
		{"an alias of tsconfig without a star", "src/frontend/src/screens/map.tsx", "~lib", []string{"src/frontend/src/lib/index.ts"}, "", false},
		{"baseUrl of tsconfig", "src/frontend/src/screens/map.tsx", "src/server/address", []string{"src/frontend/src/server/address.ts"}, "", false},
		{"a subpath import of the package", "src/frontend/src/screens/map.tsx", "#texts", []string{"src/frontend/src/texts/index.ts"}, "", false},
		{"an address from the root of the website", "src/frontend/src/main.tsx", "/src/app.tsx", []string{"src/frontend/src/app.tsx"}, "", false},
		{"a file of the public folder", "src/frontend/src/main.tsx", "/logo.svg", []string{"src/frontend/public/logo.svg"}, "", false},
		{"a package from outside", "src/frontend/src/main.tsx", "preact", nil, "npm:preact", false},
		{"a file of a package from outside", "src/frontend/src/main.tsx", "preact/hooks", nil, "npm:preact", false},
		{"a scoped package from outside", "src/frontend/src/main.tsx", "@connectrpc/connect-web", nil, "npm:@connectrpc/connect-web", false},
		{"a file of a scoped package", "src/frontend/src/main.tsx", "@bufbuild/protobuf/wkt", nil, "npm:@bufbuild/protobuf", false},
		{"a built-in with its prefix", "src/mock-server/src/serve.ts", "node:http", nil, "node:http", false},
		{"a built-in without its prefix", "src/mock-server/src/serve.ts", "fs/promises", nil, "node:fs", false},
		{"a built-in of child processes", "src/mock-server/src/serve.ts", "child_process", nil, "node:child_process", false},
		{"a package that is not a member of the workspace is still found by name", "src/frontend/src/main.tsx", "vendored-thing", []string{"outside/vendored/index.js"}, "", false},
		{"an address of the web", "src/frontend/src/main.tsx", "https://esm.sh/preact@10", nil, "url:esm.sh", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := npm.Resolve(repo, c.from, architecture.Import{Spec: c.spec})
			if !slices.Equal(got.Files, c.files) || got.External != c.external || got.Unresolved != c.unresolved {
				t.Errorf("%s from %s leads to %+v, want the files %v, the package %q, unresolved %v", c.spec, c.from, got, c.files, c.external, c.unresolved)
			}
		})
	}
}

func TestNpmResolverDescribesPackages(t *testing.T) {
	t.Parallel()
	repo := newRepo(workspaceFiles())
	facts := npm.Prepare(repo)
	byFolder := map[string]architecture.PackageFact{}
	for _, fact := range facts {
		if fact.Ecosystem != "npm" || fact.Manifest == "" || fact.Name == "" {
			t.Errorf("the package %+v is not well formed", fact)
		}
		if _, twice := byFolder[fact.Folder]; twice {
			t.Errorf("the folder %q has two packages", fact.Folder)
		}
		byFolder[fact.Folder] = fact
	}
	entry := func(folder, file, kind string) {
		t.Helper()
		fact, ok := byFolder[folder]
		if !ok {
			t.Errorf("the package of %q is missing", folder)
			return
		}
		for _, have := range fact.Entries {
			if have.Path == file && have.Kind == kind {
				if have.Name == "" {
					t.Errorf("the entry %s of %s has no name", file, folder)
				}
				return
			}
		}
		t.Errorf("the package of %q has the entries %+v, want %s as a %s", folder, fact.Entries, file, kind)
	}
	if len(byFolder) != 8 {
		t.Errorf("found %d packages, want 8: %+v", len(byFolder), facts)
	}
	members := map[string]bool{
		"": false, "src/contracts": true, "src/mock-server": true, "src/frontend": true, "src/desktop": false,
		"packages/cli": true, "tools/lint": true, "outside/vendored": false,
	}
	for folder, member := range members {
		if fact, ok := byFolder[folder]; !ok || fact.WorkspaceMember != member {
			t.Errorf("the package of %q: found %v, member of the workspace %v, want %v", folder, ok, fact.WorkspaceMember, member)
		}
	}
	if got := byFolder["src/contracts"].Name; got != "@lgtm/api" {
		t.Errorf("the contract package is named %q", got)
	}
	entry("src/frontend", "src/frontend/src/main.tsx", "website")
	entry("src/mock-server", "src/mock-server/src/serve.ts", "server")
	entry("packages/cli", "packages/cli/src/cli.ts", "command")
	entry("src/desktop", "src/desktop/main.js", "desktop")
	entry("tools/lint", "tools/lint/index.js", "library")
	for _, fact := range byFolder["packages/cli"].Entries {
		if fact.Kind == "command" && fact.Name != "lgtm" {
			t.Errorf("the command of the package is named %q, want the name of its bin", fact.Name)
		}
	}

	// The same facts come from every language of the family, so that the engine may ask any.
	again := (scriptAnalyzer{}).Prepare(repo)
	if len(again) != len(facts) {
		t.Errorf("the analyzer prepares %d packages and the resolver %d", len(again), len(facts))
	}
}

func TestNpmResolverKeepsRepositoriesApart(t *testing.T) {
	t.Parallel()
	first := newRepo(map[string]string{"package.json": `{"name": "one"}`, "a.ts": "export {};\n", "b.ts": "import './a';\n"})
	second := newRepo(map[string]string{"package.json": `{"name": "two"}`, "b.ts": "import './a';\n"})
	npm.Prepare(first)
	npm.Prepare(second)
	if got := npm.Resolve(first, "b.ts", architecture.Import{Spec: "./a"}); !slices.Equal(got.Files, []string{"a.ts"}) {
		t.Errorf("the first repository: %+v", got)
	}
	if got := npm.Resolve(second, "b.ts", architecture.Import{Spec: "./a"}); !got.Unresolved {
		t.Errorf("the second repository holds no a.ts, got %+v", got)
	}
	// A resolver that was never prepared for a repository builds its state on the first question.
	third := newRepo(map[string]string{"pkg/package.json": `{"name": "three", "main": "lib.js"}`, "pkg/lib.js": "", "x.js": ""})
	if got := npm.Resolve(third, "x.js", architecture.Import{Spec: "three"}); !slices.Equal(got.Files, []string{"pkg/lib.js"}) {
		t.Errorf("the third repository: %+v", got)
	}
}

func TestNpmResolverToleratesBrokenManifests(t *testing.T) {
	t.Parallel()
	repo := newRepo(map[string]string{
		"package.json":        `{"name": 7, "exports": [1, {"a": null}], "workspaces": {"packages": ["apps/*", 3]}, "bin": "cli.js", "main": {"x": 1}`,
		"apps/a/package.json": `not json at all`,
		"apps/b/package.json": `{"name": "b", "exports": {".": {"import": {"default": "./src/deep.ts"}}, "./x/*": ["./src/x/*.ts", "./src/y/*.ts"]}}`,
		"apps/b/src/deep.ts":  "export {};\n",
		"apps/b/src/y/k.ts":   "export {};\n",
		"tsconfig.json":       `{"extends": "./tsconfig.json", "compilerOptions": {"paths": {"*": 5, "x/*": ["apps/b/src/y/*"]}}}`,
		"cli.js":              "",
		"main.ts":             "",
	})
	facts := npm.Prepare(repo)
	if len(facts) == 0 {
		t.Fatalf("no package was described")
	}
	cases := map[string][]string{
		"b":     {"apps/b/src/deep.ts"},
		"b/x/k": {"apps/b/src/y/k.ts"},
		"x/k":   {"apps/b/src/y/k.ts"},
	}
	for spec, want := range cases {
		if got := npm.Resolve(repo, "main.ts", architecture.Import{Spec: spec}); !slices.Equal(got.Files, want) {
			t.Errorf("%s leads to %+v, want %v", spec, got, want)
		}
	}
	for _, spec := range []string{"", "!", "?", "#", "#x", "@", "@/", "@scope", "./", "../../../..", "\x00", "a\nb", "node:", "npm:", "://"} {
		_ = npm.Resolve(repo, "main.ts", architecture.Import{Spec: spec})
		_ = npm.Resolve(repo, "", architecture.Import{Spec: spec})
	}
}
