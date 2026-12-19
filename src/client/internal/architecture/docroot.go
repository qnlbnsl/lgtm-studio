package architecture

import (
	"path"
	"strings"
)

// documentRoots are the folders that a web server serves PHP scripts from.
var documentRoots = map[string]bool{"public": true, "public_html": true, "www": true, "htdocs": true}

// PHPDocumentRoot returns the document root of a PHP script and the address that the script
// answers, or false for a file outside a document root or one that the server does not serve.
func PHPDocumentRoot(file string) (root, address string, ok bool) {
	lower := strings.ToLower(file)
	if !strings.HasSuffix(lower, ".php") || strings.HasSuffix(lower, ".blade.php") {
		return "", "", false
	}
	segments := strings.Split(file, "/")
	at := -1
	for k := 0; k < len(segments)-1; k++ {
		if documentRoots[segments[k]] {
			at = k
		}
	}
	if at < 0 {
		return "", "", false
	}
	rest := segments[at+1:]
	for _, part := range rest {
		if part == "" || part[0] == '_' || part[0] == '.' {
			return "", "", false
		}
	}
	if strings.EqualFold(rest[len(rest)-1], "index.php") {
		rest = rest[:len(rest)-1]
	}
	return strings.Join(segments[:at+1], "/"), "/" + strings.Join(rest, "/"), true
}

// phpPages tells which pages of PHP scripts the join step drops: a script that another file
// includes, and every script of a document root whose index.php loads Composer's autoloader. It
// is computed once, on the first question.
type phpPages struct {
	ready    bool
	included map[int]bool
	front    map[string]bool
}

// dropped reports whether the page of the file at an index is not a page.
func (p *phpPages) dropped(j *joiner, at int) bool {
	if !p.ready {
		p.ready, p.included, p.front = true, map[int]bool{}, map[string]bool{}
		for from, file := range j.files {
			if file.language != LangPHP || file.facts == nil {
				continue
			}
			for k, imp := range file.facts.Imports {
				if strings.HasSuffix(imp.Spec, "vendor/autoload.php") && path.Base(j.paths[from]) == "index.php" {
					p.front[path.Dir(j.paths[from])] = true
				}
				if k >= len(j.imports[from]) {
					continue
				}
				for _, target := range j.imports[from][k].Files {
					if other, ok := j.index[target]; ok && other != from {
						p.included[other] = true
					}
				}
			}
		}
	}
	root, _, ok := PHPDocumentRoot(j.paths[at])
	return !ok || p.included[at] || p.front[root]
}
