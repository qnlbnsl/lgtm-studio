package agents

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The sign-in of each start, stage 2, part 6. The Sign-ins part keeps the sign-ins and their
// secrets; this file chooses the sign-in that each start receives, records it on the agent, and
// starts a living agent again when the secret of its sign-in changed.

// stopOwnerSignInRemoved and stopOwnerSignInRenewal attribute a stop that the server asked for
// because of a sign-in. The stop ends the agent as the owner's Stop does.
const (
	stopOwnerSignInRemoved = "sign_in_removed"
	stopOwnerSignInRenewal = "sign_in_renewal"
)

// ErrLeadSignInUnavailable refuses a New project whose named sign-in belongs to another harness, is
// turned off, or cannot be used on the machine.
var ErrLeadSignInUnavailable = projects.ErrLeadSignInUnavailable

// harnessSignIns reports whether the starts of the harness receive a sign-in: the Sign-ins part is
// installed and holds at least one sign-in of the harness. A harness of which the server holds none
// starts without one, and the harness then reports itself signed out on the machine.
func (s *Service) harnessSignIns(ctx context.Context, q machines.Querier, harness string) (bool, error) {
	if !s.signInsHeld() {
		return false, nil
	}
	return s.signIns.Held(ctx, q, harness)
}

// signInRefusal refuses a start whose sign-in is known not to work on the machine, before anything of
// it is saved. Without the id of a sign-in, it refuses only when no sign-in of the harness can be tried.
func (s *Service) signInRefusal(ctx context.Context, q machines.Querier, machineID, harness, id string) error {
	known, err := s.startStanding(ctx, q, machineID, harness, id)
	if err != nil || known.Refused == "" {
		return err
	}
	return refusedSignIn(known)
}

func (s *Service) startStanding(ctx context.Context, q machines.Querier, machineID, harness, id string) (StartStanding, error) {
	if s.signIns.StartStanding == nil || harness == "" && id == "" {
		return StartStanding{}, nil
	}
	return s.signIns.StartStanding(ctx, q, machineID, harness, id)
}

func refusedSignIn(known StartStanding) error {
	failure := "signed_out"
	if known.Gone {
		failure = "account_changed"
	}
	return &workflow.Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE, Sentence: known.Refused, Failure: failure}
}

// ownerPick returns what the owner limited an agent to: an account, and for an import a harness. The pick is
// saved with the request for the agent's model, and every later start of the agent keeps it. The pick of an
// account that was removed ended with it.
func (s *Service) ownerPick(ctx context.Context, q machines.Querier, saved *webv1.AgentModelSelection) (signIn, harness string, err error) {
	if saved == nil {
		return "", "", nil
	}
	request, err := s.modelPolicy.OriginalRequest(ctx, q, saved.Requested.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if request.Request.ImportPlanning {
		harness = request.Request.TargetHarness
	}
	signIn, err = s.pickedSignIn(ctx, q, request.OwnerSignIn)
	return signIn, harness, err
}

func (s *Service) pickedSignIn(ctx context.Context, q machines.Querier, id string) (string, error) {
	if id == "" || s.signIns.Name == nil {
		return id, nil
	}
	_, found, err := s.signIns.Name(ctx, q, id)
	if err != nil || !found {
		return "", err
	}
	return id, nil
}

// resumeStanding is the one rule for can_resume and for the owner's Resume. It returns the refusal of a
// resume whose sign-in is known not to work, or nil. An account that the owner picked decides alone, and a
// conversation keeps its account. Any other agent resumes with every sign-in that can be tried, and the
// model order can give it another harness. A lead with the default model of its harness keeps the harness.
func (s *Service) resumeStanding(ctx context.Context, q machines.Querier, agentID string) (refusal, err error) {
	var machineID, project, harness, signIn, limit, picked string
	var chat, ownerDefault bool
	var mode webv1.RunMode
	var data []byte
	if err := q.QueryRow(ctx, `
SELECT machine_id, coalesce(project_id, ''), harness, coalesce(sign_in_id, ''), chat_id IS NOT NULL, owner_harness_default, coalesce(owner_sign_in_id, ''), run_mode, model_selection
FROM agents WHERE id = $1`, agentID).Scan(&machineID, &project, &harness, &signIn, &chat, &ownerDefault, &picked, &mode, &data); err != nil {
		return nil, err
	}
	// The record of an agent outlives its machine, and the page still lists it.
	var present bool
	if err := q.QueryRow(ctx, "SELECT EXISTS (SELECT FROM machines WHERE id = $1)", machineID).Scan(&present); err != nil {
		return nil, err
	}
	if !present {
		return errResumeMachineRemoved, nil
	}
	var saved *webv1.AgentModelSelection
	switch {
	case chat:
	case ownerDefault:
		signIn, err = s.pickedSignIn(ctx, q, picked)
	default:
		signIn = ""
		if s.modelPolicy == nil {
			break
		}
		selection := &webv1.AgentModelSelection{}
		if err := proto.Unmarshal(data, selection); err != nil {
			return nil, err
		}
		if selection.GetRequested().GetId() != "" {
			saved = selection
		}
		signIn, limit, err = s.ownerPick(ctx, q, saved)
	}
	if err != nil {
		return nil, err
	}
	if signIn != "" {
		return rememberStanding(ctx, machineID+" "+signIn, func() (refusal, err error) {
			known, err := s.startStanding(ctx, q, machineID, "", signIn)
			if err != nil || known.Refused == "" {
				return nil, err
			}
			return workflowRefusal(refusedSignIn(known)), nil
		})
	}
	refusal, err = s.harnessStanding(ctx, q, machineID, cmp.Or(limit, harness))
	if err != nil {
		return nil, err
	}
	if ownerDefault && refusal == nil {
		// The default model of a harness needs an account of Studio.
		if held, err := s.harnessSignIns(ctx, q, harness); err != nil || !held {
			return errResumeSignedOut, err
		}
	}
	if refusal == nil || chat || ownerDefault || limit != "" || s.modelPolicy == nil {
		return refusal, nil
	}
	others, err := s.signedInHarnesses(ctx, q, machineID)
	if err != nil || len(others) == 0 {
		return refusal, err
	}
	var order []string
	request, err := s.resumeRequest(ctx, q, machineID, agentID, mode, saved, false)
	if err == nil {
		request.Request.ProjectID = project
		order, err = s.modelPolicy.OrderHarnesses(ctx, q, request.Request)
	}
	if err != nil && !modelpolicy.Refusal(err) && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if slices.ContainsFunc(order, func(harness string) bool { return slices.Contains(others, harness) }) {
		return nil, nil
	}
	return refusal, nil
}

type standingsKey struct{}

// withStandings lets the reads of one snapshot share what they learn about each sign-in.
func withStandings(ctx context.Context) context.Context {
	return context.WithValue(ctx, standingsKey{}, map[string]error{})
}

func rememberStanding(ctx context.Context, key string, read func() (refusal, err error)) (refusal, err error) {
	known, ok := ctx.Value(standingsKey{}).(map[string]error)
	if !ok {
		return read()
	}
	if refusal, ok := known[key]; ok {
		return refusal, nil
	}
	if refusal, err = read(); err == nil {
		known[key] = refusal
	}
	return refusal, err
}

func (s *Service) harnessStanding(ctx context.Context, q machines.Querier, machineID, harness string) (refusal, err error) {
	return rememberStanding(ctx, machineID+" "+harness, func() (refusal, err error) { return s.readHarnessStanding(ctx, q, machineID, harness) })
}

// readHarnessStanding returns the refusal of every sign-in of a harness on the machine, or nil. The machine's own
// login counts for a harness of which Studio holds no sign-in, and what the machine said about it last.
func (s *Service) readHarnessStanding(ctx context.Context, q machines.Querier, machineID, harness string) (refusal, err error) {
	held, err := s.harnessSignIns(ctx, q, harness)
	if err != nil {
		return nil, err
	}
	if held {
		known, err := s.startStanding(ctx, q, machineID, harness, "")
		if err != nil || known.Refused == "" {
			return nil, err
		}
		return workflowRefusal(refusedSignIn(known)), nil
	}
	var choice []byte
	var machine machines.Machine
	if err := q.QueryRow(ctx, `
SELECT (SELECT result FROM harness_choices WHERE machine_id = $1 AND harness = $2 AND present),
       (SELECT isolation FROM machines WHERE id = $1)`, machineID, harness).Scan(&choice, &machine.Isolation); err != nil {
		return nil, err
	}
	// A machine that said nothing refuses nothing. A description runs inside the isolation, so a failed probe
	// says nothing about the login.
	if len(choice) == 0 || choiceSignedInFor(harness, choice) || reportedIsolationUnavailable(machine) && (harness != "claude" || choiceHasStudioSignIn(choice)) {
		return nil, nil
	}
	return errResumeSignedOut, nil
}

// signedInHarnesses names the harnesses with a sign-in on the machine that is not refused: an account that is
// turned on, or the machine's own login of a harness of which Studio holds no account.
func (s *Service) signedInHarnesses(ctx context.Context, q machines.Querier, machineID string) ([]string, error) {
	rows, err := q.Query(ctx, "SELECT DISTINCT harness FROM sign_ins WHERE enabled ORDER BY harness")
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if rows, err = q.Query(ctx, `SELECT harness, result FROM harness_choices c WHERE machine_id = $1 AND present AND result IS NOT NULL
AND NOT EXISTS (SELECT FROM sign_ins s WHERE s.harness = c.harness) ORDER BY harness`, machineID); err != nil {
		return nil, err
	}
	var harness string
	var result []byte
	if _, err := pgx.ForEachRow(rows, []any{&harness, &result}, func() error {
		if choiceSignedInFor(harness, result) {
			names = append(names, harness)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var working []string
	for _, name := range names {
		if refusal, err := s.harnessStanding(ctx, q, machineID, name); err != nil {
			return nil, err
		} else if refusal == nil {
			working = append(working, name)
		}
	}
	return working, nil
}

// RecordSignInLeads saves on the agents watch every ended agent that a change of a sign-in can let resume or
// keep from it: those of its harness, and each lead, which the model order can give another harness.
func RecordSignInLeads(ctx context.Context, tx *store.Tx, signInID string) error {
	return recordFinalLeads(ctx, tx, `
SELECT a.id FROM agents a LEFT JOIN projects p ON p.id = a.project_id
WHERE a.state IN ('stopped', 'failed') AND (a.project_id IS NULL OR NOT p.deleted AND NOT p.archived)
    AND (a.role = 'lead' OR a.harness = coalesce((SELECT harness FROM sign_ins WHERE id = $1), a.harness)) ORDER BY a.id`, signInID)
}

// unresolved says why no model of an order can start on the machine: an answer about a sign-in that the
// machine still owes, as *projects.LeadWaits, or a known refusal of the sign-in. It is nil for any other
// cause. The sign-in and the harness are the owner's choice; without one, every sign-in of the order counts.
func (s *Service) unresolved(ctx context.Context, tx *store.Tx, machine, harness, signIn string, r *webv1.ModelResolution) error {
	harnesses := []string{harness}
	if harness == "" && signIn == "" {
		harnesses = nil
		for _, rejection := range slices.Concat(r.GetRejections(), r.GetUnavailableShippedSuggestions()) {
			if !validSignInID(rejection.GetSignInId()) {
				continue
			}
			var of string
			if err := tx.QueryRow(ctx, "SELECT harness FROM sign_ins WHERE id=$1", rejection.GetSignInId()).Scan(&of); err != nil {
				return err
			}
			if !slices.Contains(harnesses, of) {
				harnesses = append(harnesses, of)
			}
		}
	}
	var refused error
	for _, name := range harnesses {
		known, err := s.startStanding(ctx, tx, machine, name, signIn)
		switch {
		case err != nil:
			return err
		case known.Waits != "":
			return &projects.LeadWaits{Reason: known.Waits, Harness: known.Harness, SignInID: known.SignInID}
		case known.Refused != "" && refused == nil:
			refused = refusedSignIn(known)
		}
	}
	return refused
}

// chooseLeadSignIn returns the sign-in of a lead's start (rule 42): the one that New project names,
// which must be usable, and otherwise the preferred sign-in of the harness on the machine. It is nil
// when the harness starts without a sign-in.
func (s *Service) chooseLeadSignIn(ctx context.Context, q machines.Querier, machineID, harness string, named *string) (*SignInChoice, error) {
	held, err := s.harnessSignIns(ctx, q, harness)
	if err != nil {
		return nil, err
	}
	if !held {
		if named != nil {
			return nil, ErrLeadSignInUnavailable
		}
		return nil, nil
	}
	if named != nil {
		choice, ok, err := s.signIns.Usable(ctx, q, machineID, harness, *named)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrLeadSignInUnavailable
		}
		return &choice, nil
	}
	choice, ok, err := s.signIns.Preferred(ctx, q, machineID, harness)
	if err != nil || !ok {
		return nil, err
	}
	return &choice, nil
}

// chooseOwnerSignIn returns the account of a start with the harness's own default model: the one that the owner
// picked, or without a pick the first account of the harness that offers the choice, the last one first. When
// none can start now, the error is the refusal or the answer that the machine still owes.
func (s *Service) chooseOwnerSignIn(ctx context.Context, q machines.Querier, machineID, harness, picked, last string, model, effort *string) (*SignInChoice, error) {
	if !s.signInsHeld() {
		return nil, projects.ErrLeadSignInUnavailable
	}
	named := []string{picked}
	if picked == "" {
		named = []string{last}
		if preferred, ok, err := s.signIns.Preferred(ctx, q, machineID, harness); err != nil {
			return nil, err
		} else if ok {
			named = append(named, preferred.ID)
		}
		others, err := s.signIns.Candidates(ctx, q, machineID, harness)
		if err != nil {
			return nil, err
		}
		for _, other := range others {
			named = append(named, other.ID)
		}
	}
	var first, undescribed *SignInChoice
	for _, id := range slices.Compact(named) {
		choice, ok, err := s.signIns.Usable(ctx, q, machineID, harness, id)
		if err != nil {
			return nil, err
		}
		if !ok || choice.Revision <= 0 {
			continue
		}
		description, err := readOwnerHarnessDescription(ctx, q, machineID, harness, id)
		if err != nil {
			return nil, err
		}
		if supportsLeadSelection(harness, description, deref(s.offeredModel(harness, description, model)), deref(effort)) {
			return &choice, nil
		}
		if first == nil && description != nil {
			first = &choice
		} else if undescribed == nil && description == nil {
			undescribed = &choice
		}
	}
	if first != nil {
		return first, nil
	}
	known, err := s.startStanding(ctx, q, machineID, harness, picked)
	switch {
	case err != nil:
		return nil, err
	case known.Refused != "":
		return nil, refusedSignIn(known)
	case known.Waits != "":
		return nil, &projects.LeadWaits{Reason: known.Waits, Harness: known.Harness, SignInID: known.SignInID}
	case undescribed != nil:
		return undescribed, nil
	}
	return nil, projects.ErrLeadSignInUnavailable
}

// chooseResumeSignIn returns the sign-in of a resumed start (rule 45): the agent's recorded sign-in
// while it is enabled and usable on the machine, and otherwise the preferred sign-in.
func (s *Service) chooseResumeSignIn(ctx context.Context, q machines.Querier, machineID, agentID, harness string) (*SignInChoice, error) {
	held, err := s.harnessSignIns(ctx, q, harness)
	if err != nil || !held {
		return nil, err
	}
	var recorded *string
	if err := q.QueryRow(ctx, "SELECT sign_in_id FROM agents WHERE id = $1", agentID).Scan(&recorded); err != nil {
		return nil, err
	}
	if recorded != nil {
		choice, ok, err := s.signIns.Usable(ctx, q, machineID, harness, *recorded)
		if err != nil {
			return nil, err
		}
		if ok {
			return &choice, nil
		}
	}
	choice, ok, err := s.signIns.Preferred(ctx, q, machineID, harness)
	if err != nil || !ok {
		return nil, err
	}
	return &choice, nil
}

// recordStartSignIn stores the sign-in that the agent's latest start received and the revision of
// its secret then (rule 21). A start without a sign-in clears both.
func recordStartSignIn(ctx context.Context, tx *store.Tx, agentID string, choice *SignInChoice) error {
	var id *string
	var revision *int64
	if choice != nil {
		id, revision = &choice.ID, &choice.Revision
	}
	_, err := tx.Exec(ctx, `
UPDATE agents SET sign_in_id = $2, sign_in_revision = $3, sign_in_renewal = NULL WHERE id = $1`, agentID, id, revision)
	return err
}

// startSignInID returns the identifier that a start command carries.
func startSignInID(choice *SignInChoice) *string {
	if choice == nil {
		return nil
	}
	return proto.String(choice.ID)
}

// CurrentStartHolds reports whether the current start of a living agent of the machine received
// the sign-in, so that the machine may fetch it after the start command settled (rule 16).
func (s *Service) CurrentStartHolds(ctx context.Context, tx *store.Tx, machineID, signInID string) (bool, error) {
	var holds bool
	err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agents
               WHERE machine_id = $1 AND sign_in_id = $2 AND state NOT IN ('failed', 'stopped'))`,
		machineID, signInID).Scan(&holds)
	return holds, err
}

// signInAgent is a living agent whose current start received a sign-in.
type signInAgent struct {
	ID, MachineID, StartID, State string
}

// livingSignInAgents reads the living agents whose current start received the sign-in, by machine.
// newerThan, when set, keeps only the agents whose start received an older revision.
func livingSignInAgents(ctx context.Context, tx *store.Tx, signInID, machineID string, newerThan *int64) ([]signInAgent, error) {
	rows, err := tx.Query(ctx, `
SELECT id, machine_id, start_id, state FROM agents
WHERE sign_in_id = $1 AND state NOT IN ('failed', 'stopped') AND start_id IS NOT NULL
    AND ($2::bigint IS NULL OR sign_in_revision < $2)
    AND ($3 = '' OR machine_id = $3)
ORDER BY machine_id, id`, signInID, newerThan, machineID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[signInAgent])
}

// waitingSignInAgents reads the stopped agents whose new start waits for a check of the sign-in.
func waitingSignInAgents(ctx context.Context, tx *store.Tx, signInID, machineID string) ([]signInAgent, error) {
	rows, err := tx.Query(ctx, `
SELECT id, machine_id, coalesce(start_id, ''), state FROM agents
WHERE sign_in_id = $1 AND state = 'stopped' AND sign_in_renewal = 'stopping' AND NOT holds_folder
    AND ($2 = '' OR machine_id = $2)
ORDER BY machine_id, id`, signInID, machineID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[signInAgent])
}

// lockAgentMachines takes the lock of each machine of the agents, in the order of the machines.
// It reports the machines that no longer exist.
func (s *Service) lockAgentMachines(ctx context.Context, tx *store.Tx, agents []signInAgent) (map[string]machines.Machine, error) {
	locked := map[string]machines.Machine{}
	var ids []string
	for _, agent := range agents {
		if !slices.Contains(ids, agent.MachineID) {
			ids = append(ids, agent.MachineID)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		machine, err := s.registry.Lock(ctx, tx, id)
		if errors.Is(err, machines.ErrNoMachine) {
			continue
		}
		if err != nil {
			return nil, err
		}
		locked[id] = machine
	}
	return locked, nil
}

// StopSignInAgents stops every living agent whose start received the sign-in, as the owner's Stop
// does, before the sign-in is removed (rule 12, the owner's ruling of 2026-11-25 on issue 261). A
// stop waits for the machine when it is away. The stopped agent keeps its conversation and its
// record of the removed sign-in, so a resume takes the preferred sign-in.
func (s *Service) StopSignInAgents(ctx context.Context, tx *store.Tx, signInID string) error {
	living, err := livingSignInAgents(ctx, tx, signInID, "", nil)
	if err != nil || len(living) == 0 {
		return err
	}
	locked, err := s.lockAgentMachines(ctx, tx, living)
	if err != nil {
		return err
	}
	for _, agent := range living {
		machine, ok := locked[agent.MachineID]
		if !ok {
			continue
		}
		if err := s.stopForSignIn(ctx, tx, machine, agent, stopOwnerSignInRemoved); err != nil {
			return err
		}
	}
	return nil
}

// stopForSignIn records a stop of the agent's current start for a reason of its sign-in, and sends
// it when the machine can receive it, as the owner's Stop does. A stop that the owner already asked
// for stays the owner's. The stop of a finished agent gives way.
func (s *Service) stopForSignIn(ctx context.Context, tx *store.Tx, machine machines.Machine, agent signInAgent, owner string) error {
	intent, err := readStopIntent(ctx, tx, machine.ID, agent.ID, agent.StartID)
	if err != nil {
		return err
	}
	if intent != nil && intent.ownerRequestedBy != nil && !intent.finished() {
		return nil
	}
	requestedAt, err := stopRequestTime(ctx, tx)
	if err != nil {
		return err
	}
	if err := s.putStopIntent(ctx, tx, machine.ID, agent.ID, agent.StartID, false, &owner, requestedAt); err != nil {
		return err
	}
	if intent, err = readStopIntent(ctx, tx, machine.ID, agent.ID, agent.StartID); err != nil {
		return err
	}
	if intent.commandID == nil {
		held, err := s.actionMachineHeld(ctx, tx, machine)
		if err != nil {
			return err
		}
		if held {
			if err := s.queueStopAttempt(ctx, tx, machine.ID, stopTarget{AgentID: agent.ID, StartID: agent.StartID}); err != nil {
				return err
			}
		}
	}
	return recordLeadReference(tx, false, "agents", "", agent.ID)
}

// SignInSecretChanged hands a changed secret of a sign-in to its living agents (rule 21, the
// owner's decision of 2026-12-02). Each agent whose start received an older revision waits for the
// end of its current turn; an idle agent's start ends at once. When the start has ended, the server
// starts the agent again on its saved conversation, and the new start fetches the new secret.
func (s *Service) SignInSecretChanged(ctx context.Context, tx *store.Tx, signInID string, revision int64) error {
	return s.MachineSignInSecretChanged(ctx, tx, signInID, "", revision)
}

// MachineSignInSecretChanged refreshes starts that received an older secret on the named machine.
// A shared secret applies to every machine.
func (s *Service) MachineSignInSecretChanged(ctx context.Context, tx *store.Tx, signInID, machineID string, revision int64) error {
	living, err := livingSignInAgents(ctx, tx, signInID, machineID, &revision)
	if err != nil {
		return err
	}
	stopped, err := waitingSignInAgents(ctx, tx, signInID, machineID)
	if err != nil || len(living)+len(stopped) == 0 {
		return err
	}
	locked, err := s.lockAgentMachines(ctx, tx, slices.Concat(living, stopped))
	if err != nil {
		return err
	}
	// The check that a stopped agent waits for was for an older secret. It waits for a check of
	// this one instead.
	for _, agent := range stopped {
		if _, ok := locked[agent.MachineID]; !ok {
			continue
		}
		waits, err := s.awaitsSignInCheck(ctx, tx, agent.MachineID, agent.ID, true)
		if err != nil {
			return err
		}
		if !waits {
			if _, err := s.cancelWaitingRenewal(ctx, tx, agent.ID, webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_NOT_CHECKED); err != nil {
				return err
			}
		}
	}
	for _, agent := range living {
		if _, err := tx.Exec(ctx, `
UPDATE agents SET sign_in_renewal = 'waiting' WHERE id = $1 AND sign_in_renewal IS NULL
    AND (idle_release IS NULL OR idle_release = 'waking')`, agent.ID); err != nil {
			return err
		}
		if _, ok := locked[agent.MachineID]; !ok {
			continue
		}
		if err := s.renewWhenIdle(ctx, tx, agent.MachineID, agent.ID); err != nil {
			return err
		}
	}
	return nil
}

// renewWhenIdle ends the start of an idle agent that waits for the new secret of its sign-in. A
// working or starting agent keeps waiting until its turn ends. An agent that gave its process back takes the
// new secret with its next start. The caller holds the machine's lock.
func (s *Service) renewWhenIdle(ctx context.Context, tx *store.Tx, machineID, agentID string) error {
	var agent signInAgent
	err := tx.QueryRow(ctx, `
UPDATE agents SET sign_in_renewal = 'stopping'
WHERE id = $1 AND machine_id = $2 AND sign_in_renewal = 'waiting' AND state = 'idle' AND start_id IS NOT NULL AND handoff_mode IS NULL
    AND (idle_release IS NULL OR idle_release = 'waking')
RETURNING id, machine_id, start_id, state`, agentID, machineID).Scan(&agent.ID, &agent.MachineID, &agent.StartID, &agent.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	machine, err := s.registry.Get(ctx, tx, machineID)
	if err != nil {
		return err
	}
	return s.stopForSignIn(ctx, tx, machine, agent, stopOwnerSignInRenewal)
}

// renewalStopping reports whether the agent's start ends because its sign-in's secret changed.
func renewalStopping(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	var renewal *string
	err := tx.QueryRow(ctx, "SELECT sign_in_renewal FROM agents WHERE id = $1", agentID).Scan(&renewal)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return renewal != nil && *renewal == "stopping", err
}

// renewalOvertaken marks a failed start as ended for its renewal when another secret replaced the one
// that it was to receive, so its failure says nothing about the agent. It reports whether it did. Only
// a start without a turn on a saved conversation counts. The opening message of any other start
// belongs to a resume, which sends it again.
func renewalOvertaken(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	tag, err := tx.Exec(ctx, `
UPDATE agents SET sign_in_renewal = 'stopping'
WHERE id = $1 AND sign_in_renewal = 'waiting' AND start_without_turn AND session_id IS NOT NULL AND handoff_mode IS NULL`, agentID)
	return tag.RowsAffected() > 0, err
}

// stopOvertakenRenewal ends a start that renewalOvertaken describes and that still holds its folder.
// Its release starts the agent again. It reports whether it did.
func (s *Service) stopOvertakenRenewal(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) (bool, error) {
	overtaken, err := renewalOvertaken(ctx, tx, agentID)
	if err != nil || !overtaken {
		return false, err
	}
	machine, err := s.registry.Get(ctx, tx, machineID)
	if err != nil {
		return false, err
	}
	return true, s.stopForSignIn(ctx, tx, machine, signInAgent{ID: agentID, MachineID: machineID, StartID: startID}, stopOwnerSignInRenewal)
}

// finishRenewal stores the end of a start that the new secret of its sign-in ended, and starts the
// agent again on its saved conversation.
func (s *Service) finishRenewal(ctx context.Context, tx *store.Tx, machineID, agentID string, lastTurn int64) error {
	// The waiting messages stay for the new start, as a resume keeps them (issue 134).
	if err := settleLeadState(ctx, tx, agentID, "stopped", "", false, false, true, lastTurn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED, ""); err != nil {
		return err
	}
	if err := s.startEnded(ctx, tx, agentID, "stopped", ""); err != nil {
		return err
	}
	return s.startRenewed(ctx, tx, machineID, agentID, lastTurn, true)
}

// startRenewed starts an agent again whose start ended for a renewal, with the sign-in of rule 45 and
// without a turn. The thread holds the note THREAD_NOTE_KIND_SIGN_IN_RENEWED with the sign-in's name.
// The lead of a worker hears nothing, because the worker goes on. The new start needs a successful
// check of the sign-in's current secret on this machine. An agent that waits for that check, or for
// the machine's start gate, stays stopped with its renewal mark, and startWaitingRenewals tries
// again (issue 2577). An agent without a saved conversation, or one whose check or new start is
// refused, stays stopped with a note, and the owner resumes it.
func (s *Service) startRenewed(ctx context.Context, tx *store.Tx, machineID, agentID string, lastTurn int64, mayCheck bool) error {
	// The end of a pause starts it.
	if paused, err := agentPaused(ctx, tx, agentID); err != nil || paused {
		return err
	}
	var session *string
	if err := tx.QueryRow(ctx, "SELECT session_id FROM agents WHERE id = $1", agentID).Scan(&session); err != nil {
		return err
	}
	if session == nil {
		return s.endRenewal(ctx, tx, agentID, lastTurn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED, "")
	}
	standing, err := s.signInStanding(ctx, tx, machineID, agentID)
	if err != nil {
		return err
	}
	if standing.ID != "" && !standing.works() {
		if waits, err := s.awaitsSignInCheck(ctx, tx, machineID, agentID, mayCheck); err != nil || waits {
			return err
		}
		return s.endRenewal(ctx, tx, agentID, lastTurn, standing.stopNote(), "")
	}
	if _, err := tx.Exec(ctx, "SAVEPOINT sign_in_renewal"); err != nil {
		return err
	}
	_, refusal := s.resumeLocked(ctx, tx, machineID, agentID, resumeRequest{automatic: true, withoutTurn: true})
	switch {
	case refusal == nil:
		if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT sign_in_renewal"); err != nil {
			return err
		}
	case failsAlone(ctx, refusal):
		if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sign_in_renewal"); err != nil {
			return err
		}
		if errors.Is(refusal, errResumeNotReady) || errors.Is(refusal, errChatCapacity) {
			return nil
		}
		if waits, err := s.waitsForSignInCheck(ctx, tx, machineID, agentID, refusal, mayCheck); err != nil || waits {
			return err
		}
		why := truncateSubject(whyNotStarted(ctx, refusal))
		if err := s.noteAtStep(ctx, tx, agentID, why); err != nil {
			return err
		}
		return s.endRenewal(ctx, tx, agentID, lastTurn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED, why)
	default:
		return refusal
	}
	refresh := link.UseFeedRefresh(ctx)
	// "Restart changed agents" of part 10 takes the same renewal, and its note names the setup.
	setupRenewed, err := s.setupRenewed(ctx, tx, agentID)
	if err != nil {
		return err
	}
	if setupRenewed {
		return appendLeadNote(ctx, tx, agentID, lastTurn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_SETUP_RENEWED, refresh)
	}
	var current *string
	if err := tx.QueryRow(ctx, "SELECT sign_in_id FROM agents WHERE id = $1", agentID).Scan(&current); err != nil {
		return err
	}
	subject, err := s.signInSubject(ctx, tx, current)
	if err != nil {
		return err
	}
	return appendSubjectNote(ctx, tx, agentID, lastTurn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_RENEWED, subject, refresh)
}

// endRenewal leaves an agent stopped whose renewal cannot start it again, as after the owner's Stop,
// and a worker's lead hears of its end. The note says why, and names the sign-in when that is the
// reason, or the refusal of the new start.
func (s *Service) endRenewal(ctx context.Context, tx *store.Tx, agentID string, lastTurn int64, note webv1.ThreadNoteKind, why string) error {
	if _, err := tx.Exec(ctx, "UPDATE agents SET sign_in_renewal = NULL WHERE id = $1", agentID); err != nil {
		return err
	}
	if _, err := s.setupRenewed(ctx, tx, agentID); err != nil {
		return err
	}
	if err := withholdWaitingMessages(ctx, tx, agentID, note == webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED); err != nil {
		return err
	}
	var subject *string
	if why != "" {
		subject = &why
	}
	if note != webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED {
		var signInID *string
		if err := tx.QueryRow(ctx, "SELECT sign_in_id FROM agents WHERE id = $1", agentID).Scan(&signInID); err != nil {
			return err
		}
		var err error
		if subject, err = s.signInSubject(ctx, tx, signInID); err != nil {
			return err
		}
	}
	refresh := link.UseFeedRefresh(ctx)
	if err := appendSubjectNote(ctx, tx, agentID, lastTurn, note, subject, refresh); err != nil {
		return err
	}
	// The record of the agent no longer says that its sign-in is renewed.
	if err := recordLeadReference(tx, refresh, "agents", "", agentID); err != nil {
		return err
	}
	return s.workerChanged(ctx, tx, agentID, WorkerChange{Kind: WorkerEnded, Turn: lastTurn, State: "stopped"})
}

// startWaitingRenewals tries again to start each agent of the machine whose renewal waits for its
// new start. Leads come first, as in resumeMarkedAgents.
func (s *Service) startWaitingRenewals(ctx context.Context, tx *store.Tx, machineID string, mayCheck bool) error {
	rows, err := tx.Query(ctx, `
SELECT id, last_turn FROM agents
WHERE machine_id = $1 AND state = 'stopped' AND sign_in_renewal = 'stopping' AND NOT holds_folder
ORDER BY role <> 'lead', id`, machineID)
	if err != nil {
		return err
	}
	type renewedAgent struct {
		ID       string
		LastTurn int64
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[renewedAgent])
	if err != nil {
		return err
	}
	for _, agent := range waiting {
		if err := s.startRenewed(ctx, tx, machineID, agent.ID, agent.LastTurn, mayCheck); err != nil {
			return err
		}
	}
	return nil
}

// cancelWaitingRenewal ends the renewal of a stopped agent that waits for its new start, so that a
// stop asked for meanwhile holds. It reports whether the agent waited.
func (s *Service) cancelWaitingRenewal(ctx context.Context, tx *store.Tx, agentID string, note webv1.ThreadNoteKind) (bool, error) {
	var lastTurn int64
	err := tx.QueryRow(ctx, `
SELECT last_turn FROM agents
WHERE id = $1 AND state = 'stopped' AND sign_in_renewal = 'stopping' AND NOT holds_folder`, agentID).Scan(&lastTurn)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.endRenewal(ctx, tx, agentID, lastTurn, note, "")
}

// signInStanding is what the machine knows of the secret that an agent's next start receives. It is
// empty for an agent without a sign-in.
type signInStanding struct {
	ID, State string
	// Replaced reports that the agent's latest start received an older secret.
	Replaced bool
}

func (s signInStanding) works() bool { return s.State == "works" }

// stopNote is the reason that a thread shows when the agent cannot start with its sign-in.
func (s signInStanding) stopNote() webv1.ThreadNoteKind {
	if s.State == "refused" || s.State == "signed_out" {
		return webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGNED_OUT
	}
	return webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_NOT_CHECKED
}

func (s *Service) signInStanding(ctx context.Context, tx *store.Tx, machineID, agentID string) (signInStanding, error) {
	if s.signIns.Standing == nil {
		return signInStanding{}, nil
	}
	var id string
	var started int64
	if err := tx.QueryRow(ctx, "SELECT coalesce(sign_in_id, ''), coalesce(sign_in_revision, 0) FROM agents WHERE id = $1",
		agentID).Scan(&id, &started); err != nil || id == "" {
		return signInStanding{}, err
	}
	state, revision, err := s.signIns.Standing(ctx, tx, machineID, id)
	return signInStanding{ID: id, State: state, Replaced: started < revision}, err
}

// refusedByDescription reports whether a resume was refused for what the machine's last check of the
// harness said. A newer check can give another answer. Without a list of models for the saved
// sign-in, the choice falls to another account, which the saved session refuses.
func refusedByDescription(refusal error) bool {
	return errors.Is(refusal, errResumeSignedOut) || errors.Is(refusal, errResumeSessionChanged) || errors.Is(refusal, modelpolicy.ErrAssignment) ||
		errors.Is(refusal, projects.ErrLeadChoiceUnavailable) || errors.Is(refusal, selection.ErrLevelNotOffered)
}

// waitsForSignInCheck reports whether a refused automatic resume waits for a check of the agent's
// sign-in, because the check that refused it is older than the sign-in's secret or a newer one is on
// its way (issue 2577). mayCheck asks the machine for a check when the secret has none. The
// settlement of the check tries the resume again without it, so a check that brings no answer ends
// the wait.
func (s *Service) waitsForSignInCheck(ctx context.Context, tx *store.Tx, machineID, agentID string, refusal error, mayCheck bool) (bool, error) {
	if !refusedByDescription(refusal) {
		return false, nil
	}
	return s.awaitsSignInCheck(ctx, tx, machineID, agentID, mayCheck)
}

// awaitsSignInCheck reports whether the machine still has to answer a check of the current secret
// of the agent's sign-in, and asks for one when mayCheck is set and the secret has none.
func (s *Service) awaitsSignInCheck(ctx context.Context, tx *store.Tx, machineID, agentID string, mayCheck bool) (bool, error) {
	pending, signInID, err := s.signInCheckPending(ctx, tx, machineID, agentID)
	if err != nil || pending || signInID == "" || !mayCheck || s.signIns.CheckSecret == nil {
		return pending, err
	}
	return s.signIns.CheckSecret(ctx, tx, s.commands, machineID, signInID)
}

// signInCheckPending reports whether the machine still has to answer a check of the agent's sign-in
// that is newer than the sign-in's secret. It also returns the sign-in, or empty without one.
func (s *Service) signInCheckPending(ctx context.Context, tx *store.Tx, machineID, agentID string) (bool, string, error) {
	var signInID, harness string
	if err := tx.QueryRow(ctx, "SELECT coalesce(sign_in_id, ''), harness FROM agents WHERE id = $1", agentID).Scan(&signInID, &harness); err != nil {
		return false, "", err
	}
	if signInID == "" || !s.signInsHeld() {
		return false, "", nil
	}
	rows, err := tx.Query(ctx, `
SELECT id FROM link_commands
WHERE machine_id = $1 AND action = 'describe_harness' AND outcome IS NULL AND expires_at > clock_timestamp()
ORDER BY seq DESC`, machineID)
	if err != nil {
		return false, "", err
	}
	commands, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, "", err
	}
	for _, id := range commands {
		command, err := link.PendingHarnessDescription(ctx, tx, machineID, harness, id)
		if err != nil {
			return false, "", err
		}
		if command.GetSignInId() == signInID {
			return true, signInID, nil
		}
	}
	return false, signInID, nil
}

// SettleDescription starts the agents whose automatic resume waited for a check of their sign-in.
// A check reports its result before it settles, and one that expired or was lost has no result.
func (s *Service) SettleDescription(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	if settlement.Command.GetDescribeHarness().GetInstall() && settlement.Outcome == link.OutcomeDone {
		if err := s.beginHarnessRestarts(ctx, tx, settlement.MachineID, settlement.Command.Id); err != nil {
			return err
		}
	}
	if settlement.Command.GetDescribeHarness().GetSignInId() == "" {
		return nil
	}
	return s.startCheckedAgents(ctx, tx, settlement.MachineID)
}

// startCheckedAgents tries the waiting agents of a machine again and asks for no other check, so an
// agent keeps waiting only while a check of its sign-in is open.
func (s *Service) startCheckedAgents(ctx context.Context, tx *store.Tx, machineID string) error {
	ready, err := agentStartsReceived(ctx, tx, machineID)
	if err != nil || !ready {
		return err
	}
	return s.startWaitingAgents(ctx, tx, machineID, false)
}

// signInSubject is the name of a sign-in as the subject of a note, or nil when it has none.
func (s *Service) signInSubject(ctx context.Context, q machines.Querier, signInID *string) (*string, error) {
	if signInID == nil || s.signIns.Name == nil {
		return nil, nil
	}
	name, found, err := s.signIns.Name(ctx, q, *signInID)
	if err != nil || !found {
		return nil, err
	}
	return proto.String(truncateSubject(name)), nil
}

// Only an authentication failure from the current account revision can invalidate
// a registry check. Fence pending results so a late success cannot undo the refusal.
func refuseRegistrySession(ctx context.Context, tx *store.Tx, machineID, id string, revision int64) error {
	tag, err := tx.Exec(ctx, `
UPDATE sign_in_machines m SET state='refused', check_failure=$4, checked_at=clock_timestamp(),
    harness_description=NULL, registry_check_id=NULL
FROM sign_ins s WHERE s.id=$1 AND m.sign_in_id=s.id AND m.machine_id=$2 AND s.enabled
    AND s.registry_id<>'' AND s.document_revision=$3 AND m.session_revision=$3 AND $3>0
    AND m.state<>'signed_out'`, id, machineID, revision, int32(webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED))
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "sign_ins", Key: id, Change: store.Saved}); err != nil {
		return err
	}
	return RecordSignInLeads(ctx, tx, id)
}

type agentSignInOutcome int

const (
	signInStarted agentSignInOutcome = iota
	signInStartRefused
	signInTurnRefused
)

// A successful process start alone cannot verify a registry login. Some adapters
// authenticate only on the first prompt. Only failed starts need a note subject.
func (s *Service) recordAgentOutcome(ctx context.Context, tx *store.Tx, machineID, agentID string, outcome agentSignInOutcome) error {
	if s.signIns.Outcome == nil {
		return nil
	}
	var id string
	var launchRevision int64
	var registry bool
	err := tx.QueryRow(ctx, `SELECT a.sign_in_id,a.sign_in_revision,s.registry_id<>''
FROM agents a JOIN sign_ins s ON s.id=a.sign_in_id WHERE a.id=$1 AND a.machine_id=$2`, agentID, machineID).Scan(&id, &launchRevision, &registry)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if registry {
		if outcome == signInStarted {
			return nil
		}
		err = refuseRegistrySession(ctx, tx, machineID, id, launchRevision)
		// The chat may still have an older session while the selected account
		// already has a working replacement. Discovery can target another account.
		if err == nil && outcome == signInTurnRefused {
			return s.renewRegistryAgents(ctx, tx, machineID, id)
		}
	} else if launchRevision > 0 {
		// A start with an older secret says nothing about the secret that replaced it.
		var standing signInStanding
		if standing, err = s.signInStanding(ctx, tx, machineID, agentID); err == nil && !standing.Replaced {
			err = s.signIns.Outcome(ctx, tx, machineID, id, outcome == signInStarted, nil)
		}
	}
	if err != nil || outcome != signInStartRefused {
		return err
	}
	subject, err := s.signInSubject(ctx, tx, &id)
	if err != nil || subject == nil {
		return err
	}
	// The note of the failed start is the agent's newest note of a failure; its subject names the
	// sign-in, so that the page can open it.
	var number, revision int64
	err = tx.QueryRow(ctx, `
WITH note AS (
    SELECT max(number) AS number FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $3
), next AS (
    UPDATE agents SET thread_revision = thread_revision + 1
    WHERE id = $1 AND EXISTS (SELECT FROM note WHERE number IS NOT NULL) RETURNING thread_revision
)
UPDATE thread_items SET note_subject = $2, revision = (SELECT thread_revision FROM next)
WHERE agent_id = $1 AND number = (SELECT number FROM note) AND EXISTS (SELECT FROM next)
RETURNING number, revision`, agentID, *subject, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)).Scan(&number, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return recordThreadItemChange(ctx, tx, agentID, number, revision)
}

// describedSignIn returns the sign-in that an unsettled description command of the machine names,
// such as a check of the Sign-ins part. A settled command keeps no payload, so a report that comes
// after its settlement names none; the description of the Agents part also keeps its sign-in in
// harness_choices.
func describedSignIn(ctx context.Context, tx *store.Tx, machineID, harness, commandID string) (*string, error) {
	command, err := link.PendingHarnessDescription(ctx, tx, machineID, harness, commandID)
	if err != nil {
		return nil, err
	}
	if command != nil {
		return command.SignInId, nil
	}
	var stored *string
	err = tx.QueryRow(ctx, `
SELECT sign_in_id FROM harness_choices WHERE machine_id = $1 AND harness = $2 AND describe_command_id = $3 AND present`,
		machineID, harness, commandID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return stored, err
}

// Renew when a verified profile becomes available, including after reconnect.
// Routine background rotations leave healthy sessions alone. An explicit login
// replaces older sessions, and a rejected turn can use a newer verified rotation.
func (s *Service) renewRegistryAgents(ctx context.Context, tx *store.Tx, machineID, id string) error {
	rows, err := tx.Query(ctx, `
UPDATE agents a SET sign_in_renewal='waiting'
FROM sign_ins s JOIN sign_in_machines m ON m.sign_in_id=s.id
WHERE s.id=$1 AND s.enabled AND s.registry_id<>'' AND m.machine_id=$2
    AND m.state='works' AND m.session_revision=s.document_revision
    AND m.description_revision=s.document_revision AND m.harness_description IS NOT NULL
    AND a.machine_id=m.machine_id AND a.sign_in_id=s.id AND a.harness=s.harness
    AND a.sign_in_revision>0 AND a.sign_in_revision<s.document_revision
    AND a.state IN ('starting','working','idle') AND a.start_id IS NOT NULL
    AND a.sign_in_renewal IS NULL AND a.handoff_mode IS NULL AND (a.idle_release IS NULL OR a.idle_release='waking')
    AND (a.sign_in_revision<s.revision OR EXISTS (
        SELECT FROM thread_items t WHERE t.agent_id=a.id AND t.turn=a.last_turn
        AND t.kind='note' AND t.note_kind=$3))
RETURNING a.id`, id, machineID, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGNED_OUT))
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, agent := range ids {
		if err := s.renewWhenIdle(ctx, tx, machineID, agent); err != nil {
			return err
		}
	}
	return nil
}

// recordDescribedOutcome records the outcome of a description that ran with a sign-in (rule 40): a
// signed-in description records "Works" and the account that the harness reports, and a
// description that reports signed out records "Refused".
func (s *Service) recordDescribedOutcome(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessDescribed, offered *webv1.HarnessDescription) error {
	if s.signIns.Outcome == nil || report.GetCommandId() == "" {
		return nil
	}
	description := report.GetDescription()
	signedOut := report.GetFailure() == linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT

	signInID, err := describedSignIn(ctx, tx, machineID, report.GetHarness(), report.GetCommandId())
	if err != nil || signInID == nil {
		return err
	}
	// Native profile discovery updates the harness choices. Only a check of
	// the registry account's own revision can report its verification result.
	var registryAccount bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sign_ins WHERE id=$1 AND registry_id<>'')`, *signInID).Scan(&registryAccount); err != nil {
		return err
	}
	if registryAccount {
		command, err := link.PendingHarnessDescription(ctx, tx, machineID, report.Harness, report.CommandId)
		if err != nil {
			return err
		}
		if command.GetAccountRevision() == 0 {
			if offered.GetSignedIn() && command.GetSignInId() == *signInID {
				return s.renewRegistryAgents(ctx, tx, machineID, *signInID)
			}
			return nil
		}
		if signedOut || description != nil && !description.GetSignedIn() {
			return refuseRegistrySession(ctx, tx, machineID, *signInID, int64(command.AccountRevision))
		}
		var data []byte
		if offered.GetSignedIn() {
			data, err = proto.Marshal(offered)
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE sign_in_machines m SET harness_description=coalesce($4,CASE WHEN m.description_revision=$3 THEN m.harness_description END),description_revision=$3 FROM sign_ins s WHERE m.sign_in_id=s.id AND s.id=$1 AND m.machine_id=$2 AND m.session_revision=$3 AND s.document_revision=$3 AND m.state='works'`, *signInID, machineID, command.AccountRevision, data)
		if err != nil {
			return err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "sign_ins", Key: *signInID, Change: store.Saved}); err != nil {
			return err
		}
		if offered.GetSignedIn() {
			return s.renewRegistryAgents(ctx, tx, machineID, *signInID)
		}
		return nil
	}
	if description == nil && !signedOut {
		return nil
	}
	works := description != nil && description.GetSignedIn()
	var account *string
	if works {
		account = description.Account
	}
	if err := s.signIns.Outcome(ctx, tx, machineID, *signInID, works, account); err != nil {
		return err
	}
	// A named account check does not replace the preferred machine choice.
	// Preserve its own inventory so policy can place an explicitly named
	// account even while another account remains preferred.
	var data []byte
	if offered.GetSignedIn() {
		data, err = proto.Marshal(offered)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `
UPDATE sign_in_machines SET harness_description = $3
WHERE machine_id = $1 AND sign_in_id = $2 AND harness = $4 AND state <> 'signed_out'`,
		machineID, *signInID, data, report.Harness)
	return err
}

// validSignInID accepts a lowercase UUID of 36 bytes, the form of a sign-in's identifier.
func validSignInID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := range len(id) {
		switch c := id[i]; {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case (c < '0' || c > '9') && (c < 'a' || c > 'f'):
			return false
		}
	}
	return true
}

// changeAgentSignIn gives the agent another sign-in of its harness, from the Subscription menu of
// the conversation. The sign-in must be enabled and usable on the agent's machine. A final agent
// keeps it for its next start (rule 45). A living agent takes it as it takes a changed secret: after
// its current turn the server ends its start and starts it again on its saved conversation with the
// new sign-in, and the note THREAD_NOTE_KIND_SIGN_IN_RENEWED names it (rule 21). locked reports
// whether the caller holds the lock of the agent's machine.
func (s *Service) changeAgentSignIn(ctx context.Context, tx *store.Tx, agent choicesAgent, signInID string, locked bool) error {
	held, err := s.harnessSignIns(ctx, tx, agent.harness)
	if err != nil {
		return err
	}
	if !held {
		return ErrLeadSignInUnavailable
	}
	choice, ok, err := s.signIns.Usable(ctx, tx, agent.machineID, agent.harness, signInID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrLeadSignInUnavailable
	}
	var current *string
	if err := tx.QueryRow(ctx, "SELECT sign_in_id FROM agents WHERE id = $1", agent.id).Scan(&current); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET owner_sign_in_id = $2 WHERE id = $1 AND owner_harness_default", agent.id, signInID); err != nil {
		return err
	}
	if current != nil && *current == signInID {
		return nil
	}
	if !agent.living() {
		if err := recordStartSignIn(ctx, tx, agent.id, &choice); err != nil {
			return err
		}
		return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agent.id)
	}
	// The living start keeps running with its secret until its turn ends. Revision 0 is below every
	// secret of the new sign-in, so a change of that secret meanwhile only keeps the mark.
	if _, err := tx.Exec(ctx, `
UPDATE agents SET sign_in_id = $2, sign_in_revision = 0, sign_in_renewal = coalesce(sign_in_renewal, 'waiting')
WHERE id = $1`, agent.id, signInID); err != nil {
		return err
	}
	if locked {
		if err := s.renewWhenIdle(ctx, tx, agent.machineID, agent.id); err != nil {
			return err
		}
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agent.id)
}
