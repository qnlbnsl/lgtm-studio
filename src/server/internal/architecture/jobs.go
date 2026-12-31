package architecture

import (
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The sentences that a job shows while it runs.
const (
	activityAsking    = "Asking the runner to scan the checkout."
	activityWaiting   = "Waiting for the runner to answer."
	activityReceiving = "Receiving the scan from the runner."
	activityPreparing = "Preparing the scan for the agent."
	activityPlanning  = "The agent reads the scan and chooses the boundaries."
	activityNudged    = "The agent was reminded to submit its boundaries."
	activityBuilding  = "Checking the boundaries and saving the graph."
	activityRescan    = "The checkout changed since the kept scan, so it is scanned again."
	activityCancelled = "The person cancelled the analysis."
)

// folderOf reads the saved folder that a request names. Architecture scans a saved folder of the
// repository and never the worktree of an agent.
func folderOf(ref *lgtmv1.CheckoutRef) (string, error) {
	place, ok := ref.GetPlace().(*lgtmv1.CheckoutRef_FolderId)
	if !ok {
		return "", refuse(connect.CodeInvalidArgument, "Architecture analyses a saved folder of the repository. Choose one.")
	}
	if !validIdentifier(place.FolderId) {
		return "", errInvalid
	}
	return place.FolderId, nil
}

// Architecture uses the global chat runtime on the checkout runner.
func supportedHarness(harness string) bool {
	return harness == "claude" || harness == "codex"
}

// validChoice checks the four fields of an account choice.
func validChoice(fields ...string) bool {
	for _, field := range fields {
		if len(field) > maxChoiceBytes || !validText(field) {
			return false
		}
	}
	return true
}

// estimate turns the measure of a checkout into the ranges that the page shows before a start.
//
// The numbers are a documented rule of thumb, decided on 2026-12-15, and not a measurement. A
// scan reads between about 400 and 3,000 files in a second, and a cached file costs nothing. The
// agent reads an overview of the scan and then explores within a budget, so its time grows with
// the number of files, with an upper bound, because the agent stops exploring at its budget. The
// descriptions have a bound too since 2026-12-26: a map asks for at most a few hundred, and
// several agents write them side by side. Only time is estimated, never tokens.
func estimate(reply *linkv1.ArchitectureProbeReply) *lgtmv1.ArchitectureEstimate {
	files, cached := uint64(reply.GetFiles()), uint64(reply.GetFilesCached())
	toRead := files - min(cached, files)
	low := 1 + toRead/3000
	high := 3 + toRead/400 + reply.GetBytes()/(40<<20)
	const longestScan = 900
	return &lgtmv1.ArchitectureEstimate{
		Files: reply.GetFiles(), Bytes: reply.GetBytes(), Revision: reply.GetRevision(), Dirty: reply.GetDirty(),
		ScanSecondsLow: uint32(min(low, longestScan)), ScanSecondsHigh: uint32(min(max(high, low), longestScan)),
		AgentMinutesLow:  uint32(min(5+files/1000, 15)),
		AgentMinutesHigh: uint32(min(15+files/200, 60)),
		FilesCached:      reply.GetFilesCached(),
	}
}

// callRefusal is the public error of a call that a runner refused or did not answer.
func callRefusal(err error) error {
	var failure *callFailure
	switch {
	case errors.Is(err, errNoAnswer):
		return errRunnerOffline
	case errors.As(err, &failure):
		switch failure.kind {
		case linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED:
			return refuse(connect.CodeFailedPrecondition, "The runner is too old to analyse a checkout for Architecture. Update the runner.")
		case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
			return refuse(connect.CodeNotFound, "The runner no longer holds the checkout.")
		case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
			return refuse(connect.CodeUnavailable, "The runner is busy. Try again in a moment.")
		}
		return refuse(connect.CodeUnavailable, "The runner could not measure the checkout.")
	}
	return refuse(connect.CodeUnavailable, "The runner answered with something that this server does not know.")
}

// EstimateArchitectureAnalysis measures one checkout with one probe, which reads no file content.
func (s *Service) EstimateArchitectureAnalysis(ctx context.Context, req *connect.Request[lgtmv1.EstimateArchitectureAnalysisRequest]) (*connect.Response[lgtmv1.EstimateArchitectureAnalysisResponse], error) {
	repositoryID := req.Msg.GetRepositoryId()
	if !validIdentifier(repositoryID) {
		return nil, publicError(errInvalid)
	}
	folderID, err := folderOf(req.Msg.GetCheckout())
	if err != nil {
		return nil, publicError(err)
	}
	var place folder
	var newest graphRow
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		exists, err := repositoryExists(ctx, tx, repositoryID)
		if err != nil {
			return err
		}
		if !exists {
			return errNoRepository
		}
		if place, err = readFolder(ctx, tx, repositoryID, folderID); err != nil {
			return err
		}
		newest, _, err = newestGraph(ctx, tx, repositoryID)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	if !s.online(place.machineID) {
		return nil, publicError(errRunnerOffline)
	}
	fingerprint, revision := "", ""
	if newest.machineID == place.machineID && newest.folderID == place.id {
		fingerprint, revision = newest.fingerprint, newest.revision
	}
	reply, err := s.probe(ctx, place.machineID, place.path, fingerprint, revision)
	if err != nil {
		if ctx.Err() != nil {
			return nil, publicError(ctx.Err())
		}
		return nil, publicError(callRefusal(err))
	}
	return connect.NewResponse(&lgtmv1.EstimateArchitectureAnalysisResponse{Estimate: estimate(reply)}), nil
}

// StartArchitectureAnalysis starts the one job of a repository. While a job runs, it returns that
// job and starts nothing. The database allows one running job for each repository.
func (s *Service) StartArchitectureAnalysis(ctx context.Context, req *connect.Request[lgtmv1.StartArchitectureAnalysisRequest]) (*connect.Response[lgtmv1.StartArchitectureAnalysisResponse], error) {
	msg := req.Msg
	repositoryID := msg.GetRepositoryId()
	if !validIdentifier(repositoryID) || !validChoice(msg.GetHarness(), msg.GetSignInId(), msg.GetModelId(), msg.GetEffortId()) {
		return nil, publicError(errInvalid)
	}
	folderID, err := folderOf(msg.GetCheckout())
	if err != nil {
		return nil, publicError(err)
	}
	if msg.GetUseAgent() && (!supportedHarness(msg.GetHarness()) || msg.GetSignInId() == "") {
		return nil, publicError(errChoice)
	}
	reply, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceStartArchitectureAnalysisProcedure, msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			exists, err := repositoryExists(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, errNoRepository
			}
			// A retry can end the wait of an import, and the lead of that import then hears about its map.
			repo, err := lockMachinesAndRepo(ctx, tx, repositoryID, func() ([]string, error) {
				if !msg.GetRetry() || s.importModels == nil {
					return nil, nil
				}
				return waitingImportMachines(ctx, tx, repositoryID)
			})
			if err != nil {
				return nil, err
			}
			if running, ok, err := runningJob(ctx, tx, repositoryID); err != nil {
				return nil, err
			} else if ok {
				return proto.Marshal(&lgtmv1.StartArchitectureAnalysisResponse{
					Job: &lgtmv1.ArchitectureJob{Id: running.id}, AlreadyRunning: true,
				})
			}
			if msg.GetUseAgent() {
				if err := s.checkAvailable(ctx, tx, repo); err != nil {
					return nil, err
				}
			}
			place, err := readFolder(ctx, tx, repositoryID, folderID)
			if err != nil {
				return nil, err
			}
			if !s.online(place.machineID) {
				return nil, errRunnerOffline
			}
			newest, hasGraph, err := newestGraph(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			var source retrySource
			if msg.GetRetry() {
				if !msg.GetUseAgent() {
					return nil, errInvalid
				}
				if source, err = findRetry(ctx, tx, repositoryID, place.id, newest, hasGraph); err != nil {
					return nil, err
				}
			}
			id, err := store.NewID()
			if err != nil {
				return nil, err
			}
			now := s.now()
			lease := now.Add(s.limits.Lease)
			job := jobRow{
				id: id, repositoryID: repositoryID,
				state:    lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING,
				stage:    lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_SCANNING,
				folderID: place.id, machineID: place.machineID, machineName: place.machineName, checkoutPath: place.path,
				useAgent: msg.GetUseAgent(), activity: activityAsking, startedAt: now, updatedAt: now,
				owner: s.instance, leaseUntil: &lease,
			}
			if job.useAgent {
				job.harness, job.signInID, job.modelID, job.effortID = msg.GetHarness(), msg.GetSignInId(), msg.GetModelId(), msg.GetEffortId()
			}
			// A refresh keeps the boundaries of the newest graph. Without a graph there is nothing
			// to keep, and the job is a first analysis.
			if msg.GetRefresh() && hasGraph {
				job.refresh, job.baseGraphID = true, newest.id
			}
			var project string
			if msg.GetRetry() {
				source.apply(&job)
				if project, err = s.retryForImport(ctx, tx, &job); err != nil {
					return nil, err
				}
			}
			if err := s.queueJob(ctx, tx, job, source); err != nil {
				return nil, err
			}
			// The import that waits for this retry owns it, so an end of the import stops it.
			if err := ownJob(ctx, tx, id, project); err != nil {
				return nil, err
			}
			return proto.Marshal(&lgtmv1.StartArchitectureAnalysisResponse{Job: &lgtmv1.ArchitectureJob{Id: id}})
		})
	if err != nil {
		return nil, publicError(err)
	}
	var response lgtmv1.StartArchitectureAnalysisResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, publicError(errInvalid)
	}
	job, err := s.loadJob(ctx, response.GetJob().GetId())
	if err != nil {
		return nil, publicError(err)
	}
	response.Job = jobView(job)
	return connect.NewResponse(&response), nil
}

// loadJob reads one job in a read of its own.
func (s *Service) loadJob(ctx context.Context, id string) (jobRow, error) {
	var job jobRow
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		job, err = readJob(ctx, tx, id, false)
		return err
	})
	return job, err
}

// CancelArchitectureAnalysis stops a running job in whatever step it is. The saved graph stays as
// it was. A job that already ended is returned as it is.
func (s *Service) CancelArchitectureAnalysis(ctx context.Context, req *connect.Request[lgtmv1.CancelArchitectureAnalysisRequest]) (*connect.Response[lgtmv1.CancelArchitectureAnalysisResponse], error) {
	id := req.Msg.GetJobId()
	if !validOwnID(id) {
		return nil, publicError(errInvalid)
	}
	_, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceCancelArchitectureAnalysisProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			return []byte{}, s.cancelJob(ctx, tx, id)
		})
	if err != nil {
		return nil, publicError(err)
	}
	job, err := s.loadJob(ctx, id)
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.CancelArchitectureAnalysisResponse{Job: jobView(job)}), nil
}

// closeJob prepares a job that ends in this write: it drops the scan and the plan that the job
// held, stops the agents that still describe a share, ends the claim of its driver and reads the
// cost of its agents so far. The caller holds the repository's lock, and the machines of the agents
// when the job describes, and saves the job.
func (s *Service) closeJob(ctx context.Context, tx *store.Tx, job *jobRow, repo repoRow) error {
	query := `UPDATE architecture_jobs SET scan = NULL, plan = NULL WHERE id = $1`
	if job.keepScan {
		query = `UPDATE architecture_jobs SET plan = NULL WHERE id = $1`
	}
	if _, err := tx.Exec(ctx, query, job.id); err != nil {
		return err
	}
	job.leaseUntil = nil
	if err := s.stopShares(ctx, tx, job.id); err != nil {
		return err
	}
	if err := s.readCost(ctx, tx, job, repo); err != nil {
		return err
	}
	if job.turnsEnded > 0 {
		job.costOpen = false
	}
	return nil
}

// readCost copies the tokens and the estimated price of the dedicated agent since the job started,
// and of every agent that described a share, from the usage tables to the job. A job whose agent
// never started has no cost.
func (s *Service) readCost(ctx context.Context, q querier, job *jobRow, repo repoRow) error {
	if !job.costOpen {
		return nil
	}
	agents := []string{repo.agentID}
	shares, err := listShares(ctx, q, job.id)
	if err != nil {
		return err
	}
	for _, share := range shares {
		agents = append(append(agents, share.agentID), share.earlier...)
	}
	// An agent stands on every batch that it described.
	slices.Sort(agents)
	agents = slices.Compact(agents)
	known := false
	var tokens, micros int64
	priced := true
	for _, agent := range agents {
		if agent == "" {
			continue
		}
		known = true
		used, cost, all, err := usageSince(ctx, q, agent, job.startedAt)
		if err != nil {
			return err
		}
		tokens, micros, priced = tokens+used, micros+cost, priced && (all || used == 0)
	}
	if known {
		job.tokens, job.costMicros, job.priced = tokens, micros, priced && tokens > 0
	}
	return nil
}

// release asks the runner to stop the scan of a job that ended early and to drop its result. It
// runs beside the caller, because the runner may take long to answer or be gone.
func (s *Service) release(job jobRow) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.working.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.working.Done()
		ctx, cancel := context.WithTimeout(s.shutdown, 10*time.Second)
		defer cancel()
		s.scanCancel(ctx, job)
	}()
}

// checkAvailable prevents switching the tool context of a turn that still has work to do.
func (s *Service) checkAvailable(ctx context.Context, q machines.Querier, repo repoRow) error {
	if chats := s.chats(); chats != nil && repo.chatID != "" {
		busy, err := chats.Busy(ctx, q, repo.chatID)
		if err != nil {
			return err
		}
		if busy {
			return errAnswering
		}
	}
	return nil
}

// interruptPlanning detaches the stopped conversation in the same write that
// ends planning. Keep its agent ID for the final usage event.
func (s *Service) interruptPlanning(ctx context.Context, tx *store.Tx, repo repoRow) error {
	if repo.chatID == "" {
		return nil
	}
	if chats := s.chats(); chats != nil {
		if err := chats.Interrupt(ctx, tx, repo.chatID); err != nil && !errors.Is(err, ErrNoConversation) {
			return err
		}
	}
	_, err := tx.Exec(ctx, "UPDATE architecture_repositories SET chat_id = '', discard_plans = true WHERE repository_id = $1", repo.repositoryID)
	return err
}

func (s *Service) queueJob(ctx context.Context, tx *store.Tx, job jobRow, source retrySource) error {
	repositoryID, id := job.repositoryID, job.id
	// A later end of a turn belongs to the new job, so the books of earlier jobs close.
	if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET cost_open = false WHERE repository_id = $1 AND cost_open`, repositoryID); err != nil {
		return err
	}
	if err := insertJob(ctx, tx, job); err != nil {
		return err
	}
	// A retry takes the scan that an ended job kept. The source of a new analysis is empty.
	if err := source.moveScan(ctx, tx, job.id); err != nil {
		return err
	}
	// A new job scans or plans anew, so the scans that ended jobs kept for a retry go.
	if _, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET scan = NULL WHERE repository_id = $1 AND id <> $2 AND state <> 1 AND scan IS NOT NULL`,
		repositoryID, job.id); err != nil {
		return err
	}
	if err := pruneJobs(ctx, tx, repositoryID); err != nil {
		return err
	}
	if err := changed(tx, repositoryID); err != nil {
		return err
	}
	tx.AfterCommit(func() { s.drive(id) })
	return nil
}

func (s *Service) cancelJob(ctx context.Context, tx *store.Tx, id string) error {
	peek, err := readJob(ctx, tx, id, false)
	if err != nil {
		return err
	}
	repo, err := s.lockForAgent(ctx, tx, peek.repositoryID)
	if err != nil {
		return err
	}
	job, err := readJob(ctx, tx, id, true)
	if err != nil {
		return err
	}
	if !job.running() {
		return nil
	}
	if job.planningStartedAt != nil {
		if err := s.interruptPlanning(ctx, tx, repo); err != nil {
			return err
		}
	}
	now := s.now()
	if job.describing() && job.graphID != "" {
		// The saved graph keeps the descriptions so far and says that it is incomplete.
		job.updatedAt = now
		if err := s.closeDescribing(ctx, tx, &job, repo, incompleteCancelled, lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED); err != nil {
			return err
		}
	} else {
		job.state = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED
		job.activity, job.finishedAt, job.updatedAt = activityCancelled, &now, now
		if err := s.closeJob(ctx, tx, &job, repo); err != nil {
			return err
		}
	}
	if err := saveJob(ctx, tx, job); err != nil {
		return err
	}
	if err := changed(tx, job.repositoryID); err != nil {
		return err
	}
	tx.AfterCommit(func() {
		s.stopDriver(id)
		// A blueprint asked the runner for no scan, so there is none to stop.
		if !job.blueprint {
			s.release(job)
		}
	})
	return nil
}
