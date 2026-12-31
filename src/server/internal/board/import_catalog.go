package board

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// CatalogRead records the catalog shape and values used by a single browser
// observation. Indices are the ordered, zero-based positions of the values.
type CatalogRead struct {
	Indices []int
	Digest  string
}

const maxCatalogReads = 64

func (r CatalogRead) valid() bool {
	if len(r.Digest) != 64 || !commitForm.MatchString(r.Digest) || len(r.Indices) == 0 || len(r.Indices) > 2048 {
		return false
	}
	prev := -1
	for _, i := range r.Indices {
		if i <= prev || i >= 16384 {
			return false
		}
		prev = i
	}
	return true
}

// Duplicate fields would allow one observation to mask another. Decode
// objects explicitly because encoding/json silently merges duplicate keys
// and accepts case-insensitive field names when decoding structs.
func observationObject(raw []byte) map[string]json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		key, err := d.Token()
		k, ok := key.(string)
		var value json.RawMessage
		if err != nil || !ok || fields[k] != nil || d.Decode(&value) != nil {
			return nil
		}
		fields[k] = value
	}
	return fields
}

func observationInputs(raw []byte) (map[string]string, map[string]CatalogRead) {
	if len(raw) > 64<<10 || !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, nil
	}
	fields := observationObject(raw)
	var catalogs map[string]CatalogRead
	// A plain file map remains exact-only, even for a file named "Files".
	if bytes.HasPrefix(fields["Files"], []byte("{")) {
		reads := observationObject(fields["Catalogs"])
		if len(fields) != 2 || len(reads) == 0 || len(reads) > 256 {
			return nil, nil
		}
		fields = observationObject(fields["Files"])
		catalogs = map[string]CatalogRead{}
		for name, data := range reads {
			entry := observationObject(data)
			var r CatalogRead
			if fields[name] == nil || !strings.HasSuffix(name, ".messages.mjs") || len(entry) != 2 ||
				bytes.Contains(entry["Indices"], []byte("null")) || json.Unmarshal(entry["Indices"], &r.Indices) != nil ||
				json.Unmarshal(entry["Digest"], &r.Digest) != nil || !r.valid() {
				return nil, nil
			}
			catalogs[name] = r
		}
	}
	if len(fields) == 0 || len(fields) > 256 {
		return nil, nil
	}
	files := make(map[string]string, len(fields))
	for name, data := range fields {
		var id string
		if clean, ok := importpaths.File(name); !ok || clean != name || len(name) > 240 || json.Unmarshal(data, &id) != nil || !commitForm.MatchString(id) {
			return nil, nil
		}
		files[name] = id
	}
	return files, catalogs
}

// Once a file has an untraced read, later observations can never narrow it.
// Keeping each distinct projection lets registration verify all clicks and
// themes without storing the text of the catalog.
func (p *previewProof) observeFile(name, id string, read CatalogRead) bool {
	old := p.Files[name]
	if old != "" && old != id {
		return false
	}
	p.Files[name] = id
	reads := p.Catalogs[name]
	if read.Digest == "" || old != "" && len(reads) == 0 {
		delete(p.Catalogs, name)
		return true
	}
	for _, prev := range reads {
		if slices.Equal(prev.Indices, read.Indices) {
			return prev.Digest == read.Digest
		}
	}
	if len(reads) == maxCatalogReads {
		delete(p.Catalogs, name)
		return true
	}
	if p.Catalogs == nil {
		p.Catalogs = map[string][]CatalogRead{}
	}
	p.Catalogs[name] = append(reads, read)
	return true
}

// A partial recheck must keep the dependencies of every prior click and
// theme matched at this revision. Registration verified each inherited
// projection against the current catalog, so use the freshly observed ID
// when available. Keep the original ID for a file that was not reloaded.
func (p *previewProof) inheritReads(previous previewProof) bool {
	for name, id := range previous.Files {
		reads := previous.Catalogs[name]
		if len(reads) == 0 {
			if !p.observeFile(name, id, CatalogRead{}) {
				return false
			}
			continue
		}
		if current := p.Files[name]; current != "" {
			id = current
		}
		for _, read := range reads {
			if !p.observeFile(name, id, read) {
				return false
			}
		}
	}
	return len(p.Files) <= 256
}

func (p previewProof) matches(files map[string]string, match func(string, CatalogRead) bool) bool {
	if p.Files[p.Entry] == "" {
		return false
	}
	for file, oid := range p.Files {
		next := files[file]
		if !commitForm.MatchString(oid) || len(next) != len(oid) {
			return false
		}
		if next == oid {
			continue
		}
		reads := p.Catalogs[file]
		if match == nil || !commitForm.MatchString(next) || !strings.HasSuffix(file, ".messages.mjs") || len(reads) == 0 || len(reads) > maxCatalogReads {
			return false
		}
		for _, read := range reads {
			if !read.valid() || !match(file, read) {
				return false
			}
		}
	}
	return true
}

// CommonPreviewInputs retains exact file identities when two runs of the
// same action have different traces. Missing or conflicting files disqualify
// that observation from reuse.
func CommonPreviewInputs(a, b []byte) []byte {
	left, _ := observationInputs(a)
	right, _ := observationInputs(b)
	if len(left) == 0 || !maps.Equal(left, right) {
		return nil
	}
	raw, _ := json.Marshal(left)
	return raw
}
