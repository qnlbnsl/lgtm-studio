package projects

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// leadLaunch is the first start of a project's lead, whose project, run and row exist.
type leadLaunch struct {
	kind, folderID, repositoryID string
	lead                         *webv1.Agent
	start                        *linkv1.StartAgent
	ownerChat                    bool
	// ready completes the start just before it is queued.
	ready func(*linkv1.StartAgent) error
}

// waitForPlace stores the start of a project's lead until the machine has a place and has answered about
// the sign-in. What neither changes is checked now, so the owner hears it at once.
func (s *Service) waitForPlace(ctx context.Context, tx *store.Tx, l leadLaunch, reason string) error {
	check := proto.CloneOf(l.start)
	var err error
	if check.MapTools, err = s.agents.MapToolsAtStart(ctx, tx, l.lead.ProjectId); err != nil {
		return err
	}
	if _, err := workflow.Equip(ctx, tx, check, ""); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET holds_folder = false WHERE id = $1", l.lead.Id); err != nil {
		return err
	}
	start, err := proto.Marshal(l.start)
	if err != nil {
		return err
	}
	return s.stages.FirstStartWaits(ctx, tx, l.lead.ProjectId, l.lead.Id, l.lead.RunnerId, start, reason)
}

// LeadRefresher reads the row of a lead whose first start waited, and chooses its model and its account
// again, because both can have changed since. The Agents part implements it.
type LeadRefresher interface {
	RefreshWaitingLead(ctx context.Context, tx *store.Tx, leadID string) (lead *webv1.Agent, ownerChat bool, err error)
	// ModelListArrives reports whether the machine still has to describe the harness of a start.
	ModelListArrives(ctx context.Context, tx *store.Tx, machineID, harness string) (bool, error)
}

// LaunchFirst stages the start of a project's lead that waited for a place. The caller holds the lock of
// the machine. A shortage that can pass is a refusal with Passes, which keeps the start in the queue.
func (s *Service) LaunchFirst(ctx context.Context, tx *store.Tx, w workflow.QueuedStart) error {
	keep := func(sentence string) error {
		return &workflow.Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL, Sentence: sentence, Passes: true}
	}
	machine, err := s.registry.Get(ctx, tx, w.MachineID)
	if err != nil {
		return err
	}
	var facts linkv1.Facts
	if err := proto.Unmarshal(machine.Facts, &facts); err != nil {
		return err
	}
	held, err := s.agents.CountHeldLeads(ctx, tx, machine.ID)
	if err != nil {
		return err
	}
	if held >= facts.GetAgentLimit() {
		return keep(errProjectAgentLimit.Error())
	}
	if !machine.IsolationWorks() {
		return keep(isolationUnavailable(machine.Name).Error())
	}
	l := leadLaunch{start: &linkv1.StartAgent{}, ready: func(*linkv1.StartAgent) error { return nil }}
	if err := proto.Unmarshal(w.Request, l.start); err != nil {
		return err
	}
	var folderHeld bool
	err = tx.QueryRow(ctx, `
SELECT p.kind, p.folder_id, p.repository_id, f.held_by_agent_id IS NOT NULL OR EXISTS (SELECT FROM folder_holds h WHERE h.folder_id = f.id)
FROM projects p JOIN repository_folders f ON f.id = p.folder_id
WHERE p.lead_agent_id = $1 AND NOT p.archived AND NOT p.deleted`, w.LeadID).Scan(&l.kind, &l.folderID, &l.repositoryID, &folderHeld)
	if errors.Is(err, pgx.ErrNoRows) {
		return &workflow.Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED, Sentence: "The project or its folder on the machine is gone."}
	}
	if err != nil {
		return err
	}
	if folderHeld && l.kind == projectKindRepository {
		return keep(errProjectFolderHeld.Error())
	}
	refresher, ok := s.agents.(LeadRefresher)
	if !ok {
		return errProjectStartNotReady
	}
	if l.lead, l.ownerChat, err = refresher.RefreshWaitingLead(ctx, tx, w.LeadID); err == nil {
		if !selection.IsolationAllows(l.lead.Harness, l.lead.PermissionLevel == webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, machine.LastIsolation()) {
			return keep(isolationUnavailable(machine.Name).Error())
		}
		l.start.Harness, l.start.ModelId, l.start.EffortId, l.start.SignInId = l.lead.Harness, l.lead.ModelId, l.lead.EffortId, l.lead.SignInId
		if l.lead.RunMode == webv1.RunMode_RUN_MODE_INTERACTIVE {
			startInteractive(l.start, l.lead)
		}
		l.start.PermissionLevel = linkv1.PermissionLevel(linkv1.PermissionLevel_value[l.lead.PermissionLevel.String()])
		if _, err = tx.Exec(ctx, "UPDATE agents SET holds_folder = true, created_at = clock_timestamp() WHERE id = $1", w.LeadID); err != nil {
			return err
		}
		err = s.launchLead(ctx, tx, l)
	}
	if waits := (*LeadWaits)(nil); errors.As(err, &waits) {
		return keep(waits.Reason)
	}
	if failure := firstStartFailure(err); failure != "" {
		sentence, problem := workflow.StartProblem(ctx, tx, w, cmp.Or(unavailableReason(err), err.Error()))
		if problem != nil {
			return problem
		}
		// A description of the machine that is on its way can still offer the choice, and its command expires.
		// After it, nothing but the owner changes the answer, so the start ends and the owner chooses again.
		if arrives, problem := refresher.ModelListArrives(ctx, tx, w.MachineID, l.lead.GetHarness()); problem != nil {
			return problem
		} else if arrives {
			return keep(sentence)
		}
		return &workflow.Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE, Sentence: sentence, Failure: failure}
	}
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: w.LeadID, Change: store.Saved})
}

// firstStartFailure is the failure reason of a lead that the machine does not offer what it needs, or empty.
func firstStartFailure(err error) string {
	switch {
	case errors.Is(err, ErrLeadChoiceUnavailable):
		return "model_unavailable"
	case errors.Is(err, ErrLeadSignInUnavailable):
		return "account_changed"
	case errors.Is(err, selection.ErrLevelNotOffered):
		return "level_not_offered"
	}
	return ""
}

// unavailableReason is what Studio knows about a choice that the machine does not offer, or empty.
func unavailableReason(err error) string {
	var known *LeadUnavailable
	if errors.As(err, &known) {
		return known.Reason
	}
	return ""
}

func startInteractive(start *linkv1.StartAgent, lead *webv1.Agent) {
	start.RunMode = linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE
	start.TerminalId = &lead.Id
	start.WriterFence = 1
}

// firstChoiceProblem names the step, the profile and the choice of a first start that the machine does not
// offer. A workflow with phases has no first step to name, and keeps the plain refusal.
func firstChoiceProblem(ctx context.Context, tx *store.Tx, projectID string, lead *webv1.Agent, machine string, err error) error {
	if !errors.Is(err, ErrLeadChoiceUnavailable) {
		return err
	}
	choice := []string{lead.GetHarness()}
	if lead.ModelId != nil {
		choice = append(choice, "the model "+lead.GetModelId())
	}
	if lead.EffortId != nil {
		choice = append(choice, "the effort "+lead.GetEffortId())
	}
	cause := cmp.Or(unavailableReason(err), err.Error())
	if unavailableReason(err) == "" && lead.GetHarness() != "" {
		cause = "The machine does not offer " + strings.Join(choice, " with ") + "."
	}
	sentence, problem := workflow.FirstStartProblem(ctx, tx, projectID, machine, cause)
	switch {
	case problem != nil:
		return problem
	case sentence == "":
		return err
	}
	return &workflow.Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE, Sentence: sentence}
}

// launchLead stages the start of a project's lead with what the machine, the owner's settings and the
// workflow give it at this moment.
func (s *Service) launchLead(ctx context.Context, tx *store.Tx, l leadLaunch) error {
	lead, start, id, machineID := l.lead, l.start, l.lead.ProjectId, l.lead.RunnerId
	var err error
	// A lead, also an import lead, reads the saved Architecture map with the owner's consent. The
	// repository agent does not, because its project is of the kind repository (issue 2447).
	if start.MapTools, err = s.agents.MapToolsAtStart(ctx, tx, id); err != nil {
		return err
	}
	if governed, ok := s.agents.(interface {
		LeadLaunchPolicy(*webv1.Agent) (*webv1.ModelLaunchPolicy, error)
	}); ok {
		if l.ownerChat {
			if err = tx.QueryRow(ctx, "SELECT sign_in_revision FROM agents WHERE id=$1 AND owner_harness_default", lead.Id).Scan(&start.OwnerAccountRevision); err != nil {
				return err
			}
		} else {
			start.LaunchPolicy, err = governed.LeadLaunchPolicy(lead)
		}
		if err != nil {
			return err
		}
	}
	if !l.ownerChat {
		if offered, err := s.agents.OfferedLevels(ctx, tx, machineID, lead.Harness); err != nil {
			return err
		} else if !offered.Offers(lead.PermissionLevel) {
			return selection.ErrLevelNotOffered
		}
	}
	var instructions roles.Instructions
	var plan roles.StartPlan
	// The lead gets the prompt and the tools of its place in the workflow.
	var pinned string
	if s.stages != nil {
		if pinned, err = workflow.Equip(ctx, tx, start, ""); err != nil {
			return err
		}
	}
	if s.roles != nil {
		// The repository agent is stored as a lead, and its instructions are those of its own role.
		role := lead.Role
		if l.kind == projectKindRepository {
			role = webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT
		}
		// With the part of agent files, the lead's instructions carry the owner's text of its role
		// and the guardrail text of its project, and its start the hash of its agent files. Stage 2,
		// part 10.
		if instructions, plan, err = s.roles.ComposeStart(ctx, tx, role, lead.Name, id, lead.Harness, start, pinned); err != nil {
			return err
		}
	}
	// The lead's start carries the account that pushes for the project and the removal of agent
	// credits. Stage 2, part 9, sprint B.
	git, err := s.gitChoice(ctx, tx, id)
	if err != nil {
		return err
	}
	start.GitIdentity, start.RemoveCredits = git.Identity, git.RemoveCredits
	// The lead's start expects the account that the machine's harness is bound to now.
	binding, binds := s.commands.(accountStartBinding)
	if binds {
		if err := binding.PrepareAgentStart(ctx, tx, machineID, start); err != nil {
			return err
		}
	}
	if err := l.ready(start); err != nil {
		return err
	}
	command := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
	startID, err := s.commands.EnqueueCommand(ctx, tx, machineID, command, s.limits.ProjectStart)
	if errors.Is(err, link.ErrAgentStartsNotReady) {
		return errProjectStartNotReady
	}
	if err != nil {
		return err
	}
	if binds {
		if err := binding.AgentStartEnqueued(ctx, tx, machineID, startID, start); err != nil {
			return err
		}
	}
	if s.roles != nil {
		if err := roles.SaveStart(ctx, tx, instructions, plan, machineID, lead.Id, startID); err != nil {
			return err
		}
	}
	if l.kind == projectKindRepository {
		if err := ReserveLeadFolder(ctx, tx, l.folderID, lead.Id, startID); err != nil {
			return err
		}
		if err := refreshEarlierLeads(ctx, tx, l.folderID, id); err != nil {
			return err
		}
		// A set-up that failed because its agent was refused ends when the agent starts.
		if tag, err := tx.Exec(ctx, "DELETE FROM repository_setups WHERE repository_id = $1 AND state = 'failed'", l.repositoryID); err != nil {
			return err
		} else if tag.RowsAffected() > 0 {
			if err := recordRepository(ctx, tx, l.repositoryID); err != nil {
				return err
			}
		}
	}
	if err := s.agents.BindLeadStart(ctx, tx, lead.Id, startID); err != nil {
		return err
	}
	if start.ImportLead && start.OpeningTurn == 0 && start.Goal == "" {
		// The checkout and its map can start without a model turn.
		_, err := tx.Exec(ctx, "UPDATE agents SET start_without_turn=true WHERE id=$1 AND start_id=$2", lead.Id, startID)
		return err
	}
	if s.stages != nil {
		if err := s.stages.FirstStartQueued(ctx, tx, id, lead.Id, startID, int64(start.GetOpeningTurn())); err != nil {
			return err
		}
	}
	return nil
}
