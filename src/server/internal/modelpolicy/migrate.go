package modelpolicy

import (
	"embed"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"io/fs"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Migrations() store.Migrations {
	f, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "selection_model_policy", Files: f}
}
