package importpaths

import (
	"path"
	"slices"
	"strings"
)

// MayDrawScreen says whether a source file can hold a screen, by its name alone.
func MayDrawScreen(file string) bool {
	name := strings.ToLower(path.Base(file))
	ext := path.Ext(name)
	switch path.Ext(strings.TrimSuffix(name, ext)) {
	case ".test", ".spec", ".stories", ".story":
		return false
	}
	// Plain JavaScript draws screens too. Its folder, or its name below the app folder of Next.js, tells
	// it apart from the other scripts.
	if ext == ".js" {
		folders := strings.Split(path.Dir(file), "/")
		if slices.ContainsFunc(folders, func(folder string) bool {
			return slices.Contains([]string{"screens", "pages", "views", "routes", "components"}, folder)
		}) {
			return true
		}
		return slices.Contains(folders, "app") && slices.Contains([]string{"page.js", "layout.js", "template.js", "default.js",
			"loading.js", "error.js", "global-error.js", "not-found.js", "forbidden.js", "unauthorized.js"}, name)
	}
	return slices.Contains([]string{".tsx", ".jsx", ".vue", ".svelte", ".astro", ".html", ".htm", ".xhtml", ".hbs", ".ejs", ".erb", ".cshtml", ".razor",
		".tmpl", ".gohtml", ".templ", ".twig", ".jinja", ".jinja2", ".j2", ".liquid", ".pug", ".mdx"}, ext) ||
		strings.HasSuffix(name, ".component.ts") || strings.HasSuffix(name, ".blade.php")
}
