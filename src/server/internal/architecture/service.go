package architecture

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Machines sends machine calls and knows which runners are connected. The hub of service streams
// implements it.
type Machines interface {
	Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error)
	Online(machineID string) bool
}

// Parts registers the routes of a part with Link.
type Parts interface {
	RegisterPart(link.PartHooks) error
}

// Limits holds the timing and the bounds of the part. A zero field means the production value. A
// test lowers them.
type Limits struct {
	// PollMin and PollMax bound the pause between two questions to a scanning runner (1 and 3
	// seconds).
	PollMin, PollMax time.Duration
	// Tick is how often the runner looks for running jobs that no process drives (2 seconds).
	Tick time.Duration
	// Lease is how long a process's claim on a job holds without renewal (20 seconds).
	Lease time.Duration
	// OfflineGrace is how long a job waits for a runner that does not answer (30 seconds).
	OfflineGrace time.Duration
	// PlanningLimit bounds the agent's step of a job (20 minutes).
	PlanningLimit time.Duration
	// SplitAbove is the most missing descriptions that the dedicated agent writes by itself, one
	// batch of 40. Several agents write more than that (shares.go).
	SplitAbove int
	// Quiet is how long a describing agent may call no tool before another agent gets its batch (15
	// minutes).
	Quiet time.Duration
	// StopGrace is how long a describing agent that was told to stop keeps its place (5 minutes).
	StopGrace time.Duration
	// CallTimeout bounds one machine call (25 seconds).
	CallTimeout time.Duration
	// ProbeTTL is how long a comparison of a graph with its checkout stays fresh (30 seconds).
	ProbeTTL time.Duration
	// MaxResultBytes is the largest compressed scan that the server accepts (64 MiB).
	MaxResultBytes uint64
	// MaxScanBytes is the largest scan after decompression (384 MiB).
	MaxScanBytes uint64
	// CachedGraphs is how many built graphs stay in memory (4).
	CachedGraphs int
}

func (l Limits) withDefaults() Limits {
	set := func(value *time.Duration, production time.Duration) {
		if *value <= 0 {
			*value = production
		}
	}
	set(&l.PollMin, time.Second)
	set(&l.PollMax, 3*time.Second)
	set(&l.Tick, 2*time.Second)
	set(&l.Lease, 20*time.Second)
	set(&l.OfflineGrace, 30*time.Second)
	set(&l.PlanningLimit, 20*time.Minute)
	set(&l.Quiet, 15*time.Minute)
	set(&l.StopGrace, 5*time.Minute)
	set(&l.CallTimeout, 25*time.Second)
	set(&l.ProbeTTL, 30*time.Second)
	if l.SplitAbove <= 0 {
		l.SplitAbove = describeBatch
	}
	if l.PollMax < l.PollMin {
		l.PollMax = l.PollMin
	}
	if l.MaxResultBytes == 0 {
		l.MaxResultBytes = 64 << 20
	}
	if l.MaxScanBytes == 0 {
		l.MaxScanBytes = 384 << 20
	}
	if l.CachedGraphs <= 0 {
		l.CachedGraphs = 4
	}
	return l
}

// Options are what the part needs of the server around it.
type Options struct {
	ImportModels  ImportModels
	ImportNotices ImportNotices
	// SettleDiscovery ends the waits for explorers of imports. The loop calls it with its own look at
	// the maps. It may be nil.
	SettleDiscovery func(context.Context) error
	Store           *store.Store
	Sessions        *auth.Sessions
	Follower        *store.Follower
	// Shutdown ends every watch and every driver of a job when it ends.
	Shutdown context.Context
	// Machines may be nil until SetMachines installs the hub.
	Machines Machines
	// Conversations may be nil. Every graph is then drawn from the scan alone.
	Conversations Conversations
	// Engine replaces the graph package in a test.
	Engine Engine
	Limits Limits
	Logger *slog.Logger
	// TeamWork is true when the tables of the Board part exist, so that a graph reads which task
	// of a team explains each recent change. The server sets it; a test of this part alone may not.
	TeamWork bool
}

// Service answers ArchitectureService, drives the jobs and answers the tools of the dedicated agent.
type Service struct {
	importModels  ImportModels
	importNotices ImportNotices
	settleImports func(context.Context) error
	lgtmv1connect.UnimplementedArchitectureServiceHandler
	store    *store.Store
	sessions *auth.Sessions
	follower *store.Follower
	shutdown context.Context
	engine   Engine
	limits   Limits
	log      *slog.Logger
	teamWork bool
	// instance names this server process among the processes that may drive jobs.
	instance string

	mu            sync.Mutex
	machines      Machines
	conversations Conversations
	// drivers holds the jobs that this process drives.
	drivers map[string]*driver
	// probes holds when the checkout of each repository was last compared with its graph.
	probes map[string]*probeState
	// watching holds the repositories that a page watches now.
	watching map[string]*watched
	// stopped is true once the part no longer starts drivers.
	stopped bool
	working sync.WaitGroup
	wakeRun chan struct{}

	cache graphCache
}

// New creates the Architecture part.
func New(options Options) (*Service, error) {
	instance, err := store.NewID()
	if err != nil {
		return nil, err
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	shutdown := options.Shutdown
	if shutdown == nil {
		shutdown = context.Background()
	}
	s := &Service{
		importModels: options.ImportModels, importNotices: options.ImportNotices, settleImports: options.SettleDiscovery,
		store: options.Store, sessions: options.Sessions, follower: options.Follower, shutdown: shutdown,
		engine: options.Engine.withDefaults(), limits: options.Limits.withDefaults(), log: logger, instance: instance,
		machines: options.Machines, conversations: options.Conversations, teamWork: options.TeamWork,
		drivers: make(map[string]*driver), probes: make(map[string]*probeState),
		watching: make(map[string]*watched), wakeRun: make(chan struct{}, 1),
	}
	s.cache.limit = s.limits.CachedGraphs
	return s, nil
}

// SetMachines installs the hub that reaches the runners. Call it before the server serves.
func (s *Service) SetMachines(machines Machines) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.machines = machines
}

// SetConversations installs the part that runs the dedicated conversation. Call it before the
// server serves. Without it, every graph is drawn from the scan alone and AskArchitecture is
// refused.
func (s *Service) SetConversations(conversations Conversations) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conversations = conversations
}

func (s *Service) hub() Machines {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.machines
}

func (s *Service) chats() Conversations {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conversations
}

// online reports whether a runner is connected.
func (s *Service) online(machineID string) bool {
	hub := s.hub()
	return hub != nil && machineID != "" && hub.Online(machineID)
}

// Register observes the end of each turn, so that a job hears when its agent stops without a plan
// and so that the cost of the agent reaches the job. It registers no route of its own.
func (s *Service) Register(parts Parts) error {
	return parts.RegisterPart(link.PartHooks{
		ReportObserved: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportTurnEnded:        s.TurnEnded,
			link.ReportThreadOutput:     s.ThreadOutput,
			link.ReportAgentEnded:       s.agentExited,
			link.ReportAgentStartFailed: s.agentExited,
		},
	})
}

// agentExited wakes the page in the same transaction as the terminal report.
// The next snapshot checks the committed agent state before showing the chat.
func (s *Service) agentExited(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	id := event.GetAgentEnded().GetAgentId()
	if id == "" {
		id = event.GetAgentStartFailed().GetAgentId()
	}
	repo, known, err := repoOfAgent(ctx, tx, id)
	if err != nil {
		return err
	}
	if !known {
		// The driver of the job gives the share of an agent that ended to another one.
		if share, job, describes, err := shareOfAgent(ctx, tx, id); err != nil || !describes || job.machineID != machineID {
			return err
		} else {
			tx.AfterCommit(func() { s.wake(share.jobID) })
		}
		return nil
	}
	if repo.runnerID != machineID || repo.chatID == "" {
		return nil
	}
	return changed(tx, repo.repositoryID)
}

// Run picks up the running jobs that no process drives, now and on every tick, until the context
// ends. It then waits for the drivers of this process. A job stays running in the database when
// the server stops, and the next start picks it up.
func (s *Service) Run(ctx context.Context) {
	var nextImportCheck time.Time
	ticker := time.NewTicker(s.limits.Tick)
	defer ticker.Stop()
	for {
		if err := s.adopt(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "The Architecture jobs could not be read.", "error", err)
		}
		if s.importModels != nil {
			if time.Now().After(nextImportCheck) {
				nextImportCheck = time.Now().Add(time.Minute)
				s.checkFinishedImports(ctx)
			}
			if err := s.reconcileImports(ctx); err != nil && ctx.Err() == nil {
				s.log.WarnContext(ctx, "Could not update import discovery.", "error", err)
			}
			if s.settleImports != nil {
				if err := s.settleImports(ctx); err != nil && ctx.Err() == nil {
					s.log.WarnContext(ctx, "Could not settle import discovery.", "error", err)
				}
			}
		}
		s.sweepOnline(ctx)
		select {
		case <-ctx.Done():
			s.Stop()
			return
		case <-ticker.C:
		case <-s.wakeRun:
		}
	}
}

// Stop ends every driver of this process and waits for them. The jobs stay running in the
// database.
func (s *Service) Stop() {
	s.mu.Lock()
	s.stopped = true
	for _, d := range s.drivers {
		d.cancel()
	}
	s.mu.Unlock()
	s.working.Wait()
}

// now is the time of a record.
func (s *Service) now() time.Time { return stamp(time.Now()) }

// write runs a write. A callback may return a public error, which rolls the write back and is
// returned as it is.
func (s *Service) write(ctx context.Context, apply func(context.Context, *store.Tx) error) error {
	var public *connect.Error
	err := untilMachinesStay(func() error {
		return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			err := apply(ctx, tx)
			if errors.As(err, &public) {
				return errRefused
			}
			return err
		})
	})
	if public != nil {
		return public
	}
	return err
}

// writeOnce runs a changing call once. With a request key, the store keeps the call's receipt and
// a repeated key answers the stored reply. Without one, the call runs as it is.
func (s *Service) writeOnce(ctx context.Context, header http.Header, procedure string, request proto.Message,
	apply func(context.Context, *store.Tx) ([]byte, error)) ([]byte, error) {
	var public *connect.Error
	guarded := func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		reply, err := apply(ctx, tx)
		if errors.As(err, &public) {
			return nil, errRefused
		}
		return reply, err
	}
	var reply []byte
	err := untilMachinesStay(func() (err error) {
		reply, err = s.writeKeyed(ctx, header, procedure, request, guarded)
		return err
	})
	if public != nil {
		return nil, public
	}
	return reply, err
}

func (s *Service) writeKeyed(ctx context.Context, header http.Header, procedure string, request proto.Message,
	apply func(context.Context, *store.Tx) ([]byte, error)) ([]byte, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) == 0 {
		return s.store.WriteOnce(ctx, store.Request{}, apply)
	}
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
	return s.store.WriteOnce(ctx, store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, apply)
}
