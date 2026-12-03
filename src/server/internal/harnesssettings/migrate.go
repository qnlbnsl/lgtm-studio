package harnesssettings

import (
	"embed"
	"io/fs"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func Migrations() store.Migrations {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic(err)
	}
	// The model scopes refer to projects, so this part runs after the projects part.
	return store.Migrations{Part: "selection_settings", Files: files}
}
