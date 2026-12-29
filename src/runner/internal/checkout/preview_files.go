package checkout

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"github.com/tdewolff/parse/v2/js"
	"golang.org/x/net/html"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
)

// Store each edge once. Hundreds of pages can share the same scripts and fonts.
type previewFiles map[string][]string

func (files previewFiles) invalidate(stale map[string]bool) {
	parents := map[string][]string{}
	for from, refs := range files {
		for _, to := range refs {
			parents[to] = append(parents[to], from)
		}
	}
	queue := slices.Collect(maps.Keys(stale))
	for len(queue) > 0 {
		for _, from := range parents[queue[0]] {
			if !stale[from] {
				stale[from] = true
				queue = append(queue, from)
			}
		}
		queue = queue[1:]
	}
}

// Include the dependency names as well as their contents in screen revisions.
func (files previewFiles) fingerprint(page string, objects map[string]string) string {
	if len(files[page]) == 0 {
		return objects[page]
	}
	seen := map[string]bool{page: true}
	queue := []string{page}
	hash := sha256.New()
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		fmt.Fprintf(hash, "%s\x00%s\x00", p, objects[p])
		for _, dep := range files[p] {
			if !seen[dep] {
				seen[dep] = true
				queue = append(queue, dep)
			}
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func previewError(name string) error {
	return &Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: "A local preview file is missing.", PreviewPath: name}
}

// Read regular blobs from the selected tree only. Batch each level of the graph
// so that recording a large set of pages does not start one process per file.
func (c *Checkout) previewFiles(ctx context.Context, head string, paths []string, objects map[string]string) (previewFiles, error) {
	files := previewFiles{}
	seen := map[string]bool{}
	var next []string
	for _, p := range paths {
		if screenName(p) && !seen[p] {
			seen[p] = true
			next = append(next, p)
		}
	}
	budget, edges := scanByteBudget, setupLimit
	for len(next) > 0 {
		level := next
		next = nil
		blobs, ok := c.treeObjects(ctx, head, level, false)
		if !ok {
			return nil, gitFailed()
		}
		var input bytes.Buffer
		var names []string
		for _, p := range level {
			if blobs[p] == "" {
				return nil, previewError(p)
			}
			objects[p] = blobs[p]
			switch strings.ToLower(path.Ext(p)) {
			case ".html", ".htm", ".svg", ".css", ".js", ".mjs", ".cjs":
				input.WriteString(blobs[p] + "\n")
				names = append(names, p)
			}
		}
		if len(names) == 0 {
			break
		}
		data, code, err := gitRun(ctx, c.git, c.Path, input.Bytes(), budget, "--no-replace-objects", "cat-file", "--batch")
		if err != nil || code != 0 {
			return nil, gitFailed()
		}
		budget -= len(data)
		if budget < 0 {
			return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The local preview sources exceed the import limit.")
		}
		for _, p := range names {
			header, rest, _ := bytes.Cut(data, []byte{'\n'})
			size, ok := strings.CutPrefix(string(header), blobs[p]+" blob ")
			n, err := strconv.Atoi(size)
			if !ok || err != nil || n < 0 || n >= len(rest) || rest[n] != '\n' {
				return nil, previewError(p)
			}
			refs, err := previewReferences(p, rest[:n:n])
			if err != nil {
				return nil, err
			}
			data = rest[n+1:]
			if len(refs) > 0 {
				files[p] = refs
			}
			for _, dep := range refs {
				edges -= len(dep) + 3
				if !seen[dep] {
					seen[dep] = true
					next = append(next, dep)
				}
				if len(seen) > importlimits.Paths || edges < 0 {
					return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The local preview references exceed the setup limit.")
				}
			}
		}
	}
	return files, nil
}

// The frame disallows base URLs. Resolve local references relative to the
// containing file, dropping query strings and fragments before the Git lookup.
func previewReferences(file string, data []byte) ([]string, error) {
	refs := map[string]bool{}
	var problem error
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "data:") || problem != nil {
			return
		}
		u, err := url.Parse(raw)
		if err != nil {
			problem = &Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "A local preview reference is invalid.", PreviewPath: file}
			return
		}
		if u.IsAbs() || u.Host != "" || u.Path == "" {
			return
		}
		name := path.Join(path.Dir(file), u.Path)
		if path.IsAbs(u.Path) {
			name = strings.TrimPrefix(path.Clean(u.Path), "/")
		}
		if !assetName(name) || name == setupPath || len(refs) >= importlimits.Paths {
			problem = &Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "A local preview reference is invalid.", PreviewPath: file}
			return
		}
		refs[name] = true
	}
	script := func(src []byte) {
		tree, err := js.Parse(parse.NewInputBytes(src[:len(src):len(src)]), js.Options{})
		if err != nil {
			problem = &Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "Studio could not read the local script imports.", PreviewPath: file}
			return
		}
		js.Walk(scriptReferences(add), tree)
	}
	switch strings.ToLower(path.Ext(file)) {
	case ".js", ".mjs", ".cjs":
		script(data)
	case ".css":
		styleReferences(data, add)
	default:
		tokens := html.NewTokenizer(bytes.NewReader(data))
		var inline string
		for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
			if kind == html.TextToken {
				switch inline {
				case "script":
					script(tokens.Text())
				case "style":
					styleReferences(tokens.Text(), add)
				}
				continue
			}
			inline = ""
			if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
				continue
			}
			tag := tokens.Token()
			attrs := map[string]string{}
			for _, attr := range tag.Attr {
				attrs[attr.Key] = attr.Val
			}
			styleReferences([]byte(attrs["style"]), add)
			switch tag.Data {
			case "script":
				add(attrs["src"])
				switch strings.ToLower(attrs["type"]) {
				case "", "module", "text/javascript", "application/javascript":
					if attrs["src"] == "" {
						inline = "script"
					}
				}
			case "style":
				inline = "style"
			case "link":
				for rel := range strings.FieldsSeq(strings.ToLower(attrs["rel"])) {
					switch rel {
					case "stylesheet", "icon", "preload", "modulepreload", "manifest", "apple-touch-icon":
						add(attrs["href"])
					}
				}
			case "image", "use":
				add(attrs["href"])
				add(attrs["xlink:href"])
			case "object":
				add(attrs["data"])
			case "img", "source", "input", "audio", "video", "track", "embed", "iframe":
				add(attrs["src"])
				add(attrs["poster"])
				for set := strings.TrimSpace(attrs["srcset"]); set != ""; {
					item, _, _ := strings.Cut(set, " ")
					if end := strings.IndexAny(item, "\t\r\n\f"); end >= 0 {
						item = item[:end]
					}
					add(strings.TrimRight(item, ","))
					set = strings.TrimSpace(set[len(item):])
					if !strings.HasSuffix(item, ",") {
						_, set, _ = strings.Cut(set, ",")
						set = strings.TrimSpace(set)
					}
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(refs)), problem
}

func styleReferences(data []byte, add func(string)) {
	if len(data) == 0 {
		return
	}
	l := css.NewLexer(parse.NewInputBytes(data[:len(data):len(data)]))
	imported := false
	for {
		kind, b := l.Next()
		switch kind {
		case css.ErrorToken:
			return
		case css.WhitespaceToken, css.CommentToken:
			continue
		case css.URLToken:
			value := strings.TrimSpace(strings.TrimSuffix(string(b[4:]), ")"))
			add(strings.Trim(value, "'\""))
		case css.StringToken:
			if imported {
				add(strings.Trim(string(b), "\"'"))
			}
		}
		imported = kind == css.AtKeywordToken && strings.EqualFold(string(b), "@import")
	}
}

type scriptReferences func(string)

func (add scriptReferences) Exit(js.INode) {}
func (add scriptReferences) Enter(node js.INode) js.IVisitor {
	var module []byte
	switch n := node.(type) {
	case *js.ImportStmt:
		module = n.Module
	case *js.ExportStmt:
		module = n.Module
	case *js.CallExpr:
		if fn, ok := n.X.(*js.LiteralExpr); ok && fn.TokenType == js.ImportToken && len(n.Args.List) > 0 {
			if value, ok := n.Args.List[0].Value.(*js.LiteralExpr); ok && value.TokenType == js.StringToken {
				module = value.Data
			}
		}
	case *js.NewExpr:
		if fn, ok := n.X.(*js.Var); ok && string(fn.Name()) == "URL" && n.Args != nil && len(n.Args.List) == 2 && moduleURL(n.Args.List[1].Value) {
			if value, ok := n.Args.List[0].Value.(*js.LiteralExpr); ok && value.TokenType == js.StringToken {
				add(strings.Trim(string(value.Data), "\"'"))
			}
		}
	}
	ref := strings.Trim(string(module), "\"'")
	if strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../") || strings.HasPrefix(ref, "/") {
		add(ref)
	}
	return add
}

func moduleURL(expr js.IExpr) bool {
	dot, ok := expr.(*js.DotExpr)
	if !ok {
		return false
	}
	_, meta := dot.X.(*js.ImportMetaExpr)
	return meta && dot.Y.String() == "url"
}
