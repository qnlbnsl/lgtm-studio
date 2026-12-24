// Package testruns runs the tests of a repository on the machines that have the role "Tests".
//
// An agent calls run_tests, and its runner adds a packed source of the agent's folder. The server
// keeps the source in PostgreSQL, makes a run with one leg for each suite and operating system of
// the approved test definition, and gives each leg to a fitting agent supervisor: first a list job, then
// one part with every listed item. Runners report their results, and when every leg has ended the
// run's outcome reaches the agent as a message. The owner approves test definitions, sets budgets
// and sees the runs and the bell's entries through TestService. Stage 2, part 11, sprint 1.
//
// A hook of the link runs in the write of one machine and never locks another machine. So a job
// reaches its agent supervisor, and a notice its agent, through the part's loop, which takes one machine's
// lock in each write.
package testruns

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Commands is the part of the link that the runs use: the presence of machines and the queue of
// their commands. The caller of EnqueueCommand holds the machine's lock.
type Commands interface {
	Presence(ctx context.Context, q machines.Querier, ids []string) (map[string]machines.Presence, error)
	EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) (string, error)
}

// NoticeFunc sends LGTM Studio's message to an agent, in a write that holds the lock of the agent's
// machine. The Agents part delivers it when the agent can receive it.
type NoticeFunc func(ctx context.Context, tx *store.Tx, machineID, agentID, text string) error

// Limits holds the times of the part. A test sets them short; zero takes the product's value.
type Limits struct {
	// Tick is how often the loop sends queued jobs, stop commands and notices. One second.
	Tick time.Duration
	// OnlineWait bounds each continuous wait for connectivity or memory. Default 15 minutes.
	OnlineWait time.Duration
	// Sweep is how often the loop removes unused sources. One hour.
	Sweep time.Duration
	// SourceIdle is how long a source that no open run uses stays. 48 hours.
	SourceIdle time.Duration
	// SourceTotal is the most bytes of sources before the oldest unused ones go. 8 GiB.
	SourceTotal int64
	// UploadIdle is how long the chunks of an upload that did not end stay. One hour.
	UploadIdle time.Duration
}

func (l Limits) withDefaults() Limits {
	if l.Tick <= 0 {
		l.Tick = time.Second
	}
	if l.OnlineWait <= 0 {
		l.OnlineWait = 15 * time.Minute
	}
	if l.Sweep <= 0 {
		l.Sweep = time.Hour
	}
	if l.SourceIdle <= 0 {
		l.SourceIdle = 48 * time.Hour
	}
	if l.SourceTotal <= 0 {
		l.SourceTotal = 8 << 30
	}
	if l.UploadIdle <= 0 {
		l.UploadIdle = time.Hour
	}
	return l
}

// Options holds the collaborators of the part.
type Options struct {
	Store    *store.Store
	Sessions *auth.Sessions
	Registry *machines.Registry
	Commands Commands
	Follower *store.Follower
	// Workflows holds the limits of the workflow runs. Without it no run has a limit.
	Workflows *workflow.Service
	// Shutdown ends every watch with `unavailable` when it ends. Nil never ends.
	Shutdown context.Context
	Limits   Limits
}

// Part keeps test definitions, budgets, sources and runs. It answers TestService, the calls of
// test sources beside the stream, the reports of runners, and the tools run_tests and
// read_test_run.
type Part struct {
	// StartTestRun and GetTestTrend belong to sprint 2 and answer `unimplemented` until it lands.
	lgtmv1connect.UnimplementedTestServiceHandler

	store    *store.Store
	sessions *auth.Sessions
	registry *machines.Registry
	commands Commands
	follower *store.Follower
	// workflows is nil in an installation without workflow runs.
	workflows *workflow.Service
	shutdown  context.Context
	limits    Limits
	notice    NoticeFunc
	wake      chan struct{}
}

var (
	_ lgtmv1connect.TestServiceHandler = (*Part)(nil)
	_ link.TestSources                 = (*Part)(nil)
)

// New returns the part.
func New(options Options) *Part {
	return &Part{
		store: options.Store, sessions: options.Sessions, registry: options.Registry, commands: options.Commands,
		follower: options.Follower, workflows: options.Workflows, shutdown: options.Shutdown, limits: options.Limits.withDefaults(),
		wake: make(chan struct{}, 1),
	}
}

// SetNotice installs the Agents part's delivery of a message to an agent. Without it, a run's end
// reaches no agent. It is set before the server serves.
func (p *Part) SetNotice(notice NoticeFunc) { p.notice = notice }

// Register installs the part's routes in the link: the calls of test sources, the settlements of
// the test commands, and the reports of runners.
func (p *Part) Register(state *link.State) error {
	return state.RegisterPart(link.PartHooks{
		TestSources: p,
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandListTests:      p.jobSettled,
			link.CommandRunTestPart:    p.jobSettled,
			link.CommandStopTestJob:    ignoreSettlement,
			link.CommandPackTestSource: ignoreSettlement,
		},
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportTestsListed:      p.testsListed,
			link.ReportTestResults:      p.testResults,
			link.ReportTestPartEnded:    p.testPartEnded,
			link.ReportTestSourcePacked: p.testSourcePacked,
		},
		MachineRemoved: p.machineRemoved,
	})
}

func ignoreSettlement(context.Context, *store.Tx, link.Settlement) error { return nil }

// kick wakes the loop. A write that queued a job or ended a run calls it; the loop's next pass reads
// the committed state, and its tick catches a kick that came before the commit.
func (p *Part) kick() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Refusal is a broken rule of a tool call, which the agent reads in the reply.
type Refusal struct {
	Kind     linkv1.ToolRefusalKind
	Sentence string
}

func (r *Refusal) Error() string { return r.Sentence }

func refuse(kind linkv1.ToolRefusalKind, sentence string) error {
	return &Refusal{Kind: kind, Sentence: sentence}
}

// The fixed sentences of the public refusals.
var (
	errNoRepository   = store.NewDomainError("The repository does not exist.")
	errNoRun          = store.NewDomainError("The test run does not exist.")
	errNoProposal     = store.NewDomainError("The proposal does not exist.")
	errProposalError  = store.NewDomainError("A proposal with an error can only be rejected.")
	errProposalClosed = store.NewDomainError("The proposal was already decided.")
	errInvalidID      = errors.New("The identifier is invalid.")
	errInvalidBudget  = errors.New("A test budget is 1 to 3,600 seconds, a suite budget 1 to 86,400 seconds, with at most 200 exceptions.")
	errInvalidSuite   = errors.New("The suite key is invalid.")
	errInvalidPage    = errors.New("The page token is invalid.")
	errInternal       = errors.New("The server could not complete the request.")
)

// publicError maps a failure to a code and a fixed sentence.
func publicError(err error) error {
	var connectErr *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &connectErr):
		return connectErr
	case errors.Is(err, errNoRepository), errors.Is(err, errNoRun), errors.Is(err, errNoProposal):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errProposalError), errors.Is(err, errProposalClosed):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return connect.NewError(connect.CodeInternal, errInternal)
}
