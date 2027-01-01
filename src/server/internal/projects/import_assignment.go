package projects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

var ErrImportAuthority = projectError(connect.CodeFailedPrecondition, "The import assignment is missing, changed or expired.")

// ImportInput identifies an operation authorized by the calling owner action.
// The server binds the bytes to the checkout without interpreting them.
type ImportInput struct {
	Drawing, Apply, Review                      bool
	Project, Runner, Checkout, Operation, Scope string
	Size                                        uint64
	Digest                                      []byte
	Prerequisites                               [][]byte
}

type importAuthority struct {
	owner, scope, source          string
	grant, priorOwner, priorScope string
	checkout, lease               uint64
	expires                       int64
}

// A runner may persist a fence before the transaction issuing it commits.
// Keep the high water mark outside that transaction. Seed from the server
// clock across restarts and never go backwards from a committed generation.
var issuedLease atomic.Uint64

func nextLease(previous uint64) uint64 {
	for {
		last := issuedLease.Load()
		next := max(previous+1, last+1, uint64(time.Now().UnixMicro()))
		if issuedLease.CompareAndSwap(last, next) {
			return next
		}
	}
}

func leaseNow() int64 { return time.Now().UnixMilli() }

func importRevision(fields ...any) string {
	data, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// Lock the owner first, including when its first grant has not yet been
// inserted. Every guard rereads the assignment, permission and scope.
func importOwner(ctx context.Context, tx *store.Tx, project, runner, path string) (importAuthority, error) {
	return readImportAuthority(ctx, tx, project, runner, path, false)
}

// A saved verdict still binds the checkout and permissions after the lead
// exits. Every new grant and receipt must have a live writer.
func readImportAuthority(ctx context.Context, tx *store.Tx, project, runner, path string, readingVerdict bool) (importAuthority, error) {
	var a importAuthority
	if project == "" || runner == "" || path == "" {
		return a, ErrImportAuthority
	}
	var lead, start, request, selection, extras, repo, branch string
	var epoch, session, fence int64
	var level int32
	err := tx.QueryRow(ctx, `SELECT p.repository_id,p.lead_agent_id,p.import_request_id,p.import_start_commit,p.import_deliverables,p.import_extras,
 p.import_epoch,p.import_session_number,p.branch,a.start_id,a.writer_fence,a.permission_level
 FROM projects p JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id
 WHERE p.id=$1 AND p.kind='import' AND p.import_status=1 AND p.import_request_id<>'' AND p.import_start_commit<>''
 AND NOT p.archived AND NOT p.deleted AND NOT p.import_end_requested
 AND p.import_epoch=(SELECT epoch FROM import_admission WHERE id=1)
 AND a.machine_id=$2 AND a.worktree_path=$3 AND a.start_id<>'' AND a.permission_level>1
 AND ($4 OR (a.state IN ('idle','working') AND NOT a.writer_closed))
 AND NOT EXISTS (SELECT 1 FROM project_pauses pause WHERE pause.project_id=p.id AND (pause.team_id='' OR pause.team_id=a.id))
 FOR UPDATE OF p,a`, project, runner, path, readingVerdict).Scan(&repo, &lead, &request, &a.source, &selection, &extras, &epoch, &session, &branch, &start, &fence, &level)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrImportAuthority
	}
	if err != nil {
		return a, err
	}
	var parts, baseline, policy string
	err = tx.QueryRow(ctx, `SELECT parts,baseline_commit,setup_policy FROM import_options WHERE project_id=$1 FOR UPDATE`, project).Scan(&parts, &baseline, &policy)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return a, err
	}
	if baseline != "" {
		a.source = baseline
	}
	a.owner = importRevision(repo, project, runner, path, branch, lead, start, fence, session, epoch)
	a.scope = importRevision(request, a.source, selection, extras, parts, policy, level)
	err = tx.QueryRow(ctx, `SELECT assignment_id,owner_key,scope_revision,checkout_generation,lease_generation,expires_ms
 FROM import_assignments WHERE project_id=$1 FOR UPDATE`, project).Scan(&a.grant, &a.priorOwner, &a.priorScope, &a.checkout, &a.lease, &a.expires)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return a, err
}

func (a importAuthority) current() bool {
	return a.grant != "" && a.owner == a.priorOwner && a.scope == a.priorScope && a.expires > leaseNow()
}

func storedImport(ctx context.Context, tx *store.Tx, project, key string) (*link.ImportOperation, []byte, bool, error) {
	var active bool
	var request, receipt []byte
	err := tx.QueryRow(ctx, "SELECT request,receipt,expires_ms>$3 FROM import_operations WHERE project_id=$1 AND operation_id=$2", project, key, leaseNow()).Scan(&request, &receipt, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	op := new(link.ImportOperation)
	if err := proto.Unmarshal(request, op); err != nil {
		return nil, nil, false, ErrImportAuthority
	}
	return op, receipt, active, nil
}

// AuthorizeImport returns the same attempt on a duplicate request. A change
// of runner, worktree or writer fence advances the checkout generation. After
// expiry the new grant has a fresh attempt even for the same operation.
func AuthorizeImport(ctx context.Context, tx *store.Tx, in ImportInput) (*link.ImportOperation, error) {
	a, err := importOwner(ctx, tx, in.Project, in.Runner, in.Checkout)
	if err != nil {
		return nil, err
	}
	if in.Scope != "" && in.Scope != a.scope {
		return nil, ErrImportAuthority
	}
	fresh := !a.current()
	if fresh {
		if a.owner != a.priorOwner {
			a.checkout++
		}
		a.lease = nextLease(a.lease)
		a.grant, err = store.NewID()
		if err != nil {
			return nil, err
		}
		a.expires = time.Now().Add(6 * time.Minute).UnixMilli()
	}
	renew := !fresh && in.Drawing && a.expires < time.Now().Add(5*time.Minute+10*time.Second).UnixMilli()
	if renew {
		a.expires = time.Now().Add(6 * time.Minute).UnixMilli()
	}
	attempt, err := store.NewID()
	if err != nil {
		return nil, err
	}
	op := &link.ImportOperation{Drawing: in.Drawing, Apply: in.Apply, Review: in.Review, Version: importlimits.PlanVersion, ProjectId: in.Project, RunnerId: in.Runner, OperationId: in.Operation,
		SourceCommit: a.source, ScopeRevision: a.scope, AssignmentId: a.grant, LeaseGeneration: a.lease, CheckoutGeneration: a.checkout,
		AttemptId: attempt, ExpiresUnixMs: a.expires, InventorySize: in.Size, InventorySha256: in.Digest, Prerequisites: in.Prerequisites}
	if !importlimits.ValidOperation(op) {
		return nil, ErrImportAuthority
	}
	in.Operation = importRevision(in.Operation, a.scope)
	op.OperationId = in.Operation
	prev, receipt, active, err := storedImport(ctx, tx, in.Project, in.Operation)
	if err != nil {
		return nil, err
	}
	if prev != nil {
		// A key is never reusable for a different scope, payload or prerequisites.
		check := proto.CloneOf(prev)
		check.RunnerId, check.CheckoutGeneration, check.LeaseGeneration = op.RunnerId, op.CheckoutGeneration, op.LeaseGeneration
		check.AssignmentId, check.AttemptId, check.ExpiresUnixMs = op.AssignmentId, op.AttemptId, op.ExpiresUnixMs
		if !proto.Equal(check, op) {
			return nil, ErrImportAuthority
		}
		// A completed proposal can be rendered again with fresh layer IDs.
		// Issue a new attempt so a delayed receipt cannot replace this one.
		if active && prev.AssignmentId == op.AssignmentId && !(in.Drawing && !in.Apply && receipt != nil) {
			return prev, nil
		}
	}
	for _, dep := range in.Prerequisites {
		var exists bool
		err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM import_operations WHERE project_id=$1 AND lease_generation=$2 AND plan_digest=$3 AND operation_id<>$4)", in.Project, a.lease, dep, in.Operation).Scan(&exists)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrImportAuthority
		}
	}
	request, err := proto.Marshal(op)
	if err != nil {
		return nil, err
	}
	if fresh || renew {
		_, err = tx.Exec(ctx, `INSERT INTO import_assignments(project_id,assignment_id,owner_key,scope_revision,checkout_generation,lease_generation,expires_ms)
   VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(project_id) DO UPDATE SET
   assignment_id=excluded.assignment_id,owner_key=excluded.owner_key,scope_revision=excluded.scope_revision,
   checkout_generation=excluded.checkout_generation,lease_generation=excluded.lease_generation,expires_ms=excluded.expires_ms`,
			in.Project, a.grant, a.owner, a.scope, a.checkout, a.lease, a.expires)
		if err != nil {
			return nil, err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO import_operations(project_id,operation_id,lease_generation,request,expires_ms) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(project_id,operation_id) DO UPDATE SET lease_generation=excluded.lease_generation,request=excluded.request,expires_ms=excluded.expires_ms,receipt=NULL,plan_digest=NULL`, in.Project, in.Operation, a.lease, request, a.expires)
	if err != nil {
		return nil, err
	}
	return proto.CloneOf(op), nil
}

func importGuard(ctx context.Context, tx *store.Tx, runner, path string, op *link.ImportOperation) ([]byte, error) {
	if !importlimits.ValidOperation(op) || op.RunnerId != runner {
		return nil, ErrImportAuthority
	}
	a, err := importOwner(ctx, tx, op.ProjectId, runner, path)
	if err != nil {
		return nil, err
	}
	if !a.current() || op.AssignmentId != a.grant || op.CheckoutGeneration != a.checkout || op.LeaseGeneration != a.lease || op.ScopeRevision != a.scope || op.SourceCommit != a.source || op.ExpiresUnixMs > a.expires || op.ExpiresUnixMs <= leaseNow() {
		return nil, ErrImportAuthority
	}
	prev, receipt, active, err := storedImport(ctx, tx, op.ProjectId, op.OperationId)
	if err != nil {
		return nil, err
	}
	if !active || !proto.Equal(prev, op) {
		return nil, ErrImportAuthority
	}
	return receipt, nil
}

// GuardImport protects a state change in the same transaction. The transport
// must independently verify the authenticated runner and payload digest.
func GuardImport(ctx context.Context, tx *store.Tx, runner, path string, op *link.ImportOperation) error {
	_, err := importGuard(ctx, tx, runner, path, op)
	return err
}

// CompleteImportOperation records only the receipt for the verified transfer.
// A replay must agree byte-for-byte with the first successful response.
func CompleteImportOperation(ctx context.Context, tx *store.Tx, runner, path string, receipt *link.ImportReceipt) error {
	op := receipt.GetOperation()
	if op == nil || receipt.PlanSize == 0 || receipt.PlanSize > importlimits.PlanBytes || len(receipt.PlanSha256) != sha256.Size || len(receipt.ProtoReflect().GetUnknown()) != 0 {
		return ErrImportAuthority
	}
	prior, err := importGuard(ctx, tx, runner, path, op)
	if err != nil {
		return err
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(receipt)
	if err != nil {
		return err
	}
	if prior != nil {
		if !bytes.Equal(data, prior) {
			return ErrImportAuthority
		}
		return nil
	}
	_, err = tx.Exec(ctx, "UPDATE import_operations SET receipt=$3,plan_digest=$4 WHERE project_id=$1 AND operation_id=$2", op.ProjectId, op.OperationId, data, receipt.PlanSha256)
	return err
}

// RevokeImport fences all open attempts before an authorized reassignment.
func RevokeImport(ctx context.Context, tx *store.Tx, project string) error {
	_, err := tx.Exec(ctx, "UPDATE import_assignments SET expires_ms=0 WHERE project_id=$1", project)
	return err
}

func ImportOperationPending(ctx context.Context, tx *store.Tx, project string) (bool, error) {
	var pending bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_operations o JOIN import_assignments a ON a.project_id=o.project_id
 WHERE o.project_id=$1 AND o.lease_generation=a.lease_generation AND a.expires_ms>$2 AND o.expires_ms>$2 AND o.receipt IS NULL)`, project, leaseNow()).Scan(&pending)
	return pending, err
}

// RevokeImportOperation isolates the failed attempt. A late failure cannot
// revoke an accepted receipt or another worker's replacement attempt.
func RevokeImportOperation(ctx context.Context, tx *store.Tx, runner, path string, op *link.ImportOperation) error {
	prior, err := importGuard(ctx, tx, runner, path, op)
	if err != nil {
		return err
	}
	if prior != nil {
		return ErrImportAuthority
	}
	_, err = tx.Exec(ctx, "UPDATE import_operations SET expires_ms=0 WHERE project_id=$1 AND operation_id=$2", op.ProjectId, op.OperationId)
	return err
}

// ErrImportReviewPending keeps the import phase while committing the starts
// of the independent reviewers in the transaction that froze the candidate.
var ErrImportReviewPending = errors.New("the independent candidate review is in progress")

// ReviewWait keeps the pending assignments when a policy decision is needed.
// Every attempt reads the candidate again before starting more workers.
type ReviewWait struct{ Message string }

func (w *ReviewWait) Error() string { return w.Message }
func (w *ReviewWait) Unwrap() error { return ErrImportReviewPending }

// CandidateReviewWork binds one use of an owner exception to one assignment.
// The input key covers scope and evidence. The pending record includes the
// exact instructions and the manifest returned by the runner.
func CandidateReviewWork(project, lead, key, assignment string, pending []byte) string {
	return importRevision(project, lead, key, assignment, sha256.Sum256(pending))
}

// ReviewScope binds a saved verdict and its pending work to today's owner
// selection, including the source and permission used to launch the review.
func ReviewScope(ctx context.Context, tx *store.Tx, project, runner, path string) (string, error) {
	a, err := readImportAuthority(ctx, tx, project, runner, path, true)
	return a.scope, err
}

// ReviewedImport checks the runner's receipt before publishing a candidate.
// No transient agent state is needed when retrying the approved delivery.
func ReviewedImport(ctx context.Context, tx *store.Tx, project, commit string) ([]byte, error) {
	var manifest string
	err := tx.QueryRow(ctx, `SELECT manifest FROM import_candidate_reviews
 WHERE project_id=$1 AND commit_id=$2 AND verdict<>'' AND review IS NOT NULL AND problem=''`, project, commit).Scan(&manifest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrImportAuthority
	}
	if err != nil {
		return nil, err
	}
	digest, err := hex.DecodeString(manifest)
	if err != nil || len(digest) != sha256.Size {
		return nil, ErrImportAuthority
	}
	return digest, nil
}
