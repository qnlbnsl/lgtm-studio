package projects

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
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

// UpdateProject changes the merge target of a work project in one keyed write.
func (s *Service) UpdateProject(ctx context.Context, req *connect.Request[webv1.UpdateProjectRequest]) (*connect.Response[webv1.UpdateProjectResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.ProjectId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	if !validBranchName(msg.MergeTarget) {
		return nil, projectBranchError()
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceUpdateProjectProcedure, msg.ProjectId, msg.MergeTarget)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		var kind *string
		err := tx.QueryRow(ctx, "SELECT kind FROM projects WHERE id = $1 FOR UPDATE", msg.ProjectId).Scan(&kind)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errProjectMissing
		}
		if err != nil {
			return nil, err
		}
		// Only a work project has a branch of its own that merges into a target.
		if kind == nil || *kind != projectKindWork {
			return nil, errProjectNoMergeTarget
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET merge_target = $2 WHERE id = $1", msg.ProjectId, msg.MergeTarget); err != nil {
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

// ArchiveProject archives a work project whose agents are all final, in one keyed write under the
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
		// Every writer of a merge locks the project's row first, which this transaction holds.
		var mergeOpen bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM project_merges WHERE project_id = $1
    AND (state IN ('waiting', 'merging') OR (state = 'refused' AND approved)))`, id).Scan(&mergeOpen); err != nil {
			return nil, err
		}
		if mergeOpen {
			return nil, errProjectMergeOpen
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET archived = true WHERE id = $1", id); err != nil {
			return nil, err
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

// savedProjectReply records the project's change and encodes the reply that carries the project.
func savedProjectReply(ctx context.Context, tx *store.Tx, id string, reply func(*webv1.Project) proto.Message) ([]byte, error) {
	project, err := scanProject(tx.QueryRow(ctx, projectSelect+" WHERE id = $1", id))
	if err != nil {
		return nil, err
	}
	if err := withProjectMerge(ctx, tx, project); err != nil {
		return nil, err
	}
	if err := tx.Record(store.ChangeRef{Topic: "projects", Key: id, Change: store.Saved}); err != nil {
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
	case errProjectMissing:
		return connect.NewError(connect.CodeNotFound, err)
	case errProjectNoMergeTarget, errProjectRepositoryKind:
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errProjectAgentsNotStopped, errProjectMergeOpen:
		return connect.NewError(connect.CodeFailedPrecondition, err)
	default:
		return folderOperationError(err)
	}
}
