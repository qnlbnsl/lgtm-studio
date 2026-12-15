package architecture

import (
	"embed"
	"io/fs"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrations provides the embedded schema of the Architecture part to the store. Its tables refer
// to the repositories of the Projects part, so it comes after that part in the list.
func Migrations() store.Migrations {
	files, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "architecture", Files: files}
}
