package architecture

import (
	"path"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Each reader contributes only its own completed facts. Never inspect files
// another worker may still be parsing. Published rows are immutable.
type scanPreview struct {
	mu    sync.Mutex
	files []*web.ArchitecturePreviewFile
}

func (p *scanPreview) add(file *web.ArchitecturePreviewFile) {
	if file.Path == "" || len(file.Path) > 256 || !utf8.ValidString(file.Path) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.files) < 12 {
		p.files = append(p.files, file)
		return
	}
	if file.EntryPoint {
		for i := len(p.files) - 1; i >= 0; i-- {
			if !p.files[i].EntryPoint {
				p.files[i] = file
				return
			}
		}
	}
}

func (p *scanPreview) snapshot() *web.ArchitecturePreview {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.files) == 0 {
		return nil
	}
	return &web.ArchitecturePreview{Files: slices.Clone(p.files)}
}

// Before linking, show only simple module references. A URL, query or
// expression in an import is never a dependency label.
func addDependency(file *web.ArchitecturePreviewFile, name string) {
	if name == "" || len(name) > 160 || slices.Contains(file.Imports, name) {
		return
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@._/-+", r)) {
			return
		}
	}
	file.Imports = append(file.Imports, name)
}

func (p *scanPreview) parsed(f *scanFile) {
	if f.category != catCode || f.facts == nil || f.generated {
		return
	}
	row := &web.ArchitecturePreviewFile{Path: f.rec.Path, EntryPoint: len(f.facts.Entries) > 0}
	for _, imp := range f.facts.Imports {
		name := imp.Spec
		if strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../") {
			name = path.Join(path.Dir(f.rec.Path), name)
		}
		addDependency(row, name)
		if len(row.Imports) == 2 {
			break
		}
	}
	if row.EntryPoint || len(row.Imports) > 0 {
		p.add(row)
	}
}

func linkedPreview(scan *link.ArchitectureScan) *web.ArchitecturePreview {
	entries := map[string]bool{}
	for _, entry := range scan.EntryPoints {
		entries[entry.Path] = true
	}
	for _, process := range scan.Processes {
		entries[process.EntryPath] = true
	}
	var p scanPreview
	for _, f := range scan.Files {
		if !entries[f.Path] && (f.Category != catCode || len(f.Imports) == 0) {
			continue
		}
		row := &web.ArchitecturePreviewFile{Path: f.Path, EntryPoint: entries[f.Path]}
		for _, imp := range f.Imports {
			if len(imp.Files) > 0 {
				addDependency(row, imp.Files[0])
			} else if _, name, ok := strings.Cut(imp.External, ":"); ok {
				addDependency(row, name)
			}
			if len(row.Imports) == 2 {
				break
			}
		}
		if row.EntryPoint || len(row.Imports) > 0 {
			p.add(row)
		}
	}
	return p.snapshot()
}
