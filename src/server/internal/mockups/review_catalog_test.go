package mockups

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
)

const exampleCatalog = catalogHeader + `"first":()=>"Ready 📖",
"second":()=>"Other",
"count":{"one":"Item","other":"Items"},
` + catalogTail

func TestSavedCatalogEvidence(t *testing.T) {
	const name = "assets/shared.messages.mjs"
	commit := strings.Repeat("a", 40)
	first := []byte(exampleCatalog)
	observe := func(src []byte, bits string) *previewInputs {
		p := &previewInputs{commit: commit, entry: "home.html"}
		p.add(p.entry, []byte("Home"))
		p.add(name, first)
		raw := fmt.Appendf(nil, `{"before":{"text":"Home"},"messageReads":{"source":"%x","bits":"%s"}}`, sha256.Sum256(src), bits)
		if got := string(p.stripMessageReads(raw)); got != `{"before":{"text":"Home"}}` {
			t.Fatal(got)
		}
		return p
	}
	var proof struct {
		Files    map[string]string
		Catalogs map[string]board.CatalogRead
	}
	raw := observe(first, "AQ==").snapshot()
	if err := json.Unmarshal(raw, &proof); err != nil || proof.Files[name] != previewBlob(commit, first) || !slices.Equal(proof.Catalogs[name].Indices, []int{0}) || bytes.Contains(raw, []byte("Ready")) {
		t.Fatalf("Unexpected saved evidence %s", raw)
	}
	for _, tt := range []struct {
		from, to string
		match    bool
	}{
		{"Other", "New text", true}, {"Other", "A longer text with emoji 🖊️", true}, {"Other", "", true},
		{"Ready", "Changed", false}, {"Items", "Many items", false}, {"second", "different", false},
		{"Other\"", "Other\"+something()", false}, {"key){", "key){run();", false},
	} {
		src := []byte(strings.Replace(exampleCatalog, tt.from, tt.to, 1))
		if bytes.Equal(src, first) {
			t.Fatal("no edit", tt)
		}
		s := &Service{}
		s.saved.put(savedFileKey{"", "", commit, name}, src)
		old := map[string][]string{name: {proof.Files[name]}}
		ids := map[string]string{name: previewBlob(commit, src)}
		c := s.resolveCatalogs(t.Context(), place{}, commit, old, ids)
		if got := c.matches(name, proof.Catalogs[name]); got != tt.match {
			t.Errorf("%v got %v", tt, got)
		}
		ids[name] = strings.Repeat("b", 40)
		if len(s.resolveCatalogs(t.Context(), place{}, commit, old, ids)) > 0 {
			t.Fatal("mismatched blob")
		}
	}
	repeated := observe(first, "AQ==")
	repeated.add(name, first)
	for _, p := range []*previewInputs{repeated, observe(first, ""), observe(first, "AA=="), observe(first, "AQE="), observe(first, "gA=="), observe(first, "BA=="), observe([]byte("wrong module"), "AQ==")} {
		var files map[string]string
		if json.Unmarshal(p.snapshot(), &files) != nil || files[name] != proof.Files[name] {
			t.Fatal("An uncertain trace must keep the exact file requirement")
		}
	}
}

func TestCatalogRequiresPureModule(t *testing.T) {
	for _, src := range []string{"", catalogHeader + catalogTail, exampleCatalog + "\n", strings.Replace(exampleCatalog, "second", "first", 1), strings.Replace(exampleCatalog, "first", "__proto__", 1), strings.Replace(exampleCatalog, "()=>", "()=>doWork()+", 1), strings.Replace(exampleCatalog, "()=>", "()=>\n", 1), strings.Replace(exampleCatalog, "Other\"", "Other\";foo()", 1), strings.Replace(exampleCatalog, "other\":", "plural\":", 1)} {
		if parseMessages([]byte(src)) != nil {
			t.Fatalf("accepted %q", src)
		}
	}
	c := parseMessages([]byte(exampleCatalog))
	for _, indices := range [][]int{nil, {-1}, {0, 0}, {1, 0}, {2}, {3}} {
		if c.digest(indices) != "" {
			t.Fatal(indices)
		}
	}
}
