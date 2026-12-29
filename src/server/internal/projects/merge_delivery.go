package projects

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	deliveryPush  = "push"
	deliveryOpen  = "open"
	deliveryReady = "ready"
	deliveryCheck = "check"
	deliveryMerge = "merge"
	deliverySync  = "sync"
	// deliveryFetch follows a merge. The next delivery of an import starts from the merge commit, so
	// its machine fetches the commit. deliveryFetching has a command under way.
	deliveryFetch    = "fetch"
	deliveryFetching = "fetching"

	localMerged = "The local base checkout was merged."
	syncDone    = "The local base checkout was fast-forwarded."
	syncLeft    = "The local base checkout was left alone because it is dirty, on another branch, or cannot fast-forward."
	syncFailed  = "GitHub merged the pull request. The local base checkout could not be updated. Refresh it before continuing."
	// syncRefusedFolder begins the sentence of a sync that the rule of identity refused, which ends
	// with the sentence of the folder's fault (issue 2033).
	syncRefusedFolder = "GitHub merged the pull request. The local base checkout was not updated. "
)

var (
	errDeliveryPending = store.NewDomainError("The GitHub pull request is still being prepared.")
	errReviewHead      = store.NewDomainError("The project branch or target changed. Review it before approving.")
	errReviewRemote    = store.NewDomainError("The repository checkout or remote changed. Restore it to continue the review.")
	deliveryCommit     = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)
)

type mergeGitHub interface {
	PrepareMergePull(context.Context, string, string, connections.PullRequest, string) (connections.PreparedMergePull, error)
	MergeReviewPull(context.Context, string, string, uint64, connections.PullRequest, string) (connections.PullMerge, error)
}

// SetMergeDelivery wires GitHub, the project's local branch head and the bell before serving.
func (s *Service) SetMergeDelivery(github mergeGitHub, head func(context.Context, string) (string, error), bell func(context.Context, *store.Tx, string) error) {
	s.mergeGitHub, s.mergeHead, s.mergeDeliveryBell = github, head, bell
}

// setMergeDelivery selects local delivery only when a GitHub remote or effective account is absent.
func (s *Service) setMergeDelivery(ctx context.Context, tx *store.Tx, id string, checkout mainCheckout) error {
	owner, _ := settings.GitHubRepository(checkout.remote)
	switch {
	case checkout.remote == "":
		return storeMergeDelivery(ctx, tx, id, "Local merge: no repository remote is configured.", "", "")
	case owner == "":
		return storeMergeDelivery(ctx, tx, id, "Local merge: the repository remote is not on GitHub.com.", "", "")
	}
	if s.mergeGitHub != nil {
		choice, err := connections.GitChoice(ctx, tx, id, checkout.remote)
		if err != nil {
			return err
		}
		if choice.Identity != nil {
			return storeMergeDelivery(ctx, tx, id, "", deliveryPush, checkout.remote)
		}
	}
	return storeMergeDelivery(ctx, tx, id, "Local merge: no GitHub account is connected for this repository.", "", "")
}

// storeMergeDelivery keeps remote_head. The next publication of an import goes on top of that commit,
// and any other delivery replaces it with its own push.
func storeMergeDelivery(ctx context.Context, tx *store.Tx, id, local, phase, remote string) error {
	_, err := tx.Exec(ctx, `
UPDATE project_merges SET local_reason = $2, delivery_phase = $3, delivery_remote = $4,
    delivery_next = clock_timestamp(), delivery_error = '', delivery_command = NULL, delivery_machine = NULL,
    local_sync = '', github_pull = NULL, published_head = '', github_merge_commit = ''
WHERE project_id = $1`, id, local, phase, remote)
	return err
}

// PrepareWaitingMerge fills in the delivery of a review saved before GitHub delivery was added.
func (s *Service) PrepareWaitingMerge(ctx context.Context, id string) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		project, found, err := readMergeProject(ctx, tx, id, true)
		if err != nil || !found || !project.mergeable() || project.archived {
			return err
		}
		stored, exists, err := lockStoredMerge(ctx, tx, id)
		if err != nil || !exists || stored.state != mergeStateWaiting || stored.approved {
			return err
		}
		checkout, found, err := project.checkout(ctx, tx)
		if err != nil || !found || !project.madeFrom(checkout) {
			return err
		}
		if stored.target != project.mergeTarget {
			if _, err := tx.Exec(ctx, "UPDATE project_merges SET target = $2 WHERE project_id = $1", id, project.mergeTarget); err != nil {
				return err
			}
		} else if stored.phase != "" {
			return nil
		} else if stored.localReason != "" {
			owner, _ := settings.GitHubRepository(checkout.remote)
			if s.mergeGitHub == nil || owner == "" {
				return nil
			}
			choice, err := connections.GitChoice(ctx, tx, id, checkout.remote)
			if err != nil || choice.Identity == nil {
				return err
			}
		}
		if err := s.setMergeDelivery(ctx, tx, id, checkout); err != nil {
			return err
		}
		return recordProjectChange(ctx, tx, id)
	})
}

func verifiedImport(ctx context.Context, tx *store.Tx, id string) (*linkv1.VerifiedImportPush, error) {
	v := &linkv1.VerifiedImportPush{}
	var branch string
	err := tx.QueryRow(ctx, "SELECT d.repository,d.base_branch,d.base_commit,d.verified_commit,coalesce(nullif(m.remote_head,''),d.previous_basic),p.branch FROM import_github_delivery d JOIN projects p ON p.id=d.project_id LEFT JOIN project_merges m ON m.project_id=d.project_id WHERE d.project_id=$1", id).Scan(&v.Repository, &v.BaseBranch, &v.BaseCommit, &v.VerifiedCommit, &v.PreviousBasic, &branch)
	if branch == importdestination.LocalBranch(id) {
		v.ReplacementProjectId = id
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func matchesImport(v *linkv1.VerifiedImportPush, remote, target, branch string) bool {
	return importdestination.ValidPush(&linkv1.PushBranch{VerifiedImport: v, RemoteBranch: importdestination.Branch}) && branch == importdestination.LocalBranch(v.ReplacementProjectId) && v.Repository == importdestination.Repository(remote) && v.BaseBranch == target
}

// The board records the verified revision before offering either manual
// delivery choice. Reuse that durable record across declines and retries.
func manualImportHead(ctx context.Context, tx *store.Tx, id string) (string, error) {
	var output string
	err := tx.QueryRow(ctx, "SELECT text FROM project_outputs WHERE project_id=$1 AND phase_id='import' ORDER BY number DESC LIMIT 1", id).Scan(&output)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	head, ok := strings.CutPrefix(output, "Verified setup commit ")
	if !ok {
		return "", err
	}
	return head, err
}

// importCommit is the one commit that publishes the import, or nil while the owner wants the
// import's own commits. The problem says why Studio cannot publish it.
func importCommit(ctx context.Context, tx *store.Tx, job dueMergeDelivery) (c *linkv1.ImportCommit, problem string, err error) {
	service, err := settings.Read(ctx, tx)
	if err != nil || !service.GetSquashImports() {
		return nil, "", err
	}
	author, err := connections.PublicIdentity(ctx, tx, job.id, job.remote)
	if err != nil {
		return nil, "", err
	}
	if author == nil {
		owner, name := settings.GitHubRepository(job.remote)
		problem, err = connections.MissingAccount(ctx, tx, owner+"/"+name)
		return nil, problem, err
	}
	c = &linkv1.ImportCommit{Title: strings.Join(strings.Fields(job.title), " "), Author: author, BaseBranch: job.target}
	if v := job.verified; v != nil {
		c.BaseCommit, c.VerifiedCommit, c.PublishedCommit = v.BaseCommit, v.VerifiedCommit, v.PreviousBasic
		return c, "", nil
	}
	c.VerifiedCommit, c.PublishedCommit = job.manualHead, job.remoteHead
	if c.BaseCommit, err = importBase(ctx, tx, job.id, job.manualHead); err != nil {
		return nil, "", err
	}
	if !deliveryCommit.MatchString(c.BaseCommit) || c.BaseCommit == c.VerifiedCommit {
		return nil, "The import has no commits after its base commit.", nil
	}
	return c, "", nil
}

// importBase is the commit against which Studio verified the head of an import.
func importBase(ctx context.Context, tx *store.Tx, id, head string) (base string, err error) {
	err = tx.QueryRow(ctx, `SELECT coalesce(nullif(h.delivery_base,''),`+importscope.SourceCommit+`)
 FROM projects p LEFT JOIN studio_history h ON h.repository_id=p.repository_id AND h.commit_id=$2 WHERE p.id=$1`, id, head).Scan(&base)
	return base, err
}

type dueMergeDelivery struct {
	manualHead                                                                    string
	verified                                                                      *linkv1.VerifiedImportPush
	id, phase, remote, target, branch, title, body, localHead, remoteHead, commit string
	pull                                                                          *webv1.ProjectMerge_GitHub
	requested                                                                     time.Time
}

// RunMergeDelivery advances durable GitHub operations outside the transactions that record
// the review. Replaying an interrupted open or merge reconciles it with GitHub first.
func (s *Service) RunMergeDelivery(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for range 16 {
				job, found, err := s.nextMergeDelivery(ctx)
				if err == nil && found {
					err = s.advanceMergeDelivery(ctx, job)
				}
				if err != nil && ctx.Err() == nil {
					report(err)
				}
				if !found || err != nil {
					break
				}
			}
		}
	}
}

func (s *Service) nextMergeDelivery(ctx context.Context) (job dueMergeDelivery, found bool, err error) {
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var pullBytes []byte
		var direct bool
		err := tx.QueryRow(ctx, `
SELECT m.project_id, m.delivery_phase, m.delivery_remote, m.target, p.branch, p.name,
    p.import_request_id IS NOT NULL AND p.import_start_commit IS NOT NULL, coalesce(m.message, ''), m.published_head, m.remote_head, m.github_merge_commit, m.github_pull, m.requested_at
FROM project_merges m JOIN projects p ON p.id = m.project_id
WHERE NOT p.archived AND NOT p.deleted AND p.branch IS NOT NULL
    AND (m.state = 'waiting' AND m.delivery_phase IN ('push', 'open', 'ready', 'check', 'merge', 'sync')
        OR m.state = 'merged' AND m.delivery_phase = 'fetch')
    AND m.delivery_next <= clock_timestamp()
ORDER BY m.delivery_next, m.project_id LIMIT 1 FOR UPDATE OF m SKIP LOCKED`).Scan(
			&job.id, &job.phase, &job.remote, &job.target, &job.branch, &job.title, &direct, &job.body,
			&job.localHead, &job.remoteHead, &job.commit, &pullBytes, &job.requested)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		job.verified, err = verifiedImport(ctx, tx, job.id)
		if err != nil {
			return err
		}
		if job.phase != deliveryFetch && job.verified == nil && direct {
			job.manualHead, err = manualImportHead(ctx, tx, job.id)
			if err != nil {
				return err
			}
			if !deliveryCommit.MatchString(job.manualHead) || (job.phase != deliveryPush && job.localHead != job.manualHead) {
				return s.blockImport(ctx, tx, job.id, "The verified import no longer matches the requested publication.")
			}
		}
		if job.phase == deliveryFetch {
			job.verified = nil
		} else if job.verified != nil && (!matchesImport(job.verified, job.remote, job.target, job.branch) ||
			job.phase != deliveryPush && job.localHead != job.verified.VerifiedCommit) {
			return s.blockImport(ctx, tx, job.id, "The verified import no longer matches the requested publication.")
		}
		if len(pullBytes) != 0 {
			var pull webv1.ProjectMerge_GitHub
			if err := proto.Unmarshal(pullBytes, &pull); err != nil {
				return err
			}
			job.pull = &pull
		}
		if job.phase == deliveryMerge {
			// Approval and delivery may be separated by a restart, a new
			// definition or another merge. Recheck before contacting GitHub.
			if _, err := s.testedHead(ctx, tx, job.id); errors.Is(err, errFullRunRequired) {
				if _, err := tx.Exec(ctx, `
UPDATE project_merges SET delivery_phase = 'ready', approved = false, delivery_error = $2,
    delivery_next = clock_timestamp() + interval '5 seconds' WHERE project_id = $1`, job.id, err.Error()); err != nil {
					return err
				}
				return recordProjectChange(ctx, tx, job.id)
			} else if err != nil {
				return err
			}
		}
		found = true
		_, err = tx.Exec(ctx, `
UPDATE project_merges SET delivery_next = clock_timestamp() +
    CASE WHEN delivery_phase IN ('open', 'merge') THEN interval '15 seconds' ELSE interval '5 seconds' END
WHERE project_id = $1`, job.id)
		return err
	})
	return job, found, err
}

func (s *Service) advanceMergeDelivery(ctx context.Context, job dueMergeDelivery) error {
	pull := connections.PullRequest{Title: job.title, Head: job.branch, Base: job.target, Body: job.body}
	if job.verified != nil {
		pull.Head = importdestination.Branch
		pull.ExpectedBase = job.verified.BaseCommit
	}
	switch job.phase {
	case deliveryPush, deliverySync, deliveryFetch:
		return s.queueDeliveryCommand(ctx, job)
	case deliveryReady, deliveryCheck:
		head, err := s.mergeHead(ctx, job.id)
		if err != nil || !deliveryCommit.MatchString(head) {
			if job.phase == deliveryCheck {
				return s.updateDelivery(ctx, job, deliveryReady, "The machine could not confirm the project branch head. Try again when it is connected.", nil, "", false)
			}
			return nil
		}
		if head != job.localHead && (job.verified != nil || job.manualHead != "") {
			if job.phase == deliveryReady {
				return nil
			}
			return s.updateDelivery(ctx, job, deliveryReady, "The import branch changed after publication. Review the verified pull request on GitHub.", nil, "", true)
		}
		if head != job.localHead {
			return s.updateDelivery(ctx, job, deliveryPush, "", nil, "", false)
		}
		if job.phase == deliveryCheck {
			return s.updateDelivery(ctx, job, deliveryMerge, "", nil, "", false)
		}
	case deliveryOpen:
		opened, err := s.mergeGitHub.PrepareMergePull(ctx, job.id, job.remote, pull, job.remoteHead)
		if err != nil {
			problem := "GitHub could not prepare the pull request. The review remains open and will retry."
			var known *connect.Error
			if (job.verified != nil || job.manualHead != "") && errors.As(err, &known) && known.Code() != connect.CodeInternal {
				problem = known.Message()
			}
			return s.updateDelivery(ctx, job, deliveryOpen, problem, nil, "", false)
		}
		if opened.Commit != "" {
			return s.updateDelivery(ctx, job, deliverySync, "", opened.Delivery, opened.Commit, false)
		}
		if job.verified != nil && opened.Delivery.GetNumber() != 0 {
			return s.updateDelivery(ctx, job, deliveryCheck, "", opened.Delivery, "", false)
		}
		return s.updateDelivery(ctx, job, deliveryReady, "", opened.Delivery, "", false)
	case deliveryMerge:
		if job.pull.GetNumber() == 0 {
			return s.updateDelivery(ctx, job, deliveryOpen, "The pull request needs to be prepared again.", nil, "", false)
		}
		out, err := s.mergeGitHub.MergeReviewPull(ctx, job.id, job.remote, job.pull.GetNumber(), pull, job.remoteHead)
		switch {
		case err != nil:
			return s.updateDelivery(ctx, job, deliveryMerge, "GitHub could not confirm the merge. The review remains open and will retry.", nil, "", false)
		case out.Refusal != "":
			if out.State != "" && job.pull != nil {
				job.pull.State = out.State
			}
			return s.updateDelivery(ctx, job, deliveryReady, out.Refusal, job.pull, "", true)
		default:
			job.pull.State = "MERGED"
			return s.updateDelivery(ctx, job, deliverySync, "", job.pull, out.Commit, false)
		}
	}
	return nil
}

func (s *Service) updateDelivery(ctx context.Context, job dueMergeDelivery, phase, problem string, pull *webv1.ProjectMerge_GitHub, commit string, bell bool) error {
	var data []byte
	if pull != nil {
		var err error
		data, err = proto.Marshal(pull)
		if err != nil {
			return err
		}
	}
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		result, err := tx.Exec(ctx, `
UPDATE project_merges SET delivery_phase = $5, delivery_error = $6,
    github_pull = coalesce($7, github_pull), github_merge_commit = coalesce(nullif($8, ''), github_merge_commit),
    decided_at = CASE WHEN $5='check' THEN clock_timestamp() ELSE decided_at END,
    approved = CASE WHEN $5='check' THEN true WHEN $5 IN ('ready', 'push') THEN false ELSE approved END,
    delivery_next = CASE WHEN $5 <> $2 THEN clock_timestamp() ELSE clock_timestamp() + interval '15 seconds' END
WHERE project_id = $1 AND delivery_phase = $2 AND requested_at = $3 AND target = $4 AND state = 'waiting'
    AND EXISTS (SELECT FROM projects WHERE id = $1 AND NOT archived AND NOT deleted)
    AND ($5 <> $2 OR delivery_error <> $6 OR $8 <> '')`,
			job.id, job.phase, job.requested, job.target, phase, problem, data, commit)
		if err != nil || result.RowsAffected() == 0 {
			return err
		}
		if commit != "" {
			if err := recordMergeCommit(ctx, tx, job.id, commit); err != nil {
				return err
			}
		}
		if job.verified != nil && phase == deliverySync {
			if !deliveryCommit.MatchString(commit) {
				return errReviewRemote
			}
			// GitHub confirmed the merge. Do not touch the owner's checkout.
			if err := s.finishGitHubMerge(ctx, tx, job.id, commit, "GitHub merged the import. The local checkout was left alone.", nil); err != nil {
				return err
			}
			if s.importPublished != nil {
				return s.importPublished(ctx, tx, job.id, commit)
			}
			return nil
		}
		if job.verified == nil && job.phase == deliveryOpen && (phase == deliveryReady || phase == deliverySync) && pull.GetNumber() != 0 && s.importPublished != nil {
			if err := s.importPublished(ctx, tx, job.id, job.localHead); err != nil {
				return err
			}
		}
		if bell && s.mergeDeliveryBell != nil {
			if err := s.mergeDeliveryBell(ctx, tx, problem); err != nil {
				return err
			}
		}
		return recordProjectChange(ctx, tx, job.id)
	})
}

func (s *Service) queueDeliveryCommand(ctx context.Context, job dueMergeDelivery) error {
	var manualHead string
	if job.phase == deliveryPush && job.manualHead != "" {
		head, err := s.mergeHead(ctx, job.id)
		if err == nil {
			manualHead = head
		}
	}
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		project, found, err := readMergeProject(ctx, tx, job.id, false)
		if err != nil || !found {
			return err
		}
		checkout, found, err := project.checkout(ctx, tx)
		if err != nil {
			return err
		}
		if found {
			if _, err := s.registry.Lock(ctx, tx, checkout.machineID); errors.Is(err, machines.ErrNoMachine) {
				found = false
			} else if err != nil {
				return err
			}
		}
		project, exists, err := readMergeProject(ctx, tx, job.id, true)
		if err != nil || !exists || project.archived {
			return err
		}
		var current bool
		err = tx.QueryRow(ctx, `
SELECT state = CASE WHEN $2 = 'fetch' THEN 'merged' ELSE 'waiting' END AND delivery_phase = $2 AND requested_at = $3 AND target = $4
FROM project_merges WHERE project_id = $1 FOR UPDATE`, job.id, job.phase, job.requested, job.target).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || !current {
			return err
		}
		if job.manualHead != "" && job.phase == deliveryPush && (manualHead != job.manualHead || project.branch == nil || *project.branch != job.branch || checkout.baseBranch != job.target || project.mergeTarget != job.target) {
			return s.blockImport(ctx, tx, job.id, "Studio could not confirm the verified import branch. Check the branch before retrying.")
		}
		if !found || !project.madeFrom(checkout) || checkout.remote != job.remote {
			if job.verified != nil || job.manualHead != "" && job.phase == deliveryPush {
				return s.blockImport(ctx, tx, job.id, "The import destination changed or its original machine is unavailable.")
			}
			if job.phase == deliveryFetch {
				return s.retryMergeFetch(ctx, tx, job.id, fetchFailed)
			}
			if job.phase == deliverySync {
				return s.finishGitHubMerge(ctx, tx, job.id, job.commit, syncFailed, nil)
			}
			result, err := tx.Exec(ctx, `
UPDATE project_merges SET delivery_error = $2
WHERE project_id = $1 AND delivery_error <> $2`, job.id, errReviewRemote.Error())
			if err != nil || result.RowsAffected() == 0 {
				return err
			}
			return recordProjectChange(ctx, tx, job.id)
		}
		if job.phase == deliverySync || job.phase == deliveryFetch {
			return s.sendGitHubSync(ctx, tx, job, checkout)
		}
		var active bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM project_merges WHERE delivery_phase = 'pushing' AND delivery_machine = $1
    AND state = 'waiting')`, checkout.machineID).Scan(&active); err != nil || active {
			return err
		}
		source, destination := job.branch, job.branch
		if job.verified != nil {
			if checkout.baseBranch != job.target || project.mergeTarget != job.target || project.branch == nil || *project.branch != job.branch || !project.direct {
				return s.blockImport(ctx, tx, job.id, "The import base or branch changed. Review the verified branch before publication.")
			}
			source, destination = "", importdestination.Branch
		}
		var single *linkv1.ImportCommit
		if job.verified != nil || job.manualHead != "" {
			var problem string
			if single, problem, err = importCommit(ctx, tx, job); err != nil {
				return err
			} else if problem != "" {
				return s.blockImport(ctx, tx, job.id, problem)
			}
		}
		commandID, err := s.commands.EnqueueCommand(ctx, tx, checkout.machineID, &linkv1.Command{
			Action: &linkv1.Command_PushBranch{PushBranch: &linkv1.PushBranch{
				FolderId: checkout.folderID, Branch: source, RemoteBranch: destination, VerifiedImport: job.verified, ImportCommit: single,
				ResolvedPath: checkout.path, FirstCommit: checkout.firstCommit,
			}},
		}, folderCommandTTL)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
UPDATE project_merges SET delivery_phase = 'pushing', delivery_command = $2, delivery_machine = $3
WHERE project_id = $1`, job.id, commandID, checkout.machineID)
		return err
	})
}

// A refused import must never restart an unattended push loop.
func (s *Service) blockImport(ctx context.Context, tx *store.Tx, id, problem string) error {
	if _, err := tx.Exec(ctx, "UPDATE project_merges SET delivery_phase='blocked',delivery_error=$2,approved=false,state='declined',decided_at=clock_timestamp() WHERE project_id=$1", id, problem); err != nil {
		return err
	}
	if s.importBlocked != nil {
		if err := s.importBlocked(ctx, tx, id); err != nil {
			return err
		}
	}
	if s.mergeDeliveryBell != nil {
		if err := s.mergeDeliveryBell(ctx, tx, problem); err != nil {
			return err
		}
	}
	return recordProjectChange(ctx, tx, id)
}

// SettleMergePush advances the review only for its currently queued push.
func (s *Service) SettleMergePush(ctx context.Context, tx *store.Tx, result link.Settlement) error {
	var id, previous string
	var direct bool
	err := tx.QueryRow(ctx, `
SELECT project_id, delivery_error, EXISTS(SELECT 1 FROM projects p WHERE p.id=project_merges.project_id AND p.import_request_id IS NOT NULL AND p.import_start_commit IS NOT NULL) FROM project_merges
WHERE delivery_phase = 'pushing' AND state = 'waiting' AND delivery_command = $1 AND delivery_machine = $2
FOR UPDATE`, result.Command.GetId(), result.MachineID).Scan(&id, &previous, &direct)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	push := result.PushBranch
	v, err := verifiedImport(ctx, tx, id)
	if err != nil {
		return err
	}
	expected := v.GetVerifiedCommit()
	if direct && v == nil {
		expected, err = manualImportHead(ctx, tx, id)
		if err != nil {
			return err
		}
	}
	if (direct || v != nil) && (result.Outcome != link.OutcomeDone || !deliveryCommit.MatchString(expected) || push.GetLocalCommit() != expected || !deliveryCommit.MatchString(push.GetRemoteCommit())) {
		problem := push.GetFailure()
		if problem == "" {
			problem = "Studio could not confirm publication of the verified import. Check the remote branch before retrying."
		}
		return s.blockImport(ctx, tx, id, problem)
	}
	if result.Outcome == link.OutcomeDone && deliveryCommit.MatchString(push.GetRemoteCommit()) {
		localHead := push.GetLocalCommit()
		if localHead == "" {
			localHead = push.GetRemoteCommit()
		}
		if (direct || v != nil) && push.GetRemoteCommit() != localHead {
			// The architecture check must not take the published commit for a change from outside.
			base, err := importBase(ctx, tx, id, expected)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO studio_history(repository_id,commit_id,delivery_base)
 SELECT repository_id,$2,$3 FROM projects WHERE id=$1 ON CONFLICT(repository_id,commit_id) DO NOTHING`, id, push.GetRemoteCommit(), base); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `
UPDATE project_merges SET delivery_phase = 'open', delivery_error = '', published_head = $2,
    remote_head = $3, delivery_next = clock_timestamp()
WHERE project_id = $1`, id, localHead, push.GetRemoteCommit())
	} else {
		problem := push.GetFailure()
		if problem == "" {
			problem = "The machine did not finish publishing the project branch."
		}
		_, err = tx.Exec(ctx, `
UPDATE project_merges SET delivery_phase = 'push', delivery_error = $2,
    delivery_next = clock_timestamp() + interval '15 seconds'
WHERE project_id = $1`, id, problem)
		if err == nil && problem != previous && s.mergeDeliveryBell != nil &&
			push.GetFailureReason() == linkv1.PushFailureReason_PUSH_FAILURE_REASON_UNSPECIFIED && push.GetFailure() != "" {
			err = s.mergeDeliveryBell(ctx, tx, problem)
		}
	}
	if err != nil {
		return err
	}
	return recordProjectChange(ctx, tx, id)
}

func (s *Service) sendGitHubSync(ctx context.Context, tx *store.Tx, job dueMergeDelivery, checkout mainCheckout) error {
	operationID, err := store.NewID()
	if err != nil {
		return err
	}
	owner, name := settings.GitHubRepository(job.remote)
	state, phase := mergeStateMerging, "syncing"
	if job.phase == deliveryFetch {
		state, phase = mergeStateMerged, deliveryFetching
	}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, checkout.machineID, &linkv1.Command{
		Action: &linkv1.Command_MergeBranch{MergeBranch: &linkv1.MergeBranch{
			OperationId: operationID, ResolvedPath: checkout.path, FirstCommit: checkout.firstCommit,
			Target: job.target, Branch: job.branch,
			GithubSync:   &linkv1.GitHubMergeSync{FolderId: checkout.folderID, Commit: job.commit, Repository: owner + "/" + name, FetchOnly: job.phase == deliveryFetch},
			FolderTarget: foldertarget.Attached(checkout.folderID, checkout.roots),
		}},
	}, folderCommandTTL)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
UPDATE project_merges SET state = $5, delivery_phase = $6, machine_id = $2, operation_id = $3, command_id = $4
WHERE project_id = $1`, job.id, checkout.machineID, operationID, commandID, state, phase)
	if err != nil {
		return err
	}
	return recordProjectChange(ctx, tx, job.id)
}

// fetchRunnerTooOld covers a runner of the same link revision that would merge instead of fetch.
const fetchRunnerTooOld = "The runner on this machine is too old to fetch the merge commit without merging it. Update the runner on this machine."

const fetchFailed = "The machine could not fetch the merge commit from GitHub."

// retryMergeFetch keeps the fetch of a merge commit open. The machine can be away for a long time.
func (s *Service) retryMergeFetch(ctx context.Context, tx *store.Tx, id, problem string) error {
	_, err := tx.Exec(ctx, `
UPDATE project_merges SET delivery_phase = $2, delivery_error = $3, delivery_next = clock_timestamp() + interval '1 minute'
WHERE project_id = $1`, id, deliveryFetch, problem+" Studio tries again every minute.")
	if err != nil {
		return err
	}
	return recordProjectChange(ctx, tx, id)
}

// settleMergeFetch applies the end of a fetch command. A fetch without a
// problem is complete. It reports false for a command that is no fetch.
func (s *Service) settleMergeFetch(ctx context.Context, tx *store.Tx, machineID, commandID, problem string) (bool, error) {
	var id string
	err := tx.QueryRow(ctx, `
SELECT project_id FROM project_merges
WHERE command_id = $1 AND machine_id = $2 AND state = 'merged' AND delivery_phase = $3 FOR UPDATE`, commandID, machineID, deliveryFetching).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if problem != "" {
		return true, s.retryMergeFetch(ctx, tx, id, problem)
	}
	if _, err := tx.Exec(ctx, "UPDATE project_merges SET delivery_phase = '', delivery_error = '' WHERE project_id = $1", id); err != nil {
		return true, err
	}
	if s.importMergeFetched != nil {
		if err := s.importMergeFetched(ctx, tx, id); err != nil {
			return true, err
		}
	}
	return true, recordProjectChange(ctx, tx, id)
}

func (s *Service) finishGitHubMerge(ctx context.Context, tx *store.Tx, id, commit, localSync string, done *linkv1.MergeDone) error {
	var raw []byte
	if err := tx.QueryRow(ctx, "SELECT github_pull FROM project_merges WHERE project_id = $1", id).Scan(&raw); err != nil {
		return err
	}
	var pull webv1.ProjectMerge_GitHub
	if err := proto.Unmarshal(raw, &pull); err != nil {
		return err
	}
	pull.State = "MERGED"
	raw, err := proto.Marshal(&pull)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE project_merges SET state = 'merged', approved = false, merge_commit = $2, merged_at = clock_timestamp(),
    github_pull = $3, local_sync = $4, delivery_phase = '', delivery_error = ''
WHERE project_id = $1`, id, commit, raw, localSync); err != nil {
		return err
	}
	if s.OnMergeFinished != nil {
		if err := s.OnMergeFinished(ctx, tx, id, commit); err != nil {
			return err
		}
	}
	if s.mergeTests != nil {
		if err := s.mergeTests.RecordBaseMerge(ctx, tx, id, done); err != nil {
			return err
		}
	}
	if err := recordProjectChange(ctx, tx, id); err != nil {
		return err
	}
	return s.noticeMerge(ctx, tx, id, MergeMerged)
}

func syncSentence(report *linkv1.MergeDone, reason webv1.MergeRefusalReason, commit string) string {
	switch {
	case report != nil && strings.EqualFold(report.GetMergeCommit(), commit):
		return syncDone
	case reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_CLEAN,
		reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_TARGET_BUSY,
		reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_CONFLICT:
		return syncLeft
	case reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FOLDER_MISSING:
		return syncRefusedFolder + foldertarget.FolderGoneSentence
	case reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_A_GIT_REPOSITORY:
		return syncRefusedFolder + foldertarget.NotGitRepositorySentence
	case reason == webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_OTHER_REPOSITORY:
		return syncRefusedFolder + foldertarget.OtherRepositorySentence
	default:
		return syncFailed
	}
}
