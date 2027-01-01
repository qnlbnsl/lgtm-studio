package agents

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const agentCollectionRefreshKey = "!refresh"

var agentCollectionSelect = `
SELECT a.id, a.project_id, a.machine_id, a.name, a.harness,
       -- An interactive agent shows the model and the effort that its keeper read back from the
       -- terminal, where it read one. Any other agent shows the chosen values.
       CASE WHEN a.run_mode = 2 THEN coalesce(a.observed_model_id, a.model_id) ELSE a.model_id END,
       CASE WHEN a.run_mode = 2 THEN coalesce(a.observed_effort_id, a.effort_id) ELSE a.effort_id END,
       a.permission_level, a.state, a.active_turn, a.failure_reason, a.failure_before_start,
       a.state_thread_revision, a.started_at, a.last_output_at, a.holds_folder,
       a.state NOT IN ('failed', 'stopped') AND EXISTS (
           SELECT 1 FROM agent_stop_intents AS stop
           WHERE stop.machine_id = a.machine_id AND stop.agent_id = a.id AND stop.start_id = a.start_id
             AND NOT stop.unknown_start AND stop.owner_requested_by IS NOT NULL
       ),
       a.session_id IS NULL OR a.failure_reason IS NOT DISTINCT FROM 'session_missing',
       -- An agent with a branch, a worker or the lead of a work project, runs in its own worktree,
       -- and a worker without a branch shares the worktree of a lead that has one. Any other agent
       -- shares the folder only with its group: a lead with its own workers, a worker with its lead
       -- and their workers. The lead of a project that the repository agent started is in no
       -- group of the repository agent.
       (a.role='global_chat' OR a.branch IS NOT NULL OR EXISTS (
           SELECT 1 FROM agents AS l WHERE a.role <> 'lead' AND l.id = a.started_by_agent_id AND l.branch IS NOT NULL
       ) OR EXISTS (
           SELECT 1 FROM projects AS p JOIN repository_folders AS f
               ON f.id = coalesce(a.checkout_folder_id, p.folder_id) AND f.machine_id = a.machine_id AND f.repository_id = p.repository_id
           WHERE p.id = a.project_id
             AND (f.held_by_agent_id IS NULL
                 OR f.held_by_agent_id = CASE WHEN a.role <> 'lead' THEN a.started_by_agent_id END)
             AND NOT EXISTS (
                 SELECT 1 FROM folder_holds AS h LEFT JOIN agents AS ha ON ha.id = h.agent_id
                 WHERE h.folder_id = f.id AND (h.agent_id = a.id
                     OR coalesce(CASE WHEN ha.role <> 'lead' THEN ha.started_by_agent_id END, h.agent_id)
                         <> CASE WHEN a.role <> 'lead' THEN a.started_by_agent_id ELSE a.id END)
             )
       )) AND NOT EXISTS (
           SELECT 1 FROM link_connections AS c WHERE c.machine_id = a.machine_id AND NOT c.agent_starts_received
       ) AND NOT EXISTS (
           SELECT 1 FROM agent_stop_intents AS u WHERE u.machine_id = a.machine_id AND u.unknown_start
       ) AND NOT EXISTS (
           SELECT FROM native_session_heads h JOIN native_session_backups b ON b.id=h.backup_id
           WHERE h.agent_id=a.id AND b.session_id=a.session_id AND ` + sessionrecovery.Claimed + `
       ),
       a.role, a.started_by_agent_id, a.task, a.assignment_label, a.assignment_sprint_id, a.branch, a.worktree_path, a.lost_at,
       -- The lead of a repository project is the repository agent. The agents of an archived
       -- project are never resumed.
       coalesce(pk.kind = 'repository', false), coalesce(pk.archived, false),
       -- The level that a SetLevel command waits to apply.
       a.requested_level,
       -- A lead leads its own team, and a worker belongs to the team of the lead that started it.
       -- An agent without the record of its project has no team.
       CASE WHEN pk.id IS NULL OR a.chat_id IS NOT NULL THEN NULL WHEN a.role IN ('lead', 'team_lead') THEN a.id ELSE a.started_by_agent_id END,
       a.requested_model_id, a.requested_effort_id, a.context_used_tokens, a.context_window_tokens,
       a.context_observed_at, a.sign_in_id, m.isolation, a.run_mode, a.run_mode_change, a.run_mode_change_cause, a.writer_fence, m.harnesses,
       -- The dialog at which an interactive agent waits, once it counts (issue 1931).
       CASE WHEN a.terminal_dialog_shown AND a.state NOT IN ('stopped', 'failed') THEN a.terminal_dialog_text END,
       CASE WHEN a.terminal_dialog_shown AND a.state NOT IN ('stopped', 'failed') THEN a.terminal_waiting_since END,
       a.state = 'idle' AND a.active_turn IS NULL AND EXISTS (
           SELECT FROM agent_waiting_messages w
           WHERE w.agent_id = a.id AND w.start_id = a.start_id AND w.usage_held AND NOT w.dispatched
       ), a.model_selection, coalesce(a.chat_id,''),
       EXISTS (SELECT FROM workflow_assignments w WHERE w.agent_id = a.id AND w.read_only),
       -- The last requested handoff and its state.
       coalesce(h.request_id, ''), ` + handoffState + `,
       coalesce(a.state = 'stopped' AND a.sign_in_renewal = 'stopping', false),
       ` + pausePending("a") + `,
       a.state IN ('stopped', 'failed') AND coalesce(` + heldByPause("a") + `, false),
       coalesce(a.state = 'stopped' AND a.finished_start = a.start_id, false),
       CASE WHEN pk.import_request_id IS NOT NULL AND a.role='reviewer'
         AND a.started_by_agent_id=pk.lead_agent_id AND a.assignment_sprint_id IS NOT NULL
         THEN 'reviews:' || a.project_id ELSE '' END,
       -- The development tool that the start waits for.
       CASE WHEN a.state = 'starting' THEN a.start_installing_tool END
FROM (SELECT a.* FROM agents a WHERE NOT a.chat_retired AND NOT EXISTS (
    SELECT FROM projects p WHERE p.id = a.project_id AND p.deleted
)) AS a
LEFT JOIN projects AS pk ON pk.id = a.project_id
LEFT JOIN machines AS m ON m.id = a.machine_id
LEFT JOIN agent_handoffs AS h ON h.agent_id = a.id`

const choiceCollectionSelect = `SELECT hc.id, hc.machine_id, hc.harness, hc.result, m.harnesses, m.harnesses_scanned FROM harness_choices hc JOIN machines m ON m.id = hc.machine_id WHERE hc.present`

var errAgentWatchStopping = errors.New("The server is stopping.")

// WatchAgents streams the full lead collection and its committed changes.
func (s *Service) WatchAgents(ctx context.Context, req *connect.Request[webv1.WatchAgentsRequest], stream *connect.ServerStream[webv1.WatchAgentsResponse]) error {
	source := agentCollectionSource("agents", agentCollectionSelect+" ORDER BY a.id", agentCollectionSelect+" WHERE a.id = $1", scanAgentCollectionRecord, s.loadAgentContinuation)
	// This baseline belongs to the stream. A reconnect, refresh or removal
	// cannot inherit a partial record from another client or subscription.
	var known map[string]*webv1.Agent
	return serveAgentCollection(ctx, s, source, func(message watch.Message[*webv1.Agent]) error {
		response := &webv1.WatchAgentsResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			if req.Msg.ChangesOnly {
				known = make(map[string]*webv1.Agent, len(message.Snapshot.Records))
				for i, agent := range message.Snapshot.Records {
					agent = listedAgent(agent)
					message.Snapshot.Records[i], known[agent.Id] = agent, agent
				}
			}
			response.Change = &webv1.WatchAgentsResponse_All{All: &webv1.AgentList{Agents: message.Snapshot.Records}}
		case message.Saved != nil:
			saved := *message.Saved
			if known != nil {
				full := listedAgent(saved)
				saved, response.ChangedFields = agentDelta(known[full.Id], full)
				known[full.Id] = full
			}
			response.Change = &webv1.WatchAgentsResponse_Saved{Saved: saved}
		default:
			delete(known, message.RemovedKey)
			response.Change = &webv1.WatchAgentsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return stream.Send(response)
	})
}

// listedAgent leaves out what no list of agents shows. The task of an agent and the record of how its
// model was chosen take about twenty kilobytes, and the website receives every agent at once.
func listedAgent(agent *webv1.Agent) *webv1.Agent {
	agent.Task = nil
	if selection := agent.ModelSelection; selection != nil {
		agent.ModelSelection = &webv1.AgentModelSelection{ContinuationBinding: selection.ContinuationBinding}
		if requested := selection.Requested; requested != nil {
			agent.ModelSelection.Requested = &webv1.ModelResolution{TaskId: requested.TaskId, ReviewedSubjectId: requested.ReviewedSubjectId}
		}
	}
	return agent
}

// agentDelta replaces top-level fields as units. Presence matters even for
// zero-valued optional fields. A no-op still advances the feed position.
func agentDelta(before, after *webv1.Agent) (*webv1.Agent, []string) {
	if before == nil {
		return after, nil
	}
	out := &webv1.Agent{Id: after.Id}
	a, b, d := before.ProtoReflect(), after.ProtoReflect(), out.ProtoReflect()
	fields := b.Descriptor().Fields()
	var names []string
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		if a.Has(f) == b.Has(f) && (!a.Has(f) || a.Get(f).Equal(b.Get(f))) {
			continue
		}
		names = append(names, f.JSONName())
		if b.Has(f) {
			d.Set(f, b.Get(f))
		}
	}
	if len(names) == 0 {
		names = []string{"id"}
	}
	return out, names
}

// WatchHarnessChoices streams visible machine and harness pairs and their committed changes.
func (s *Service) WatchHarnessChoices(ctx context.Context, _ *connect.Request[webv1.WatchHarnessChoicesRequest], stream *connect.ServerStream[webv1.WatchHarnessChoicesResponse]) error {
	source := agentCollectionSource(choiceTopic, choiceCollectionSelect+" ORDER BY hc.id", choiceCollectionSelect+" AND hc.id = $1", scanHarnessChoiceRecord, nil)
	return serveAgentCollection(ctx, s, source, func(message watch.Message[*webv1.HarnessChoice]) error {
		response := &webv1.WatchHarnessChoicesResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &webv1.WatchHarnessChoicesResponse_All{All: &webv1.HarnessChoiceList{Choices: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &webv1.WatchHarnessChoicesResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &webv1.WatchHarnessChoicesResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return stream.Send(response)
	})
}

func agentCollectionSource[T any](topic, snapshot, load string, scan func(pgx.Row) (T, error), enrich func(context.Context, *store.ReadTx, T) error) watch.Source[T] {
	return watch.Source[T]{
		Topic: topic, RefreshKey: agentCollectionRefreshKey, SnapshotOnRefresh: true,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]T, error) {
			rows, err := tx.Query(ctx, snapshot)
			if err != nil {
				return nil, err
			}
			records, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (T, error) {
				return scan(row)
			})
			if err != nil {
				return nil, err
			}
			// Finish the rows before reading dependent records on the same transaction.
			if enrich != nil {
				ctx := withStandings(ctx)
				for _, record := range records {
					if err := enrich(ctx, tx, record); err != nil {
						return nil, err
					}
				}
			}
			return records, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (T, bool, error) {
			record, err := scan(tx.QueryRow(ctx, load, id))
			if errors.Is(err, pgx.ErrNoRows) {
				return record, false, nil
			}
			if err == nil && enrich != nil {
				err = enrich(ctx, tx, record)
			}
			return record, err == nil, err
		},
	}
}

// loadAgentContinuation reads current assignment authority in the watch's snapshot, and whether the sign-in
// of a resume can work. Stored projections can predate this field, and their assignment can have ended since
// the last report.
func (s *Service) loadAgentContinuation(ctx context.Context, tx *store.ReadTx, agent *webv1.Agent) error {
	if err := s.loadCanResume(ctx, tx, agent); err != nil {
		if err := s.skipRecord(ctx, tx, agent.Id, err); err != nil {
			return err
		}
	}
	if s.LoadContextTarget != nil {
		if err := s.LoadContextTarget(ctx, tx, agent); err != nil {
			if err := s.skipRecord(ctx, tx, agent.Id, err); err != nil {
				return err
			}
		}
	}
	if s.modelPolicy == nil || agent.ModelSelection == nil {
		return nil
	}
	binding, err := s.modelPolicy.Binding(ctx, tx, agent.Id)
	if err != nil && !errors.Is(err, modelpolicy.ErrAssignment) {
		return s.skipRecord(ctx, tx, agent.Id, err)
	}
	agent.ModelSelection.ContinuationBinding = binding
	return nil
}

// skipRecord keeps the watch open when the saved record of one agent cannot be read, and logs that once for the
// agent. A database that no longer answers in this snapshot still ends the watch.
func (s *Service) skipRecord(ctx context.Context, q machines.Querier, agentID string, err error) error {
	var answers int
	if q.QueryRow(ctx, "SELECT 1").Scan(&answers) != nil {
		return err
	}
	if _, logged := s.unreadable.LoadOrStore(agentID, true); !logged {
		slog.ErrorContext(ctx, "The saved record of an agent cannot be read.", "agent", agentID, "error", err)
	}
	return nil
}

// loadCanResume completes can_resume with the sign-in that a resume would use.
func (s *Service) loadCanResume(ctx context.Context, q machines.Querier, agent *webv1.Agent) error {
	if !agent.CanResume {
		return nil
	}
	refusal, err := s.resumeStanding(ctx, q, agent.Id)
	agent.CanResume = err == nil && refusal == nil
	return err
}

func scanAgentCollectionRecord(row pgx.Row) (*webv1.Agent, error) {
	agent := new(webv1.Agent)
	var state, role string
	var failure *string
	var beforeStart bool
	var started, lastOutput, lost *time.Time
	var underPause, opensNewSession, folderFree, repositoryProject, archived bool
	var modelSelection []byte
	var machine machines.Machine
	var contextUsed, contextWindow *int64
	var contextAt *time.Time
	var writerFence int64
	var dialogSince *time.Time
	var readOnly bool
	handoff := new(webv1.AgentHandoff)
	err := row.Scan(&agent.Id, &agent.ProjectId, &agent.RunnerId, &agent.Name, &agent.Harness, &agent.ModelId,
		&agent.EffortId, &agent.PermissionLevel, &state, &agent.ActiveTurn, &failure, &beforeStart,
		&agent.ThreadRevision, &started, &lastOutput, &agent.HoldsFolder, &agent.Stopping,
		&opensNewSession, &folderFree,
		&role, &agent.StartedByAgentId, &agent.Task, &agent.AssignmentLabel, &agent.AssignmentSprintId, &agent.Branch, &agent.WorktreePath, &lost,
		&repositoryProject, &archived, &agent.RequestedLevel, &agent.TeamId,
		&agent.RequestedModelId, &agent.RequestedEffortId, &contextUsed, &contextWindow, &contextAt, &agent.SignInId, &machine.Isolation, &agent.RunMode, &agent.RunModeChange, &agent.RunModeChangeCause, &writerFence, &machine.Harnesses,
		&agent.TerminalDialog, &dialogSince, &agent.HasUsageHeldMessages, &modelSelection, &agent.ChatId, &readOnly, &handoff.RequestId, &handoff.State, &agent.RenewingSignIn, &underPause, &agent.Paused, &agent.Finished, &agent.ReviewTeamId, &agent.InstallingTool)
	if err != nil {
		return nil, err
	}
	if agent.Paused || failure != nil && *failure == pausedReason {
		state, failure, lost = "stopped", nil, nil
	}
	if readOnly {
		agent.HighestLevel = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	}
	if handoff.RequestId != "" {
		agent.Handoff = handoff
	}
	if len(modelSelection) > 0 {
		agent.ModelSelection = &webv1.AgentModelSelection{}
		if err := proto.Unmarshal(modelSelection, agent.ModelSelection); err != nil {
			// loadCanResume reads this again for an agent that could resume, and reports it.
			agent.ModelSelection = nil
		}
	}
	// The protocol's zero values represent an ACP agent that never had a writer fence: it never
	// ran in the interactive mode. Its first change shows as it runs and when it fails.
	if writerFence == 0 {
		agent.RunMode = webv1.RunMode_RUN_MODE_UNSPECIFIED
		if agent.RunModeChange == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE {
			agent.RunModeChange = webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_UNSPECIFIED
		}
	}
	if contextWindow != nil && contextUsed != nil && contextAt != nil {
		agent.Context = &webv1.ContextUse{UsedTokens: uint64(*contextUsed), WindowTokens: uint64(*contextWindow),
			ObservedAt: timestamppb.New(*contextAt)}
	}
	agent.Role = agentRoles[role]
	if agent.ChatId != "" {
		agent.StartedByAgentId = nil
	}
	if role == "lead" && repositoryProject {
		agent.Role = webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT
	}
	if state == "stopped" || state == "failed" {
		// The same conditions as ResumeAgent, apart from the machine's connection and the sign-in, which
		// loadAgentContinuation adds. While a connection exists, its start gate counts: the runner's
		// inventory has arrived and no unknown start waits.
		agent.ResumeOpensNewSession = opensNewSession
		agent.CanResume = !agent.HoldsFolder && !underPause && !agent.Paused && folderFree && !archived &&
			(agent.RunMode != modeInteractive || harnesssettings.Support(agent.Harness, machine.Harnesses) == webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE)
	}
	agent.State = webv1.AgentState(webv1.AgentState_value["AGENT_STATE_"+strings.ToUpper(state)])
	if failure != nil {
		reason, ok := webv1.AgentFailureReason_value["AGENT_FAILURE_REASON_"+strings.ToUpper(*failure)]
		if !ok {
			reason = int32(webv1.AgentFailureReason_AGENT_FAILURE_REASON_OTHER)
		}
		agent.Failure = &webv1.AgentFailure{Reason: webv1.AgentFailureReason(reason), BeforeStart: beforeStart}
	}
	if started != nil {
		agent.StartedAt = timestamppb.New(*started)
	}
	if lastOutput != nil {
		agent.LastOutputAt = timestamppb.New(*lastOutput)
	}
	if lost != nil {
		agent.LostAt = timestamppb.New(*lost)
	}
	if agent.TerminalDialog != nil && dialogSince != nil {
		agent.TerminalDialogSince = timestamppb.New(*dialogSince)
	} else {
		agent.TerminalDialog = nil
	}
	return agent, nil
}

// choiceSignedIn reports whether a stored harness choice describes a signed-in harness.
func choiceSignedIn(result []byte) bool {
	if len(result) == 0 {
		return false
	}
	var choice webv1.HarnessChoice
	return proto.Unmarshal(result, &choice) == nil && usableHarnessLogin(choice.GetHarness(), &choice)
}

func usableHarnessLogin(harness string, choice *webv1.HarnessChoice) bool {
	return choice.GetDescription().GetSignedIn() && (harness != "claude" || choice.GetSignInId() != "")
}
func choiceSignedInFor(harness string, data []byte) bool {
	var c webv1.HarnessChoice
	return proto.Unmarshal(data, &c) == nil && usableHarnessLogin(harness, &c)
}

// recordResumableLeads saves on the agents watch every ended agent of one machine that a new description of a
// harness can let resume or keep from it: those of the harness, and each lead, which the model order can give
// another harness.
func recordResumableLeads(ctx context.Context, tx *store.Tx, machineID, harness string) error {
	return recordFinalLeads(ctx, tx, `
SELECT a.id FROM agents a WHERE a.machine_id = $1 AND (a.role = 'lead' OR a.harness = $2) AND a.state IN ('stopped', 'failed')
AND NOT EXISTS (SELECT FROM projects p WHERE p.id = a.project_id AND p.deleted) ORDER BY a.id`,
		machineID, harness)
}

// recordMachineFinalLeads saves every final lead of one machine on the agents watch, because the
// machine's start gate changed: a new connection closes it until the runner's inventory arrives,
// and a start that the server did not know keeps it closed until its cleanup.
func recordMachineFinalLeads(ctx context.Context, tx *store.Tx, machineID string) error {
	return recordFinalLeads(ctx, tx, `
SELECT a.id FROM agents a WHERE a.machine_id = $1 AND a.state IN ('stopped', 'failed')
AND NOT EXISTS (SELECT FROM projects p WHERE p.id = a.project_id AND p.deleted) ORDER BY a.id`, machineID)
}

// recordFolderNeighbours saves every other final lead whose project uses a folder,
// because a hold on that folder changes whether each can be resumed.
func recordFolderNeighbours(ctx context.Context, tx *store.Tx, folderID, agentID string) error {
	return recordFinalLeads(ctx, tx, `
SELECT a.id
FROM agents AS a JOIN projects AS p ON p.id = a.project_id
WHERE coalesce(a.checkout_folder_id, p.folder_id) = $1 AND NOT p.deleted AND a.id <> $2 AND a.state IN ('stopped', 'failed') ORDER BY a.id`,
		folderID, agentID)
}

// recordLeadFolderNeighbours finds the folder of an agent's project and saves its final neighbours.
func recordLeadFolderNeighbours(ctx context.Context, tx *store.Tx, agentID string) error {
	var folderID string
	err := tx.QueryRow(ctx, `
SELECT coalesce(a.checkout_folder_id, p.folder_id) FROM agents AS a JOIN projects AS p ON p.id = a.project_id
WHERE a.id = $1`, agentID).Scan(&folderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return recordFolderNeighbours(ctx, tx, folderID, agentID)
}

func recordFinalLeads(ctx context.Context, tx *store.Tx, query string, args ...any) error {
	// A release also writes notices, task history and the machine checkpoint.
	// Bound this fan-out before recording any references. Exceeding the feed
	// limit rolls back the entire event and would block every later report.
	limit := store.MaxWriteChanges / 4
	if link.UseFeedRefresh(ctx) {
		limit = 0
	}
	rows, err := tx.Query(ctx, query+" LIMIT "+strconv.Itoa(limit+1), args...)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(ids) > limit {
		return tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: agentCollectionRefreshKey, Change: store.Saved})
	}
	for _, id := range ids {
		if err := recordLeadReference(tx, false, "agents", "", id); err != nil {
			return err
		}
	}
	return nil
}

func scanHarnessChoiceRecord(row pgx.Row) (*webv1.HarnessChoice, error) {
	var id, machineID, harness string
	var result, inventory []byte
	var scanned bool
	if err := row.Scan(&id, &machineID, &harness, &result, &inventory, &scanned); err != nil {
		return nil, err
	}
	var choice webv1.HarnessChoice
	if err := proto.Unmarshal(result, &choice); err != nil {
		return nil, err
	}
	choice.Id, choice.RunnerId, choice.Harness = id, machineID, harness
	if scanned {
		choice.InteractiveSupport = harnesssettings.Support(harness, inventory)
	}
	return &choice, nil
}

func serveAgentCollection[T any](ctx context.Context, s *Service, source watch.Source[T], send func(watch.Message[T]) error) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)

	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return agentCollectionWatchError(watch.ErrWatchUnauthorized, false)
	}
	if s.watchShutdown != nil {
		if s.watchShutdown.Err() != nil {
			return agentCollectionWatchError(errAgentWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.watchShutdown, func() { cancel(errAgentWatchStopping) })
		defer stop()
	}
	if s.follower == nil {
		return agentCollectionWatchError(store.ErrFeedUnavailable, false)
	}
	source.Authorize = func(ctx context.Context, tx *store.ReadTx) error {
		err := s.sessions.CheckInRead(ctx, tx, verifier)
		if errors.Is(err, auth.ErrNoSession) {
			return watch.ErrWatchUnauthorized
		}
		return err
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[T]) error {
		err := transport.Send(ctx, func() error { return send(message) })
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return agentCollectionWatchError(err, sentSnapshot)
}

func agentCollectionWatchError(err error, sentSnapshot bool) error {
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
	case errors.Is(err, errAgentWatchStopping):
		return connect.NewError(connect.CodeUnavailable, errAgentWatchStopping)
	default:
		return publicerr.OrUnreachable(err)
	}
}

func choiceHasStudioSignIn(data []byte) bool {
	var c webv1.HarnessChoice
	return proto.Unmarshal(data, &c) == nil && c.GetSignInId() != ""
}
