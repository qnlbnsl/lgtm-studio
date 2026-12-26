package signins

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// choiceColumns read a sign-in with whether it can be used on the machine of $1, and whether it is
// marked there for new agents. A token serves every machine, and a session serves its own.
const choiceColumns = `s.id, s.name,
    CASE WHEN s.document_revision>0 THEN s.document_revision
         WHEN NOT s.sync_session AND s.harness = 'antigravity' AND s.kind = 'subscription' THEN coalesce(m.session_revision, 0)
         ELSE s.revision END,
    CASE WHEN s.document_revision>0 AND m.state='signed_out' THEN false
         WHEN s.registry_id <> '' THEN coalesce(s.document_revision>0 AND m.state='works' AND m.session_revision=s.document_revision,false)
         ELSE s.has_token OR coalesce(m.has_session,false) END, coalesce(m.preferred, false)`

const choiceFrom = ` FROM sign_ins AS s
JOIN machines AS host ON host.id = $1 AND host.approval = 'approved' AND host.runs_agents
LEFT JOIN sign_in_machines AS m ON m.sign_in_id = s.id AND m.machine_id = $1`

// chosen is a sign-in with its standing on one machine.
type chosen struct {
	choice    agents.SignInChoice
	usable    bool
	preferred bool
}

func scanChosen(row pgx.Row) (chosen, error) {
	var c chosen
	err := row.Scan(&c.choice.ID, &c.choice.Name, &c.choice.Revision, &c.usable, &c.preferred)
	return c, err
}

// Held reports whether the server holds a sign-in of the harness. A harness of which it holds none
// starts without a sign-in, and the harness then reports itself signed out on the machine.
func Held(ctx context.Context, q machines.Querier, harness string) (bool, error) {
	var held bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sign_ins WHERE harness = $1)`, harness).Scan(&held)
	return held, err
}

// Usable returns the sign-in when it belongs to the harness, is enabled, and can be used on the
// machine (rules 10 and 45).
func Usable(ctx context.Context, q machines.Querier, machineID, harness, id string) (agents.SignInChoice, bool, error) {
	if !lowerUUID.MatchString(id) {
		return agents.SignInChoice{}, false, nil
	}
	c, err := scanChosen(q.QueryRow(ctx, `SELECT `+choiceColumns+choiceFrom+`
WHERE s.id = $2 AND s.harness = $3 AND s.enabled`, machineID, id, harness))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !c.usable) {
		return agents.SignInChoice{}, false, nil
	}
	if err != nil {
		return agents.SignInChoice{}, false, err
	}
	return c.choice, true, nil
}

// Candidates returns the enabled sign-ins of the harness that can be used on the machine, in the
// order of the harness (rule 43).
func Candidates(ctx context.Context, q machines.Querier, machineID, harness string) ([]agents.SignInChoice, error) {
	all, err := standings(ctx, q, machineID, harness)
	if err != nil {
		return nil, err
	}
	var out []agents.SignInChoice
	for _, c := range all {
		if c.usable {
			out = append(out, c.choice)
		}
	}
	return out, nil
}

// Preferred returns the preferred sign-in of the harness on the machine (rule 8): the one marked
// for new agents there while it is enabled and usable there, and otherwise the first enabled
// sign-in in the order that can be used there.
func Preferred(ctx context.Context, q machines.Querier, machineID, harness string) (agents.SignInChoice, bool, error) {
	all, err := standings(ctx, q, machineID, harness)
	if err != nil {
		return agents.SignInChoice{}, false, err
	}
	for _, c := range all {
		if c.usable && c.preferred {
			return c.choice, true, nil
		}
	}
	for _, c := range all {
		if c.usable {
			return c.choice, true, nil
		}
	}
	return agents.SignInChoice{}, false, nil
}

// standings reads every enabled sign-in of the harness with its standing on the machine.
func standings(ctx context.Context, q machines.Querier, machineID, harness string) ([]chosen, error) {
	rows, err := q.Query(ctx, `SELECT `+choiceColumns+choiceFrom+`
WHERE s.harness = $2 AND s.enabled ORDER BY s.position`, machineID, harness)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []chosen
	for rows.Next() {
		c, err := scanChosen(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Name returns the name of a sign-in, and false when it no longer exists.
func Name(ctx context.Context, q machines.Querier, id string) (string, bool, error) {
	var name string
	err := q.QueryRow(ctx, `SELECT name FROM sign_ins WHERE id = $1`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

// Revision returns the revision of a sign-in's secret, and false when it no longer exists.
func Revision(ctx context.Context, q machines.Querier, id string) (int64, bool, error) {
	var revision int64
	err := q.QueryRow(ctx, `SELECT revision FROM sign_ins WHERE id = $1`, id).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return revision, err == nil, err
}

// standing returns the outcome of a sign-in's current secret on a machine, because every new secret
// resets the outcome. A registry account counts only for the revision that the machine holds. The
// revision is the one that a replacement raises, and it is 0 for a sign-in that no longer exists.
func standing(ctx context.Context, q machines.Querier, machineID, id string) (string, int64, error) {
	state, revision := "not_checked", int64(0)
	err := q.QueryRow(ctx, `
SELECT CASE WHEN m.state = 'works' AND s.registry_id <> '' AND m.session_revision <> s.document_revision THEN 'not_checked'
            ELSE coalesce(m.state, 'not_checked') END,
       CASE WHEN s.document_revision = 0 AND NOT s.sync_session AND s.harness = 'antigravity' AND s.kind = 'subscription'
            THEN coalesce(m.session_revision, 0) ELSE s.revision END
FROM sign_ins s LEFT JOIN sign_in_machines m ON m.sign_in_id = s.id AND m.machine_id = $1
WHERE s.id = $2`, machineID, id).Scan(&state, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return "not_checked", 0, nil
	}
	return state, revision, err
}

// harnessNames are the names of the harnesses in the reasons of a refused start.
var harnessNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "antigravity": "Antigravity CLI", "cursor": "Cursor", "opencode": "OpenCode"}

// StartStanding returns what is known about the sign-in of id for a new agent on the machine, or
// without an id, about every enabled sign-in of the harness. Only a known refusal refuses: one by the
// provider, a sign-in that is signed out there, one that was never signed in there, and a named one that
// is gone. An account whose machine still owes an answer, and a check that errored, refuse nothing. One
// sign-in that can be tried is enough for the harness, and a harness whose sign-ins are all turned off has
// none. A harness of which the server holds no sign-in has no refusal.
func StartStanding(ctx context.Context, q machines.Querier, machineID, harness, id string) (agents.StartStanding, error) {
	var out agents.StartStanding
	all, err := readSignIns(ctx, q, id)
	if err != nil {
		return out, err
	}
	var machine string
	if err := q.QueryRow(ctx, "SELECT coalesce(nullif(name,''),host_name) FROM machines WHERE id=$1", machineID).Scan(&machine); err != nil {
		return out, err
	}
	if id != "" && (len(all) == 0 || !all[0].Enabled) {
		out = agents.StartStanding{SignInID: id, Harness: harness, Gone: true, Refused: "The sign-in of this start was removed."}
		if len(all) > 0 {
			out.Harness, out.Refused = all[0].Harness, "The sign-in "+all[0].Name+" is turned off."
		}
		return out, nil
	}
	var refused *webv1.SignIn
	var worst webv1.SignInMachineState
	usable, off := false, false
	for _, s := range all {
		if id == "" && (s.Harness != harness || !s.Enabled) {
			off = off || s.Harness == harness
			continue
		}
		there := &webv1.SignInMachine{State: webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED}
		if i := slices.IndexFunc(s.Machines, func(m *webv1.SignInMachine) bool { return m.RunnerId == machineID }); i >= 0 {
			there = s.Machines[i]
		}
		if signedIn, err := hasCredential(ctx, q, s); err != nil {
			return out, err
		} else if !signedIn && refusalRank(there.State) < 0 {
			there.State = webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NO_SESSION
		}
		if refusalRank(there.State) >= 0 && !checkErrored(s, there) {
			if refused == nil || refusalRank(there.State) < refusalRank(worst) {
				refused, worst = s, there.State
			}
			continue
		}
		usable = true
		waits, err := awaitedAnswer(ctx, q, s, there, machine)
		if err != nil {
			return out, err
		}
		if waits != "" && out.Waits == "" {
			out = agents.StartStanding{SignInID: s.Id, Harness: s.Harness, Waits: waits}
		}
	}
	if !usable && refused == nil && off {
		return agents.StartStanding{Harness: harness, Refused: harnessName(harness) + " has no sign-in that is turned on."}, nil
	}
	if usable || refused == nil {
		return out, nil
	}
	name := harnessName(refused.Harness)
	out = agents.StartStanding{SignInID: refused.Id, Harness: refused.Harness}
	switch worst {
	case webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED:
		out.Refused = name + " is signed out on " + machine + ". The provider refused the sign-in " + refused.Name + "."
	case webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT:
		out.Refused = name + " is signed out on " + machine + "."
	default:
		out.Refused = name + " was never signed in on " + machine + "."
	}
	return out, nil
}

func harnessName(id string) string { return cmp.Or(harnessNames[id], id) }

// hasCredential reports whether an account of the registry was ever signed in. Studio checks an account only
// after its first sign-in (reconcileRegistryMachine), so no answer about one without a document comes.
func hasCredential(ctx context.Context, q machines.Querier, s *webv1.SignIn) (bool, error) {
	if s.RegistryId == "" {
		return true, nil
	}
	var signedIn bool
	err := q.QueryRow(ctx, "SELECT document_revision > 0 FROM sign_ins WHERE id=$1", s.Id).Scan(&signedIn)
	return signedIn, err
}

// checkErrored reports a check of an account that ended before the provider answered.
func checkErrored(s *webv1.SignIn, there *webv1.SignInMachine) bool {
	return there.State == webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED && s.RegistryId != "" &&
		there.CheckFailure != webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED
}

// awaitedAnswer names the answer that a machine still owes about an account: whether it works there, or
// its list of models. Studio asks for both by itself (reconcileRegistryMachine). A sign-in that is no
// account of the registry is tried without an answer.
func awaitedAnswer(ctx context.Context, q machines.Querier, s *webv1.SignIn, there *webv1.SignInMachine, machine string) (string, error) {
	if s.RegistryId == "" {
		return "", nil
	}
	if checkErrored(s, there) {
		return "The check of the sign-in " + s.Name + " errored on " + machine + ".", nil
	}
	if there.State == webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
		var listed bool
		if err := q.QueryRow(ctx, `SELECT m.harness_description IS NOT NULL AND m.description_revision=s.document_revision
FROM sign_ins s JOIN sign_in_machines m ON m.sign_in_id=s.id WHERE s.id=$1 AND m.machine_id=$2`, s.Id, there.RunnerId).Scan(&listed); err != nil || listed {
			return "", err
		}
		if !slices.Contains([]string{HarnessClaude, HarnessCodex, HarnessCursor, HarnessAntigravity}, s.Harness) {
			return "", nil
		}
	}
	return "The sign-in " + s.Name + " is being checked on " + machine + ".", nil
}

// refusalRank puts the refusal that says most about a harness first, and is negative for a state that refuses nothing.
func refusalRank(state webv1.SignInMachineState) int {
	return slices.Index([]webv1.SignInMachineState{
		webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED,
		webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT,
		webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NO_SESSION,
	}, state)
}

// checkSecret asks a machine to check a sign-in whose current secret it has not checked, such as a
// new token of a sign-in that is not the preferred one there. It reports whether it asked.
func checkSecret(ctx context.Context, tx *store.Tx, commands agents.CommandLink, machineID, id string) (bool, error) {
	r, err := readRecord(ctx, tx, id)
	if errors.Is(err, errNoSignIn) {
		return false, nil
	}
	if err != nil || !r.enabled {
		return false, err
	}
	row, found, err := readMachineRow(ctx, tx, id, machineID)
	if err != nil || found && row.state != "not_checked" || !r.hasToken && !row.hasSession {
		return false, err
	}
	if eligible, err := agentMachine(ctx, tx, machineID); err != nil || !eligible {
		return false, err
	}
	return true, enqueueSignInCheck(ctx, tx, commands, machineID, r)
}

// AgentHooks returns the answers of this part that the Agents part needs for each start, each
// description and each report of a machine. usage reads the usage account of a sign-in as a
// machine sees it; nil excludes nothing.
func AgentHooks(usage agents.SignInUsageFunc) agents.SignInHooks {
	return agents.SignInHooks{
		Held: Held, Usable: Usable, Preferred: Preferred, Candidates: Candidates, Name: Name,
		Outcome: RecordOutcome, RecheckRegistry: recheckRegistry, Standing: standing, CheckSecret: checkSecret, Usage: usage, StartStanding: StartStanding,
	}
}

// ConnectAgents installs the Agents part's side of this part's hooks: the stop of a removed
// sign-in's agents (rule 12), the new start of an agent whose sign-in's secret changed (rule 21),
// and whether the current start of a machine's agent received a sign-in (rule 16).
func (s *Service) ConnectAgents(service *agents.Service) {
	s.SetStopAgents(service.StopSignInAgents)
	s.SetSecretChanged(func(ctx context.Context, tx *store.Tx, id string) error {
		revision, found, err := Revision(ctx, tx, id)
		if err != nil || !found {
			return err
		}
		return service.SignInSecretChanged(ctx, tx, id, revision)
	})
	s.machineSecretChanged = service.MachineSignInSecretChanged
	s.SetCurrentStart(service.CurrentStartHolds)
	s.refreshDescription = service.RefreshHarnessSignIn
	s.prepareProfile = service.PrepareRegistryProfile
}
