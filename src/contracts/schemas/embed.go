// Package schemas embeds the shared JSON schemas in Studio binaries.
package schemas

import "embed"

//go:embed addon.schema.json addons.schema.json
var Addons embed.FS
