package mockups

import (
	"embed"
	"io/fs"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrations returns the schema for mockups and design files. Its part name sorts after
// projects because a design file revision references its repository.
func Migrations() store.Migrations {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "projects_mockups", Files: files}
}
