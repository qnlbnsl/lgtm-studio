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
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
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

func outsidePreview(name string) error {
	return &Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_OUTSIDE, Detail: "The preview cannot serve this reference.", PreviewPath: name}
}

type previewRef struct {
	name string
	// A bare stylesheet import may name a package. Only a committed file
	// beside the stylesheet makes it a local dependency.
	bare    bool
	outside bool
	module  bool
}

// Read regular blobs from the selected tree only. Batch each level of the graph
// so that recording a large set of pages does not start one process per file.
func (c *Checkout) previewFiles(ctx context.Context, head string, paths []string, objects map[string]string) (previewFiles, error) {
	return c.scanPreviewFiles(ctx, head, paths, objects, nil)
}

// A restore can withhold just the parents of a broken reference. A new
// recording must instead stop at the first broken reference.
func (c *Checkout) scanPreviewFiles(ctx context.Context, head string, paths []string, objects map[string]string, stale map[string]bool) (previewFiles, error) {
	type resource struct {
		previewRef
		frame         importpaths.PreviewFrame
		outsideParent string
	}
	files := previewFiles{}
	bareImports := map[string][]string{}
	seen := map[resource]bool{}
	var next []resource
	enqueue := func(r resource) {
		if !seen[r] {
			seen[r] = true
			next = append(next, r)
		}
	}
	for _, p := range paths {
		if screenName(p) {
			enqueue(resource{previewRef: previewRef{name: p}, frame: importpaths.FrameFor(p)})
		}
	}
	// References to directories are optional. Bind the index page when
	// present, so changes to unrelated files in the folder do not count.
	alias := map[string]string{}
	budget, edges := scanByteBudget, setupLimit
	for len(next) > 0 {
		level := next
		next = nil
		paths := make([]string, 0, len(level))
		dirs := map[string]bool{}
		for _, r := range level {
			if r.name == "." {
				// A root page can refer to its own folder. Never list the
				// whole tree to discover the root index.
				dirs["."] = true
				continue
			}
			paths = append(paths, r.name)
		}
		blobs, ok := c.treeObjects(ctx, head, paths, dirs)
		if !ok {
			return nil, gitFailed()
		}
		if len(dirs) > 0 {
			var indexes []string
			for dir := range dirs {
				if name := path.Join(dir, "index.html"); assetName(name) {
					indexes = append(indexes, name)
				}
				alias[dir] = ""
			}
			found, ok := c.treeObjects(ctx, head, indexes, map[string]bool{})
			if !ok {
				return nil, gitFailed()
			}
			for name, id := range found {
				alias[path.Dir(name)] = name
				blobs[name] = id
			}
		}
		var input bytes.Buffer
		var names []resource
		for _, r := range level {
			p := r.name
			if r.bare && blobs[p] == "" {
				continue
			}
			if dirs[p] && r.module {
				if stale == nil {
					return nil, previewError(p)
				}
				stale[p] = true
				continue
			}
			if dirs[p] {
				p = alias[p]
				if p == "" {
					continue
				}
				r.name = p
			}
			if blobs[p] == "" {
				if !r.module && path.Ext(p) == "" {
					alias[p] = ""
					continue
				}
				if stale != nil {
					stale[p] = true
					continue
				}
				return nil, previewError(p)
			}
			if r.outside {
				if stale != nil {
					// A different frame can serve the same target.
					stale[r.outsideParent] = true
					continue
				}
				return nil, outsidePreview(p)
			}
			objects[p] = blobs[p]
			switch strings.ToLower(path.Ext(p)) {
			case "":
				if !r.module {
					continue
				}
				fallthrough
			case ".html", ".htm", ".svg", ".css", ".js", ".mjs", ".cjs":
				input.WriteString(blobs[p] + "\n")
				names = append(names, r)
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
		for _, r := range names {
			p := r.name
			header, rest, _ := bytes.Cut(data, []byte{'\n'})
			size, ok := strings.CutPrefix(string(header), blobs[p]+" blob ")
			n, err := strconv.Atoi(size)
			if !ok || err != nil || n < 0 || n >= len(rest) || rest[n] != '\n' {
				return nil, gitFailed()
			}
			refs, err := previewReferences(r.frame, p, rest[:n:n])
			data = rest[n+1:]
			if err != nil {
				if stale != nil && AsCallError(err).GetPreviewPath() != "" {
					stale[p] = true
					continue
				}
				return nil, err
			}
			for _, dep := range refs {
				if dep.bare {
					bareImports[dep.name] = append(bareImports[dep.name], p)
				} else {
					files[p] = append(files[p], dep.name)
				}
				edges -= len(dep.name) + 3
				child := resource{previewRef: dep, frame: r.frame}
				if stale != nil && dep.outside {
					child.outsideParent = p
				}
				enqueue(child)
				if len(seen) > importlimits.Paths || edges < 0 {
					return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The local preview references exceed the setup limit.")
				}
			}
		}
	}
	for name, parents := range bareImports {
		// A recorded source directory can already have an object of its own.
		if _, folder := alias[name]; !folder && objects[name] != "" {
			for _, parent := range parents {
				files[parent] = append(files[parent], name)
			}
		}
	}
	if stale != nil {
		files.invalidate(stale)
	}
	for p, refs := range files {
		for i, dep := range refs {
			if name, ok := alias[dep]; ok {
				refs[i] = name
			}
		}
		slices.Sort(refs)
		refs = slices.Compact(refs)
		if refs[0] == "" {
			refs = refs[1:]
		}
		if len(refs) == 0 {
			delete(files, p)
		} else {
			files[p] = refs
		}
	}
	return files, nil
}

// The frame disallows base URLs. Resolve local references relative to the
// containing file, dropping query strings and fragments before the Git lookup.
func previewReferences(frame importpaths.PreviewFrame, file string, data []byte) ([]previewRef, error) {
	refs := map[string]previewRef{}
	var problem error
	reference := func(raw string, imported, module bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "data:") || problem != nil {
			return
		}
		u, err := url.Parse(raw)
		if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || strings.ContainsAny(u.Path, "{}") {
			return
		}
		name, served := frame.Resolve(file, u.Path)
		if name == ".." || strings.HasPrefix(name, "../") {
			// Keep the original reference for the agent. Never pass it to Git.
			problem = outsidePreview(u.Path)
			return
		}
		if (name != "." && !assetName(name)) || name == setupPath {
			if ext := path.Ext(name); module || ext != "" && ext != "." {
				problem = outsidePreview(u.Path)
			}
			return
		}
		bare := imported && !path.IsAbs(u.Path) && !strings.HasPrefix(u.Path, "./") && !strings.HasPrefix(u.Path, "../")
		if prior, ok := refs[name]; ok {
			module = module || prior.module
			bare = bare && prior.bare
			served = served && !prior.outside
		}
		if len(refs) >= importlimits.Paths {
			problem = refuse(link.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The local preview references exceed the setup limit.")
			return
		}
		refs[name] = previewRef{name: name, bare: bare, outside: !served, module: module}
	}
	add := func(raw string) { reference(raw, false, false) }
	module := func(raw string) { reference(raw, false, true) }
	style := func(raw string, imported bool) { reference(raw, imported, false) }
	script := func(src []byte) {
		tree, err := js.Parse(parse.NewInputBytes(src[:len(src):len(src)]), js.Options{})
		if err != nil {
			// A parser limitation is not evidence of a missing local file.
			return
		}
		js.Walk(scriptReferences{module: module, asset: add}, tree)
	}
	switch strings.ToLower(path.Ext(file)) {
	case "", ".js", ".mjs", ".cjs":
		script(data)
	case ".css":
		styleReferences(data, style)
	default:
		tokens := html.NewTokenizer(bytes.NewReader(data))
		var inline string
		for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
			if kind == html.TextToken {
				switch inline {
				case "script":
					script(tokens.Text())
				case "style":
					styleReferences(tokens.Text(), style)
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
			styleReferences([]byte(attrs["style"]), style)
			switch tag.Data {
			case "script":
				module(attrs["src"])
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
	result := make([]previewRef, 0, len(refs))
	for _, name := range slices.Sorted(maps.Keys(refs)) {
		result = append(result, refs[name])
	}
	return result, problem
}

func styleReferences(data []byte, add func(string, bool)) {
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
			add(strings.Trim(value, "'\""), imported)
		case css.StringToken:
			if imported {
				add(strings.Trim(string(b), "\"'"), true)
			}
		}
		imported = kind == css.AtKeywordToken && strings.EqualFold(string(b), "@import")
	}
}

type scriptReferences struct{ module, asset func(string) }

// A bundler can use a template without substitutions as a module path.
// Tagged and interpolated templates require executing the script.
func staticScriptPath(expr js.IExpr) []byte {
	switch value := expr.(type) {
	case *js.LiteralExpr:
		if value.TokenType == js.StringToken {
			return value.Data
		}
	case *js.TemplateExpr:
		if value.Tag == nil && len(value.List) == 0 {
			return value.Tail
		}
	}
	return nil
}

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
			module = staticScriptPath(n.Args.List[0].Value)
		}
	case *js.NewExpr:
		if fn, ok := n.X.(*js.Var); ok && string(fn.Name()) == "URL" && n.Args != nil && len(n.Args.List) == 2 && moduleURL(n.Args.List[1].Value) {
			if value := staticScriptPath(n.Args.List[0].Value); value != nil {
				add.asset(strings.Trim(string(value), "\"'`"))
			}
		}
	}
	ref := strings.Trim(string(module), "\"'`")
	if strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../") || strings.HasPrefix(ref, "/") {
		add.module(ref)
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
