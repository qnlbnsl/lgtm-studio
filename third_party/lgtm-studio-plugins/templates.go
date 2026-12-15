// Package plugintemplates bundles the reviewed starter files for offline use.
package plugintemplates

import "embed"

//go:embed all:templates
var Files embed.FS
