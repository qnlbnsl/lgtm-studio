// Package actions runs the GitHub Actions files of projects and repositories on their machines and
// answers ActionService, stage 2, part 9, sprint F.
//
// A run works on a commit: the head of the project lead's worktree, or of a repository's main
// checkout. The owner starts one, an agent starts one with the tool run_action, and LGTM Studio
// starts one when its trigger happens: after a merge (push), before a merge that waits for the
// owner (pull_request), at the times of a schedule, and every night for a project's full run. A
// machine runs one action at a time, so the server keeps later runs queued and sends each with
// RunAction when the machine's run ends. The machine reports a run's plan, each step's state and
// the end; the logs stay on the machine and the website reads them through the service stream.
//
// A hook of the link runs in the write of one machine and never waits on a machine. So a queued
// run reaches its machine, a trigger starts its runs, and a notice reaches its agent through the
// part's loop.
package actions

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// commandLife is the lifetime of RunAction and CancelActionRun.
const commandLife = 2 * time.Minute

// logPiece is the most bytes of one read of a step's log.
const logPiece = 262_144

// Commands stores a command for a machine in the caller's write, which holds the machine's lock.
// Link's state implements it.
type Commands interface {
	EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) (string, error)
}

// Machines sends machine calls. The hub of service streams implements it.
type Machines interface {
	Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error)
	Online(machineID string) bool
}

// LockFunc locks a machine for the rest of a write. A machine that the server does not know is not
// an error.
type LockFunc func(ctx context.Context, tx *store.Tx, machineID string) error

// NoticeFunc sends LGTM Studio's message to an agent, in a write that holds the lock of the agent's
// machine. The Agents part delivers it when the agent can receive it.
type NoticeFunc func(ctx context.Context, tx *store.Tx, machineID, agentID, text string) error

// NightlyNotification records the owner's notification in the write that ends the nightly run.
type NightlyNotification func(ctx context.Context, tx *store.Tx, runID, projectID string, outcome lgtmv1.RunState) error

// Limits holds the times of the part. A test sets them; zero takes the product's value.
type Limits struct {
	// Tick is how often the loop runs. One second.
	Tick time.Duration
	// Refresh is how old a listing of action files may be before the loop reads it again. 15
	// minutes.
	Refresh time.Duration
	// NightlyHour is the hour of the server's local time after which the nightly full run starts.
	// Two in the morning, as the mock's nightly file runs. A negative value means midnight.
	NightlyHour int
	// Location is the time zone of the night. The server's local zone.
	Location *time.Location
	// Now is the clock. time.Now.
	Now func() time.Time
}

func (l Limits) withDefaults() Limits {
	if l.Tick <= 0 {
		l.Tick = time.Second
	}
	if l.Refresh <= 0 {
		l.Refresh = 15 * time.Minute
	}
	switch {
	case l.NightlyHour == 0:
		l.NightlyHour = 2
	case l.NightlyHour < 0:
		l.NightlyHour = 0
	}
	if l.Location == nil {
		l.Location = time.Local
	}
	if l.Now == nil {
		l.Now = time.Now
	}
	return l
}

// Options are what the part needs of the server around it.
type Options struct {
	Store    *store.Store
	Sessions *auth.Sessions
	Follower *store.Follower
	// Shutdown ends every watch when it ends.
	Shutdown context.Context
	Commands Commands
	Lock     LockFunc
	Limits   Limits
	// Workflows holds the limits of the workflow runs. Without it no run has a limit.
	Workflows *workflow.Service
}

// Part keeps the action runs and answers ActionService.
type Part struct {
	started      time.Time
	prepareMerge func(context.Context, string) error
	lgtmv1connect.UnimplementedActionServiceHandler

	store    *store.Store
	sessions *auth.Sessions
	follower *store.Follower
	shutdown context.Context
	commands Commands
	lockFn   LockFunc
	limits   Limits
	// workflows is nil in an installation without workflow runs.
	workflows *workflow.Service
	// machines is set after the hub of service streams exists.
	machines            Machines
	notice              NoticeFunc
	nightlyNotification NightlyNotification
	wake                chan struct{}
	// nextRefresh is when the loop next looks for old listings. Only the loop uses it.
	nextRefresh time.Time
	// listings holds the listings that calls of run_action wait for.
	listings listingWaits
}

var _ lgtmv1connect.ActionServiceHandler = (*Part)(nil)

// New creates the Actions part.
func New(options Options) *Part {
	return &Part{
		started: time.Now(),
		store:   options.Store, sessions: options.Sessions, follower: options.Follower, shutdown: options.Shutdown,
		commands: options.Commands, workflows: options.Workflows, lockFn: options.Lock, limits: options.Limits.withDefaults(),
		wake: make(chan struct{}, 1),
	}
}

// SetMachines installs the hub of service streams.
func (p *Part) SetMachines(machines Machines) { p.machines = machines }

// SetNotice installs the Agents part's delivery of a message to an agent. Without it, a run's end
// reaches no agent. It is set before the server serves.
func (p *Part) SetNotice(notice NoticeFunc) { p.notice = notice }

// SetNightlyNotification installs the owner notification before the server starts the run loop.
func (p *Part) SetNightlyNotification(notify NightlyNotification) { p.nightlyNotification = notify }

func (p *Part) lock(ctx context.Context, tx *store.Tx, machineID string) error {
	if p.lockFn == nil {
		return nil
	}
	return p.lockFn(ctx, tx, machineID)
}

// publicError maps a failure to a code and a fixed sentence.
func publicError(err error) error {
	var ce *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return ce
	case errors.As(err, new(*inputRefusal)):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errInvalid), errors.Is(err, errPath), errors.Is(err, errCommit),
		errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errNoPlace), errors.Is(err, errNoAction), errors.Is(err, errNoRun):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errApproval), errors.Is(err, errChanged), errors.Is(err, errNoCheckout), errors.Is(err, errNoAgent):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errNoHead), errors.Is(err, errMachineCall):
		return connect.NewError(connect.CodeInternal, err)
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return connect.NewError(connect.CodeInternal, errInternal)
}

// writeOnce runs a changing call once under its required request key. The fingerprint holds the
// procedure and the request.
func (p *Part) writeOnce(ctx context.Context, header http.Header, procedure string, request proto.Message,
	apply func(context.Context, *store.Tx) ([]byte, error)) ([]byte, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, store.ErrInvalidRequestKey
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		return nil, errInvalid
	}
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(procedure)))
	fingerprint = append(fingerprint, procedure...)
	fingerprint = append(fingerprint, encoded...)
	const version = 1
	return p.store.WriteOnce(ctx, store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, apply)
}

// resolve reads where the runs of a place work.
func (p *Part) resolve(ctx context.Context, pl place) (target, error) {
	if !pl.valid() {
		return target{}, errInvalid
	}
	var where target
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		where, err = resolvePlace(ctx, tx, pl)
		return err
	})
	return where, err
}

// call sends one machine call for a checkout and returns the reply, or the error that the website
// receives.
func (p *Part) call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	if p.machines == nil {
		return machinecalls.Result{}, machinecalls.NotConnected()
	}
	result, err := p.machines.Call(ctx, machineID, req)
	if err != nil {
		var ce *connect.Error
		if errors.As(err, &ce) {
			return machinecalls.Result{}, ce
		}
		if public := publicerr.Of(err); public != nil {
			return machinecalls.Result{}, public
		}
		return machinecalls.Result{}, connect.NewError(connect.CodeUnavailable, errMachineCall)
	}
	if failure := result.Reply.GetError(); failure != nil {
		return result, callFailure(failure)
	}
	if result.EndError != nil {
		return result, callFailure(result.EndError)
	}
	return result, nil
}

// callFailure maps the error of a machine call: a missing file or run is not found, and every other
// kind is the machine's failure.
func callFailure(failure *linkv1.CallError) error {
	switch failure.GetKind() {
	case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
		return errNoAction
	case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
		return connect.NewError(connect.CodeResourceExhausted, errors.New("The machine is busy."))
	}
	return errMachineCall
}

// callListActions lists the action files of a place's checkout.
func (p *Part) callListActions(ctx context.Context, where target) ([]*linkv1.ActionFile, error) {
	result, err := p.call(ctx, where.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
		CheckoutPath: where.checkoutPath, Kind: &linkv1.MachineCall_ListActions{ListActions: &linkv1.ListActions{}},
	}})
	if err != nil {
		return nil, err
	}
	return result.Reply.GetListActions().GetActions(), nil
}

// head reads the commit of the head of a place's checkout.
func (p *Part) head(ctx context.Context, where target) (string, error) {
	result, err := p.call(ctx, where.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
		CheckoutPath: where.checkoutPath, Kind: &linkv1.MachineCall_GitStatus{GitStatus: &linkv1.GitStatus{}},
	}})
	if err != nil {
		return "", err
	}
	head := result.Reply.GetGitStatus().GetHead()
	if !validCommit(head) {
		return "", errNoHead
	}
	return head, nil
}

// publicFile copies an action file of the link into the website's.
func publicFile(file *linkv1.ActionFile) *lgtmv1.ActionFile {
	out := &lgtmv1.ActionFile{ManualUnavailable: !manualAvailable(fileOptions(file), file.GetTriggerLines()), Path: file.GetPath(), Name: file.GetName(), TriggerLines: file.GetTriggerLines(),
		Unsupported: file.GetUnsupported(), WorkflowSha256: file.GetWorkflowSha256()}
	for _, input := range file.GetDispatchInputs() {
		out.DispatchInputs = append(out.DispatchInputs, &lgtmv1.DispatchInput{
			Name: input.GetName(), Type: input.GetType(), Required: input.GetRequired(),
			DefaultValue: input.GetDefaultValue(), Options: input.GetOptions(), Description: input.GetDescription(),
		})
	}
	for _, job := range file.GetJobs() {
		j := &lgtmv1.ActionJob{Id: job.GetId(), Name: job.GetName(), Needs: job.GetNeeds()}
		for _, step := range job.GetSteps() {
			j.Steps = append(j.Steps, &lgtmv1.ActionStep{Name: step.GetName(), Run: step.Run, Uses: step.Uses,
				Supported: step.GetSupported()})
		}
		out.Jobs = append(out.Jobs, j)
	}
	return out
}

// ListActions lists the action files of a project or a repository from its checkout's working tree,
// and keeps them for the triggers.
func (p *Part) ListActions(ctx context.Context, req *connect.Request[lgtmv1.ListActionsRequest]) (*connect.Response[lgtmv1.ListActionsResponse], error) {
	pl := place{projectID: req.Msg.GetProjectId(), repositoryID: req.Msg.GetRepositoryId()}
	where, err := p.resolve(ctx, pl)
	if err != nil {
		return nil, publicError(err)
	}
	files, err := p.callListActions(ctx, where)
	if err != nil {
		return nil, publicError(err)
	}
	response := &lgtmv1.ListActionsResponse{}
	if path := req.Msg.GetReviewPath(); path != "" {
		if !validActionPath(path) {
			return nil, publicError(errPath)
		}
		response.ReviewContent, err = p.reviewContent(ctx, where, path, files)
		if err != nil {
			return nil, publicError(err)
		}
	}
	approvals := make(map[string]string)
	if err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := keepListing(ctx, tx, pl, files, p.limits.Now()); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT path, workflow_sha256 FROM action_approvals WHERE repository_id = $1", where.repositoryID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var path, digest string
			if err := rows.Scan(&path, &digest); err != nil {
				return err
			}
			approvals[path] = digest
		}
		return rows.Err()
	}); err != nil {
		return nil, publicError(err)
	}
	for _, file := range files {
		out := publicFile(file)
		out.Approved = validDigest(out.WorkflowSha256) && approvals[out.Path] == out.WorkflowSha256
		response.Actions = append(response.Actions, out)
	}
	return connect.NewResponse(response), nil
}

// RunAction runs one action file of a project or a repository on the head of its checkout, for the
// owner. The run is queued until its machine's earlier run ends.
func (p *Part) RunAction(ctx context.Context, req *connect.Request[lgtmv1.RunActionRequest]) (*connect.Response[lgtmv1.RunActionResponse], error) {
	pl := place{projectID: req.Msg.GetProjectId(), repositoryID: req.Msg.GetRepositoryId()}
	filePath := req.Msg.GetPath()
	if !validActionPath(filePath) {
		return nil, publicError(errPath)
	}
	if keys := req.Header().Values(store.RequestKeyHeader); len(keys) != 1 || keys[0] == "" {
		return nil, publicError(store.ErrInvalidRequestKey)
	}
	where, err := p.resolve(ctx, pl)
	if err != nil {
		return nil, publicError(err)
	}
	files, err := p.callListActions(ctx, where)
	if err != nil {
		return nil, publicError(err)
	}
	var file *linkv1.ActionFile
	for _, f := range files {
		if f.GetPath() == filePath {
			file = f
		}
	}
	if file == nil {
		return nil, publicError(errNoAction)
	}
	inputs, err := dispatchValues(req.Msg.GetInputs(), fileOptions(file))
	if err != nil {
		return nil, publicError(err)
	}
	commit, err := p.head(ctx, where)
	if err != nil {
		return nil, publicError(err)
	}
	reply, err := p.writeOnce(ctx, req.Header(), lgtmv1connect.ActionServiceRunActionProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			if digest := req.Msg.GetWorkflowSha256(); !validDigest(digest) || digest != file.GetWorkflowSha256() {
				return nil, errChanged
			}
			if err := keepListing(ctx, tx, pl, files, p.limits.Now()); err != nil {
				return nil, err
			}
			id, err := createRun(ctx, tx, newRun{where: where, path: filePath, name: file.GetName(), commit: commit,
				starter: starterOwner, inputs: inputs})
			if err != nil {
				return nil, err
			}
			runs, err := readRuns(ctx, tx, runFilter{runID: id})
			if err != nil || len(runs) != 1 {
				return nil, errors.Join(err, errInternal)
			}
			return proto.Marshal(&lgtmv1.RunActionResponse{Run: runs[0]})
		})
	if err != nil {
		return nil, publicError(err)
	}
	var response lgtmv1.RunActionResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, publicError(err)
	}
	p.kick()
	return connect.NewResponse(&response), nil
}

// RunActionTool returns the accepted run's identifier or a refusal that the agent can read. A call
// whose file waits for a listing of the checkout gets `unavailable`, and the runner tries it again.
func (p *Part) RunActionTool(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.RunActionRequest) (*linkv1.CallToolResponse, error) {
	run, err := p.StartForAgent(ctx, tx, agentID, req)
	refusal := func(kind linkv1.ToolRefusalKind) (*linkv1.CallToolResponse, error) {
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{
			Refusal: &linkv1.ToolRefusal{Kind: kind, Sentence: err.Error()},
		}}, nil
	}
	switch {
	case err == nil:
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RunAction{
			RunAction: &linkv1.RunActionResult{RunId: run.GetId()},
		}}, nil
	case errors.Is(err, errPath), errors.Is(err, errCommit), errors.Is(err, errInvalid), errors.Is(err, errNoAgent),
		errors.As(err, new(*inputRefusal)):
		return refusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	case errors.Is(err, errApproval), errors.Is(err, errNoAction), errors.Is(err, errListingFailed), errors.As(err, new(*notRunHere)):
		return refusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER)
	default:
		return nil, publicError(err)
	}
}

// notRunHere refuses a run of a file that the listing marks "Not run here", with the listed parts
// that the machine cannot run.
type notRunHere struct{ unsupported []string }

func (r *notRunHere) Error() string {
	return "The action is not run here: " + strings.Join(r.unsupported, ", ") + "."
}

// StartForAgent starts a run of an action file on a commit of the agent's checkout, for the tool
// run_action. It runs in the write of the tool call, which holds the agent's machine's lock, and
// returns the queued run. The agent hears the run's end as a notice. The run takes its options from
// the kept listing of the file; without one, the call waits for a listing of the agent's checkout
// (agentFile). A file that is not run here is refused, and the inputs are checked against the
// file's declared inputs.
func (p *Part) StartForAgent(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.RunActionRequest) (*lgtmv1.ActionRun, error) {
	filePath, commit := req.GetPath(), req.GetCommit()
	if !validActionPath(filePath) {
		return nil, errPath
	}
	if !validCommit(commit) {
		return nil, errCommit
	}
	if !validIdentifier(agentID) {
		return nil, errInvalid
	}
	var where target
	var worktree *string
	err := tx.QueryRow(ctx, `
SELECT a.project_id, p.repository_id, a.machine_id, a.worktree_path, coalesce(a.branch, ''), p.check_action, p.full_run_action
FROM agents a JOIN projects p ON p.id = a.project_id WHERE a.id = $1 AND NOT p.deleted`, agentID).Scan(
		&where.place.projectID, &where.repositoryID, &where.machineID, &worktree, &where.branch, &where.checkAction, &where.fullRunAction)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoAgent
	}
	if err != nil {
		return nil, err
	}
	if worktree != nil && *worktree != "" {
		where.checkoutPath = *worktree
	} else if err := resolveSharedAgentCheckout(ctx, tx, agentID, &where); err != nil {
		return nil, err
	}
	file, err := p.agentFile(ctx, tx, where, filePath)
	if err != nil {
		return nil, err
	}
	if len(file.options.Unsupported) != 0 && !manualAvailable(file.options, file.triggerLines) {
		return nil, &notRunHere{unsupported: file.options.Unsupported}
	}
	inputs, err := dispatchValues(req.GetInputs(), file.options)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-action-approval:' || $1::text, 0))", where.repositoryID); err != nil {
		return nil, err
	}
	id, err := createRun(ctx, tx, newRun{where: where, path: filePath, name: file.name, commit: commit,
		starter: starterAgent, starterAgentID: agentID, inputs: inputs})
	if errors.Is(err, errApproval) && validDigest(file.options.WorkflowSHA256) {
		if _, saveErr := tx.Exec(ctx, `INSERT INTO action_agent_waits(agent_id,repository_id,path,workflow_sha256) VALUES ($1,$2,$3,$4)
 ON CONFLICT(agent_id,repository_id,path) DO UPDATE SET workflow_sha256=excluded.workflow_sha256`, agentID, where.repositoryID, filePath, file.options.WorkflowSHA256); saveErr != nil {
			return nil, saveErr
		}
	} else if err == nil {
		if _, clearErr := tx.Exec(ctx, `DELETE FROM action_agent_waits WHERE agent_id=$1 AND repository_id=$2 AND path=$3`, agentID, where.repositoryID, filePath); clearErr != nil {
			return nil, clearErr
		}
	}
	if err != nil {
		return nil, err
	}
	if p.workflows != nil {
		if err := p.workflows.Ask(ctx, tx, workflow.ResourceAction, id, agentID); err != nil {
			return nil, err
		}
	}
	runs, err := readRuns(ctx, tx, runFilter{runID: id})
	if err != nil || len(runs) != 1 {
		return nil, errors.Join(err, errInternal)
	}
	p.kick()
	return runs[0], nil
}

// CancelActionRun stops a run. A queued run that was not sent ends at once; a run that its machine
// holds hears CancelActionRun, and the machine reports its end. A run that ended stays as it is.
func (p *Part) CancelActionRun(ctx context.Context, req *connect.Request[lgtmv1.CancelActionRunRequest]) (*connect.Response[lgtmv1.CancelActionRunResponse], error) {
	id := req.Msg.GetRunId()
	if !validIdentifier(id) {
		return nil, publicError(errInvalid)
	}
	var machineID string
	if err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		r, err := readRunRecord(ctx, tx, id, false)
		machineID = r.machineID
		return err
	}); err != nil {
		return nil, publicError(err)
	}
	_, err := p.writeOnce(ctx, req.Header(), lgtmv1connect.ActionServiceCancelActionRunProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			// The machine's lock comes before the run's row, as in the writes of Link.
			if err := p.lock(ctx, tx, machineID); err != nil {
				return nil, err
			}
			r, err := readRunRecord(ctx, tx, id, true)
			if err != nil {
				return nil, err
			}
			return []byte{}, p.cancelRun(ctx, tx, r, sentenceCancelled)
		})
	if err != nil {
		return nil, publicError(err)
	}
	p.kick()
	return connect.NewResponse(&lgtmv1.CancelActionRunResponse{}), nil
}

func (p *Part) cancelRun(ctx context.Context, tx *store.Tx, r runRecord, reason string) error {
	switch {
	case !open(r.state) || r.cancelSent:
		return nil
	case !r.sent:
		return p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_CANCELLED, reason, nil)
	}
	// A run that a machine has shows a reason only for its cancellation. The reason also keeps the
	// cancellation wanted until the machine got it.
	if _, err := tx.Exec(ctx, `UPDATE action_runs SET reason = $2 WHERE id = $1`, r.id, clip(reason, maxReasonBytes)); err != nil {
		return err
	}
	if err := recordRun(tx, r.place, r.id); err != nil {
		return err
	}
	err := p.enqueueCancel(ctx, tx, r)
	if errors.Is(err, link.ErrUnknownMachine) {
		return p.endRun(ctx, tx, r.id, lgtmv1.RunState_RUN_STATE_ERRORED, sentenceMachineRemoved, nil)
	}
	return err
}

func (p *Part) enqueueCancel(ctx context.Context, tx *store.Tx, r runRecord) error {
	_, err := p.commands.EnqueueCommand(ctx, tx, r.machineID, &linkv1.Command{Action: &linkv1.Command_CancelActionRun{
		CancelActionRun: &linkv1.CancelActionRun{RunId: r.id},
	}}, commandLife)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE action_runs SET cancel_sent = true WHERE id = $1`, r.id)
	return err
}

// ReadActionLog reads a part of the log of one step from the run's machine, also while the step
// runs. A log that the machine no longer keeps reads as gone.
func (p *Part) ReadActionLog(ctx context.Context, req *connect.Request[lgtmv1.ReadActionLogRequest]) (*connect.Response[lgtmv1.ReadActionLogResponse], error) {
	msg := req.Msg
	if !validIdentifier(msg.GetRunId()) || msg.GetJob() > 63 || msg.GetStep() > 63 {
		return nil, publicError(errInvalid)
	}
	var r runRecord
	if err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		r, err = readRunRecord(ctx, tx, msg.GetRunId(), false)
		return err
	}); err != nil {
		return nil, publicError(err)
	}
	log, err := p.readActionLog(ctx, r, msg.GetJob(), msg.GetStep(), msg.GetOffset(), logPiece)
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(log), nil
}

func (p *Part) readActionLog(ctx context.Context, r runRecord, job, step uint32, offset uint64, length int) (*lgtmv1.ReadActionLogResponse, error) {
	result, err := p.call(ctx, r.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
		CheckoutPath: r.checkoutPath,
		Kind: &linkv1.MachineCall_ReadActionLog{ReadActionLog: &linkv1.ReadActionLog{
			RunId: r.id, Job: job, Step: step, Offset: offset, Length: uint64(length),
		}},
	}, Download: length})
	if errors.Is(err, errNoAction) {
		return &lgtmv1.ReadActionLogResponse{Gone: true}, nil
	}
	if err != nil {
		return nil, err
	}
	data := result.Data
	if len(data) > length {
		data = data[:length]
	}
	return &lgtmv1.ReadActionLogResponse{Data: data, Size: result.Reply.GetReadActionLog().GetSize()}, nil
}

var errWatchStopping = errors.New("The server is stopping.")

// WatchActionRuns sends the newest 200 runs of a project or a repository, then each change.
func (p *Part) WatchActionRuns(ctx context.Context, req *connect.Request[lgtmv1.WatchActionRunsRequest], stream *connect.ServerStream[lgtmv1.WatchActionRunsResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	pl := place{projectID: req.Msg.GetProjectId(), repositoryID: req.Msg.GetRepositoryId()}
	if !pl.valid() {
		return publicError(errInvalid)
	}
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if p.shutdown != nil {
		if p.shutdown.Err() != nil {
			return watchError(errWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(p.shutdown, func() { cancel(errWatchStopping) })
		defer stop()
	}
	if p.follower == nil || p.sessions == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	source := watch.Source[*lgtmv1.ActionRun]{
		Topic: topic,
		Scope: pl.scope(),
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := p.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.ActionRun, error) {
			if err := placeExists(ctx, tx, pl); err != nil {
				return nil, err
			}
			return readRuns(ctx, tx, runFilter{place: pl, limit: keptRuns})
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*lgtmv1.ActionRun, bool, error) {
			runs, err := readRuns(ctx, tx, runFilter{runID: id})
			if err != nil || len(runs) == 0 {
				return nil, false, err
			}
			return runs[0], true, nil
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, p.store, p.follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.ActionRun]) error {
		response := &lgtmv1.WatchActionRunsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchActionRunsResponse_All{All: &lgtmv1.ActionRunList{Runs: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchActionRunsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchActionRunsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		err := transport.Send(ctx, func() error { return stream.Send(response) })
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return watchError(err, sentSnapshot)
}

// placeExists refuses a project or a repository that does not exist.
func placeExists(ctx context.Context, q querier, pl place) error {
	var exists bool
	sql, id := `SELECT EXISTS (SELECT FROM projects WHERE id = $1 AND NOT deleted)`, pl.projectID
	if pl.projectID == "" {
		sql, id = `SELECT EXISTS (SELECT FROM repositories WHERE id = $1)`, pl.repositoryID
	}
	if err := q.QueryRow(ctx, sql, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errNoPlace
	}
	return nil
}

func watchError(err error, sentSnapshot bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		if !sentSnapshot {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
		}
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errWatchStopping):
		return connect.NewError(connect.CodeUnavailable, errWatchStopping)
	}
	return publicError(err)
}
