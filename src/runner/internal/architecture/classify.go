package architecture

import (
	"bytes"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// The categories, under short names.
const (
	catCode          = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	catTest          = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST
	catGenerated     = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_GENERATED
	catVendored      = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_VENDORED
	catDocumentation = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_DOCUMENTATION
	catConfiguration = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CONFIGURATION
	catAsset         = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_ASSET
	catData          = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_DATA
	catLock          = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_LOCK
	catPrivate       = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE
	catTooling       = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TOOLING
)

// The words of ArchitectureScanFile.hints.
const (
	hintDeprecated = "deprecated"
	hintExperiment = "experiment"
	hintExample    = "example"
	hintFixture    = "fixture"
	hintMock       = "mock"
	hintMigration  = "migration"
	hintEntry      = "entry"
	hintScript     = "script"
	// hintGenerated is a hint of FileFacts only. It makes the file's category generated and is not
	// written into the scan.
	hintGenerated = "generated"
)

var languageByExtension = map[string]string{
	".go": LangGo, ".proto": LangProto, ".sql": LangSQL,
	".ts": LangTypeScript, ".mts": LangTypeScript, ".cts": LangTypeScript, ".tsx": LangTSX,
	".js": LangJavaScript, ".mjs": LangJavaScript, ".cjs": LangJavaScript, ".jsx": LangJSX,
	".vue": LangVue, ".svelte": LangSvelte,
	".py": LangPython, ".pyi": LangPython,
	".rs": LangRust, ".java": LangJava, ".kt": LangKotlin, ".kts": LangKotlin, ".cs": LangCSharp,
	".rb": LangRuby, ".rake": LangRuby, ".php": LangPHP, ".swift": LangSwift,
	".c": LangC, ".h": LangC, ".cc": LangCPP, ".cpp": LangCPP, ".cxx": LangCPP, ".hpp": LangCPP, ".hh": LangCPP, ".hxx": LangCPP,
	".sh": LangShell, ".bash": LangShell, ".zsh": LangShell, ".fish": LangShell,
	".css": LangCSS, ".scss": LangCSS, ".sass": LangCSS, ".less": LangCSS,
	".html": LangHTML, ".htm": LangHTML,
	".md": LangMarkdown, ".mdx": LangMarkdown, ".markdown": LangMarkdown,
	".json": LangJSON, ".jsonc": LangJSON, ".json5": LangJSON,
	".yaml": LangYAML, ".yml": LangYAML, ".toml": LangTOML,
}

// programmingLanguages are the languages whose files are source code. A file of one of them that
// no analyzer reads is a gap of the scan.
var programmingLanguages = map[string]bool{
	LangGo: true, LangProto: true, LangSQL: true, LangTypeScript: true, LangTSX: true, LangJavaScript: true,
	LangJSX: true, LangVue: true, LangSvelte: true, LangPython: true, LangRust: true, LangJava: true,
	LangKotlin: true, LangCSharp: true, LangRuby: true, LangPHP: true, LangSwift: true, LangC: true,
	LangCPP: true, LangShell: true,
}

// LanguageOf returns the language of a file by its name, as one of the Lang constants. It returns
// the empty string for a name that tells no language.
func LanguageOf(name string) string {
	base := strings.ToLower(path.Base(name))
	if language, ok := languageByExtension[path.Ext(base)]; ok {
		return language
	}
	switch base {
	case "gemfile", "rakefile":
		return LangRuby
	}
	return ""
}

var privateExtensions = map[string]bool{
	".pem": true, ".key": true, ".p12": true, ".pfx": true, ".jks": true, ".keystore": true, ".crt": true,
	".cer": true, ".der": true, ".ppk": true, ".kdbx": true, ".tfvars": true, ".tfstate": true, ".ovpn": true,
	".gpg": true, ".asc": true, ".secret": true, ".secrets": true, ".env": true, ".p8": true, ".mobileprovision": true,
}

var privateNames = map[string]bool{
	".env": true, ".npmrc": true, ".pypirc": true, ".netrc": true, "_netrc": true, ".htpasswd": true,
	".git-credentials": true, "credentials": true, "kubeconfig": true, ".dockercfg": true, "id_rsa": true,
	"id_dsa": true, "id_ecdsa": true, "id_ed25519": true, ".pgpass": true, ".my.cnf": true, "secrets": true,
	"terraform.tfstate.backup": true,
}

var privateFolders = map[string]bool{".ssh": true, ".gnupg": true, ".aws": true, "secrets": true, ".secrets": true}

// environmentTemplates are the endings of an environment file that holds no values of its own.
var environmentTemplates = []string{".example", ".sample", ".template", ".dist", ".defaults", ".tpl"}

// settingsExtensions are the extensions of files that hold settings and not code.
var settingsExtensions = map[string]bool{
	"": true, ".json": true, ".yaml": true, ".yml": true, ".toml": true, ".txt": true, ".ini": true,
	".properties": true, ".xml": true, ".conf": true, ".cfg": true,
}

// IsPrivate reports whether a file may hold a secret or private settings by its name. The scan
// lists such a file and never opens it.
func IsPrivate(name string) bool {
	lower := strings.ToLower(name)
	base := path.Base(lower)
	ext := path.Ext(base)
	if strings.HasPrefix(base, ".env") {
		for _, ending := range environmentTemplates {
			if strings.HasSuffix(base, ending) {
				return false
			}
		}
		return base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasPrefix(base, ".envrc")
	}
	if privateNames[base] || privateExtensions[ext] {
		return true
	}
	if strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") || strings.HasPrefix(base, "id_ecdsa") {
		return true
	}
	stem := strings.TrimSuffix(base, ext)
	if settingsExtensions[ext] {
		switch stem {
		case "secrets", "secret", "credentials", "credential", "service-account", "service_account", "serviceaccount",
			"client_secret", "client-secret", "htpasswd", "passwords", "password", "token", "tokens", "apikey", "api_key", "api-key":
			return true
		}
		if strings.HasPrefix(stem, "service-account") || strings.HasPrefix(stem, "client_secret") ||
			strings.HasSuffix(stem, ".secrets") || strings.HasSuffix(stem, ".secret") || strings.HasSuffix(stem, "-secrets") ||
			strings.HasSuffix(stem, "_secrets") || strings.HasSuffix(stem, "-credentials") || strings.HasSuffix(stem, "_credentials") {
			return true
		}
	}
	if base == "config.json" && strings.HasSuffix(path.Dir(lower), ".docker") {
		return true
	}
	dir := path.Dir(lower)
	for dir != "." && dir != "/" && dir != "" {
		if privateFolders[path.Base(dir)] {
			// A folder of secrets may hold code that reads them, which is not private.
			return !programmingLanguages[LanguageOf(base)] && languageByExtension[ext] != LangMarkdown
		}
		dir = path.Dir(dir)
	}
	return false
}

var lockNames = map[string]bool{
	"package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true, "go.sum": true, "go.work.sum": true,
	"cargo.lock": true, "poetry.lock": true, "pipfile.lock": true, "composer.lock": true, "gemfile.lock": true,
	"uv.lock": true, "bun.lockb": true, "bun.lock": true, "flake.lock": true, "pubspec.lock": true,
	"podfile.lock": true, "packages.lock.json": true, "gradle.lockfile": true, "mix.lock": true,
	"npm-shrinkwrap.json": true, "pdm.lock": true, "deno.lock": true, "package.resolved": true,
}

var vendoredFolders = map[string]bool{
	"vendor": true, "vendored": true, "third_party": true, "third-party": true, "thirdparty": true,
	"node_modules": true, "bower_components": true, "pods": true, "carthage": true, ".yarn": true,
}

var generatedFolders = map[string]bool{
	"gen": true, "generated": true, "__generated__": true, "dist": true, ".next": true, ".nuxt": true,
	"__pycache__": true, ".output": true, "storybook-static": true,
}

var testFolders = map[string]bool{
	"test": true, "tests": true, "testing": true, "testdata": true, "testutil": true, "testutils": true,
	"testhelpers": true, "__tests__": true, "__mocks__": true, "__fixtures__": true, "fixtures": true,
	"e2e": true, "spec": true, "specs": true, "__snapshots__": true, "cypress": true, "playwright": true,
}

var assetExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true, ".bmp": true, ".avif": true,
	".tif": true, ".tiff": true, ".heic": true, ".icns": true, ".cur": true, ".psd": true, ".ai": true, ".sketch": true, ".fig": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
	".mp3": true, ".mp4": true, ".wav": true, ".ogg": true, ".webm": true, ".mov": true, ".avi": true, ".flac": true, ".m4a": true,
	".zip": true, ".gz": true, ".tar": true, ".tgz": true, ".bz2": true, ".xz": true, ".7z": true, ".rar": true, ".jar": true, ".war": true,
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".wasm": true, ".bin": true, ".pdf": true, ".class": true, ".o": true, ".a": true,
	".pyc": true, ".dmg": true, ".iso": true, ".deb": true, ".rpm": true, ".msi": true, ".node": true, ".ds_store": true,
}

var dataExtensions = map[string]bool{
	".csv": true, ".tsv": true, ".jsonl": true, ".ndjson": true, ".parquet": true, ".sqlite": true, ".sqlite3": true,
	".db": true, ".geojson": true, ".avro": true, ".arrow": true, ".dat": true, ".log": true, ".npy": true, ".pkl": true,
}

var documentationExtensions = map[string]bool{".md": true, ".mdx": true, ".markdown": true, ".rst": true, ".adoc": true, ".asciidoc": true, ".txt": true, ".rtf": true, ".tex": true}

var documentationNames = map[string]bool{
	"readme": true, "license": true, "licence": true, "notice": true, "changelog": true, "authors": true,
	"contributors": true, "copying": true, "contributing": true, "history": true, "todo": true, "patents": true, "security": true,
}

var toolingFolders = map[string]bool{
	"scripts": true, "script": true, "tools": true, "tooling": true, "hack": true, "deploy": true, "deployment": true,
	"deployments": true, "infra": true, "infrastructure": true, "ops": true, "ci": true, ".github": true, ".gitlab": true,
	".circleci": true, ".husky": true, ".devcontainer": true, "helm": true, "k8s": true, "kubernetes": true, "charts": true,
	"terraform": true, "ansible": true, "docker": true, ".buildkite": true, "packaging": true, "installer": true, "installers": true,
}

var toolingNames = map[string]bool{
	"makefile": true, "gnumakefile": true, "justfile": true, "jenkinsfile": true, "procfile": true, "vagrantfile": true,
	"rakefile": true, "taskfile.yml": true, "taskfile.yaml": true, ".gitlab-ci.yml": true, "dockerfile": true,
	"containerfile": true, "build.sh": true, "tiltfile": true, "brewfile": true, "cmakelists.txt": true,
}

var toolingExtensions = map[string]bool{".sh": true, ".bash": true, ".zsh": true, ".fish": true, ".ps1": true, ".bat": true, ".cmd": true, ".tf": true, ".nix": true, ".dockerfile": true, ".mk": true, ".cmake": true}

var configurationNames = map[string]bool{
	"package.json": true, "go.mod": true, "go.work": true, "cargo.toml": true, "pyproject.toml": true, "setup.py": true,
	"setup.cfg": true, "pipfile": true, "gemfile": true, "pom.xml": true, "build.gradle": true, "build.gradle.kts": true,
	"settings.gradle": true, "settings.gradle.kts": true, "composer.json": true, "codeowners": true, "manifest.in": true,
	"tox.ini": true, "pytest.ini": true, "buf.yaml": true, "buf.gen.yaml": true, "buf.work.yaml": true, "deno.json": true,
	"pubspec.yaml": true, "mix.exs": true, "build.sbt": true, "package.swift": true, "requirements.txt": true,
}

var configurationExtensions = map[string]bool{
	".toml": true, ".ini": true, ".cfg": true, ".conf": true, ".properties": true, ".yaml": true, ".yml": true,
	".xml": true, ".plist": true, ".csproj": true, ".sln": true, ".fsproj": true, ".vbproj": true, ".props": true,
	".targets": true, ".editorconfig": true, ".gradle": true, ".iml": true, ".service": true,
}

var dataFolders = map[string]bool{"data": true, "datasets": true, "seed": true, "seeds": true, "locales": true, "i18n": true, "samples": true, "translations": true, "lang": true}

var hintFolders = map[string]string{
	"legacy": hintDeprecated, "deprecated": hintDeprecated, "obsolete": hintDeprecated, "old": hintDeprecated,
	"archive": hintDeprecated, "archived": hintDeprecated, "attic": hintDeprecated, "_old": hintDeprecated, "graveyard": hintDeprecated,
	"experiments": hintExperiment, "experiment": hintExperiment, "experimental": hintExperiment, "spike": hintExperiment,
	"spikes": hintExperiment, "poc": hintExperiment, "prototype": hintExperiment, "prototypes": hintExperiment,
	"playground": hintExperiment, "scratch": hintExperiment, "wip": hintExperiment, "labs": hintExperiment,
	"example": hintExample, "examples": hintExample, "sample": hintExample, "samples": hintExample, "demo": hintExample,
	"demos": hintExample, "tutorial": hintExample, "tutorials": hintExample,
	"fixtures": hintFixture, "fixture": hintFixture, "testdata": hintFixture, "__fixtures__": hintFixture,
	"mock": hintMock, "mocks": hintMock, "__mocks__": hintMock, "fake": hintMock, "fakes": hintMock, "stub": hintMock, "stubs": hintMock,
	"migrations": hintMigration, "migration": hintMigration, "migrate": hintMigration, "alembic": hintMigration,
	"scripts": hintScript, "script": hintScript, "bin": hintScript, "tools": hintScript, "hack": hintScript, "deploy": hintScript,
}

// mockWords are the whole words of a name that say that a file stands in for the real thing.
var mockWords = map[string]bool{"mock": true, "mocks": true, "mocked": true, "fake": true, "fakes": true}

// fixtureFolders hold the input of tests. The Go tool ignores the first, so a Go file below one
// is no product code although its name does not end in _test.go.
var fixtureFolders = map[string]bool{"testdata": true, "fixtures": true, "__fixtures__": true, "__snapshots__": true}

// nameWords splits one part of a path into its words, in lower case. A word ends at a character
// that is no letter and no digit, and where a small letter meets a capital one. The name
// "mock-server" has the words mock and server, and "mockups" is one word.
func nameWords(part string) []string {
	var words []string
	start := -1
	flush := func(end int) {
		if start >= 0 && end > start {
			words = append(words, strings.ToLower(part[start:end]))
		}
		start = -1
	}
	previous := rune(0)
	for i, r := range part {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r > 127
		switch {
		case !letter:
			flush(i)
		case start < 0:
			start = i
		case r >= 'A' && r <= 'Z' && previous >= 'a' && previous <= 'z':
			flush(i)
			start = i
		}
		previous = r
	}
	flush(len(part))
	return words
}

// mockFile knows the name of a file that stands in for the real thing by the conventions for
// such files: store_mock, mock_store, api.mock, MockStore and StoreMock, and the same with fake.
// A product may have a feature that is called mocks, so the bare name "mocks" and a name such as
// "mock-controls" say nothing.
var mockFile = regexp.MustCompile(`^(mocks?|fakes?)_|[_.](mocks?|fakes?)$|^(Mock|Fake)[A-Z]|[a-z0-9](Mock|Fake)$`)

func mockStem(stem string) bool { return mockFile.MatchString(stem) }

func hasWord(part string, set map[string]bool) bool {
	for _, word := range nameWords(part) {
		if set[word] {
			return true
		}
	}
	return false
}

var (
	// testFile knows a test of a language other than Go by the conventions of its name. A Go test
	// is a file whose name ends in _test.go, and nothing else.
	testFile       = regexp.MustCompile(`[._-](test|spec)\.[a-z0-9]+$|\.(e2e|stories)\.[a-z]+$|\.cy\.([cm]?[jt]s|[jt]sx)$|^tests?\.py$|^test_[^/]*\.py$|^conftest\.py$|(Test|Tests|IT|Spec)\.(java|kt|cs|scala|swift)$|\.snap$|\.golden$`)
	generatedFile  = regexp.MustCompile(`\.pb\.[a-z]+$|_pb\.[a-z.]+$|_pb2(_grpc)?\.pyi?$|\.connect\.go$|_connect\.[a-z.]+$|[._]gen\.[a-z]+$|\.generated\.[a-z]+$|\.g\.(dart|cs)$|\.min\.(js|css)$|\.map$|^zz_generated|\.designer\.cs$|_generated\.[a-z]+$|\.pb\.gw\.go$|_grpc\.pb\.go$|\.bundle\.js$`)
	migrationFile  = regexp.MustCompile(`^(v?\d{2,}|\d{4}[-_]?\d{2}[-_]?\d{2})[-_.].*\.(sql|py|rb|js|ts|go|php)$|\.(up|down)\.sql$`)
	generatedMark  = regexp.MustCompile(`(?i)code generated .{0,120}do not edit|@generated\b|\bdo not edit( this file)?( directly| by hand| manually)?[.!]?\s*$|\bautogenerated\b|\bauto-generated\b|automatically generated|this file (is|was) generated|generated by [a-z0-9_.@/ -]+(\. do not|, do not| do not)`)
	configFile     = regexp.MustCompile(`^(\.[a-z0-9_-]+rc(\.[a-z]+)?|.*\.config\.[cm]?[jt]s|.*\.conf\.[cm]?[jt]s|tsconfig.*\.json|jsconfig.*\.json|\.eslint.*|\.prettier.*|\.babel.*|\.stylelint.*|\.env\..*|\.git[a-z]+|\.[a-z]+ignore|\.nvmrc|\.tool-versions|\.python-version|\.ruby-version|\.node-version|requirements[-_.a-z0-9]*\.txt|constraints[-_.a-z0-9]*\.txt|dockerfile\..*|docker-compose.*\.ya?ml|compose.*\.ya?ml|.*\.code-workspace)$`)
	composeFile    = regexp.MustCompile(`^(docker-compose.*\.ya?ml|compose.*\.ya?ml|dockerfile(\..*)?|.*\.dockerfile|containerfile)$`)
	workflowFolder = regexp.MustCompile(`(^|/)\.(github|gitlab|circleci|buildkite)(/|$)`)
)

// Classify says what a tracked file is, and gives the words about its standing that its path
// shows. The head holds the first bytes of the file, or nothing for a file that was not opened.
// The words are in order and without repeats.
func Classify(name string, head []byte) (linkv1.ArchitectureFileCategory, []string) {
	category, hints := classifyPath(name)
	if (category == catCode || category == catConfiguration || category == catTooling || category == catTest) && looksGenerated(head) {
		category = catGenerated
	} else if len(head) > 0 && ambiguousScript(name, category) {
		language := LanguageOf(name)
		if a := AnalyzerFor(language); a != nil && testEvidence(a.Analyze(name, language, head)) {
			category = catTest
		}
	}
	return category, hints
}

// A product can have a testing feature. For a bare script name, use the script
// analyzer's framework imports and test calls, including when reusing cached facts.
func ambiguousScript(name string, category linkv1.ArchitectureFileCategory) bool {
	return (category == catCode || category == catTooling) && BareTestScript(name)
}

// BareTestScript reports the script names that require extra evidence of testing.
func BareTestScript(name string) bool {
	switch strings.ToLower(path.Base(name)) {
	case "test.ts", "tests.ts", "test.js", "tests.js":
		return true
	}
	return false
}

func testEvidence(facts *FileFacts) bool {
	return facts != nil && slices.Contains(facts.Hints, "test")
}

// classifyPath is the part of Classify that needs no content.
func classifyPath(name string) (linkv1.ArchitectureFileCategory, []string) {
	lower := strings.ToLower(name)
	base := path.Base(lower)
	ext := path.Ext(base)
	segments := strings.Split(lower, "/")
	folders := segments[:len(segments)-1]
	language := LanguageOf(name)

	// The words about a file's standing come from whole parts of its path and from whole words of
	// a name, never from a piece of a word: the folder "mockups" is no mock, and the file
	// "legacy_import.go" is not retired.
	original := strings.Split(name, "/")
	hintSet := map[string]bool{}
	testFolder, fixture := false, false
	for i, folder := range folders {
		// A root documentation tree can contain written specifications. Elsewhere
		// spec and specs retain their ordinary meaning for test suites.
		if testFolders[folder] && !((folder == "spec" || folder == "specs") && importpaths.DocumentationRoot(folders[0])) {
			testFolder = true
		}
		if fixtureFolders[folder] || testFolder && folder == "data" && !programmingLanguages[language] {
			fixture = true
		}
		if hint, ok := hintFolders[folder]; ok {
			hintSet[hint] = true
		}
		if hasWord(original[i], mockWords) {
			hintSet[hintMock] = true
		}
	}
	stem := strings.TrimSuffix(base, ext)
	originalBase := original[len(original)-1]
	// A retired file is known by a whole folder of its path or by a marker in its content, which
	// its analyzer reports. The name of a file alone does not retire it.
	if mockStem(strings.TrimSuffix(originalBase, path.Ext(originalBase))) {
		hintSet[hintMock] = true
	}
	if migrationFile.MatchString(base) && (hintSet[hintMigration] || ext == ".sql") {
		hintSet[hintMigration] = true
	} else if hintSet[hintMigration] && !programmingLanguages[language] {
		delete(hintSet, hintMigration)
	}
	if toolingExtensions[ext] && language == LangShell {
		hintSet[hintScript] = true
	}
	if hintSet[hintScript] && !programmingLanguages[language] {
		delete(hintSet, hintScript)
	}
	hints := make([]string, 0, len(hintSet))
	for hint := range hintSet {
		hints = append(hints, hint)
	}
	sort.Strings(hints)

	inFolder := func(set map[string]bool) bool {
		for _, folder := range folders {
			if set[folder] {
				return true
			}
		}
		return false
	}
	// A test name is stronger evidence than a folder called specs. Go only
	// compiles files ending in _test.go as tests.
	testName := func() bool {
		if language == LangGo {
			return strings.HasSuffix(base, "_test.go")
		}
		if language == LangRuby && (base == "rails_helper.rb" || base == "spec_helper.rb") {
			return true
		}
		return testFile.MatchString(originalBase) || testFile.MatchString(base)
	}

	switch {
	case IsPrivate(name):
		return catPrivate, hints
	case lockNames[base] || ext == ".lock" || ext == ".lockb":
		return catLock, hints
	case inFolder(vendoredFolders):
		return catVendored, hints
	case generatedFile.MatchString(base) || inFolder(generatedFolders):
		return catGenerated, hints
	// Test inputs and snapshots can themselves be documents or contracts.
	case fixture:
		return catTest, hints
	case documentationExtensions[ext] && !configurationNames[base] && !configFile.MatchString(base) && base != "cmakelists.txt" && base != "robots.txt":
		return catDocumentation, hints
	case ext == "" && documentationNames[base]:
		return catDocumentation, hints
	case documentationNames[stem] && !programmingLanguages[language] && ext != ".json" && ext != ".yaml" && ext != ".yml" && ext != ".toml":
		return catDocumentation, hints
	case importpaths.DocumentationSource(name) && (language == LangProto || !testName()):
		return catDocumentation, hints
	case testName(), language != LangGo && testFolder:
		return catTest, hints
	case assetExtensions[ext] || ext == ".svg":
		return catAsset, hints
	case toolingNames[base] || composeFile.MatchString(base) || workflowFolder.MatchString(lower):
		return catTooling, hints
	case toolingExtensions[ext]:
		return catTooling, hints
	case configurationNames[base] || configFile.MatchString(base):
		return catConfiguration, hints
	case inFolder(toolingFolders):
		if programmingLanguages[language] || configurationExtensions[ext] || ext == ".json" || ext == "" {
			return catTooling, hints
		}
	}
	switch {
	case dataExtensions[ext]:
		return catData, hints
	case language == LangJSON:
		if inFolder(dataFolders) {
			return catData, hints
		}
		return catConfiguration, hints
	case language == LangSQL && inFolder(dataFolders) && !hintSet[hintMigration]:
		return catData, hints
	case configurationExtensions[ext]:
		if inFolder(dataFolders) {
			return catData, hints
		}
		return catConfiguration, hints
	case programmingLanguages[language] || language == LangCSS || language == LangHTML:
		return catCode, hints
	case inFolder(map[string]bool{"docs": true, "doc": true, "documentation": true}):
		return catDocumentation, hints
	case strings.HasPrefix(base, ".") && ext == base:
		return catConfiguration, hints
	case ext == ".tmpl" || ext == ".tpl" || ext == ".gotmpl" || ext == ".hbs" || ext == ".ejs" || ext == ".erb" || ext == ".j2" || ext == ".jinja" || ext == ".mustache" || ext == ".graphql" || ext == ".gql" || ext == ".thrift" || ext == ".avsc":
		return catCode, hints
	}
	return catData, hints
}

// looksGenerated reports whether the first lines of a file say that a tool wrote it.
func looksGenerated(head []byte) bool {
	if len(head) == 0 {
		return false
	}
	if len(head) > 2048 {
		head = head[:2048]
	}
	lines := bytes.SplitN(head, []byte("\n"), 16)
	if len(lines) > 15 {
		lines = lines[:15]
	}
	for _, line := range lines {
		text := strings.TrimSpace(string(line))
		if len(text) > 300 {
			continue
		}
		// Only a comment says who wrote a file. A sentence of prose or a string of code does not.
		comment := false
		for _, prefix := range []string{"//", "#", "/*", "*", "--", "<!--", ";", "%", "\"\"\"", "'''"} {
			if strings.HasPrefix(text, prefix) {
				comment = true
				break
			}
		}
		if comment && generatedMark.MatchString(text) {
			return true
		}
	}
	return false
}

// looksBinary reports whether content is not text: it holds a zero byte in its first part.
func looksBinary(content []byte) bool {
	if len(content) > 8192 {
		content = content[:8192]
	}
	return bytes.IndexByte(content, 0) >= 0
}

// countLines counts the lines that are not blank.
func countLines(content []byte) uint32 {
	var lines uint32
	blank := true
	for _, b := range content {
		switch b {
		case '\n':
			if !blank {
				lines++
			}
			blank = true
		case ' ', '\t', '\r':
		default:
			blank = false
		}
	}
	if !blank {
		lines++
	}
	return lines
}
