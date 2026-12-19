// Package architecture scans a checkout for the Architecture page.
//
// The owner decided on 2026-12-15 that the client that holds a checkout scans it on demand. The
// scan reads tracked files of the working tree. It runs no repository script, no build and no
// package manager. It never reads a file that Git ignores or a file that looks private. It writes
// nothing into the checkout, and it keeps its cache in the client's state folder.
//
// A scan has two steps. The first step reads each file alone and turns it into FileFacts. That
// step is a pure function of the file's path and content, so its result is kept by content hash
// and reused by the next scan. The second step joins the facts of all files: it resolves imports
// to files, uses to definitions, and calls to the addresses that answer them.
//
// Each language has one Analyzer. An Analyzer may also be a Resolver when the imports of its
// language need the repository's layout to be resolved.
package architecture

import (
	"sort"
	"strings"
)

// FactsVersion is the version of FileFacts. A cache entry of another version is ignored. Raise it
// whenever an analyzer reports different facts for the same content.
const FactsVersion = 4

// Limits of one file's facts. An analyzer keeps the first entries and drops the rest.
const (
	MaxSymbols     = 300
	MaxImports     = 300
	MaxUses        = 600
	MaxEndpoints   = 400
	MaxRemoteCalls = 400
	MaxStoreUses   = 400
	MaxDocBytes    = 240
)

// The kinds of an Endpoint and a RemoteCall.
const (
	KindHTTP     = "http"
	KindRPC      = "rpc"
	KindMessage  = "message"
	KindCommand  = "command"
	KindSchedule = "schedule"
	KindConsumer = "consumer"
)

// Symbol is one named definition of a file.
type Symbol struct {
	Name string `json:"n"`
	// Kind is one of: function, method, type, interface, class, component, constant, variable,
	// message, service, table, rule.
	Kind     string `json:"k"`
	Line     int    `json:"l"`
	EndLine  int    `json:"e,omitempty"`
	Exported bool   `json:"x,omitempty"`
	// Doc is the first sentence of the definition's comment.
	Doc string `json:"d,omitempty"`
	// Receiver is the type that a method belongs to.
	Receiver string `json:"r,omitempty"`
}

// Import is one import as the source writes it.
type Import struct {
	Spec string `json:"s"`
	Line int    `json:"l"`
	// Alias is the local name that the file gives the whole import, such as the package name in Go
	// or a namespace import in TypeScript. Empty when the import binds names only.
	Alias string `json:"a,omitempty"`
	// Names are the single names that the import binds, as the file uses them. A renamed name is
	// written as "local=original".
	Names []string `json:"n,omitempty"`
}

// Use is one use of an imported name inside a file.
type Use struct {
	// Symbol is the index of the enclosing definition in FileFacts.Symbols, or -1 at file level.
	Symbol int `json:"y"`
	Line   int `json:"l"`
	// Import is the index, in FileFacts.Imports, of the import that brought the name in.
	Import int `json:"i"`
	// Name is the definition that is used, as the other file names it. Empty when the file uses
	// the import as a whole and no single name is known.
	Name string `json:"n,omitempty"`
}

// Values of Use.Import below zero. Only an analyzer of a language without an import for every
// name writes them.
const (
	// UseSamePackage says that the name is visible without an import. The join step looks for it in
	// the other files of the same package, and then in the files of the file's imports.
	UseSamePackage = -1
	// UseMethodByName says that the name is a method that is called on a value of an unknown type.
	// The join step matches it by its spelling among the methods that the file can reach.
	UseMethodByName = -2
)

// Endpoint is one address that the file declares or answers. An Endpoint with an empty Address
// that is not Declared is a weak handler: the join step keeps it only when one of its keys joins
// it with a declaration.
type Endpoint struct {
	// Kind is one of the Kind constants.
	Kind   string `json:"k"`
	Method string `json:"m,omitempty"`
	// Address is the path of a web request, the full name of a remote call such as
	// "/shop.v1.OrderService/PlaceOrder", the type of a message, or the name of a command.
	Address string `json:"a"`
	Line    int    `json:"l"`
	// Symbol is the name of the definition that answers. Empty for a declaration without code.
	Symbol string `json:"y,omitempty"`
	// Declared is true when the file declares the address in a contract and holds no handler, as a
	// Protocol Buffers file does for a remote call.
	Declared bool `json:"c,omitempty"`
	// Keys are further names under which a handler, a declaration and a call of the same address
	// meet when their addresses are written differently. See the key helpers below.
	Keys []string `json:"q,omitempty"`
	Doc  string   `json:"d,omitempty"`
	// Mount is the name of a router or a group that the address is registered on, when the file
	// cannot know the prefix. The join step adds the prefix of the place that mounts the router.
	Mount string `json:"o,omitempty"`
	// Weight ranks the handlers of one address when several places hold one. The join step keeps
	// the heaviest. Zero is the ordinary weight.
	Weight int `json:"w,omitempty"`
	// Owner names the code of another file that answers, when the declaring file holds no handler.
	// It is a class whose method Symbol answers, as a Laravel route names its controller, or, when
	// it starts with "./", a file relative to the declaring file's folder and without its
	// extension, whose definition Symbol answers, as the handler of a function of the Serverless
	// Framework names it. The join step places the endpoint at that code when it finds it.
	Owner string `json:"ow,omitempty"`
}

// RemoteCall is one place where the file calls an address.
type RemoteCall struct {
	Kind    string `json:"k"`
	Method  string `json:"m,omitempty"`
	Address string `json:"a,omitempty"`
	Line    int    `json:"l"`
	// Symbol is the name of the enclosing definition.
	Symbol string   `json:"y,omitempty"`
	Keys   []string `json:"q,omitempty"`
	// Host is the host of an address outside the repository.
	Host string `json:"h,omitempty"`
}

// StoreUse is one use or definition of a place that keeps state.
type StoreUse struct {
	// Kind is one of: table, bucket, key, file, browser, queue, topic.
	Kind string `json:"k"`
	Name string `json:"n"`
	Line int    `json:"l"`
	// Symbol is the name of the enclosing definition.
	Symbol string `json:"y,omitempty"`
	Write  bool   `json:"w,omitempty"`
	// Defines is true where the store is created, such as a CREATE TABLE statement.
	Defines bool `json:"f,omitempty"`
}

// ExternalUse is one use of something outside the repository that is not an import: a host that
// the code names, or a program that it starts.
type ExternalUse struct {
	// Kind is host or program.
	Kind   string `json:"k"`
	Name   string `json:"n"`
	Line   int    `json:"l"`
	Symbol string `json:"y,omitempty"`
}

// Entry is one place where a process starts or work enters.
type Entry struct {
	// Kind is one of: program, server, screen, command, schedule, handler.
	Kind   string `json:"k"`
	Line   int    `json:"l"`
	Symbol string `json:"y,omitempty"`
	Label  string `json:"b,omitempty"`
}

// Screen is one screen of the product that the file draws.
type Screen struct {
	Line   int    `json:"l"`
	Symbol string `json:"y,omitempty"`
	Route  string `json:"r,omitempty"`
	Label  string `json:"b,omitempty"`
}

// FileFacts is everything that one analyzer learns from one file alone.
type FileFacts struct {
	// Doc is the first sentence of the file's leading comment.
	Doc string `json:"doc,omitempty"`
	// Package is the name that the file declares for its package or module, when the language has one.
	Package     string        `json:"pkg,omitempty"`
	Symbols     []Symbol      `json:"sym,omitempty"`
	Imports     []Import      `json:"imp,omitempty"`
	Uses        []Use         `json:"use,omitempty"`
	Endpoints   []Endpoint    `json:"end,omitempty"`
	RemoteCalls []RemoteCall  `json:"call,omitempty"`
	StoreUses   []StoreUse    `json:"store,omitempty"`
	Externals   []ExternalUse `json:"ext,omitempty"`
	Entries     []Entry       `json:"entry,omitempty"`
	Screens     []Screen      `json:"screen,omitempty"`
	// Hints are words about the file's standing: deprecated, experiment, example, fixture, mock,
	// migration, entry, script, generated.
	Hints []string `json:"hint,omitempty"`
	// Mounts say that this file registers a router or a group of another name under a prefix.
	Mounts []Mount `json:"mount,omitempty"`
}

// Mount says that a file registers the router named Name under Prefix.
type Mount struct {
	Name   string `json:"n"`
	Prefix string `json:"p"`
	Line   int    `json:"l"`
	// Import is the index of the import that brought the router in, or one of the Mount kinds below.
	Import int `json:"i"`
	// On is the name of the router or the group of this file that the mount is made on, as the
	// Mount field of an Endpoint of this file would name it. The prefix of that router comes in
	// front of Prefix, so that mounts in a chain compose. Empty when the mount is made on the
	// application itself.
	On string `json:"on,omitempty"`
}

// The kinds of a mount that no single import names.
const (
	// MountLocal mounts a router of a file in the same folder and package.
	MountLocal = -1
	// MountAnywhere mounts the routers of that name in any file of the same language. The join step
	// uses it only when no import, no file of the same folder and no file itself mounts the router.
	// A C# extension mapper is visible through global usings that the scan does not follow.
	MountAnywhere = -2
	// MountDefault is the prefix that a file gives its own routes by convention, such as /api for
	// Laravel's routes/api.php. A mount by any other file replaces it.
	MountDefault = -3
)

// InheritedMount starts the mount name of the routes of an abstract or generic ASP.NET Core
// controller, followed by the class name. ASP.NET Core serves those routes only through the classes
// that derive from it. Each such class states a mount of that name for each of its own route
// templates, and the join step copies the routes into that class's file under each template.
const InheritedMount = "aspnet-base:"

// The Serverless Framework names in mounts and in the Mount field of an endpoint. A route of a
// function at the key path P of a YAML file, such as "functions.createOrder", carries
// ServerlessFunction+P, and a file that is itself one function has the key path "". An inclusion
// ${file(x.yml):key} at the key path P is a mount named ServerlessInclude+P whose Prefix is the
// included file as written, relative to the including file, and whose On is the selected key. A
// function at the key path P whose handler or events hold an inclusion, such as
// `events: ${file(./events.yml):orders}`, gives no routes of its own and states a mount named
// ServerlessDeferred+P, and the join step reads the file again with the included values in place.
// A configuration states a mount named ServerlessConfig. The join step starts from each
// configuration at its key "functions" and follows the inclusions.
const (
	ServerlessFunction = "serverless-fn:"
	ServerlessInclude  = "serverless-include:"
	ServerlessConfig   = "serverless-config"
	ServerlessDeferred = "serverless-deferred:"
)

// FirebaseFunction is the mount name of the route of a Firebase function, at its exported name.
// ExportedAs starts the name of a mount that says that a file exports a name of another file again
// under a new name, as in `export { approveItem as approve } from './items'`: the name follows the
// mark, the Prefix is the new name, and the Import names the other file. Firebase deploys the
// function under the new name, so the join step moves its route there.
const (
	FirebaseFunction = "firebase-function"
	ExportedAs       = "exported-as:"
)

// BaseTemplateMount starts the mount name under which an abstract or generic ASP.NET Core
// controller states each of its own route templates, followed by the class name. BaseTemplate
// starts the prefix of an InheritedMount of a class that has no template of its own: the class
// takes the templates of its base, with its controller name, which follows the mark, for the
// [controller] token.
const (
	BaseTemplateMount = "aspnet-template:"
	BaseTemplate      = "[base-template]"
)

// ConventionalMount is the mount name of the actions of an ASP.NET Core controller without
// attribute routes, at the address /controller/action. ConventionalAreaMount is that of the actions
// of a controller of an area, at /area/controller/action. Conventional routing reaches them through
// a pattern that MapControllerRoute names in another file, which states the whole pattern as the
// prefix of a mount named ConventionalMount. The join step puts each action into each pattern that
// takes an area exactly when the action has one, and drops an action that no pattern reaches.
const (
	ConventionalMount     = "aspnet-conventional"
	ConventionalAreaMount = "aspnet-conventional-area"
)

// DocumentPage is the mount name of a PHP script under a document root, such as public/, which
// answers at its own address. The join step drops it when another file includes the script, which
// is then a part of a page, or when the index.php of its document root loads Composer's autoloader,
// which says that a framework's front controller answers every request of that root.
const DocumentPage = "php-page"

// Analyzer reads the files of one language.
type Analyzer interface {
	// Languages returns the language names that the analyzer reads, as LanguageOf returns them.
	Languages() []string
	// Analyze turns one file into facts. It must depend only on the path, the language and the
	// content, because its result is cached by content hash. It must not read any other file, and
	// it must return within a time that is linear in the size of the content. A file that it
	// cannot read gives empty facts and no panic.
	Analyze(path, language string, content []byte) *FileFacts
}

// Repository is what a Resolver may know about the whole checkout.
type Repository interface {
	// Has reports whether the path is a tracked file.
	Has(path string) bool
	// Files returns every tracked path in order. The caller must not change the slice.
	Files() []string
	// InFolder returns the tracked files directly inside a folder, in order.
	InFolder(folder string) []string
	// ReadSmall reads a tracked configuration file of at most 256 KiB, such as a manifest. It
	// returns nil for a file that is missing, larger, private or not regular.
	ReadSmall(path string) []byte
	// Facts returns the facts of a tracked file that was parsed, or nil.
	Facts(path string) *FileFacts
	// Language returns the language of a tracked file.
	Language(path string) string
}

// Resolution is where one import leads.
type Resolution struct {
	// Files are the tracked files that the import names. A package of several files lists each.
	Files []string
	// External is the package outside the repository, with its ecosystem in front, such as
	// "npm:preact" or "go:github.com/jackc/pgx/v5".
	External string
	// Unresolved is true when the import names something of the repository that was not found.
	Unresolved bool
}

// Resolver resolves the imports of the languages of an Analyzer. The join step calls Prepare once
// for each scan and then Resolve for each import.
type Resolver interface {
	// Prepare reads what the resolver needs, such as manifests. It returns the packages that it found.
	Prepare(repo Repository) []PackageFact
	// Resolve says where one import of one file leads.
	Resolve(repo Repository, path string, imp Import) Resolution
}

// PackageFact is one package or module that a manifest declares.
type PackageFact struct {
	// Folder is the folder of the manifest. It identifies the package.
	Folder string
	Name   string
	// Ecosystem is one of: go, npm, python, rust, jvm, dotnet, ruby, php.
	Ecosystem       string
	Manifest        string
	WorkspaceMember bool
	// Entries are the files that the manifest names as the starts of programs, with the name of each.
	Entries []PackageEntry
}

// PackageEntry is one program that a manifest declares.
type PackageEntry struct {
	Path string
	Name string
	// Kind is one of: website, server, client, command, worker, desktop, library.
	Kind string
}

var analyzers = map[string]Analyzer{}

// Register makes an analyzer answer for its languages. It is called from init.
func Register(a Analyzer) {
	for _, language := range a.Languages() {
		analyzers[language] = a
	}
}

// AnalyzerFor returns the analyzer of a language, or nil.
func AnalyzerFor(language string) Analyzer { return analyzers[language] }

// Languages returns the languages that have an analyzer, in order.
func Languages() []string {
	out := make([]string, 0, len(analyzers))
	for language := range analyzers {
		out = append(out, language)
	}
	sort.Strings(out)
	return out
}

// The key helpers. A key joins a declaration, a handler and a call that name one address in
// different ways. Two facts meet when they share a kind and either an address or a key.

// RPCInputKey is the key of a remote call by the short name of its request message, such as
// "PlaceOrderRequest". A handler in Go names its request type and not its service.
func RPCInputKey(message string) string {
	if i := strings.LastIndexByte(message, '.'); i >= 0 {
		message = message[i+1:]
	}
	return "rpc-input:" + message
}

// RPCMethodKey is the key of a remote call by its method name alone, in lower case without
// separators, such as "placeorder". A caller in TypeScript names the method and not the service.
// A match by this key alone is a match by name.
func RPCMethodKey(method string) string {
	return "rpc-method:" + strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(method))
}

// RPCServiceKey is the key of a remote call by its service and method, in lower case without
// separators, such as "orderservice.placeorder".
func RPCServiceKey(service, method string) string {
	if i := strings.LastIndexByte(service, '.'); i >= 0 {
		service = service[i+1:]
	}
	clean := strings.NewReplacer("_", "", "-", "")
	return "rpc:" + strings.ToLower(clean.Replace(service)) + "." + strings.ToLower(clean.Replace(method))
}

// MessageKey is the key of a typed message by the name of its type in lower case without
// separators, such as "machinecallcommitsetup" for the Go type MachineCall_CommitSetup and for the
// field commit_setup of the message MachineCall.
func MessageKey(name string) string {
	return "message:" + strings.ToLower(strings.NewReplacer("_", "", "-", "", ".", "").Replace(name))
}

// PackageKey is the key of the package that declares a typed message, such as "shop.v1". It joins
// nothing alone. It only decides between two declarations that share another key, such as two
// messages of one name in two packages of a contract.
func PackageKey(name string) string {
	return "package:" + strings.ToLower(name)
}

// FirstSentence cuts a comment to its first sentence and to MaxDocBytes.
func FirstSentence(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	for i := 0; i < len(text)-1; i++ {
		if (text[i] == '.' || text[i] == '!' || text[i] == '?') && text[i+1] == ' ' {
			text = text[:i+1]
			break
		}
	}
	if len(text) > MaxDocBytes {
		cut := MaxDocBytes
		for cut > 0 && text[cut]&0xC0 == 0x80 {
			cut--
		}
		text = strings.TrimSpace(text[:cut]) + "…"
	}
	return text
}

// RPCStemKey is the key of a remote call by the stem of its owner and its method. The owner is a
// service such as "FileService" or the name that a caller gives its client, such as "files". Both
// give the stem "file", so a caller that writes `clients.files.listCheckouts(...)` meets the
// method ListCheckouts of FileService. A match by this key is a match by name.
func RPCStemKey(owner, method string) string {
	if i := strings.LastIndexByte(owner, '.'); i >= 0 {
		owner = owner[i+1:]
	}
	clean := strings.NewReplacer("_", "", "-", "")
	owner = strings.ToLower(clean.Replace(owner))
	for _, suffix := range []string{"serviceclient", "service", "client", "api"} {
		if len(owner) > len(suffix) {
			owner = strings.TrimSuffix(owner, suffix)
		}
	}
	if len(owner) > 2 && strings.HasSuffix(owner, "s") {
		owner = owner[:len(owner)-1]
	}
	return "rpc-stem:" + owner + "." + strings.ToLower(clean.Replace(method))
}

// The language names. LanguageOf returns one of them, or the empty string for a file whose
// language no analyzer could read. An analyzer registers for the names that it reads.
const (
	LangGo         = "go"
	LangProto      = "proto"
	LangSQL        = "sql"
	LangTypeScript = "typescript"
	LangTSX        = "tsx"
	LangJavaScript = "javascript"
	LangJSX        = "jsx"
	LangVue        = "vue"
	LangSvelte     = "svelte"
	LangPython     = "python"
	LangRust       = "rust"
	LangJava       = "java"
	LangKotlin     = "kotlin"
	LangCSharp     = "csharp"
	LangRuby       = "ruby"
	LangPHP        = "php"
	LangSwift      = "swift"
	LangC          = "c"
	LangCPP        = "cpp"
	LangShell      = "shell"
	LangCSS        = "css"
	LangHTML       = "html"
	LangMarkdown   = "markdown"
	LangJSON       = "json"
	LangYAML       = "yaml"
	LangTOML       = "toml"
)
