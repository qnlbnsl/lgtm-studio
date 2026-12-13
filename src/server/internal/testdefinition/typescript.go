package testdefinition

import (
	"bytes"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"text/scanner"
)

var scriptExtensions = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"}

func scriptFile(name string) bool {
	return slices.Contains(scriptExtensions, path.Ext(name))
}

func scriptTest(name string) bool {
	stem := strings.TrimSuffix(name, path.Ext(name))
	return scriptFile(name) && (strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec"))
}

func scriptConfig(name string) bool {
	base := path.Base(name)
	switch base {
	case "package.json", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "bun.lock", "bun.lockb":
		return true
	}
	return strings.HasPrefix(base, "tsconfig") && strings.HasSuffix(base, ".json")
}

type scriptConfigPaths struct {
	base    string
	baseURL bool
	paths   map[string][]string
}

// Consider every matching alias. A project with overlapping configurations
// may require extra entries, but a more specific configuration cannot hide one.
func (c scriptConfigPaths) targets(specifier string) []string {
	var targets []string
	for pattern, templates := range c.paths {
		prefix, suffix, wildcard := strings.Cut(pattern, "*")
		part, ok := strings.CutPrefix(specifier, prefix)
		if !ok {
			continue
		}
		part, ok = strings.CutSuffix(part, suffix)
		if !ok || (!wildcard && part != "") {
			continue
		}
		for _, template := range templates {
			targets = append(targets, path.Join(c.base, strings.Replace(template, "*", part, 1)))
		}
	}
	return targets
}

func scriptGraph(files map[string][]byte) *graph {
	g := newGraph()
	localPackages := make(map[string]bool)
	var configs []scriptConfigPaths
	for name, data := range files {
		if !scriptConfig(name) {
			continue
		}
		if path.Base(name) == "package.json" {
			var pkg struct{ Name string }
			if json.Unmarshal(data, &pkg) == nil && pkg.Name != "" {
				localPackages[pkg.Name] = true
			}
		} else if bytes.Contains(data, []byte(`"paths"`)) || bytes.Contains(data, []byte(`"baseUrl"`)) {
			var config struct {
				CompilerOptions struct {
					BaseURL string
					Paths   map[string][]string
				}
			}
			if json.Unmarshal(data, &config) != nil || len(configs) >= listLimit {
				g.uncertain = true
				continue
			}
			count := len(config.CompilerOptions.Paths)
			for _, aliases := range config.CompilerOptions.Paths {
				count += len(aliases)
			}
			if count > listLimit {
				g.uncertain = true
				continue
			}
			configs = append(configs, scriptConfigPaths{
				base:    path.Join(path.Dir(name), config.CompilerOptions.BaseURL),
				baseURL: config.CompilerOptions.BaseURL != "",
				paths:   config.CompilerOptions.Paths,
			})
		}
	}
	for name, data := range files {
		if !scriptFile(name) {
			continue
		}
		if scriptTest(name) {
			g.testFiles[name] = []string{name}
		}
		imports, complete := scriptImports(data)
		if !complete {
			g.uncertain = true
		}
		for _, specifier := range imports {
			var targets []string
			if strings.HasPrefix(specifier, ".") {
				targets = append(targets, path.Join(path.Dir(name), specifier))
			} else {
				for _, config := range configs {
					targets = append(targets, config.targets(specifier)...)
					if config.baseURL {
						for _, candidate := range scriptCandidates(path.Join(config.base, specifier)) {
							if _, exists := files[candidate]; exists {
								g.dependsOn(name, candidate)
							}
						}
					}
				}
			}
			if len(targets) == 0 {
				pkg, rest, _ := strings.Cut(specifier, "/")
				if strings.HasPrefix(pkg, "@") {
					second, _, _ := strings.Cut(rest, "/")
					pkg += "/" + second
				}
				if localPackages[pkg] || strings.HasPrefix(specifier, "@/") || strings.HasPrefix(specifier, "#") || strings.HasPrefix(specifier, "/") {
					g.uncertain = true
				}
				continue
			}
			found := false
			for _, target := range targets {
				for _, candidate := range scriptCandidates(target) {
					if _, exists := files[candidate]; exists {
						g.dependsOn(name, candidate)
						found = true
					}
				}
			}
			if !found {
				g.uncertain = true
			}
		}
	}
	return g
}

// Include all possible local resolutions, including TypeScript's substitution
// of source extensions for the .js spelling in an import.
func scriptCandidates(base string) []string {
	names := []string{base}
	switch ext := path.Ext(base); ext {
	case ".js", ".jsx", ".mjs", ".cjs":
		names = append(names, strings.TrimSuffix(base, ext)+strings.Replace(ext, "j", "t", 1))
		if ext == ".js" {
			names = append(names, strings.TrimSuffix(base, ext)+".tsx")
		}
	default:
		for _, ext := range scriptExtensions {
			names = append(names, base+ext, path.Join(base, "index"+ext))
		}
	}
	return names
}

// Read import/export ... from, side-effect imports and literal import()/require()
// arguments. Consume comments and strings as tokens so examples cannot form edges.
func scriptImports(data []byte) ([]string, bool) {
	var scan scanner.Scanner
	scan.Init(bytes.NewReader(data))
	scan.Mode = scanner.ScanIdents | scanner.ScanComments | scanner.SkipComments
	scan.Error = func(*scanner.Scanner, string) {}
	var imports []string
	var older, last string
	argument := false
	for tok := scan.Scan(); tok != scanner.EOF; tok = scan.Scan() {
		if argument && tok != ')' && tok != ',' {
			// For example, import("./prefix" + suffix) is not a literal import.
			return imports, false
		}
		call := last == "(" && (older == "import" || older == "require")
		argument = call
		current := scan.TokenText()
		switch tok {
		case '\'', '"', '`':
			start := scan.Pos().Offset
			escaped := false
			for {
				r := scan.Next()
				if r == scanner.EOF {
					return imports, false
				}
				if r == tok {
					break
				}
				if r == '\\' {
					escaped = true
					scan.Next()
				}
			}
			value := string(data[start : scan.Pos().Offset-1])
			if tok == '`' && strings.Contains(value, "${") &&
				(strings.Contains(value, "import") || strings.Contains(value, "require")) {
				return imports, false
			}
			if call || last == "from" || last == "import" {
				if escaped || strings.Contains(value, "${") {
					return imports, false
				}
				imports = append(imports, value)
			}
			current = "literal"
		default:
			if call || (last == "import" && current == ".") {
				return imports, false
			}
		}
		older, last = last, current
	}
	return imports, scan.ErrorCount == 0
}
