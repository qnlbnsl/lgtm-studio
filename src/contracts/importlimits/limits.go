// Package importlimits defines how much one repository's mockup record can hold. The server combines
// the parts of a record, and the runner keeps the combined record in the committed setup.
package importlimits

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
