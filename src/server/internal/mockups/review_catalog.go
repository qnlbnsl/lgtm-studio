package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
)

// Only the private, data-only ES module emitted by the preview builder is
// eligible. Including a key, changing an eager value, or changing even one
// byte of executable code must cost the ordinary check.
const catalogHeader = "const messages={__proto__:null,\n"
const catalogTail = "};\nexport default function message(key){const value=messages[key];return typeof value===\"function\"?value():value}\n"

var messageKey = regexp.MustCompile(`^"[A-Za-z0-9_.-]+"$`)

type messageCatalog struct {
	shape  [32]byte
	values [][]byte
}

func parseMessages(src []byte) *messageCatalog {
	if len(src) > 1<<20 || !utf8.Valid(src) || !bytes.HasPrefix(src, []byte(catalogHeader)) || !bytes.HasSuffix(src, []byte(catalogTail)) {
		return nil
	}
	src = src[len(catalogHeader) : len(src)-len(catalogTail)]
	if len(src) == 0 || src[len(src)-1] != '\n' {
		return nil
	}
	c := new(messageCatalog)
	h := sha256.New()
	h.Write([]byte(catalogHeader + catalogTail))
	seen := map[string]bool{}
	for line := range bytes.SplitSeq(src[:len(src)-1], []byte("\n")) {
		key, value, ok := bytes.Cut(line, []byte(":"))
		if !ok || len(c.values) >= 16384 || !messageKey.Match(key) || string(key) == `"__proto__"` || seen[string(key)] || len(value) < 3 || value[len(value)-1] != ',' {
			return nil
		}
		seen[string(key)] = true
		value = value[:len(value)-1]
		if literal, ok := bytes.CutPrefix(value, []byte("()=>")); ok {
			if len(literal) < 2 || literal[0] != '"' || !json.Valid(literal) {
				return nil
			}
			c.values = append(c.values, literal)
			h.Write(key)
		} else {
			var forms map[string]string
			if value[0] != '{' || json.Unmarshal(value, &forms) != nil || len(forms) != 2 {
				return nil
			}
			if _, ok := forms["one"]; !ok {
				return nil
			}
			if _, ok := forms["other"]; !ok {
				return nil
			}
			c.values = append(c.values, nil)
			h.Write(line)
		}
		h.Write([]byte{'\n'})
	}
	copy(c.shape[:], h.Sum(nil))
	return c
}

func (c *messageCatalog) digest(indices []int) string {
	if c == nil || len(indices) == 0 || len(indices) > 2048 {
		return ""
	}
	h := sha256.New()
	h.Write(c.shape[:])
	previous := -1
	for _, i := range indices {
		if i <= previous || i >= len(c.values) || c.values[i] == nil {
			return ""
		}
		previous = i
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(i)))
		h.Write(c.values[i])
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Coverage comes directly from the isolated browser. Strip it from the
// reviewer's response before applying the ordinary report size limit.
type messageReads struct {
	Source string
	Bits   []byte
}

func (p *previewInputs) stripMessageReads(raw []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields["messageReads"] == nil {
		return raw
	}
	var trace messageReads
	if json.Unmarshal(fields["messageReads"], &trace) == nil {
		p.mu.Lock()
		p.trace = trace
		p.mu.Unlock()
	}
	delete(fields, "messageReads")
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(fields) != nil {
		return nil
	}
	return bytes.TrimSpace(out.Bytes())
}

// Called with the input lock held, after the frame is closed. An ambiguous
// read keeps the raw file map. Never let an optimization lose an input.
func (p *previewInputs) projectedInputs() []byte {
	if p.catalogName == "" || len(p.trace.Bits) == 0 {
		return nil
	}
	source := sha256.Sum256(p.catalogData)
	if p.trace.Source != hex.EncodeToString(source[:]) {
		return nil
	}
	catalog := parseMessages(p.catalogData)
	if catalog == nil || len(p.trace.Bits) != (len(catalog.values)+7)/8 {
		return nil
	}
	var indices []int
	for i := range 8 * len(p.trace.Bits) {
		if p.trace.Bits[i/8]&(1<<(i%8)) != 0 {
			indices = append(indices, i)
		}
	}
	digest := catalog.digest(indices)
	if digest == "" {
		return nil
	}
	proof := board.CatalogRead{Indices: indices, Digest: digest}
	raw, err := json.Marshal(struct {
		Files    map[string]string
		Catalogs map[string]board.CatalogRead
	}{p.files, map[string]board.CatalogRead{p.catalogName: proof}})
	if err != nil || len(raw) > 64<<10 {
		return nil
	}
	return raw
}

type reviewCatalogs map[string]*messageCatalog

func (c reviewCatalogs) matches(name string, r board.CatalogRead) bool {
	return r.Digest != "" && c[name].digest(r.Indices) == r.Digest
}

// Fetch a changed catalog at most once outside the database lock. The
// transaction still verifies every proof against the latest accepted pass.
func (s *Service) resolveCatalogs(ctx context.Context, checkout place, commit string, previous map[string][]string, files map[string]string) reviewCatalogs {
	if len(previous) == 0 || len(previous) > 4 || !validCommit(commit) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	result := reviewCatalogs{}
	for name, ids := range previous {
		id := files[name]
		if id == "" || !strings.HasSuffix(name, ".messages.mjs") || !slices.ContainsFunc(ids, func(old string) bool { return old != id }) {
			continue
		}
		data, err := s.readSaved(ctx, checkout, commit, name)
		if err != nil || len(data) > 1<<20 || previewBlob(commit, data) != id {
			continue
		}
		if parsed := parseMessages(data); parsed != nil {
			result[name] = parsed
		}
	}
	return result
}
