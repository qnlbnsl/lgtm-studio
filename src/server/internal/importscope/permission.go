package importscope

import (
	"context"
	"encoding/json"
	"slices"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Permission is the owner's permission to run the applications of an import. It covers the interface
// cells on Now of the saved selection and nothing else. SaveExtras ends it with that selection.
type Permission struct {
	// Policy is prepare, manual, skip, or empty before the owner's answer.
	Policy string
	// Components are the paths of the interface cells on Now.
	Components []string
	inventory  *web.RepositoryInventory
}

// ReadPermission reads the permission under the lock of the project, so that no other selection is
// saved before the caller's write ends.
func ReadPermission(ctx context.Context, tx *store.Tx, project string) (p Permission, err error) {
	var raw, inventory, head string
	if err := tx.QueryRow(ctx, "SELECT import_extras,import_extras_inventory,import_start_commit FROM projects WHERE id=$1 FOR UPDATE", project).Scan(&raw, &inventory, &head); err != nil {
		return p, err
	}
	extras, err := DecodeExtras(raw)
	if err != nil {
		return p, err
	}
	p.inventory = PinnedInventory(inventory, head)
	p.Components = NowPaths(extras, web.ImportPart_IMPORT_PART_INTERFACE)
	slices.Sort(p.Components)
	err = tx.QueryRow(ctx, "SELECT coalesce((SELECT setup_policy FROM import_options WHERE project_id=$1),'')", project).Scan(&p.Policy)
	return p, err
}

// Refusal says why the application of a component must not start. It is empty when the start is permitted.
func (p Permission) Refusal(component string) string {
	switch {
	case len(p.Components) == 0:
		return "The owner imports no interface now, so no application of this import runs."
	case p.Policy != "prepare" && p.Policy != "manual":
		return "The owner has not authorized preview launches for this import. The environment decision belongs in Define."
	case !slices.Contains(p.Components, component) || component == "." || !importpaths.PreviewFolder(component):
		names, _ := json.Marshal(p.Components)
		return "The permission of the owner covers only the interface cells on Now. Set component to one of these paths: " + string(names) + "."
	}
	return ""
}

// PreviewScope binds one approved app to the same shared lockfiles on the
// permission page and on each launch, even after the source commit changes.
type PreviewScope struct {
	Folder    string
	Lockfiles []string
	Manifests []string
	Prepare   bool
}

func (p Permission) Scope(component string) PreviewScope {
	scope := PreviewScope{Folder: component}
	if component == "Root" {
		scope.Folder = "."
	}
	if p.Policy == "manual" {
		return scope
	}
	for _, group := range p.inventory.GetComponents() {
		if group.Name == component {
			scope.Lockfiles, scope.Manifests = group.WorkspaceLockfiles, group.PackageManifests
			break
		}
		for _, sub := range group.Subpaths {
			if sub.Name == component {
				scope.Lockfiles, scope.Manifests = sub.WorkspaceLockfiles, sub.PackageManifests
				break
			}
		}
	}
	scope.Prepare = p.Policy == "prepare" && len(scope.Manifests) > 0
	if len(scope.Manifests) == 0 {
		scope.Lockfiles = nil
	}
	return scope
}
