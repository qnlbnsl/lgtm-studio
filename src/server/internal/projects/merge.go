package projects

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	maxMergeMessageBytes = 4096
	maxDeclineNoteBytes  = 1024
	maxCommitBytes       = 128
	maxConflictedPaths   = 50
	maxConflictPathBytes = 4096
	mergeStateWaiting    = "waiting"
	mergeStateMerging    = "merging"
	mergeStateMerged     = "merged"
	mergeStateRefused    = "refused"
	mergeStateDeclined   = "declined"
	projectsRefreshKey   = "refresh"
)

var (
	// ErrMergeUnknownProject refuses a merge of a project that is not a work project of the
	// caller's repository, or that is archived.
	ErrMergeUnknownProject = store.NewDomainError("The project is not a project of this repository.")
	// ErrMergeUnavailable refuses a merge of a project whose worktree was not made from the
	// repository's main checkout, or of a repository without an agent.
	ErrMergeUnavailable = store.NewDomainError("Only a project made from the repository's main checkout can be merged.")
	// ErrMergeMessageInvalid refuses a merge message that is too long or not text.
	ErrMergeMessageInvalid = store.NewDomainError("The merge message is invalid.")

	errNoMergeWaiting  = store.NewDomainError("No merge waits for the owner.")
	errFullRunRequired = store.NewDomainError("This merge needs a passing full test run on the current project branch. Check the repository's Tests page.")
)

// MergeTests checks a base merge against the held tests and records a new
// commit in the same transaction that accepts the runner's report.
type MergeTests interface {
	MergeTestHead(context.Context, *store.Tx, string) (head string, required bool, err error)
	RecordBaseMerge(context.Context, *store.Tx, string, *linkv1.MergeDone) error
}

func (s *Service) SetMergeTests(tests MergeTests) { s.mergeTests = tests }

func (s *Service) testedHead(ctx context.Context, tx *store.Tx, projectID string) (string, error) {
	if s.mergeTests == nil {
		return "", nil
	}
	head, required, err := s.mergeTests.MergeTestHead(ctx, tx, projectID)
	if err == nil && required && !deliveryCommit.MatchString(head) {
		return "", errFullRunRequired
	}
	return head, err
}

// MergeNoticeKind names a change of a merge that the repository agent hears of.
type MergeNoticeKind int

const (
	// MergeApproved: the owner approved the merge, and the merge has started.
	MergeApproved MergeNoticeKind = iota + 1
	// MergeDeclined: the owner declined the merge, with the owner's note when there is one.
	MergeDeclined
	// MergeMerged: the project was merged, with the merge commit unless it was merged already.
	MergeMerged
	// MergeRefused: the merge was refused, with the reason and up to 50 conflicted files.
	MergeRefused
)

// MergeNotice is one change of a project's merge. The notice is about the project's lead.
type MergeNotice struct {
	Kind         MergeNoticeKind
	RepositoryID string
	ProjectID    string
	ProjectName  string
	LeadAgentID  string
	// Merge is the merge after the change.
	Merge *webv1.ProjectMerge
}

// MergeNotices tells the repository agent of each change of a merge, in the write of the change.
type MergeNotices interface {
	MergeChanged(context.Context, *store.Tx, MergeNotice) error
}

// SetSigningFailures installs the bell entry of a merge that failed on a locked signing key,
// rule 52 of the bot identity design. Without it the merge is refused with no bell entry.
func (s *Service) SetSigningFailures(record func(ctx context.Context, tx *store.Tx, machine string) error) {
	s.signingFailures = record
}

// SetMergeNotices installs the notices of merges before the service starts serving. Without it a
// merge changes without a notice.
func (s *Service) SetMergeNotices(notices MergeNotices) {
	s.mergeNotices = notices
}

// mainCheckout is the folder of a repository's own project, where the repository agent works.
type mainCheckout struct {
	folderID, machineID, path string
	firstCommit               *string
	roots                     []string
	baseBranch, remote        string
}

// readMainCheckout finds the main checkout of a repository with an agent that is not archived.
func readMainCheckout(ctx context.Context, q machines.Querier, repositoryID string) (mainCheckout, bool, error) {
	return readCheckout(ctx, q, repositoryID, nil)
}

// A direct import pins its original checkout without starting a repository
// agent. Ordinary projects still require the active repository project.
func (p mergeProject) checkout(ctx context.Context, q machines.Querier) (mainCheckout, bool, error) {
	if p.direct {
		if p.branch == nil || !importdestination.IsLocalBranch(*p.branch) {
			return mainCheckout{}, false, nil
		}
		return readCheckout(ctx, q, p.repositoryID, &p.folderID)
	}
	return readMainCheckout(ctx, q, p.repositoryID)
}

func readCheckout(ctx context.Context, q machines.Querier, repositoryID string, folder *string) (mainCheckout, bool, error) {
	var checkout mainCheckout
	err := q.QueryRow(ctx, `
SELECT f.id, f.machine_id, f.resolved_path, f.first_commit, f.root_commits, r.main_branch, coalesce(r.remote, '')
FROM repository_folders f
JOIN repositories r ON r.id = f.repository_id
WHERE f.repository_id = $1 AND (f.id = $2 OR ($2 IS NULL AND EXISTS (
    SELECT 1 FROM projects p WHERE p.repository_id = f.repository_id AND p.folder_id = f.id
        AND p.machine_id = f.machine_id AND p.kind = 'repository' AND NOT p.archived)))`, repositoryID, folder).
		Scan(&checkout.folderID, &checkout.machineID, &checkout.path, &checkout.firstCommit, &checkout.roots, &checkout.baseBranch, &checkout.remote)
	if errors.Is(err, pgx.ErrNoRows) {
		return mainCheckout{}, false, nil
	}
	return checkout, err == nil, err
}

type mergeProject struct {
	repositoryID, folderID, machineID, leadID, name string
	kind, branch                                    *string
	mergeTarget                                     string
	archived, direct                                bool
}

func readMergeProject(ctx context.Context, q machines.Querier, id string, lock bool) (mergeProject, bool, error) {
	query := `
SELECT repository_id, folder_id, machine_id, lead_agent_id, name, kind, branch, coalesce(merge_target, ''), archived, import_start_commit IS NOT NULL AND import_request_id IS NOT NULL
FROM projects WHERE id = $1`
	if lock {
		query += " FOR UPDATE"
	}
	var p mergeProject
	err := q.QueryRow(ctx, query, id).Scan(&p.repositoryID, &p.folderID, &p.machineID, &p.leadID, &p.name,
		&p.kind, &p.branch, &p.mergeTarget, &p.archived, &p.direct)
	if errors.Is(err, pgx.ErrNoRows) {
		return mergeProject{}, false, nil
	}
	return p, err == nil, err
}

// work reports whether the project is a work project. A project from before the kinds counts as
// work.
func (p mergeProject) work() bool {
	return p.kind == nil || *p.kind != projectKindRepository
}

// mergeable reports whether the work project has a branch of its own and a merge target, which a
// project in a worktree made from the main checkout always has.
func (p mergeProject) mergeable() bool {
	return p.work() && p.branch != nil && p.mergeTarget != ""
}

// madeFrom reports whether the project's worktree was made from the main checkout.
func (p mergeProject) madeFrom(checkout mainCheckout) bool {
	return p.folderID == checkout.folderID && p.machineID == checkout.machineID
}

type storedMerge struct {
	state, target, phase, localReason, publishedHead, remote string
	approved                                                 bool
}

func lockStoredMerge(ctx context.Context, tx *store.Tx, projectID string) (storedMerge, bool, error) {
	var merge storedMerge
	err := tx.QueryRow(ctx, `
SELECT state, target, approved, delivery_phase, local_reason, published_head, delivery_remote FROM project_merges WHERE project_id = $1 FOR UPDATE`, projectID).
		Scan(&merge.state, &merge.target, &merge.approved, &merge.phase, &merge.localReason, &merge.publishedHead, &merge.remote)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedMerge{}, false, nil
	}
	return merge, err == nil, err
}

// RequestMerge asks for the merge of a work project's branch into its merge target, for the tool
// merge_project of the repository agent of repositoryID. A merge into the base branch waits for
// the owner. A merge into another branch is sent at once. A merge that the owner approved and
// that was refused afterwards is sent again without a new approval. The caller holds the lock of
// the caller's machine, which is the machine of the main checkout.
func (s *Service) RequestMerge(ctx context.Context, tx *store.Tx, repositoryID, id, message string) (linkv1.MergeProjectOutcome, error) {
	return s.requestMerge(ctx, tx, repositoryID, id, message, false)
}

func (s *Service) requestMerge(ctx context.Context, tx *store.Tx, repositoryID, id, message string, fromBoard bool) (linkv1.MergeProjectOutcome, error) {
	const unspecified = linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_UNSPECIFIED
	if !validMergeMessage(message) {
		return unspecified, ErrMergeMessageInvalid
	}
	if !projectID.MatchString(id) {
		return unspecified, ErrMergeUnknownProject
	}
	project, found, err := readMergeProject(ctx, tx, id, false)
	if err != nil {
		return unspecified, err
	}
	if !found || project.repositoryID != repositoryID || !project.work() || project.archived {
		return unspecified, ErrMergeUnknownProject
	}
	if project.direct && !fromBoard {
		return unspecified, ErrMergeUnavailable
	}
	checkout, found, err := project.checkout(ctx, tx)
	if err != nil {
		return unspecified, err
	}
	// A project without a branch of its own was not made from the main checkout. Without the
	// main branch, a merge into the base branch could not wait for the owner.
	if !found || !project.mergeable() || !project.madeFrom(checkout) || checkout.baseBranch == "" || fromBoard && project.mergeTarget != checkout.baseBranch {
		return unspecified, ErrMergeUnavailable
	}
	// The machine lock comes before the project's rows, as for a report of the machine.
	if _, err := s.registry.Lock(ctx, tx, checkout.machineID); err != nil {
		if errors.Is(err, machines.ErrNoMachine) {
			return unspecified, ErrMergeUnavailable
		}
		return unspecified, err
	}
	if project, found, err = readMergeProject(ctx, tx, id, true); err != nil {
		return unspecified, err
	} else if !found || !project.work() || project.archived {
		return unspecified, ErrMergeUnknownProject
	} else if !project.mergeable() || !project.madeFrom(checkout) || project.direct && !fromBoard || fromBoard && project.mergeTarget != checkout.baseBranch {
		return unspecified, ErrMergeUnavailable
	}
	stored, exists, err := lockStoredMerge(ctx, tx, id)
	if err != nil {
		return unspecified, err
	}
	target := project.mergeTarget
	toBase := target == checkout.baseBranch
	if message != "" {
		if _, err := tx.Exec(ctx, "UPDATE project_merges SET message = $2 WHERE project_id = $1", id, message); err != nil {
			return unspecified, err
		}
	}
	if exists {
		switch {
		case stored.state == mergeStateMerging:
			return linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT, nil
		case stored.state == mergeStateWaiting && (toBase || stored.phase != ""):
			if stored.target != target && (stored.phase == deliveryCheck || stored.phase == deliveryMerge || stored.phase == deliverySync) {
				return linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER, nil
			}
			if stored.target != target {
				if _, err := tx.Exec(ctx, "UPDATE project_merges SET target = $2 WHERE project_id = $1", id, target); err != nil {
					return unspecified, err
				}
			}
			if fromBoard && stored.phase == "blocked" || stored.target != target || (stored.phase == "" && stored.localReason == "") {
				if err := s.setMergeDelivery(ctx, tx, id, checkout); err != nil {
					return unspecified, err
				}
				if err := recordProjectChange(ctx, tx, id); err != nil {
					return unspecified, err
				}
			}
			return linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER, nil
		case stored.state == mergeStateRefused && stored.approved && stored.target == target:
			if toBase && s.mergeTests != nil {
				// The project or base may have moved after a refusal. A fresh
				// request queues a new run and needs the owner's review again.
				if _, required, err := s.mergeTests.MergeTestHead(ctx, tx, id); err != nil {
					return unspecified, err
				} else if required {
					break
				}
			}
			// The owner's approval holds until the merge succeeds.
			if err := s.sendMerge(ctx, tx, id, project, checkout); err != nil {
				return unspecified, err
			}
			return linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT, nil
		}
	}

	// A new request replaces a declined, refused or merged one. A merged project may have new
	// commits on its branch since, and only the runner can tell that nothing is new: its report
	// says that the branch was merged already.
	var storedMessage *string
	if message != "" {
		storedMessage = &message
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO project_merges (project_id, state, target, message, requested_at)
VALUES ($1, 'waiting', $2, $3, transaction_timestamp())
ON CONFLICT (project_id) DO UPDATE SET
    state = 'waiting', target = EXCLUDED.target, message = coalesce(EXCLUDED.message, project_merges.message),
    approved = false, requested_at = EXCLUDED.requested_at, decided_at = NULL,
    machine_id = NULL, operation_id = NULL, command_id = NULL, merge_commit = NULL, merged_at = NULL,
    refusal = NULL, conflicted_paths = '{}', conflicted_paths_cut = false, decline_note = NULL`,
		id, target, storedMessage); err != nil {
		return unspecified, err
	}
	if toBase {
		if err := s.setMergeDelivery(ctx, tx, id, checkout); err != nil {
			return unspecified, err
		}
		if err := recordProjectChange(ctx, tx, id); err != nil {
			return unspecified, err
		}
		return linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER, nil
	}
	if err := storeMergeDelivery(ctx, tx, id, "Local merge: this target does not require a merge review.", "", ""); err != nil {
		return unspecified, err
	}
	if err := s.sendMerge(ctx, tx, id, project, checkout); err != nil {
		return unspecified, err
	}
	return linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT, nil
}

// sendMerge stores the command MergeBranch for the machine of the main checkout and marks the
// merge as running. The caller holds the machine lock and the merge row.
func (s *Service) sendMerge(ctx context.Context, tx *store.Tx, projectID string, project mergeProject, checkout mainCheckout) error {
	if s.commands == nil {
		return errFolderMachineUnavailable
	}
	tested, err := s.testedHead(ctx, tx, projectID)
	if err != nil {
		return err
	}
	var message *string
	if err := tx.QueryRow(ctx, "SELECT message FROM project_merges WHERE project_id = $1", projectID).Scan(&message); err != nil {
		return err
	}
	operationID, err := store.NewID()
	if err != nil {
		return err
	}
	// The merge carries the account that pushes for the project and leaves out the credits of
	// agents when the project or the service says so. Stage 2, part 9, sprint B.
	git, err := s.gitChoice(ctx, tx, projectID)
	if err != nil {
		return err
	}
	command := &linkv1.Command{Action: &linkv1.Command_MergeBranch{MergeBranch: &linkv1.MergeBranch{
		OperationId: operationID, ResolvedPath: checkout.path, FirstCommit: checkout.firstCommit,
		Target: project.mergeTarget, Branch: *project.branch, Message: deref(message), ExpectedHead: tested,
		RemoveCredits: git.RemoveCredits, Identity: git.Identity, FolderTarget: foldertarget.Attached(checkout.folderID, checkout.roots),
	}}}
	if tested != "" {
		merge := command.GetMergeBranch()
		merge.TestedBranch, merge.Branch = merge.Branch, ""
	}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, checkout.machineID, command, folderCommandTTL)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE project_merges SET state = 'merging', target = $2, machine_id = $3, operation_id = $4, command_id = $5,
    merge_commit = NULL, merged_at = NULL, refusal = NULL, conflicted_paths = '{}', conflicted_paths_cut = false
WHERE project_id = $1`, projectID, project.mergeTarget, checkout.machineID, operationID, commandID); err != nil {
		return err
	}
	return recordProjectChange(ctx, tx, projectID)
}

// ApproveMerge approves a merge into the base branch that waits for the owner, and sends it.
func (s *Service) ApproveMerge(ctx context.Context, req *connect.Request[webv1.ApproveMergeRequest]) (*connect.Response[webv1.ApproveMergeResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.ProjectId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	fields := []string{msg.ProjectId}
	if msg.ReviewedHead != "" {
		if !deliveryCommit.MatchString(msg.ReviewedHead) {
			return nil, projectError(connect.CodeInvalidArgument, "The reviewed commit is invalid.")
		}
		fields = append(fields, msg.ReviewedHead)
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceApproveMergeProcedure, fields...)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return s.approveMerge(ctx, tx, msg.ProjectId, msg.ReviewedHead)
	})
	if err != nil {
		return nil, mergeCallError(err)
	}
	var response webv1.ApproveMergeResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

func (s *Service) approveMerge(ctx context.Context, tx *store.Tx, id, reviewedHead string) ([]byte, error) {
	project, found, err := readMergeProject(ctx, tx, id, false)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errProjectMissing
	}
	checkout, hasCheckout, err := project.checkout(ctx, tx)
	if err != nil {
		return nil, err
	}
	if hasCheckout {
		if _, err := s.registry.Lock(ctx, tx, checkout.machineID); errors.Is(err, machines.ErrNoMachine) {
			hasCheckout = false
		} else if err != nil {
			return nil, err
		}
	}
	if project, _, err = readMergeProject(ctx, tx, id, true); err != nil {
		return nil, err
	}
	stored, exists, err := lockStoredMerge(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	// An archived project is merged no more, as RequestMerge refuses it. Its waiting merge stays as
	// it is, and the owner can still decline it.
	if !exists || stored.state != mergeStateWaiting || project.archived {
		return nil, errNoMergeWaiting
	}
	if stored.phase == "" && stored.localReason == "" && s.mergeGitHub != nil && hasCheckout && checkout.remote != "" {
		choice, err := connections.GitChoice(ctx, tx, id, checkout.remote)
		if err != nil {
			return nil, err
		}
		if choice.Identity != nil {
			return nil, errDeliveryPending
		}
	}
	if stored.phase != "" && stored.phase != deliveryReady {
		return nil, errDeliveryPending
	}
	if stored.phase == deliveryReady {
		if !hasCheckout || checkout.remote != stored.remote || !project.madeFrom(checkout) {
			return nil, errReviewRemote
		}
		if reviewedHead != stored.publishedHead || stored.target != project.mergeTarget {
			return nil, errReviewHead
		}
		if _, err := s.testedHead(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE project_merges SET approved = true, decided_at = transaction_timestamp() WHERE project_id = $1`, id); err != nil {
		return nil, err
	}
	if err := s.noticeMerge(ctx, tx, id, MergeApproved); err != nil {
		return nil, err
	}
	if stored.phase == deliveryReady {
		_, err = tx.Exec(ctx, `
UPDATE project_merges SET delivery_phase = 'check', delivery_next = clock_timestamp(), delivery_error = ''
WHERE project_id = $1`, id)
		if err == nil {
			err = recordProjectChange(ctx, tx, id)
		}
	} else if hasCheckout && project.mergeable() && project.madeFrom(checkout) {
		err = s.sendMerge(ctx, tx, id, project, checkout)
	} else {
		// The main checkout is gone since the request. The approval holds for a later request.
		err = s.refuseMerge(ctx, tx, id, webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FOLDER_MISSING, nil, false)
	}
	if err != nil {
		return nil, err
	}
	return mergeProjectReply(ctx, tx, id, func(project *webv1.Project) proto.Message {
		return &webv1.ApproveMergeResponse{Project: project}
	})
}

// DeclineMerge declines a merge into the base branch that waits for the owner, or that the owner
// approved and that was refused afterwards.
func (s *Service) DeclineMerge(ctx context.Context, req *connect.Request[webv1.DeclineMergeRequest]) (*connect.Response[webv1.DeclineMergeResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.ProjectId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	var note *string
	if msg.Note != nil && *msg.Note != "" {
		if len(*msg.Note) > maxDeclineNoteBytes || !validFolderFactText(*msg.Note) {
			return nil, projectError(connect.CodeInvalidArgument, "The note is invalid.")
		}
		note = msg.Note
	}
	fields := []string{msg.ProjectId}
	if note != nil {
		fields = append(fields, *note)
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceDeclineMergeProcedure, fields...)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		project, found, err := readMergeProject(ctx, tx, msg.ProjectId, false)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errProjectMissing
		}
		// The notice delivers a message to the repository agent, and a delivery holds the lock of
		// the agent's machine. The machine lock comes before the project's rows, as in approveMerge.
		checkout, hasCheckout, err := project.checkout(ctx, tx)
		if err != nil {
			return nil, err
		}
		if hasCheckout {
			if _, err := s.registry.Lock(ctx, tx, checkout.machineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
				return nil, err
			}
		}
		if _, found, err := readMergeProject(ctx, tx, msg.ProjectId, true); err != nil {
			return nil, err
		} else if !found {
			return nil, errProjectMissing
		}
		stored, exists, err := lockStoredMerge(ctx, tx, msg.ProjectId)
		if err != nil {
			return nil, err
		}
		// The owner's approval holds until the merge succeeds or the owner declines, so a merge
		// that was refused after the approval can be declined too.
		declinable := stored.state == mergeStateWaiting && !stored.approved ||
			(stored.state == mergeStateRefused && stored.approved)
		if !exists || !declinable {
			return nil, errNoMergeWaiting
		}
		if _, err := tx.Exec(ctx, `
UPDATE project_merges SET state = 'declined', approved = false, decided_at = transaction_timestamp(), decline_note = $2,
    delivery_phase = '', delivery_error = '',
    refusal = NULL, conflicted_paths = '{}', conflicted_paths_cut = false
WHERE project_id = $1`, msg.ProjectId, note); err != nil {
			return nil, err
		}
		if err := recordProjectChange(ctx, tx, msg.ProjectId); err != nil {
			return nil, err
		}
		if project.direct && s.importBlocked != nil {
			if err := s.importBlocked(ctx, tx, msg.ProjectId); err != nil {
				return nil, err
			}
		}
		if err := s.noticeMerge(ctx, tx, msg.ProjectId, MergeDeclined); err != nil {
			return nil, err
		}
		return mergeProjectReply(ctx, tx, msg.ProjectId, func(project *webv1.Project) proto.Message {
			return &webv1.DeclineMergeResponse{Project: project}
		})
	})
	if err != nil {
		return nil, mergeCallError(err)
	}
	var response webv1.DeclineMergeResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

// ApplyBranchMerged applies a merge report in Link's write under the authenticated machine lock.
// A report that does not match the merge's latest command, or that is not whole, changes nothing.
func (s *Service) ApplyBranchMerged(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.BranchMerged) error {
	if !projectID.MatchString(report.GetOperationId()) || !projectID.MatchString(report.GetCommandId()) {
		return nil
	}
	var done *linkv1.MergeDone
	var reason webv1.MergeRefusalReason
	switch result := report.GetResult().(type) {
	case *linkv1.BranchMerged_Merged:
		if result == nil || !validMergeDone(result.Merged) {
			return nil
		}
		done = result.Merged
	case *linkv1.BranchMerged_Refusal:
		if result == nil {
			return nil
		}
		if reason = mergeRefusalReason(result.Refusal); reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_UNSPECIFIED {
			return nil
		}
	default:
		return nil
	}

	problem := fetchFailed
	if done != nil {
		problem = ""
	}
	if fetch, err := s.settleMergeFetch(ctx, tx, machineID, report.GetCommandId(), problem); err != nil || fetch {
		return err
	}
	var id, githubCommit string
	err := tx.QueryRow(ctx, `
SELECT project_id, github_merge_commit FROM project_merges
WHERE operation_id = $1 AND command_id = $2 AND machine_id = $3 AND state = 'merging'
FOR UPDATE`, report.GetOperationId(), report.GetCommandId(), machineID).Scan(&id, &githubCommit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if githubCommit != "" {
		return s.finishGitHubMerge(ctx, tx, id, githubCommit, syncSentence(done, reason, githubCommit), done)
	}
	if done == nil {
		if report.GetSigningNeedsUnlock() && reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FAILED {
			machine, err := s.registry.Get(ctx, tx, machineID)
			if err != nil {
				return err
			}
			if s.signingFailures != nil {
				if err := s.signingFailures(ctx, tx, machine.Name); err != nil {
					return err
				}
			}
		}
		var paths []string
		cut := false
		if reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_CONFLICT {
			paths, cut = conflictedPaths(report.GetConflictedPaths(), report.GetConflictedPathsCut())
		}
		return s.refuseMerge(ctx, tx, id, reason, paths, cut)
	}
	var commit *string
	if !done.GetAlreadyMerged() {
		commit = &done.MergeCommit
	}
	// The approval is used up by a merge that succeeded.
	if _, err := tx.Exec(ctx, `
UPDATE project_merges SET state = 'merged', approved = false, merge_commit = $2, merged_at = clock_timestamp(), local_sync = $3
WHERE project_id = $1`, id, commit, localMerged); err != nil {
		return err
	}
	if commit != nil {
		if s.OnMergeFinished != nil {
			if err := s.OnMergeFinished(ctx, tx, id, *commit); err != nil {
				return err
			}
		}
		if err := recordMergeCommit(ctx, tx, id, *commit); err != nil {
			return err
		}
	}
	if s.mergeTests != nil && commit != nil {
		if err := s.mergeTests.RecordBaseMerge(ctx, tx, id, done); err != nil {
			return err
		}
	}
	if err := recordProjectChange(ctx, tx, id); err != nil {
		return err
	}
	return s.noticeMerge(ctx, tx, id, MergeMerged)
}

// mergeRefusalReason translates the runner's refusal of a merge into the public reason, or returns
// UNSPECIFIED for a refusal that the runner does not send. The reasons 1 to 9 keep their numbers,
// and the faults of the rule of identity of issue 2033 follow the server's own reasons.
func mergeRefusalReason(refusal linkv1.MergeRefusal) webv1.MergeRefusalReason {
	switch {
	case refusal == linkv1.MergeRefusal_MERGE_REFUSAL_NOT_A_GIT_REPOSITORY:
		return webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_A_GIT_REPOSITORY
	case refusal == linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY:
		return webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_OTHER_REPOSITORY
	case refusal >= linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_MISSING && refusal <= linkv1.MergeRefusal_MERGE_REFUSAL_FAILED:
		return webv1.MergeRefusalReason(refusal)
	default:
		return webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_UNSPECIFIED
	}
}

// settleMerge refuses a running merge whose command ended without a report.
func (s *Service) settleMerge(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	var reason webv1.MergeRefusalReason
	switch settlement.Outcome {
	case link.OutcomeDone, link.OutcomeFailed:
		reason = webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FAILED
	case link.OutcomeExpired, link.OutcomeUnsupported:
		reason = webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_TAKEN
	case link.OutcomeInterrupted, link.OutcomeTimedOut, link.OutcomeHistoryRestored:
		reason = webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_UNKNOWN
	case link.OutcomeRemoved:
		reason = webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_MACHINE_REMOVED
	default:
		return nil
	}
	// The report of a finished fetch comes first. A command that ends without one fetched nothing.
	problem := fetchFailed
	if settlement.RunnerTooOld {
		problem = fetchRunnerTooOld
	}
	if fetch, err := s.settleMergeFetch(ctx, tx, settlement.MachineID, settlement.Command.GetId(), problem); err != nil || fetch {
		return err
	}
	var id, githubCommit string
	err := tx.QueryRow(ctx, `
SELECT project_id, github_merge_commit FROM project_merges
WHERE command_id = $1 AND machine_id = $2 AND state = 'merging'
FOR UPDATE`, settlement.Command.GetId(), settlement.MachineID).Scan(&id, &githubCommit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if githubCommit != "" {
		return s.finishGitHubMerge(ctx, tx, id, githubCommit, syncFailed, nil)
	}
	return s.refuseMerge(ctx, tx, id, reason, nil, false)
}

// refuseMerge stores a refusal and keeps the owner's approval for the next request.
func (s *Service) refuseMerge(ctx context.Context, tx *store.Tx, id string, reason webv1.MergeRefusalReason, paths []string, cut bool) error {
	if paths == nil {
		paths = []string{}
	}
	if _, err := tx.Exec(ctx, `
UPDATE project_merges SET state = 'refused', refusal = $2, conflicted_paths = $3, conflicted_paths_cut = $4,
    merge_commit = NULL, merged_at = NULL
WHERE project_id = $1`, id, int16(reason), paths, cut); err != nil {
		return err
	}
	if err := recordProjectChange(ctx, tx, id); err != nil {
		return err
	}
	return s.noticeMerge(ctx, tx, id, MergeRefused)
}

func (s *Service) noticeMerge(ctx context.Context, tx *store.Tx, id string, kind MergeNoticeKind) error {
	if s.mergeNotices == nil {
		return nil
	}
	project, found, err := readMergeProject(ctx, tx, id, false)
	if err != nil || !found {
		return err
	}
	// The import lead owns delivery. Routine progress must not start a
	// repository conversation or spend a turn in an existing one.
	if project.direct {
		return nil
	}
	merge, err := ProjectMergeOf(ctx, tx, id)
	if err != nil {
		return err
	}
	return s.mergeNotices.MergeChanged(ctx, tx, MergeNotice{
		Kind: kind, RepositoryID: project.repositoryID, ProjectID: id, ProjectName: project.name,
		LeadAgentID: project.leadID, Merge: merge,
	})
}

const projectMergeSelect = `
SELECT project_id, state, target, approved, requested_at, decided_at, merge_commit, merged_at, refusal,
    conflicted_paths, conflicted_paths_cut, decline_note, local_reason, local_sync, delivery_phase,
    delivery_error, github_pull, published_head
FROM project_merges`

// ProjectMergeOf reads the merge of a project, or nil when no merge was asked.
func ProjectMergeOf(ctx context.Context, q machines.Querier, projectID string) (*webv1.ProjectMerge, error) {
	_, merge, err := scanProjectMerge(q.QueryRow(ctx, projectMergeSelect+" WHERE project_id = $1", projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return merge, err
}

// attachProjectMerges adds its merge to each project of a snapshot, in one query.
func attachProjectMerges(ctx context.Context, q machines.Querier, projects []*webv1.Project) error {
	if len(projects) == 0 {
		return nil
	}
	ids := make([]string, len(projects))
	for i, project := range projects {
		ids[i] = project.GetId()
	}
	rows, err := q.Query(ctx, projectMergeSelect+" WHERE project_id = ANY($1)", ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	merges := make(map[string]*webv1.ProjectMerge)
	for rows.Next() {
		id, merge, err := scanProjectMerge(rows)
		if err != nil {
			return err
		}
		merges[id] = merge
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, project := range projects {
		project.Merge = merges[project.GetId()]
	}
	return nil
}

func scanProjectMerge(row pgx.Row) (string, *webv1.ProjectMerge, error) {
	var merge webv1.ProjectMerge
	var id, state, localReason, phase string
	var pull []byte
	var requested time.Time
	var decided, merged *time.Time
	var refusal *int16
	if err := row.Scan(&id, &state, &merge.Target, &merge.Approved, &requested, &decided, &merge.MergeCommit, &merged,
		&refusal, &merge.ConflictedPaths, &merge.ConflictedPathsCut, &merge.DeclineNote, &localReason, &merge.LocalSync,
		&phase, &merge.DeliveryError, &pull, &merge.PublishedHead); err != nil {
		return "", nil, err
	}
	switch {
	case len(pull) > 0:
		var github webv1.ProjectMerge_GitHub
		if err := proto.Unmarshal(pull, &github); err != nil {
			return "", nil, err
		}
		merge.Delivery = &webv1.ProjectMerge_Delivery{Method: &webv1.ProjectMerge_Delivery_Github{Github: &github}}
	case localReason != "":
		merge.Delivery = &webv1.ProjectMerge_Delivery{Method: &webv1.ProjectMerge_Delivery_LocalReason{LocalReason: localReason}}
	}
	// A fetch after the merge belongs to the next delivery.
	merge.DeliveryPending = phase != "" && phase != deliveryReady && state != mergeStateMerged
	switch state {
	case mergeStateWaiting:
		merge.State = webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER
	case mergeStateMerging:
		merge.State = webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGING
	case mergeStateMerged:
		merge.State = webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED
	case mergeStateRefused:
		merge.State = webv1.ProjectMergeState_PROJECT_MERGE_STATE_REFUSED
	case mergeStateDeclined:
		merge.State = webv1.ProjectMergeState_PROJECT_MERGE_STATE_DECLINED
	}
	merge.RequestedAt = timestamppb.New(requested)
	if decided != nil {
		merge.DecidedAt = timestamppb.New(*decided)
	}
	if merged != nil {
		merge.MergedAt = timestamppb.New(*merged)
	}
	if refusal != nil {
		merge.Refusal = webv1.MergeRefusalReason(*refusal)
	}
	if len(merge.ConflictedPaths) == 0 {
		merge.ConflictedPaths = nil
	}
	return id, &merge, nil
}

// withProjectMerge adds the project's merge to a project that the watch or a reply carries.
func withProjectMerge(ctx context.Context, q machines.Querier, project *webv1.Project) error {
	merge, err := ProjectMergeOf(ctx, q, project.GetId())
	project.Merge = merge
	return err
}

// mergeProjectReply encodes the reply of a call that changed a merge, with the project and its merge.
func mergeProjectReply(ctx context.Context, tx *store.Tx, id string, reply func(*webv1.Project) proto.Message) ([]byte, error) {
	project, err := scanProject(tx.QueryRow(ctx, projectSelect+" WHERE id = $1", id))
	if err != nil {
		return nil, err
	}
	if err := withProjectMerge(ctx, tx, project); err != nil {
		return nil, err
	}
	return proto.Marshal(reply(project))
}

// recordProjectChange publishes the project on the projects watch. A write of many settlements
// publishes one refresh instead.
func recordProjectChange(ctx context.Context, tx *store.Tx, id string) error {
	if link.UseFeedRefresh(ctx) {
		return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: projectsRefreshKey, Change: store.Saved})
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: id, Change: store.Saved})
}

func mergeCallError(err error) error {
	if errors.Is(err, errNoMergeWaiting) || errors.Is(err, errDeliveryPending) || errors.Is(err, errReviewHead) || errors.Is(err, errReviewRemote) || errors.Is(err, errFullRunRequired) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return projectSettingsError(err)
}

func validMergeMessage(message string) bool {
	return message == "" || (len(message) <= maxMergeMessageBytes && validFolderFactText(message))
}

func validMergeDone(done *linkv1.MergeDone) bool {
	if done == nil || !validCommitText(done.GetBranchHead()) {
		return false
	}
	if done.GetAlreadyMerged() {
		return true
	}
	return validCommitText(done.GetMergeCommit())
}

func validCommitText(value string) bool {
	return len(value) <= maxCommitBytes && validFolderFactText(value)
}

// conflictedPaths keeps at most 50 paths that are text, and says whether the list was cut.
func conflictedPaths(reported []string, cut bool) ([]string, bool) {
	paths := make([]string, 0, min(len(reported), maxConflictedPaths))
	for _, path := range reported {
		if len(path) > maxConflictPathBytes || !utf8.ValidString(path) || !validFolderFactText(path) {
			cut = true
			continue
		}
		if len(paths) == maxConflictedPaths {
			cut = true
			break
		}
		paths = append(paths, path)
	}
	return paths, cut
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// Each project can merge repeatedly before the next import probe.
func recordMergeCommit(ctx context.Context, tx *store.Tx, project, commit string) error {
	_, err := tx.Exec(ctx, `INSERT INTO studio_history(repository_id,commit_id)
 SELECT repository_id,$2 FROM projects WHERE id=$1 ON CONFLICT(repository_id,commit_id) DO NOTHING`, project, commit)
	return err
}
