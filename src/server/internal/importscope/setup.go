package importscope

import web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

// DirectProjectSQL distinguishes an import in its own worktree from a survey
// run by the repository agent. Both use the same 'importing' setup state.
// The outer query must use the full repository_imports table name.
const DirectProjectSQL = `EXISTS (
 SELECT 1 FROM projects ip
 WHERE ip.repository_id=repository_imports.repository_id
 AND ip.import_request_id IS NOT NULL AND ip.import_start_commit IS NOT NULL
 AND NOT ip.deleted AND NOT ip.archived
)`

// SetupProblem is shared by owner actions and automatic delivery. An older
// client's empty summary does not distinguish a missing file from a failed read.
func SetupProblem(inv *web.RepositoryInventory) string {
	switch inv.GetSetupRead() {
	case web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING:
		if !inv.Invalid && inv.Head != "" && inv.Summary == "" {
			return ""
		}
	case web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID:
		if !inv.Invalid && inv.Head != "" && inv.Summary != "" {
			return ""
		}
	case web.RepositorySetupRead_REPOSITORY_SETUP_READ_INVALID:
		return "The committed .lgtm/studio.json is invalid. Review the file before continuing."
	case web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNSUPPORTED:
		return "The committed .lgtm/studio.json needs a newer version of Studio. Update Studio before continuing."
	case web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE:
		return "Studio could not read the committed setup. Check the checkout and retry the scan."
	case web.RepositorySetupRead_REPOSITORY_SETUP_READ_NO_COMMIT:
		return "Create the first commit before starting the repository setup."
	default:
		return "Update the Studio client and retry the setup check."
	}
	return "The setup check returned inconsistent results. Refresh the checkout."
}
