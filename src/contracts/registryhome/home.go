// Package registryhome describes a portable login created inside a Studio account home.
package registryhome

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FileBytes bounds the combined account files before their Base64 encoding.
const FileBytes = 32 << 10

// Limit includes Base64 expansion and paths. The vault Base64-encodes the
// whole document once more inside its 64 KiB response.
const Limit = 45 << 10

// ValidSessionSize keeps the original limit for native session documents.
func ValidSessionSize(data []byte) bool {
	if len(data) <= FileBytes {
		return len(data) > 0
	}
	_, ok := Decode(data)
	return ok
}

// Document is carried only by the private session-document arm of the client link.
type Document struct {
	NativeACP bool              `json:"nativeAcp,omitempty"`
	Agent     string            `json:"acpRegistryAccount"`
	Files     map[string][]byte `json:"files"`
}

var agentID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

func ValidID(name string) bool { return agentID.MatchString(name) }

func ValidName(name string) bool {
	return fs.ValidPath(name) && name != "." && len(name) <= 512 && !strings.ContainsAny(name, "\\:") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func Decode(data []byte) (Document, bool) {
	var doc Document
	if len(data) > Limit || json.Unmarshal(data, &doc) != nil || !ValidID(doc.Agent) || len(doc.Files) == 0 || len(doc.Files) > 128 {
		return Document{}, false
	}
	total := 0
	for name, value := range doc.Files {
		total += len(value)
		if total > FileBytes || !ValidName(name) {
			return Document{}, false
		}
	}
	return doc, true
}

// SecretValues includes opaque files and string values in JSON credentials for the output filter.
func (d Document) SecretValues() []string {
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			if len(v) >= 8 {
				out = append(out, v)
			}
		case map[string]any:
			for _, value := range v {
				walk(value)
			}
		case []any:
			for _, value := range v {
				walk(value)
			}
		}
	}
	for _, data := range d.Files {
		if len(data) == 0 {
			continue
		}
		out = append(out, string(data))
		var v any
		if json.Unmarshal(data, &v) == nil {
			walk(v)
		}
	}
	return out
}

func ValidMethodLabels(labels []string) bool {
	if len(labels) > 16 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 128 || !utf8.ValidString(label) || strings.IndexFunc(label, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

// ValidChoice checks the button and its compatible terminal representation together.
func ValidChoice(choice uint32, data []byte, code bool) bool {
	return choice == 0 || (!code && choice <= 16 && string(data) == strconv.FormatUint(uint64(choice), 10)+"\r")
}
