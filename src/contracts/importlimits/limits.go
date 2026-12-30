// Package importlimits defines how much one repository's mockup record can hold. The server combines
// the parts of a record, and the runner keeps the combined record in the committed setup.
package importlimits

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidPreviewSite checks the portable command both at registration and in a checkout.
func ValidPreviewSite(command string, port uint32) bool {
	return port > 0 && port <= 65535 && len(command) <= 1024 && utf8.ValidString(command) &&
		strings.TrimSpace(command) != "" && !strings.ContainsAny(command, "\u2028\u2029") &&
		strings.IndexFunc(command, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) < 0
}

const (
	// Screens, Components and Fields bound a combined record.
	Screens    = 512
	Components = 1024
	Fields     = 2048
	// Paths bounds the distinct committed paths that a setup binds, for the mockups and the design.
	Paths = 8192
	// RecordBytes bounds a combined record as JSON. A design record is much smaller, so
	// together they stay below IndexBytes.
	RecordBytes = 768 << 10
	// IndexBytes bounds the design and mockup metadata in .lgtm/studio.json.
	IndexBytes = 1 << 20
	// SetupBytes bounds .lgtm/studio.json, which also names one Git object for each path.
	SetupBytes = 3 << 20
	// InlineBytes is the most portable metadata that a single link message carries. Longer metadata
	// follows its message as bytes.
	InlineBytes = 16 << 10
)
