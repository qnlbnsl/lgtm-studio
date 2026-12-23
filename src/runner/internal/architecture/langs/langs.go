// Package langs holds the analyzers and the import resolvers of the web and scripting languages.
//
// The owner decided on 2026-12-15 that the client scans a checkout for Architecture on demand. The
// engine in the parent package reads Go, Protocol Buffers and SQL (Structured Query Language).
// This package reads TypeScript, JavaScript, the script blocks of Vue and Svelte files, Python,
// Rust, Java, Kotlin, C#, Ruby, PHP, Swift and shell scripts.
//
// No analyzer here uses a parser library, starts a program or reads a second file. Each one is a
// tokenizer written by hand that skips comments and strings, and each one works in a time that is
// linear in the size of the file. An analyzer never panics: it recovers and returns what it has.
//
// The package registers its analyzers when it is imported. Each analyzer of a language whose
// imports need the repository's layout is also an architecture.Resolver, and Resolvers returns the
// same resolvers by language.
package langs

import (
	"bytes"
	"path"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

func init() {
	for _, analyzer := range All() {
		architecture.Register(analyzer)
	}
}

var (
	npm    = &npmResolver{}
	python = &pythonResolver{}
	light  = &lightResolver{}
)

// All returns one analyzer for each group of languages of this package.
func All() []architecture.Analyzer {
	return []architecture.Analyzer{
		scriptAnalyzer{},
		pythonAnalyzer{},
		lightAnalyzer{},
		shellAnalyzer{},
		serverlessAnalyzer{},
	}
}

// Resolvers returns the resolver of each language of this package whose imports can be resolved.
// The analyzer that AnalyzerFor returns for such a language implements architecture.Resolver too,
// and it is the same resolver.
func Resolvers() map[string]architecture.Resolver {
	out := map[string]architecture.Resolver{}
	for _, language := range (scriptAnalyzer{}).Languages() {
		out[language] = npm
	}
	out[architecture.LangPython] = python
	for _, language := range (lightAnalyzer{}).Languages() {
		out[language] = light
	}
	return out
}

// maxContent is the largest file that an analyzer reads. The engine sends at most 4 MiB.
const maxContent = 4 << 20

// guard runs one analysis and turns a panic into the facts that were collected before it.
func guard(facts *architecture.FileFacts, work func()) {
	defer func() {
		if recover() != nil {
			clamp(facts)
		}
	}()
	work()
	clamp(facts)
}

// clamp enforces the limits of the parent package and removes references that point nowhere.
func clamp(f *architecture.FileFacts) {
	if len(f.Symbols) > architecture.MaxSymbols {
		f.Symbols = f.Symbols[:architecture.MaxSymbols]
	}
	if len(f.Imports) > architecture.MaxImports {
		f.Imports = f.Imports[:architecture.MaxImports]
	}
	uses := f.Uses[:0]
	for _, use := range f.Uses {
		if use.Import < 0 || use.Import >= len(f.Imports) || use.Symbol >= len(f.Symbols) || len(uses) >= architecture.MaxUses {
			continue
		}
		if use.Symbol < -1 {
			use.Symbol = -1
		}
		uses = append(uses, use)
	}
	f.Uses = uses
	if len(f.Endpoints) > architecture.MaxEndpoints {
		f.Endpoints = f.Endpoints[:architecture.MaxEndpoints]
	}
	if len(f.RemoteCalls) > architecture.MaxRemoteCalls {
		f.RemoteCalls = f.RemoteCalls[:architecture.MaxRemoteCalls]
	}
	if len(f.StoreUses) > architecture.MaxStoreUses {
		f.StoreUses = f.StoreUses[:architecture.MaxStoreUses]
	}
	if len(f.Externals) > maxExternals {
		f.Externals = f.Externals[:maxExternals]
	}
	if len(f.Entries) > maxEntries {
		f.Entries = f.Entries[:maxEntries]
	}
	if len(f.Screens) > maxScreens {
		f.Screens = f.Screens[:maxScreens]
	}
	mounts := f.Mounts[:0]
	for _, mount := range f.Mounts {
		if mount.Import >= len(f.Imports) || len(mounts) >= maxMounts {
			continue
		}
		mounts = append(mounts, mount)
	}
	f.Mounts = mounts
	for i := range f.Symbols {
		if len(f.Symbols[i].Name) > maxName {
			f.Symbols[i].Name = f.Symbols[i].Name[:maxName]
		}
	}
	f.Hints = uniqueSorted(f.Hints)
}

// The limits of the facts that the parent package does not bound.
const (
	maxExternals = 200
	maxEntries   = 40
	maxScreens   = 200
	maxMounts    = 200
	maxName      = 120
)

func uniqueSorted(words []string) []string {
	if len(words) < 2 {
		return words
	}
	sort.Strings(words)
	out := words[:1]
	for _, word := range words[1:] {
		if word != out[len(out)-1] {
			out = append(out, word)
		}
	}
	return out
}

// lineIndex finds the line of a byte offset.
type lineIndex struct{ starts []int32 }

func newLineIndex(content []byte) lineIndex {
	starts := make([]int32, 1, 1+bytes.Count(content, []byte{'\n'}))
	for offset := 0; ; {
		next := bytes.IndexByte(content[offset:], '\n')
		if next < 0 {
			break
		}
		offset += next + 1
		starts = append(starts, int32(offset))
	}
	return lineIndex{starts}
}

// line returns the line of an offset, from 1.
func (l lineIndex) line(offset int) int {
	return sort.Search(len(l.starts), func(i int) bool { return int(l.starts[i]) > offset })
}

// span is a part of the content.
type span struct{ start, end int32 }

// factSet collects facts with their limits and without repeats.
type factSet struct {
	*architecture.FileFacts
	seen map[string]bool
}

func newFactSet(facts *architecture.FileFacts) factSet {
	return factSet{FileFacts: facts, seen: map[string]bool{}}
}

// once reports whether a key is new, and remembers it.
func (f *factSet) once(parts ...string) bool {
	key := strings.Join(parts, "\x00")
	if f.seen[key] {
		return false
	}
	if len(f.seen) < 20000 {
		f.seen[key] = true
	}
	return true
}

func (f *factSet) hint(word string) {
	if f.once("hint", word) {
		f.Hints = append(f.Hints, word)
	}
}

func (f *factSet) host(literal string, line int, symbol string) {
	if len(literal) > 2048 || len(f.Externals) >= maxExternals {
		return
	}
	if host := architecture.ExternalHost(urlHead(literal)); host != "" && f.once("host", host, symbol) {
		f.Externals = append(f.Externals, architecture.ExternalUse{Kind: "host", Name: host, Line: line, Symbol: symbol})
	}
}

func (f *factSet) program(command string, line int, symbol string) {
	name := programName(command)
	if name == "" || len(f.Externals) >= maxExternals || !f.once("program", name, symbol) {
		return
	}
	f.Externals = append(f.Externals, architecture.ExternalUse{Kind: "program", Name: name, Line: line, Symbol: symbol})
}

func (f *factSet) sql(text string, line int, symbol string) {
	if len(text) < 12 || len(f.StoreUses) >= architecture.MaxStoreUses || !startsSQL(text) {
		return
	}
	for _, use := range architecture.SQLStoreUses(text, line, symbol) {
		f.store(use)
	}
}

func (f *factSet) store(use architecture.StoreUse) {
	if use.Name == "" || len(use.Name) > maxName || len(f.StoreUses) >= architecture.MaxStoreUses {
		return
	}
	flags := "r"
	if use.Write {
		flags = "w"
	}
	if use.Defines {
		flags += "d"
	}
	if f.once("store", use.Kind, use.Name, use.Symbol, flags) {
		f.StoreUses = append(f.StoreUses, use)
	}
}

func (f *factSet) endpoint(endpoint architecture.Endpoint) {
	if endpoint.Address == "" || len(endpoint.Address) > 400 || len(f.Endpoints) >= architecture.MaxEndpoints {
		return
	}
	if f.once("endpoint", endpoint.Kind, endpoint.Method, endpoint.Address, endpoint.Mount) {
		f.Endpoints = append(f.Endpoints, endpoint)
	}
}

func (f *factSet) call(call architecture.RemoteCall) {
	if call.Address == "" || len(call.Address) > 400 || len(f.RemoteCalls) >= architecture.MaxRemoteCalls {
		return
	}
	if f.once("call", call.Kind, call.Method, call.Address, call.Symbol, call.Host) {
		f.RemoteCalls = append(f.RemoteCalls, call)
	}
}

func (f *factSet) entry(entry architecture.Entry) {
	if len(f.Entries) < maxEntries && f.once("entry", entry.Kind, entry.Label, entry.Symbol) {
		f.Entries = append(f.Entries, entry)
		f.hint("entry")
	}
}

func (f *factSet) screen(screen architecture.Screen) {
	if len(f.Screens) < maxScreens && f.once("screen", screen.Symbol, screen.Route) {
		f.Screens = append(f.Screens, screen)
	}
}

func (f *factSet) use(symbol, line, imp int, name string) {
	if len(f.Uses) >= architecture.MaxUses || imp < 0 {
		return
	}
	if f.once("use", itoa(symbol), itoa(imp), name) {
		f.Uses = append(f.Uses, architecture.Use{Symbol: symbol, Line: line, Import: imp, Name: name})
	}
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// urlHead cuts a literal that starts with a web address at the first character that cannot be
// part of the host or the path, such as the start of a variable part.
func urlHead(literal string) string {
	literal = strings.TrimSpace(literal)
	if !strings.Contains(literal, "://") {
		return ""
	}
	if i := strings.IndexAny(literal, " \t\r\n\"'`<>"); i >= 0 {
		literal = literal[:i]
	}
	scheme := strings.Index(literal, "://")
	rest := literal[scheme+3:]
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		// Only the host matters, and a variable part after it must not spoil the parse.
		rest = rest[:i]
	}
	return literal[:scheme+3] + rest
}

// hasScheme reports whether a literal starts with the scheme of a web address.
func hasScheme(literal string) bool {
	literal = strings.TrimLeft(literal, " \t")
	return strings.HasPrefix(literal, "http://") || strings.HasPrefix(literal, "https://") ||
		strings.HasPrefix(literal, "ws://") || strings.HasPrefix(literal, "wss://")
}

// programName returns the name of the program that a command line starts.
func programName(command string) string {
	fields := strings.Fields(command)
	for len(fields) > 0 && (strings.Contains(fields[0], "=") || fields[0] == "sudo" || fields[0] == "env" || fields[0] == "exec" || fields[0] == "nohup") {
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return ""
	}
	name := path.Base(strings.ReplaceAll(fields[0], "\\", "/"))
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".exe"), ".cmd")
	if name == "" || len(name) > 40 {
		return ""
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '+') {
			return ""
		}
	}
	if name[0] == '-' || name[0] == '.' {
		return ""
	}
	return name
}

// requestAddress turns the literal parts of the address of a web request into the normal address
// and the host. A variable part is written as "${}" by the caller. A leading variable part stands
// for a base address and is dropped.
func requestAddress(literal string) (address, host string) {
	literal = strings.TrimSpace(literal)
	if literal == "" || len(literal) > 2048 {
		return "", ""
	}
	if hasScheme(literal) {
		host = architecture.ExternalHost(urlHead(literal))
	} else {
		for strings.HasPrefix(literal, "${") {
			end := strings.IndexByte(literal, '}')
			if end < 0 {
				return "", ""
			}
			literal = literal[end+1:]
		}
		if literal == "" || literal[0] != '/' {
			return "", ""
		}
	}
	return architecture.NormalAddress(literal), host
}

// joinRoute joins a prefix and a path of a route.
func joinRoute(prefix, route string) string {
	if prefix == "" {
		return route
	}
	if route == "" || route == "/" {
		return prefix
	}
	return strings.TrimSuffix(prefix, "/") + "/" + strings.TrimPrefix(route, "/")
}

// cleanComment removes the comment marks of a comment and returns its text up to the first tag.
func cleanComment(text string) string {
	text = strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(text, "/*"):
		text = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
	case strings.HasPrefix(text, "<!--"):
		text = strings.TrimSuffix(strings.TrimPrefix(text, "<!--"), "-->")
	}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if ruledLine(line) {
			// A ruled line heads a section of the file. It says nothing about one definition.
			continue
		}
		line = strings.TrimLeft(line, "/#*!-;")
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "@") {
			if len(out) > 0 {
				break
			}
			continue
		}
		if line == "" {
			if len(out) > 0 {
				break
			}
			continue
		}
		out = append(out, line)
		if len(out) > 12 {
			break
		}
	}
	return strings.Join(out, " ")
}

// ruledLine reports whether a line of a comment is drawn with a row of marks.
func ruledLine(line string) bool {
	for _, rule := range []string{"----", "====", "****", "####", "~~~~", "───"} {
		if strings.Contains(line, rule) {
			return true
		}
	}
	return false
}

// sqlSecond holds, for each word that starts a statement of SQL, the
// words of which one must follow somewhere in the statement.
var sqlSecond = map[string][]string{
	"select":   {" from "},
	"insert":   {" into "},
	"update":   {" set "},
	"delete":   {" from "},
	"create":   {" table ", " index ", " view ", " schema ", " type ", " extension ", " trigger ", " function ", " sequence ", " database "},
	"alter":    {" table ", " index ", " view ", " schema ", " type ", " sequence ", " database "},
	"drop":     {" table ", " index ", " view ", " schema ", " type ", " trigger ", " function ", " sequence ", " database "},
	"truncate": {" table "},
	"with":     {" select ", " insert ", " update ", " delete "},
	"replace":  {" into "},
	"merge":    {" into "},
	"upsert":   {" into "},
}

// startsSQL reports whether a text starts as a statement of SQL does and goes on as one. A text
// that only holds a word of SQL, such as a list of style classes or a sentence, is no statement.
func startsSQL(text string) bool {
	at := 0
	for at < len(text) && at < 64 && (isSpace(text[at]) || text[at] == '(') {
		at++
	}
	end := at
	for end < len(text) && end-at < 10 && (text[end]|0x20 >= 'a' && text[end]|0x20 <= 'z') {
		end++
	}
	if end == at || end >= len(text) || !isSpace(text[end]) && text[end] != '(' {
		return false
	}
	word := text[at:end]
	second, ok := sqlSecond[strings.ToLower(word)]
	if !ok {
		return false
	}
	if word == "TRUNCATE" {
		return true
	}
	rest := text[end-1:]
	if len(rest) > 2048 {
		rest = rest[:2048]
	}
	rest = " " + strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer("(", " ", ")", " ", "*", " ").Replace(rest[1:])), " ")) + " "
	for _, need := range second {
		if strings.Contains(rest, need) {
			return true
		}
	}
	return false
}

// markupTags removes the tags that documentation comments of C# and Java wrap a sentence in.
var markupTags = strings.NewReplacer("<summary>", "", "</summary>", "", "<remarks>", "", "</remarks>", "", "<p>", "", "</p>", "", "<br>", "", "<br/>", "", "<para>", "", "</para>", "")

// docSentence returns the first sentence of a comment for a Doc field.
func docSentence(comment string) string {
	if len(comment) > 4096 {
		comment = comment[:4096]
	}
	clean := cleanComment(comment)
	if strings.Contains(clean, "<") {
		clean = strings.TrimSpace(markupTags.Replace(clean))
	}
	lower := strings.ToLower(clean)
	if len(lower) > 24 {
		lower = lower[:24]
	}
	for _, prefix := range []string{"eslint", "ts-", "prettier", "istanbul", "c8 ", "biome", "deno-", "nolint", "noqa", "pylint", "type: ignore", "rubocop", "shellcheck", "jshint", "todo", "fixme", "xxx"} {
		if strings.HasPrefix(lower, prefix) {
			// The comment speaks to a tool or to the next editor. It does not describe the code.
			return ""
		}
	}
	text := architecture.FirstSentence(clean)
	if !validText(text) {
		return ""
	}
	switch text[len(text)-1] {
	case '{', '}', ';', ':', '(', ',', '=':
		// The comment holds code that was switched off.
		return ""
	}
	return text
}

func validText(text string) bool {
	if text == "" || strings.ToValidUTF8(text, "") != text {
		return false
	}
	for at := 0; at < len(text); at++ {
		if text[at] < 0x20 || text[at] == 0x7f {
			return false
		}
	}
	return true
}

// directiveComment reports whether a comment speaks to a tool and not to a reader.
func directiveComment(comment string) bool {
	text := strings.ToLower(cleanComment(comment))
	for _, prefix := range []string{"eslint", "ts-", "prettier", "istanbul", "c8 ", "jshint", "global ", "globals ", "copyright", "spdx", "license", "licensed", "use strict", "vim:", "-*-", "type: ignore", "noqa", "pylint", "flake8", "mypy", "coding", "frozen_string_literal", "rubocop", "shellcheck", "biome", "deno-", "nolint", "(c)", "©"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return text == ""
}

// deprecatedComment reports whether a leading comment says that the file should not be used any more.
func deprecatedComment(comment string) bool {
	if len(comment) > 2048 {
		comment = comment[:2048]
	}
	lower := strings.ToLower(comment)
	if strings.Contains(lower, "@deprecated") || strings.Contains(lower, ".. deprecated::") {
		return true
	}
	return strings.HasPrefix(strings.TrimLeft(lower, "/*#!-;\"' \t\r\n"), "deprecated")
}

// generatedComment reports whether a leading comment says that a tool wrote the file.
func generatedComment(comment string) bool {
	if len(comment) > 2048 {
		comment = comment[:2048]
	}
	lower := strings.ToLower(comment)
	for _, mark := range []string{"@generated", "code generated", "do not edit", "auto-generated", "autogenerated", "automatically generated", "this file was generated", "this file is generated", "generated by", "generated from"} {
		if strings.Contains(lower, mark) {
			return true
		}
	}
	return false
}

// pathHints adds the hints that the path alone shows.
func pathHints(f *factSet, file string) {
	lower := "/" + strings.ToLower(file)
	base := path.Base(lower)
	switch {
	case strings.Contains(lower, "/__mocks__/") || strings.Contains(lower, "/mocks/") || strings.Contains(lower, "/mock/") ||
		strings.Contains(base, ".mock.") || strings.HasPrefix(base, "mock_") || strings.HasPrefix(base, "mock."):
		f.hint("mock")
	}
	if strings.Contains(base, ".stories.") || strings.Contains(base, ".story.") || strings.Contains(lower, "/examples/") || strings.Contains(lower, "/example/") {
		f.hint("example")
	}
	if strings.Contains(lower, "/fixtures/") || strings.Contains(lower, "/__fixtures__/") || strings.Contains(lower, "/testdata/") {
		f.hint("fixture")
	}
	if strings.Contains(lower, "/migrations/") || strings.Contains(lower, "/migrate/") {
		f.hint("migration")
	}
}

// testPath reports whether the path names a test file.
func testPath(file string) bool {
	lower := "/" + strings.ToLower(file)
	base := path.Base(lower)
	return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") || strings.Contains(base, "_test.") ||
		strings.HasPrefix(base, "test_") || strings.Contains(lower, "/__tests__/") || strings.Contains(lower, "/e2e/") ||
		strings.HasSuffix(strings.TrimSuffix(base, path.Ext(base)), "tests") && strings.Contains(lower, "/tests/")
}

// isUpper reports whether a name starts with a capital letter.
func isUpper(name string) bool {
	return name != "" && name[0] >= 'A' && name[0] <= 'Z'
}

// repoCache keeps what a resolver prepared for each repository. A resolver is shared by every
// scan of the process, and two scans may run at the same time. The cache does not hold a
// repository itself, so that the files and facts of a finished scan can be freed.
type repoCache[T any] struct {
	mu      sync.Mutex
	entries []repoEntry[T]
}

type repoEntry[T any] struct {
	key   repoKey
	value *T
}

// repoKey identifies one repository of one scan.
type repoKey struct {
	// pointer is the address of the repository when its type is a pointer, and zero otherwise.
	pointer uintptr
	// kept is a repository whose type is no pointer. It has no address, so it is compared itself.
	kept architecture.Repository
	// files, first and last tell a repository from a later one that got the same address.
	files       int
	first, last string
}

func keyOf(repo architecture.Repository) (key repoKey) {
	defer func() {
		if recover() != nil {
			key = repoKey{kept: repo}
		}
	}()
	if value := reflect.ValueOf(repo); value.Kind() == reflect.Pointer {
		key.pointer = value.Pointer()
	} else {
		key.kept = repo
	}
	files := repo.Files()
	key.files = len(files)
	if len(files) > 0 {
		key.first, key.last = files[0], files[len(files)-1]
	}
	return key
}

// same compares two keys and survives a repository type that cannot be compared.
func (k repoKey) same(other repoKey) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return k.pointer == other.pointer && k.files == other.files && k.first == other.first && k.last == other.last && k.kept == other.kept
}

func (c *repoCache[T]) get(repo architecture.Repository) *T {
	key := keyOf(repo)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		if entry.key.same(key) {
			return entry.value
		}
	}
	return nil
}

func (c *repoCache[T]) put(repo architecture.Repository, value *T) {
	key := keyOf(repo)
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, entry := range c.entries {
		if entry.key.same(key) || entry.key.pointer != 0 && entry.key.pointer == key.pointer {
			// The same address holds one repository at a time, so the older entry is of a scan that ended.
			c.entries[i] = repoEntry[T]{key, value}
			return
		}
	}
	if len(c.entries) >= 4 {
		c.entries = append(c.entries[:0], c.entries[1:]...)
	}
	c.entries = append(c.entries, repoEntry[T]{key, value})
}

// cleanPath joins and cleans a path of the repository. It returns nothing for a path that leaves the root.
func cleanPath(parts ...string) string {
	joined := path.Clean(path.Join(parts...))
	if joined == "." {
		return ""
	}
	if joined == ".." || strings.HasPrefix(joined, "../") || strings.HasPrefix(joined, "/") {
		return "\x00"
	}
	return joined
}

// dirOf returns the folder of a path, and the empty string for a file of the root.
func dirOf(file string) string {
	if i := strings.LastIndexByte(file, '/'); i >= 0 {
		return file[:i]
	}
	return ""
}

// within reports whether a file lies in a folder. The empty folder is the root.
func within(file, folder string) bool {
	return folder == "" || strings.HasPrefix(file, folder+"/")
}
