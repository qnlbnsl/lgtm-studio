package agentfiles

import (
	"embed"
	"io/fs"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrations provides the embedded schema of the agent files to the store. Its tables refer to
// the agents, projects and repositories. The store applies the parts in the order of their names,
// so the part is named start_files, which comes after agents, projects and roles.
func Migrations() store.Migrations {
	files, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "start_files", Files: files}
}
