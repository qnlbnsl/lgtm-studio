package importpaths

import (
	"bytes"
	"crypto/sha256"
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

const fingerprintBytes = 4

func fingerprint(file string) []byte {
	sum := sha256.Sum256([]byte(file))
	return sum[:fingerprintBytes]
}

// Fingerprints packs the paths of files. Two paths can share a fingerprint, so a lookup can take a
// new file for a tracked one, and never the other way round.
func Fingerprints(files []string) []byte {
	prints := make([][]byte, 0, len(files))
	for _, file := range files {
		prints = append(prints, fingerprint(file))
	}
	slices.SortFunc(prints, bytes.Compare)
	return bytes.Join(slices.CompactFunc(prints, bytes.Equal), nil)
}

// HasFingerprint says whether the packed paths can contain the file.
func HasFingerprint(packed []byte, file string) bool {
	want := fingerprint(file)
	for print := range slices.Chunk(packed, fingerprintBytes) {
		if bytes.Equal(print, want) {
			return true
		}
	}
	return false
}
