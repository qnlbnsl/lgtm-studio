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

// Refusal says why a new agent cannot start on the machine with the sign-in of id, or without an
// id, with any enabled sign-in of the harness. It is empty when a start can be tried, and for a
// harness of which the server holds no sign-in. It names only what is known: a refusal by the
// provider, a check that errored, a sign-in that is signed out there or was never signed in there,
// and an account that its machine has not checked at its current revision.
func Refusal(ctx context.Context, q machines.Querier, machineID, harness, id string) (string, error) {
	all, err := readSignIns(ctx, q, id)
	if err != nil {
		return "", err
	}
	var worst *webv1.SignIn
	var state webv1.SignInMachineState
	var failure webv1.RegistryCheckFailure
	for _, s := range all {
		if id == "" && (s.Harness != harness || !s.Enabled) {
			continue
		}
		there := webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED
		var check webv1.RegistryCheckFailure
		if i := slices.IndexFunc(s.Machines, func(m *webv1.SignInMachine) bool { return m.RunnerId == machineID }); i >= 0 {
			there, check = s.Machines[i].State, s.Machines[i].CheckFailure
		}
		if there == webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS ||
			there == webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED && s.RegistryId == "" {
			return "", nil
		}
		if worst == nil || refusalRank(there) < refusalRank(state) {
			worst, state, failure = s, there, check
		}
	}
	if worst == nil {
		return "", nil
	}
	var machine string
	if err := q.QueryRow(ctx, "SELECT coalesce(nullif(name,''),host_name) FROM machines WHERE id=$1", machineID).Scan(&machine); err != nil {
		return "", err
	}
	name := cmp.Or(harnessNames[worst.Harness], worst.Harness)
	switch state {
	case webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED:
		if worst.RegistryId != "" && failure != webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED {
			return "The check of the " + name + " sign-in " + worst.Name + " errored on " + machine + ".", nil
		}
		return name + " is signed out on " + machine + ". The provider refused the sign-in " + worst.Name + ".", nil
	case webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT:
		return name + " is signed out on " + machine + ".", nil
	case webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NO_SESSION:
		return name + " was never signed in on " + machine + ".", nil
	}
	return "The " + name + " sign-in " + worst.Name + " is not checked on " + machine + " yet.", nil
}

// refusalRank puts the state that says most about a harness first.
func refusalRank(state webv1.SignInMachineState) int {
	return slices.Index([]webv1.SignInMachineState{
		webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED,
		webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED,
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
		Outcome: RecordOutcome, RecheckRegistry: recheckRegistry, Standing: standing, CheckSecret: checkSecret, Usage: usage, Refusal: Refusal,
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
