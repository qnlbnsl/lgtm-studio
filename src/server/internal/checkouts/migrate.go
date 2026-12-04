package checkouts

import (
	"embed"
	"io/fs"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

//go:embed migrations/*.sql
var remoteMigrations embed.FS

// Migrations provides the schema of the Checkouts part.
func Migrations() store.Migrations {
	files, err := fs.Sub(remoteMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "checkouts", Files: files}
}
