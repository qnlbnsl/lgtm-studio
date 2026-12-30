package langs

import (
	"bytes"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// everyPath names one file of each language that this package reads.
var everyPath = []string{
	"a.ts", "a.tsx", "a.js", "a.jsx", "a.mjs", "a.vue", "a.svelte", "a.py", "a.rs", "a.java", "a.kt", "a.cs", "a.rb", "a.php", "a.swift", "a.sh",
	"app/x/page.tsx", "pages/api/x.ts", "src/routes/+page.svelte", "shop/urls.py", "src/screens/x.tsx",
}

// bounded runs the analyzer of a path over a content and fails when it panics or takes too long.
func bounded(t *testing.T, name string, content []byte, limit time.Duration) *architecture.FileFacts {
	t.Helper()
	language := architecture.LanguageOf(name)
	analyzer := architecture.AnalyzerFor(language)
	if analyzer == nil {
		t.Fatalf("no analyzer answers for %s", name)
	}
	start := time.Now()
	facts := analyzer.Analyze(name, language, content)
	if took := time.Since(start); took > limit {
		t.Errorf("%s: %d bytes took %v, more than %v", name, len(content), took, limit)
	}
	checkFacts(t, name, facts)
	return facts
}

func TestEveryLanguageIsRegistered(t *testing.T) {
	t.Parallel()
	want := []string{
		architecture.LangTypeScript, architecture.LangTSX, architecture.LangJavaScript, architecture.LangJSX, architecture.LangVue,
		architecture.LangSvelte, architecture.LangPython, architecture.LangRust, architecture.LangJava, architecture.LangKotlin,
		architecture.LangCSharp, architecture.LangRuby, architecture.LangPHP, architecture.LangSwift, architecture.LangShell,
	}
	resolvers := Resolvers()
	for _, language := range want {
		analyzer := architecture.AnalyzerFor(language)
		if analyzer == nil {
			t.Errorf("no analyzer is registered for %s", language)
			continue
		}
		resolver, resolves := analyzer.(architecture.Resolver)
		if language == architecture.LangShell {
			if resolves || resolvers[language] != nil {
				t.Errorf("shell scripts have a resolver")
			}
			continue
		}
		if !resolves || resolvers[language] == nil {
			t.Errorf("%s has no resolver: by assertion %v, by Resolvers %v", language, resolves, resolvers[language] != nil)
			continue
		}
		// Both ways to a resolver give the same answers.
		repo := newRepo(map[string]string{"package.json": `{"name": "x"}`, "a.ts": "", "b.ts": ""})
		one := resolver.Resolve(repo, "a.ts", architecture.Import{Spec: "./b"})
		two := resolvers[language].Resolve(repo, "a.ts", architecture.Import{Spec: "./b"})
		if strings.Join(one.Files, ",") != strings.Join(two.Files, ",") || one.External != two.External || one.Unresolved != two.Unresolved {
			t.Errorf("%s: the two resolvers disagree: %+v and %+v", language, one, two)
		}
	}
	for _, name := range everyPath {
		if architecture.AnalyzerFor(architecture.LanguageOf(name)) == nil {
			t.Errorf("no analyzer answers for the path %s", name)
		}
	}
}

func TestEmptyAndTinyFiles(t *testing.T) {
	t.Parallel()
	for _, name := range everyPath {
		for _, text := range []string{"", "\n", " ", "\x00", "\xff\xfe", "\xef\xbb\xbf", "{", "}", "(", "`", "'", "\"", "/", "/*", "//", "#", "<", "<script>", "</script>", "<?php", "\"\"\"", "'''", "r#\"", "@", "import", "from", "export", "export default", "use", "def", "class", "fn", "func", "=>", "${", "<a", "</", "<>"} {
			bounded(t, name, []byte(text), 2*time.Second)
		}
	}
}

func TestRandomBytes(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewSource(20261215))
	alphabet := []byte("abcxyzIE_$ \n\t(){}[]<>/\\*'\"`=;:,.#@!?&|+-0123456789\x00\xff")
	words := []string{"import ", "export ", "from ", "function ", "class ", "const ", "return ", "=> ", "${", "</", "/>", "/*", "*/", "//", "'''", "\"\"\"", "def ", "fn ", "use ", "impl ", "end\n", "<script>", "</script>", "require(", "fetch(", "app.get(", "router.service(", "createClient(", "@app.route(", "#[get(", "<?php ", "namespace ", "interface ", "enum ", "type ", "async ", "await ", "new ", "render(<", "path:", "element:", "mod ", "package ", "using "}
	for round := 0; round < 60; round++ {
		size := 1 + random.Intn(6000)
		var raw, mixed bytes.Buffer
		for raw.Len() < size {
			raw.WriteByte(byte(random.Intn(256)))
		}
		for mixed.Len() < size {
			if random.Intn(4) == 0 {
				mixed.WriteString(words[random.Intn(len(words))])
			} else {
				mixed.WriteByte(alphabet[random.Intn(len(alphabet))])
			}
		}
		for _, name := range everyPath {
			bounded(t, name, raw.Bytes(), 2*time.Second)
			bounded(t, name, mixed.Bytes(), 2*time.Second)
		}
	}
}

func TestUnterminatedText(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x y z ", 40000)
	cases := map[string]string{
		"a string of one quote":        "const a = 'never closed " + long,
		"a string of two quotes":       "const a = \"never closed " + long,
		"a template":                   "const a = `never closed ${ b + `inner ${ c " + long,
		"a hole of a template":         "const a = `x ${ { { ( [ " + long,
		"a block comment":              "/* never closed " + long,
		"a regular expression":         "const a = /never[closed " + long,
		"an element":                   "const a = <div className=\"x\" {...b}><span>{ c " + long,
		"an attribute":                 "const a = <div className=\"never closed " + long,
		"a script block":               "<script>\nimport a from 'b';\nconst c = `" + long,
		"a triple string":              "x = \"\"\"never closed\n" + long,
		"a raw string":                 "let a = r##\"never closed " + long,
		"a here document":              "x = <<~EOS\n" + long,
		"an import":                    "import { a, b, c " + long,
		"a call":                       "fetch('/api/x', { method: 'POST', body: JSON.stringify({ " + long,
		"a class":                      "export class A { m() { if (x) { " + long,
		"an escape at the end":         "const a = 'x\\",
		"a template escape at the end": "const a = `x\\",
		"a decorator":                  "@app.route(\"/x\"\ndef f(" + long,
	}
	for name, text := range cases {
		for _, file := range everyPath {
			t.Run(name+" in "+file, func(t *testing.T) {
				t.Parallel()
				bounded(t, file, []byte(text), 3*time.Second)
			})
		}
	}
}

func TestDeepNesting(t *testing.T) {
	t.Parallel()
	const depth = 200000
	cases := map[string]string{
		"braces":            strings.Repeat("{", depth) + strings.Repeat("}", depth),
		"open braces":       strings.Repeat("{", depth),
		"closing braces":    strings.Repeat("}", depth),
		"round brackets":    "f" + strings.Repeat("(", depth) + strings.Repeat(")", depth),
		"square brackets":   "x = " + strings.Repeat("[", depth) + strings.Repeat("]", depth),
		"arrow functions":   "const f = " + strings.Repeat("() => { return ", depth/10) + "1" + strings.Repeat(" }", depth/10),
		"templates":         "const a = " + strings.Repeat("`${", depth/10) + "1" + strings.Repeat("}`", depth/10),
		"elements":          "const a = " + strings.Repeat("<div>", depth/10) + strings.Repeat("</div>", depth/10) + ";",
		"element holes":     "const a = " + strings.Repeat("<a b={", depth/20) + "1" + strings.Repeat("}/>", depth/20) + ";",
		"generics":          "const a: " + strings.Repeat("Array<", depth/10) + "number" + strings.Repeat(">", depth/10) + " = [];",
		"calls of routers":  strings.Repeat("app.get('/x', (", depth/40) + strings.Repeat("))", depth/40),
		"classes":           strings.Repeat("class A { m() { ", depth/20) + strings.Repeat("} } ", depth/20),
		"python blocks":     pythonLadder(2000),
		"ruby blocks":       strings.Repeat("module A\nclass B\ndef c\n", 3000) + strings.Repeat("end\n", 9000),
		"rust modules":      strings.Repeat("mod a { impl B { fn c() { ", 3000) + strings.Repeat("} } } ", 3000),
		"objects of routes": "const routes = " + strings.Repeat("[{ path: '/a', children: ", depth/40) + "[]" + strings.Repeat(" }]", depth/40) + ";",
	}
	for name, text := range cases {
		for _, file := range everyPath {
			t.Run(name+" in "+file, func(t *testing.T) {
				t.Parallel()
				facts := bounded(t, file, []byte(text), 5*time.Second)
				if name == "python blocks" && file == "a.py" && (len(facts.Symbols) == 0 || facts.Symbols[0].Name != "f" || facts.Symbols[0].Line != 1) {
					t.Fatal("The Python parser missed the outer function.")
				}
			})
		}
	}
}

// pythonLadder writes functions nested one inside the other.
func pythonLadder(depth int) string {
	var out strings.Builder
	for level := 0; level < depth; level++ {
		out.WriteString(strings.Repeat(" ", level))
		out.WriteString("def f():\n")
	}
	return out.String()
}

func TestTwoMebibyteMinifiedLine(t *testing.T) {
	t.Parallel()
	unit := `var a0=function(e,t){return e.b?t.c(e,"x"):fetch("/api/v"+e.id,{method:"POST"}).then(function(r){return r.json()})},b0=/[a-z]+\/x/g.test(s)?1/2/3:` + "`t${e.a}u`" + `;app.get("/r/"+n,function(q,s){s.send(h("div",{className:"c"},x<y?1:2))});class C0 extends B{m(){return import("./l"+this.i)}}`
	var line bytes.Buffer
	for line.Len() < 2<<20 {
		line.WriteString(unit)
	}
	content := line.Bytes()
	if bytes.IndexByte(content, '\n') >= 0 {
		t.Fatalf("the minified text has a line break")
	}
	for _, name := range []string{"dist/bundle.min.js", "dist/bundle.ts", "dist/bundle.tsx", "dist/bundle.jsx", "dist/bundle.vue", "dist/bundle.py", "dist/bundle.rs", "dist/bundle.java", "dist/bundle.kt", "dist/bundle.cs", "dist/bundle.rb", "dist/bundle.php", "dist/bundle.swift", "dist/bundle.sh"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			facts := bounded(t, name, content, 10*time.Second)
			if facts == nil {
				t.Fatalf("no facts")
			}
		})
	}
	// A file over the limit of the scan is not read at all.
	huge := bytes.Repeat([]byte("export const a = 1;\n"), (5<<20)/20)
	for _, name := range []string{"big.ts", "big.py", "big.rs", "big.sh"} {
		facts := bounded(t, name, huge, 2*time.Second)
		if len(facts.Symbols) != 0 || len(facts.Imports) != 0 {
			t.Errorf("%s: a file of %d bytes was read", name, len(huge))
		}
	}
}

func TestLimitsHold(t *testing.T) {
	t.Parallel()
	var script, python, rust strings.Builder
	for at := 0; at < max(architecture.MaxSymbols, architecture.MaxImports)+1; at++ {
		n := itoa(at)
		script.WriteString("import { a" + n + " } from './m" + n + "';\nexport function f" + n + "() { a" + n + "(); fetch('/api/x" + n + "'); app.get('/r" + n + "', h); localStorage.getItem('k" + n + "'); return 'https://h" + n + ".partner.io/x'; }\n")
		python.WriteString("import m" + n + "\n\n@app.get(\"/r" + n + "\")\ndef f" + n + "():\n    requests.get(\"/api/x" + n + "\")\n    return m" + n + ".run(\"SELECT * FROM t" + n + " WHERE a = 1\")\n\n")
		rust.WriteString("use c" + n + "::Thing;\n#[get(\"/r" + n + "\")]\npub fn f" + n + "() { let _ = \"https://h" + n + ".partner.io/x\"; }\n")
	}
	for name, text := range map[string]string{"src/many.ts": "import express from 'express';\nconst app = express();\n" + script.String(), "many.py": python.String(), "many.rs": rust.String()} {
		facts := bounded(t, name, []byte(text), 10*time.Second)
		if len(facts.Symbols) != architecture.MaxSymbols || len(facts.Imports) != architecture.MaxImports {
			t.Errorf("%s: %d definitions and %d imports, want the limits %d and %d", name, len(facts.Symbols), len(facts.Imports), architecture.MaxSymbols, architecture.MaxImports)
		}
		if len(facts.Endpoints) == 0 || len(facts.Externals) > 200 {
			t.Errorf("%s: %d endpoints and %d externals", name, len(facts.Endpoints), len(facts.Externals))
		}
	}
}

func TestAnalysisIsAFunctionOfItsInput(t *testing.T) {
	t.Parallel()
	inputs := map[string]string{
		"src/server/app.ts":      serverSource,
		"app/api/main.py":        pythonService,
		"crates/api/src/main.rs": rustSource,
		"src/main/java/com/acme/shop/OrderController.java": javaSource,
	}
	for name, text := range inputs {
		first := analyze(t, name, text)
		done := make(chan *architecture.FileFacts, 8)
		for worker := 0; worker < 8; worker++ {
			go func() {
				language := architecture.LanguageOf(name)
				done <- architecture.AnalyzerFor(language).Analyze(name, language, []byte(text))
			}()
		}
		for worker := 0; worker < 8; worker++ {
			again := <-done
			if len(again.Symbols) != len(first.Symbols) || len(again.Imports) != len(first.Imports) || len(again.Uses) != len(first.Uses) ||
				len(again.Endpoints) != len(first.Endpoints) || len(again.RemoteCalls) != len(first.RemoteCalls) || len(again.StoreUses) != len(first.StoreUses) || again.Doc != first.Doc {
				t.Errorf("%s: two runs over the same content differ", name)
			}
		}
	}
}

func TestResolversAreSafeForConcurrentScans(t *testing.T) {
	t.Parallel()
	done := make(chan bool, 6)
	for worker := 0; worker < 6; worker++ {
		go func() {
			ok := true
			for round := 0; round < 20; round++ {
				name := "m" + itoa(worker) + "x" + itoa(round)
				repo := newRepo(map[string]string{
					"package.json":        `{"name": "` + name + `", "main": "index.ts"}`,
					"index.ts":            "import './" + name + "';\n",
					name + ".ts":          "export {};\n",
					"pkg/__init__.py":     "",
					"pkg/" + name + ".py": "",
					"Cargo.toml":          "[package]\nname = \"" + name + "\"\n",
					"src/lib.rs":          "mod " + name + ";\n",
					"src/" + name + ".rs": "",
				})
				facts := npm.Prepare(repo)
				python.Prepare(repo)
				light.Prepare(repo)
				ok = ok && len(facts) == 1 && facts[0].Name == name
				script := npm.Resolve(repo, "index.ts", architecture.Import{Spec: "./" + name})
				ok = ok && len(script.Files) == 1 && script.Files[0] == name+".ts"
				module := python.Resolve(repo, "index.py", architecture.Import{Spec: "pkg." + name})
				ok = ok && len(module.Files) == 1 && module.Files[0] == "pkg/"+name+".py"
				crate := light.Resolve(repo, "src/lib.rs", architecture.Import{Spec: "mod " + name})
				ok = ok && len(crate.Files) == 1 && crate.Files[0] == "src/"+name+".rs"
			}
			done <- ok
		}()
	}
	for worker := 0; worker < 6; worker++ {
		if !<-done {
			t.Errorf("a scan got the answers of another scan")
		}
	}
}
