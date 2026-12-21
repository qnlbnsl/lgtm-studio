// Package uicapture holds Studio's fixed client-side capture program.
package uicapture

import "embed"

// Files contains the same capture and comparison functions as the calibration run.
//
//go:embed studio.mjs lib/capture.js lib/compare-all.mjs lib/compare-local.mjs lib/png.mjs lib/regions.mjs
var Files embed.FS
