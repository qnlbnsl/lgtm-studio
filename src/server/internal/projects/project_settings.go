package projects

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	maxBranchBytes       = 255
	maxBranchWordsBytes  = 40
	projectBranchSuffix  = 6
	projectBranchPrefix  = "lgtm/"
	projectBranchDefault = "project"
)

var (
	errProjectMissing       = store.NewDomainError("The project was not found.")
	errProjectNoMergeTarget = store.NewDomainError("This project has no merge target.")
	// errProjectMainBranchUnusable refuses a work project whose default merge target, the
	// repository's main branch, breaks Git's rules for a branch name.
	errProjectMainBranchUnusable = store.NewDomainError("The repository's main branch is not a valid branch name.")
	errProjectRepositoryKind     = store.NewDomainError("The repository's own project cannot be archived.")
	errImportExtrasKind          = store.NewDomainError("Only an import project can have Extras.")
	errProjectAgentsNotStopped   = store.NewDomainError("An agent of the project has not stopped.")
	// errProjectMergeOpen refuses to archive a project whose merge waits for the owner, runs, or
	// holds the owner's approval after a refusal. The command center leaves out archived projects,
	// so such a merge could be neither seen nor declined.
	errProjectMergeOpen = store.NewDomainError("A merge of the project has not ended.")
)

func projectBranchError() error {
	return projectError(connect.CodeInvalidArgument, "The branch name is invalid.")
}

// projectBranch returns the server's branch of a work project: lgtm/<words>-<six characters>. The
// words are the first four words of the project's name in lower case, with each character other
// than an ASCII letter or digit replaced by a dash, runs of dashes joined, and dashes trimmed from
// both ends. They are at most 40 bytes, or "project" when nothing is left. The six characters are
// the last six hexadecimal digits of the project's identifier.
func projectBranch(name, id string) string {
	words := strings.Fields(name)
	var text strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.Join(words[:min(4, len(words))], " ")) {
		if ('a' <= r && r <= 'z') || ('0' <= r && r <= '9') {
			text.WriteRune(r)
			dash = false
		} else if !dash {
			text.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(text.String(), "-")
	slug = strings.TrimRight(slug[:min(maxBranchWordsBytes, len(slug))], "-")
	if slug == "" {
		slug = projectBranchDefault
	}
	digits := strings.ReplaceAll(id, "-", "")
	return projectBranchPrefix + slug + "-" + digits[max(0, len(digits)-projectBranchSuffix):]
}

// validBranchName follows Git's rules for a branch name (git check-ref-format --branch) and
// allows at most 255 bytes. The Agents part checks a worker's branch by the same rules.
func validBranchName(branch string) bool {
	if branch == "" || len(branch) > maxBranchBytes || !utf8.ValidString(branch) ||
		branch == "@" || branch == "HEAD" || strings.HasPrefix(branch, "-") ||
		strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") || strings.HasSuffix(branch, ".") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "//") || strings.Contains(branch, "@{") ||
		strings.ContainsAny(branch, " ~^:?*[\\") {
		return false
	}
	for _, r := range branch {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for component := range strings.SplitSeq(branch, "/") {
		if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

// UpdateProject changes the merge target of a work project, the read-only folders of any project,
// and its name and goal, in one keyed write. An empty merge target keeps it, and absent folders,
// name and goal keep them. A new name changes no branch, and a new goal reaches the lead as a
// notice.
func (s *Service) UpdateProject(ctx context.Context, req *connect.Request[webv1.UpdateProjectRequest]) (*connect.Response[webv1.UpdateProjectResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.ProjectId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	// A request that changes nothing keeps the refusal of an empty merge target.
	nothingElse := msg.ReadOnlyFolders == nil && msg.Name == nil && msg.Goal == nil
	if (msg.MergeTarget != "" || nothingElse) && !validBranchName(msg.MergeTarget) {
		return nil, projectBranchError()
	}
	name, err := projectName(msg.Name)
	if err != nil {
		return nil, err
	}
	if msg.Goal != nil && !validGoal(msg.GetGoal()) {
		return nil, projectError(connect.CodeInvalidArgument, "The goal must be 1 to 4,096 bytes of text.")
	}
	var folders []string
	if msg.ReadOnlyFolders != nil {
		var err error
		if folders, err = readOnlyFolders(msg.ReadOnlyFolders.GetPaths()); err != nil {
			return nil, err
		}
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceUpdateProjectProcedure,
		append(append([]string{msg.ProjectId, msg.MergeTarget}, readOnlyFolderFields(msg.ReadOnlyFolders)...),
			nameGoalFields(msg)...)...)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		var kind *string
		err := tx.QueryRow(ctx, "SELECT kind FROM projects WHERE id = $1 AND NOT deleted FOR UPDATE", msg.ProjectId).Scan(&kind)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errProjectMissing
		}
		if err != nil {
			return nil, err
		}
		// Only a work project has a branch of its own that merges into a target.
		if msg.MergeTarget != "" && (kind == nil || *kind != projectKindWork && *kind != projectKindImport) {
			return nil, errProjectNoMergeTarget
		}
		if msg.MergeTarget != "" {
			if _, err := tx.Exec(ctx, "UPDATE projects SET merge_target = $2 WHERE id = $1", msg.ProjectId, msg.MergeTarget); err != nil {
				return nil, err
			}
		}
		if msg.ReadOnlyFolders != nil {
			if err := saveReadOnlyFolders(ctx, tx, msg.ProjectId, folders); err != nil {
				return nil, err
			}
		}
		if err := s.saveNameAndGoal(ctx, tx, msg.ProjectId, name, msg.Goal); err != nil {
			return nil, err
		}
		return savedProjectReply(ctx, tx, msg.ProjectId, func(project *webv1.Project) proto.Message {
			return &webv1.UpdateProjectResponse{Project: project}
		})
	})
	if err != nil {
		return nil, projectSettingsError(err)
	}
	var response webv1.UpdateProjectResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

// ArchiveProject archives a work or import project whose agents are all final, in one keyed write under the
// lock of the project's machine. Resume takes the same lock, so no agent of the project starts
// again while it is archived. An archived project stays archived.
func (s *Service) ArchiveProject(ctx context.Context, req *connect.Request[webv1.ArchiveProjectRequest]) (*connect.Response[webv1.ArchiveProjectResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.ProjectId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceArchiveProjectProcedure, msg.ProjectId)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return s.archiveProject(ctx, tx, msg.ProjectId)
	})
	if err != nil {
		return nil, projectSettingsError(err)
	}
	var response webv1.ArchiveProjectResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

func (s *Service) archiveProject(ctx context.Context, tx *store.Tx, id string) ([]byte, error) {
	var machineID string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM projects WHERE id = $1", id).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errProjectMissing
	}
	if err != nil {
		return nil, err
	}
	// A removed machine has no lock, and its removal made every agent of the machine final.
	if _, err := s.registry.Lock(ctx, tx, machineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
		return nil, err
	}
	// The map of an import comes before the project, because its writes lock the repository first. A
	// refusal below takes this back.
	if s.CancelImportMap != nil {
		if err := s.CancelImportMap(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	// No start waits for a place in an archived project, and a lead whose first start waits ends here. A
	// refusal below takes this back.
	if s.stages != nil {
		if err := s.stages.CancelWaiting(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	var kind *string
	var archived bool
	if err := tx.QueryRow(ctx, "SELECT kind, archived FROM projects WHERE id = $1 FOR UPDATE", id).Scan(&kind, &archived); err != nil {
		return nil, err
	}
	if kind != nil && *kind == projectKindRepository {
		return nil, errProjectRepositoryKind
	}
	if !archived {
		var living bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agents WHERE project_id = $1 AND state NOT IN ('failed', 'stopped'))`, id).Scan(&living); err != nil {
			return nil, err
		}
		if living {
			return nil, errProjectAgentsNotStopped
		}
		if err := requireNoOpenProjectMerges(ctx, tx, []string{id}); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET archived = true WHERE id = $1", id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM project_pauses WHERE project_id = $1", id); err != nil {
			return nil, err
		}
		if err := s.stopPreviews(ctx, tx, id); err != nil {
			return nil, err
		}
		if kind != nil && *kind == projectKindImport {
			if err := releaseImport(ctx, tx, id); err != nil {
				return nil, err
			}
		}
		// The agents watch publishes that the agents of an archived project cannot resume.
		if err := tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: agentsRefreshKey, Change: store.Saved}); err != nil {
			return nil, err
		}
	}
	return savedProjectReply(ctx, tx, id, func(project *webv1.Project) proto.Message {
		return &webv1.ArchiveProjectResponse{Project: project}
	})
}

func (s *Service) stopPreviews(ctx context.Context, tx *store.Tx, id string) error {
	if s.StopPreviews == nil {
		return nil
	}
	return s.StopPreviews(ctx, tx, id)
}

// requireNoOpenProjectMerges checks projects whose rows the caller has already locked.
func requireNoOpenProjectMerges(ctx context.Context, tx *store.Tx, ids []string) error {
	var open bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM project_merges WHERE project_id = ANY($1)
    AND (state IN ('waiting', 'merging') OR (state = 'refused' AND approved)))`, ids).Scan(&open); err != nil {
		return err
	}
	if open {
		return errProjectMergeOpen
	}
	return nil
}

// savedProjectReply records the project's change and encodes the reply that carries the project.
func savedProjectReply(ctx context.Context, tx *store.Tx, id string, reply func(*webv1.Project) proto.Message) ([]byte, error) {
	project, err := scanProject(tx.QueryRow(ctx, projectSelect+" WHERE id = $1", id))
	if err != nil {
		return nil, err
	}
	if err := withProjectMerge(ctx, tx, project); err != nil {
		return nil, err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: id, Change: store.Saved}); err != nil {
		return nil, err
	}
	return proto.Marshal(reply(project))
}

// projectSettingsReceipt builds the owner's keyed receipt of a call that changes one project.
func projectSettingsReceipt(header interface{ Values(string) []string }, procedure string, fields ...string) (store.Request, error) {
	keys := header.Values(store.RequestKeyHeader)
	// WriteOnce validates nonempty keys. An empty key would opt out of receipts.
	if len(keys) != 1 || keys[0] == "" {
		return store.Request{}, folderOperationError(store.ErrInvalidRequestKey)
	}
	var fingerprint []byte
	for _, field := range fields {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(field)))
		fingerprint = append(fingerprint, field...)
	}
	const version = 1
	return store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure,
		ReceiptSafe: true, FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, nil
}

func projectSettingsError(err error) error {
	switch err {
	case errProjectMissing, errTeamMissing:
		return connect.NewError(connect.CodeNotFound, err)
	case errProjectNoMergeTarget, errImportExtrasKind, errProjectRepositoryKind, errProjectRepositoryRestore:
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errImportFolderRemoved, errImportProjectLive, errProjectAgentsNotStopped, errProjectMergeOpen, errProjectNotArchived, errProjectRepositoryRemoved, errProjectArchived:
		return connect.NewError(connect.CodeFailedPrecondition, err)
	default:
		return folderOperationError(err)
	}
}

// The bounds of a project's name and goal. Stage 2, part 9, sprint B.
const (
	maxProjectNameRunes = 80
	// maxNewGoalBytes bounds a goal that the owner sets in the project's settings. A goal at the
	// creation of a project may be longer.
	maxNewGoalBytes = 4096
)

var (
	errProjectNotArchived = store.NewDomainError("Only an archived project can be deleted.")
	// errProjectRepositoryRestore refuses to restore a repository's own project, which only the
	// removal of its machine archives.
	errProjectRepositoryRestore = store.NewDomainError("The repository's own project cannot be restored.")
	errImportFolderRemoved      = store.NewDomainError("The unfinished import cannot be restored because its original checkout is no longer attached.")
	// errProjectRepositoryRemoved refuses to restore a project whose repository the owner removed.
	// The project stays readable in the archive.
	errProjectRepositoryRemoved = store.NewDomainError("The repository of the project was removed.")
)

// projectName checks a new name: 1 to 80 characters of text after trimming. It returns the trimmed
// name, or nil when the request keeps the name.
func projectName(name *string) (*string, error) {
	if name == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*name)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > maxProjectNameRunes || !utf8.ValidString(trimmed) ||
		strings.ContainsFunc(trimmed, unicode.IsControl) {
		return nil, projectError(connect.CodeInvalidArgument, "The name must be 1 to 80 characters.")
	}
	return &trimmed, nil
}

// validGoal accepts 1 to 4,096 bytes of UTF-8 text without a zero byte.
func validGoal(goal string) bool {
	return strings.TrimSpace(goal) != "" && len(goal) <= maxNewGoalBytes && utf8.ValidString(goal) && !strings.ContainsRune(goal, 0)
}

// nameGoalFields are the fingerprint fields of a new name and goal. Absent ones add none, so that
// an earlier request keeps its fingerprint.
func nameGoalFields(msg *webv1.UpdateProjectRequest) []string {
	var fields []string
	if msg.Name != nil {
		fields = append(fields, "name", msg.GetName())
	}
	if msg.Goal != nil {
		fields = append(fields, "goal", msg.GetGoal())
	}
	return fields
}

// GoalNotice stores a notice for the lead of a project, in the caller's write. The Agents part
// implements it.
type GoalNotice func(ctx context.Context, tx *store.Tx, machineID, leadID, text string) error

// goalNotices holds the notice of each service. The Service type belongs to the Projects part's
// shared file, so the notice is kept beside it.
var goalNotices sync.Map

// SetGoalNotices installs the notice that tells a lead of a new goal. Call it once, before the
// server serves. Without it a new goal sends no notice.
func (s *Service) SetGoalNotices(notice GoalNotice) { goalNotices.Store(s, notice) }

// saveNameAndGoal stores a new name and goal. A goal that changed sends the lead the notice "The
// owner changed the goal: {goal}".
func (s *Service) saveNameAndGoal(ctx context.Context, tx *store.Tx, id string, name, goal *string) error {
	if name != nil {
		if _, err := tx.Exec(ctx, "UPDATE projects SET name = $2 WHERE id = $1", id, *name); err != nil {
			return err
		}
	}
	if goal == nil {
		return nil
	}
	var machineID, leadID, before string
	if err := tx.QueryRow(ctx, "SELECT machine_id, lead_agent_id, goal FROM projects WHERE id = $1", id).
		Scan(&machineID, &leadID, &before); err != nil {
		return err
	}
	if before == *goal {
		return nil
	}
	if _, err := tx.Exec(ctx, "UPDATE projects SET goal = $2 WHERE id = $1", id, *goal); err != nil {
		return err
	}
	if notice, ok := goalNotices.Load(s); ok && leadID != "" {
		return notice.(GoalNotice)(ctx, tx, machineID, leadID, "The owner changed the goal: "+*goal)
	}
	return nil
}

// RestoreProject makes an archived work or import project active again. Its agents stay as they are. An
// active project stays active.
func (s *Service) RestoreProject(ctx context.Context, req *connect.Request[webv1.RestoreProjectRequest]) (*connect.Response[webv1.RestoreProjectResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.ProjectId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceRestoreProjectProcedure, msg.ProjectId)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return s.restoreProject(ctx, tx, msg.ProjectId)
	})
	if err != nil {
		return nil, projectSettingsError(err)
	}
	var response webv1.RestoreProjectResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

func (s *Service) restoreProject(ctx context.Context, tx *store.Tx, id string) ([]byte, error) {
	kind, archived, err := s.lockOwnedProject(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if kind == projectKindRepository {
		return nil, errProjectRepositoryRestore
	}
	if archived {
		// The key lock makes a removal of the repository wait for this restore, or shows the
		// removal to it. A project of a removed repository stays archived.
		var removed bool
		if err := tx.QueryRow(ctx, `
SELECT r.removed FROM repositories r JOIN projects p ON p.repository_id = r.id
WHERE p.id = $1 FOR KEY SHARE OF r`, id).Scan(&removed); err != nil {
			return nil, err
		}
		if removed {
			return nil, errProjectRepositoryRemoved
		}
		if kind == projectKindImport {
			// A repository has one live import. A concurrent start or restore that passes this
			// check meets the unique index, which gives the same refusal.
			var live, unfinished, attached bool
			if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM projects o WHERE o.repository_id=p.repository_id AND o.id<>p.id
               AND o.kind='import' AND NOT o.archived AND NOT o.deleted AND o.import_status<>$3) AND p.import_status<>$3,
       p.import_status=$2,
       EXISTS (SELECT 1 FROM repository_folders f WHERE f.id=p.folder_id AND f.machine_id=p.machine_id AND f.repository_id=p.repository_id)
FROM projects p WHERE p.id=$1`, id, int32(webv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS), int32(webv1.ImportStatus_IMPORT_STATUS_COMPLETE)).Scan(&live, &unfinished, &attached); err != nil {
				return nil, err
			}
			if live {
				return nil, errImportProjectLive
			}
			if unfinished {
				if !attached {
					return nil, errImportFolderRemoved
				}
				// Claim setup before the live project slot, in the same order as start.
				// An independently saved setup takes priority.
				if _, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state)
SELECT repository_id,folder_id,'importing' FROM projects WHERE id=$1
ON CONFLICT(repository_id) DO NOTHING`, id); err != nil {
					return nil, err
				}
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET archived = false WHERE id = $1", id); err != nil {
			return nil, err
		}
		// The agents watch publishes that the agents of the project can resume again.
		if err := tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: agentsRefreshKey, Change: store.Saved}); err != nil {
			return nil, err
		}
	}
	return savedProjectReply(ctx, tx, id, func(project *webv1.Project) proto.Message {
		return &webv1.RestoreProjectResponse{Project: project}
	})
}

// SetProjectRuleRemovals installs the Requests part's deletion hook before the server serves.
func (s *Service) SetProjectRuleRemovals(record func(context.Context, *store.Tx, string) error) {
	s.projectRuleRemovals = record
}

// DeleteProject hides an archived work or import project for good. The project leaves the projects watch
// through its removed arm, and every run of its workflows ends. Nothing on a machine is removed, and a deleted project cannot be
// restored.
func (s *Service) DeleteProject(ctx context.Context, req *connect.Request[webv1.DeleteProjectRequest]) (*connect.Response[webv1.DeleteProjectResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.ProjectId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceDeleteProjectProcedure, msg.ProjectId)
	if err != nil {
		return nil, err
	}
	_, err = s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return s.deleteProject(ctx, tx, msg.ProjectId)
	})
	if err != nil {
		return nil, projectSettingsError(err)
	}
	return connect.NewResponse(&webv1.DeleteProjectResponse{}), nil
}

func (s *Service) deleteProject(ctx context.Context, tx *store.Tx, id string) ([]byte, error) {
	kind, archived, err := s.lockOwnedProject(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if kind != projectKindWork && kind != projectKindImport || !archived {
		return nil, errProjectNotArchived
	}
	if s.stages != nil {
		if err := s.stages.EndProject(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE projects SET deleted = true WHERE id = $1", id); err != nil {
		return nil, err
	}
	if err := s.stopPreviews(ctx, tx, id); err != nil {
		return nil, err
	}
	if kind == projectKindImport {
		if err := releaseImport(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Record(store.ChangeRef{Topic: "projects", Key: id, Change: store.Removed}); err != nil {
		return nil, err
	}
	if err := recordDeletedProjectCollections(ctx, tx, id); err != nil {
		return nil, err
	}
	if s.projectRuleRemovals != nil {
		if err := s.projectRuleRemovals(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	return []byte{}, nil
}

// recordDeletedProjectCollections removes project records from their watches in the deletion write.
// A thread's removal is keyed by its agent because the entire thread leaves the website.
func recordDeletedProjectCollections(ctx context.Context, tx *store.Tx, id string) error {
	rows, err := tx.Query(ctx, `
SELECT 'agents' AS topic, '' AS scope, id AS key FROM agents WHERE project_id = $1
UNION ALL SELECT 'agent_thread', id, id FROM agents WHERE project_id = $1
UNION ALL SELECT 'sprints', $1, id FROM sprints WHERE project_id = $1
UNION ALL SELECT 'repository_sprints', repository_id, id FROM sprints WHERE project_id = $1
UNION ALL SELECT 'tasks', $1, id FROM tasks WHERE project_id = $1
UNION ALL SELECT 'posts', $1, id FROM posts WHERE project_id = $1
UNION ALL SELECT 'channels', $1, id FROM channels WHERE project_id = $1
UNION ALL SELECT 'requests', '', id FROM requests WHERE project_id = $1
UNION ALL SELECT 'reviews', $1, id FROM review_series WHERE project_id = $1
UNION ALL SELECT 'teams', $1, id FROM teams WHERE project_id = $1
UNION ALL SELECT 'teams', id, lead_agent_id FROM projects WHERE id = $1
UNION ALL SELECT 'project_stages', $1, project_id FROM project_stages WHERE project_id = $1
UNION ALL SELECT 'every_project_stage', '', project_id FROM project_stages WHERE project_id = $1
ORDER BY topic, scope, key`, id)
	if err != nil {
		return err
	}
	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.ChangeRef, error) {
		ref := store.ChangeRef{Change: store.Removed}
		err := row.Scan(&ref.Topic, &ref.Scope, &ref.Key)
		return ref, err
	})
	if err != nil {
		return err
	}
	return tx.RecordRemovals(changes)
}

// lockOwnedProject takes the lock of the project's machine, then the project's row, and returns
// its kind and whether it is archived. A deleted project is missing.
func (s *Service) lockOwnedProject(ctx context.Context, tx *store.Tx, id string) (string, bool, error) {
	var machineID string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM projects WHERE id = $1 AND NOT deleted", id).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, errProjectMissing
	}
	if err != nil {
		return "", false, err
	}
	if _, err := s.registry.Lock(ctx, tx, machineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
		return "", false, err
	}
	var kind *string
	var archived bool
	err = tx.QueryRow(ctx, "SELECT kind, archived FROM projects WHERE id = $1 AND NOT deleted FOR UPDATE", id).Scan(&kind, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, errProjectMissing
	}
	if err != nil {
		return "", false, err
	}
	if kind == nil {
		return "", archived, nil
	}
	return *kind, archived, nil
}

// projectSettingsColumns are the columns of a project's settings of sprint B, in the order of
// settingsRow.targets.
const projectSettingsColumns = `agent_review, full_rounds, stuck_points, auto_merge_fix,
    remove_credits, github_as, check_action, full_run_action, nightly_full_run,
    import_extras`

// settingsRow is the part of a project's row that holds the settings of sprint B.
type settingsRow struct {
	agentReview                *bool
	fullRounds, stuckPoints    *int32
	autoMergeFix               bool
	removeCredits              *bool
	githubAs                   *int16
	checkAction, fullRunAction *string
	nightlyFullRun             bool
	importExtras               string
}

// targets are the scan targets of projectSettingsColumns.
func (r *settingsRow) targets() []any {
	return []any{&r.agentReview, &r.fullRounds, &r.stuckPoints, &r.autoMergeFix,
		&r.removeCredits, &r.githubAs, &r.checkAction, &r.fullRunAction, &r.nightlyFullRun,
		&r.importExtras}
}

// isDefault reports whether every setting has the value of a new project.
func (r settingsRow) isDefault() bool {
	return r.agentReview == nil && r.fullRounds == nil && r.stuckPoints == nil &&
		r.autoMergeFix && r.removeCredits == nil && r.githubAs == nil && r.checkAction == nil &&
		r.fullRunAction == nil && r.nightlyFullRun &&
		r.importExtras == ""
}

// projectSettings returns the settings that a project carries: nil while every setting of sprints
// B and I has the value of a new project, so that a project's record stays as it was. A website
// reads an absent record as the defaults: automatic merge of fix sprints and the nightly full run
// on, and nothing overridden.
func projectSettings(b settingsRow, lead leadSettingsRow) *webv1.ProjectSettings {
	if b.isDefault() && lead == (leadSettingsRow{}) {
		return nil
	}
	settings := lead.settings()
	if settings == nil {
		settings = &webv1.ProjectSettings{}
	}
	settings.AgentReview = b.agentReview
	settings.ImportExtras, _ = importscope.DecodeExtras(b.importExtras)
	settings.FullRounds = unsigned(b.fullRounds)
	settings.StuckPoints = unsigned(b.stuckPoints)
	settings.AutoMergeFix = b.autoMergeFix
	settings.RemoveCredits = b.removeCredits
	if b.githubAs != nil {
		as := webv1.GithubAs(*b.githubAs)
		settings.GithubAs = &as
	}
	settings.CheckAction = b.checkAction
	settings.FullRunAction = b.fullRunAction
	settings.NightlyFullRun = b.nightlyFullRun
	return settings
}

func unsigned(value *int32) *uint32 {
	if value == nil {
		return nil
	}
	converted := uint32(*value)
	return &converted
}

func signed(value *uint32) *int32 {
	if value == nil {
		return nil
	}
	converted := int32(*value)
	return &converted
}

// maxActionPathBytes bounds the path of an action file of sprint F.
const maxActionPathBytes = 512

// validProjectSettings checks the settings of sprint B: the rounds of a full review 1 to 20, the
// points of the stuck rule 1 to 100, the bot or the owner, and the paths of the check and the full
// run.
func validProjectSettings(settings *webv1.ProjectSettings) bool {
	inside := func(value *uint32, low, high uint32) bool { return value == nil || low <= *value && *value <= high }
	action := func(path *string) bool {
		return path == nil || *path != "" && len(*path) <= maxActionPathBytes && utf8.ValidString(*path) &&
			!strings.ContainsFunc(*path, unicode.IsControl)
	}
	as := settings.GithubAs == nil || settings.GetGithubAs() == webv1.GithubAs_GITHUB_AS_BOT ||
		settings.GetGithubAs() == webv1.GithubAs_GITHUB_AS_OWNER
	return inside(settings.FullRounds, 1, 20) && inside(settings.StuckPoints, 1, 100) &&
		as && action(settings.CheckAction) && action(settings.FullRunAction)
}

// saveProjectSettings stores the settings of sprint B of a project, in the write of
// SetProjectSettings. Only FinishImportExtras writes Extras, so stale settings cannot undo Finish. A change reaches the sprints that are planned after it.
func saveProjectSettings(ctx context.Context, tx *store.Tx, id string, settings *webv1.ProjectSettings) error {
	if settings.GetImportExtras() != nil {
		var kind *string
		if err := tx.QueryRow(ctx, "SELECT kind FROM projects WHERE id = $1 AND NOT deleted", id).Scan(&kind); errors.Is(err, pgx.ErrNoRows) {
			return errProjectMissing
		} else if err != nil {
			return err
		}
		if kind == nil || *kind != projectKindImport {
			return errImportExtrasKind
		}
	}
	var githubAs *int16
	if settings.GithubAs != nil {
		as := int16(settings.GetGithubAs())
		githubAs = &as
	}
	tag, err := tx.Exec(ctx, `
UPDATE projects SET agent_review = $2, full_rounds = $3, stuck_points = $4,
    auto_merge_fix = $5, remove_credits = $6, github_as = $7, check_action = $8, full_run_action = $9,
    nightly_full_run = $10
WHERE id = $1 AND NOT deleted`, id, settings.AgentReview, signed(settings.FullRounds), signed(settings.StuckPoints),
		settings.GetAutoMergeFix(), settings.RemoveCredits, githubAs,
		settings.CheckAction, settings.FullRunAction, settings.GetNightlyFullRun())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errProjectMissing
	}
	return nil
}

// gitChoices holds the reader of the account that pushes and of the removal of credits of each
// service, beside the Service type of the part's shared file.
var gitChoices sync.Map

// SetGitChoice installs the reader of the account that pushes for a project and of the removal of
// agent credits, which each merge of a project carries. Call it once, before the server serves.
// Without it a merge carries neither, and the checkout's own Git identity stays.
func (s *Service) SetGitChoice(read settings.GitReader) { gitChoices.Store(s, read) }

func (s *Service) gitChoice(ctx context.Context, tx *store.Tx, projectID string) (settings.GitChoice, error) {
	if read, ok := gitChoices.Load(s); ok {
		return read.(settings.GitReader)(ctx, tx, projectID)
	}
	return settings.GitChoice{}, nil
}

// WorkflowValues reads a project's own values of its workflow settings, which the Board writes
// into the copy of each new sprint's workflow. A project that the server does not hold has none.
// Stage 2, part 9, sprint B.
func WorkflowValues(ctx context.Context, tx *store.Tx, projectID string) (*webv1.ProjectSettings, error) {
	var b settingsRow
	err := tx.QueryRow(ctx, "SELECT "+projectSettingsColumns+" FROM projects WHERE id = $1", projectID).Scan(b.targets()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return &webv1.ProjectSettings{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &webv1.ProjectSettings{AgentReview: b.agentReview, FullRounds: unsigned(b.fullRounds),
		StuckPoints: unsigned(b.stuckPoints)}, nil
}

// An empty claim belongs to the live import. A delivered setup and a
// surviving Complete project retain the repository's ready state.
func releaseImport(ctx context.Context, tx *store.Tx, id string) error {
	_, err := tx.Exec(ctx, `UPDATE repository_imports SET state='ready'
 WHERE repository_id=(SELECT repository_id FROM projects WHERE id=$1)
 AND state='importing' AND NOT EXISTS(SELECT 1 FROM projects p WHERE p.repository_id=repository_imports.repository_id
 AND p.kind='import' AND NOT p.archived AND NOT p.deleted AND p.import_status<>2)`, id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM repository_imports WHERE state='ready' AND commit_id='' AND setup_object=''
 AND repository_id=(SELECT repository_id FROM projects WHERE id=$1)
 AND NOT EXISTS(SELECT 1 FROM projects p WHERE p.repository_id=repository_imports.repository_id AND p.kind='import'
 AND ((NOT p.archived AND NOT p.deleted)
 OR EXISTS(SELECT 1 FROM import_local_delivery d WHERE d.project_id=p.id AND d.delivered_commit<>'')
 OR EXISTS(SELECT 1 FROM project_merges m WHERE m.project_id=p.id AND m.state='merged')))`, id)
	return err
}
