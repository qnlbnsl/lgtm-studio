package projects

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of a project's read-only folders. Stage 2, part 12, rules 51a and 51b.
const (
	maxReadOnlyFolders     = 16
	maxReadOnlyFolderBytes = 1024
	// homePrefix names the owner's home folder on the machine.
	homePrefix = "~/"
	// runnerStateFolder is the runner's state folder below the owner's home folder. Its machine key,
	// identity and journals are never shared with an agent.
	runnerStateFolder = ".local/state/lgtm-runner"
	// formerStateFolder is where the runner kept the same files under its former name. A machine
	// that ran it can still hold live keys there.
	formerStateFolder = ".local/state/lgtm-client"
)

// readOnlyFolders checks the owner's read-only folders of a project and returns them cleaned, in
// their order, without repeats. A path is absolute or begins with "~/". The server refuses a path
// that holds "..", and a path that is "/", the owner's home folder itself, or a folder inside the
// runner's current or former state folder. The error is invalid_argument and names the path.
func readOnlyFolders(paths []string) ([]string, error) {
	if len(paths) > maxReadOnlyFolders {
		return nil, projectError(connect.CodeInvalidArgument, "A project has at most 16 read-only folders.")
	}
	cleaned := make([]string, 0, len(paths))
	for _, folder := range paths {
		clean, ok := cleanReadOnlyFolder(folder)
		if !ok {
			return nil, projectError(connect.CodeInvalidArgument, "The read-only folder is not allowed: "+printableFolder(folder))
		}
		if !slices.Contains(cleaned, clean) {
			cleaned = append(cleaned, clean)
		}
	}
	return cleaned, nil
}

// cleanReadOnlyFolder returns the folder without a trailing slash or repeated slashes, and whether
// the rules allow it.
func cleanReadOnlyFolder(folder string) (string, bool) {
	if folder == "" || len(folder) > maxReadOnlyFolderBytes || !utf8.ValidString(folder) ||
		strings.ContainsFunc(folder, unicode.IsControl) {
		return "", false
	}
	var rest string
	switch {
	case strings.HasPrefix(folder, homePrefix):
		rest = folder[len(homePrefix):]
	case strings.HasPrefix(folder, "/"):
		rest = folder[1:]
	default:
		return "", false
	}
	if slices.Contains(strings.Split(rest, "/"), "..") {
		return "", false
	}
	// "/" and the home folder itself clean to an empty rest.
	rest = strings.TrimPrefix(path.Clean("/"+rest), "/")
	if rest == "" {
		return "", false
	}
	// A folder inside a state folder of the runner, under the home folder or under any absolute home.
	components := "/" + rest + "/"
	for _, state := range []string{runnerStateFolder, formerStateFolder} {
		if strings.HasPrefix(folder, homePrefix) && strings.HasPrefix(components, "/"+state+"/") ||
			strings.HasPrefix(folder, "/") && strings.Contains(components, "/"+state+"/") {
			return "", false
		}
	}
	if strings.HasPrefix(folder, homePrefix) {
		return homePrefix + rest, true
	}
	return "/" + rest, true
}

// printableFolder cuts a refused path to its first 256 bytes of valid text for the error.
func printableFolder(folder string) string {
	folder = strings.ToValidUTF8(folder, "?")
	folder = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, folder)
	if len(folder) <= 256 {
		return folder
	}
	end := 256
	for !utf8.RuneStart(folder[end]) {
		end--
	}
	return folder[:end]
}

// readOnlyFolderFields are the fingerprint fields of an UpdateProject request's folders. An absent
// list adds none, so a request that changes only the merge target keeps its earlier fingerprint.
func readOnlyFolderFields(folders *webv1.ReadOnlyFolders) []string {
	if folders == nil {
		return nil
	}
	return append([]string{"read_only_folders"}, folders.GetPaths()...)
}

// saveReadOnlyFolders stores the checked folders of a project. A change reaches an agent at its
// next start or resume (rule 51d).
func saveReadOnlyFolders(ctx context.Context, tx *store.Tx, projectID string, folders []string) error {
	_, err := tx.Exec(ctx, "UPDATE projects SET read_only_folders = $2 WHERE id = $1", projectID, folders)
	return err
}

// ReadOnlyFolders returns the read-only folders of a project, which every start of its agents
// carries in StartAgent. A missing project has none.
func ReadOnlyFolders(ctx context.Context, tx *store.Tx, projectID string) ([]string, error) {
	var folders []string
	err := tx.QueryRow(ctx, "SELECT read_only_folders FROM projects WHERE id = $1", projectID).Scan(&folders)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if len(folders) == 0 {
		folders = nil
	}
	return folders, err
}
