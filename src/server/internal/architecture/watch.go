package architecture

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// probeState remembers the last comparison of a repository's graph with its checkout.
type probeState struct {
	at      time.Time
	running bool
}

// watched is one repository that at least one page watches.
type watched struct {
	watchers int
	// machineID is the runner of the newest graph, and online is what sweepOnline last saw of it.
	machineID string
	online    bool
	// turned says that sweepOnline still has to tell the pages, although it may see no difference: a page
	// saw the runner otherwise in between, or the last attempt failed.
	turned bool
}

// loadState reads what the page needs of one repository. It makes no machine call.
func (s *Service) loadState(ctx context.Context, q *store.ReadTx, repositoryID string) (*lgtmv1.ArchitectureState, graphRow, error) {
	state := &lgtmv1.ArchitectureState{RepositoryId: repositoryID}
	graphs, err := listGraphs(ctx, q, repositoryID, keptHistory+1)
	if err != nil {
		return nil, graphRow{}, err
	}
	var newest graphRow
	for index, row := range graphs {
		info := &lgtmv1.ArchitectureGraphInfo{}
		if err := proto.Unmarshal(row.info, info); err != nil {
			return nil, graphRow{}, errRead
		}
		if index == 0 {
			newest, state.Graph = row, info
		} else {
			state.History = append(state.History, info)
		}
	}
	job, has, err := latestJob(ctx, q, repositoryID)
	if err != nil {
		return nil, graphRow{}, err
	}
	if running, isRunning, err := runningJob(ctx, q, repositoryID); err != nil {
		return nil, graphRow{}, err
	} else if isRunning {
		job, has = running, true
	}
	if has {
		state.Job = jobView(job)
	}
	repo, err := readRepo(ctx, q, repositoryID)
	if err != nil {
		return nil, graphRow{}, err
	}
	if chats := s.chats(); chats != nil && repo.chatID != "" {
		ended, _, err := chats.Ended(ctx, q, repo.chatID)
		if err != nil {
			return nil, graphRow{}, err
		}
		if !ended {
			state.ChatId, state.AgentId = repo.chatID, repo.agentID
		}
	}
	state.MapForAgents = repo.mapForAgents
	state.CorrectionsVersion = repo.correctionsVersion
	// The blueprint is kept apart from the graphs above, and the page shows it beside them.
	if blueprint, versions, has, err := newestBlueprint(ctx, q, repositoryID); err != nil {
		return nil, graphRow{}, err
	} else if has {
		if state.Blueprint, err = s.blueprintView(ctx, q, blueprint, versions); err != nil {
			return nil, graphRow{}, err
		}
	}
	if state.Answers, err = listAnswers(ctx, q, repositoryID); err != nil {
		return nil, graphRow{}, err
	}
	if state.Graph != nil {
		fresh := &lgtmv1.ArchitectureFreshness{}
		if len(repo.freshness) > 0 && repo.freshnessGraphID == newest.id {
			if err := proto.Unmarshal(repo.freshness, fresh); err != nil {
				fresh = &lgtmv1.ArchitectureFreshness{}
			}
		}
		// Whether the runner is online is known now. The rest is the runner's last answer.
		fresh.RunnerOnline = s.online(newest.machineID)
		if !fresh.RunnerOnline {
			fresh.Checked = false
		}
		state.Freshness = fresh
	}
	return state, newest, nil
}

// WatchArchitecture sends the state of one repository's Architecture, and again when it changes.
// It starts no analysis. For a repository without a graph it makes no machine call. For one with a
// graph it may ask the runner once, beside the stream, whether the checkout still matches.
func (s *Service) WatchArchitecture(ctx context.Context, req *connect.Request[lgtmv1.WatchArchitectureRequest], stream *connect.ServerStream[lgtmv1.WatchArchitectureResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	repositoryID := req.Msg.GetRepositoryId()
	if !validIdentifier(repositoryID) {
		return publicError(errInvalid)
	}
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if s.shutdown.Err() != nil {
		return watchError(errWatchStopping, false)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(s.shutdown, func() { cancel(errWatchStopping) })
	defer stop()
	if s.follower == nil || s.sessions == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	s.watchBegin(repositoryID)
	defer s.watchEnd(repositoryID)

	load := func(ctx context.Context, tx *store.ReadTx) (*lgtmv1.ArchitectureState, error) {
		state, newest, err := s.loadState(ctx, tx, repositoryID)
		if err != nil {
			return nil, err
		}
		s.watchNote(repositoryID, newest.machineID, state.GetFreshness().GetRunnerOnline())
		return state, nil
	}
	source := watch.Source[*lgtmv1.ArchitectureState]{
		Topic: topic,
		Scope: repositoryID,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.ArchitectureState, error) {
			exists, err := repositoryExists(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, errNoRepository
			}
			state, err := load(ctx, tx)
			if err != nil {
				return nil, err
			}
			// A page that opens may learn whether its graph is stale. A repository without a graph
			// is left alone, and so is one whose job runs, because the job ends with a fresh graph.
			if state.GetGraph() != nil && state.GetJob().GetState() != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING {
				s.probeSoon(repositoryID)
			}
			return []*lgtmv1.ArchitectureState{state}, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*lgtmv1.ArchitectureState, bool, error) {
			if id != repositoryID {
				return nil, false, nil
			}
			state, err := load(ctx, tx)
			return state, err == nil, err
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.ArchitectureState]) error {
		response := &lgtmv1.WatchArchitectureResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchArchitectureResponse_All{All: &lgtmv1.ArchitectureStateList{States: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchArchitectureResponse_Saved{Saved: *message.Saved}
		case message.RemovedKey != "":
			response.Change = &lgtmv1.WatchArchitectureResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		err := transport.Send(ctx, func() error { return stream.Send(response) })
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return watchError(err, sentSnapshot)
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
	case errors.Is(err, errNoRepository):
		return connect.NewError(connect.CodeNotFound, errNoRepository)
	case errors.Is(err, errRead):
		return connect.NewError(connect.CodeInternal, errRead)
	default:
		return publicerr.OrUnreachable(err)
	}
}

func (s *Service) watchBegin(repositoryID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.watching[repositoryID]
	if entry == nil {
		entry = &watched{}
		s.watching[repositoryID] = entry
	}
	entry.watchers++
}

func (s *Service) watchEnd(repositoryID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.watching[repositoryID]; entry != nil {
		if entry.watchers--; entry.watchers <= 0 {
			delete(s.watching, repositoryID)
		}
	}
}

// watchNote records what a page of a repository just heard about the runner of its graph. A page that
// loads for another reason can see a turn of the runner first. It leaves the turn to sweepOnline, which
// also tells the other pages and asks a runner that came back.
func (s *Service) watchNote(repositoryID, machineID string, online bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.watching[repositoryID]; entry != nil {
		if entry.machineID != machineID {
			entry.machineID, entry.online, entry.turned = machineID, online, false
		} else if entry.online != online {
			entry.turned = true
		}
	}
}

// sweepOnline tells the pages when the runner of a watched graph came online or went offline. A
// runner that comes back is asked once whether the checkout still matches. A repository that no
// page watches, or that has no graph, is left alone.
func (s *Service) sweepOnline(ctx context.Context) {
	hub := s.hub()
	if hub == nil {
		return
	}
	type turn struct {
		repositoryID string
		entry        *watched
		online       bool
	}
	var turns []turn
	s.mu.Lock()
	for repositoryID, entry := range s.watching {
		if entry.machineID == "" {
			continue
		}
		if online := hub.Online(entry.machineID); online != entry.online || entry.turned {
			entry.online, entry.turned = online, false
			turns = append(turns, turn{repositoryID, entry, online})
		}
	}
	s.mu.Unlock()
	for _, turned := range turns {
		err := s.store.Write(ctx, func(_ context.Context, tx *store.Tx) error { return changed(tx, turned.repositoryID) })
		if err != nil {
			s.mu.Lock()
			turned.entry.turned = true
			s.mu.Unlock()
		} else if turned.online {
			s.probeSoon(turned.repositoryID)
		}
	}
}

// noteProbe says that the graph of a repository was compared with its checkout just now.
func (s *Service) noteProbe(repositoryID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.probes[repositoryID]
	if state == nil {
		state = &probeState{}
		s.probes[repositoryID] = state
	}
	state.at = time.Now()
}

// probeSoon compares the newest graph of a repository with its checkout, beside the caller. A
// comparison that is younger than the limit, or still in progress, is not repeated.
func (s *Service) probeSoon(repositoryID string) {
	s.mu.Lock()
	state := s.probes[repositoryID]
	if state == nil {
		state = &probeState{}
		s.probes[repositoryID] = state
	}
	if s.stopped || state.running || (!state.at.IsZero() && time.Since(state.at) < s.limits.ProbeTTL) {
		s.mu.Unlock()
		return
	}
	state.running, state.at = true, time.Now()
	s.working.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.working.Done()
		defer func() {
			s.mu.Lock()
			state.running = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(s.shutdown, s.limits.CallTimeout+10*time.Second)
		defer cancel()
		if err := s.compare(ctx, repositoryID); err != nil && ctx.Err() == nil {
			s.log.DebugContext(ctx, "The Architecture graph could not be compared with its checkout.", "error", err)
		}
	}()
}

// compare asks the runner of the newest graph for the measure of the checkout, which reads no file
// content, and stores whether the graph still matches. It records a change only when the answer
// differs from the last one.
func (s *Service) compare(ctx context.Context, repositoryID string) error {
	var newest graphRow
	var has, running bool
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if newest, has, err = newestGraph(ctx, tx, repositoryID); err != nil {
			return err
		}
		_, running, err = runningJob(ctx, tx, repositoryID)
		return err
	})
	if err != nil || !has || running || !s.online(newest.machineID) {
		return err
	}
	reply, err := s.probe(ctx, newest.machineID, newest.checkoutPath, newest.fingerprint, newest.revision)
	if err != nil {
		return err
	}
	fresh := &lgtmv1.ArchitectureFreshness{
		Checked: true, CheckedAt: timestamppb.New(s.now()), Revision: clip(reply.GetRevision(), 64), RunnerOnline: true,
	}
	// The fingerprint covers the tracked content, so it also sees uncommitted changes. A runner
	// that sends none is compared by its commit.
	if reply.GetFingerprint() != "" && newest.fingerprint != "" {
		fresh.Stale = reply.GetFingerprint() != newest.fingerprint
	} else {
		fresh.Stale = reply.GetRevision() != newest.revision
	}
	// A runner that no longer holds the files of the graph cannot count what differs. It still says that the checkout
	// differs, and the page then names no count.
	if fresh.Stale && reply.GetCompared() {
		fresh.Compared = true
		fresh.ChangedFiles = reply.GetChangedFiles()
		for _, path := range reply.GetChangedPaths() {
			if len(fresh.Paths) == 20 {
				break
			}
			if path = cleanSentence(path, 1024); path != "" {
				fresh.Paths = append(fresh.Paths, path)
			}
		}
	}
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		repo, err := lockRepo(ctx, tx, repositoryID)
		if err != nil {
			return err
		}
		current, has, err := newestGraph(ctx, tx, repositoryID)
		if err != nil || !has || current.id != newest.id {
			return err
		}
		if err := saveFreshness(ctx, tx, repositoryID, newest.id, fresh); err != nil {
			return err
		}
		before := &lgtmv1.ArchitectureFreshness{}
		if repo.freshnessGraphID == newest.id && len(repo.freshness) > 0 {
			_ = proto.Unmarshal(repo.freshness, before)
		} else {
			before = nil
		}
		if before != nil {
			after := proto.Clone(fresh).(*lgtmv1.ArchitectureFreshness)
			before.CheckedAt, after.CheckedAt = nil, nil
			if proto.Equal(before, after) {
				return nil
			}
		}
		return changed(tx, repositoryID)
	})
}
