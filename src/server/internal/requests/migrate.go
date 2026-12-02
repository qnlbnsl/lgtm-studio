// Package requests holds the requests that agents wait on, the standing rules that answer them,
// and the owner's permission settings, and serves them to the website. Stage 1, part 2.
package requests

import (
	"embed"
	"io/fs"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrations provides the embedded Requests schema to the store.
func Migrations() store.Migrations {
	files, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "requests", Files: files}
}
