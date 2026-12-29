package board

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/titles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The teams of a project. Stage 1, part 3, sprint B.
//
// Each lead has a team, and a team's identifier is its lead's. The project lead's team is named
// after the project, needs no row, and holds every sprint of the project that no team of a team
// lead holds. Only the project lead starts a team lead, for one sprint. The team lead's team is
// "Team 1", "Team 2" and so on, holds that sprint, and has a row in teams. When the owner deletes
// such a team, its sprints return to the project lead's team.

// topicTeams is the topic of the change feed for WatchTeams, scoped by the project.
const topicTeams = "teams"

// roleTeamLead is the stored role of a team lead.
const roleTeamLead = "team_lead"

// maxTeamBriefBytes is the largest first message of a team lead, as StartWorker allows.
const maxTeamBriefBytes = 32_768

var errTeamTaskElsewhere = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_UNKNOWN,
	"The task belongs to a sprint of another team. A worker takes the tasks of its own team's sprints.")

// inTeamOf returns the SQL condition that the sprint in sprintColumn belongs to the team of the lead
// in leadParam: a sprint of the team lead's team, or, for the project lead, a sprint that no team of
// a team lead holds. A deleted team holds no sprint. The caller restricts the sprint's project.
func inTeamOf(sprintColumn, leadParam string) string {
	return `(EXISTS (SELECT 1 FROM teams tm WHERE tm.id = ` + leadParam + ` AND NOT tm.deleted AND ` + sprintColumn + ` = ANY(tm.sprint_ids))
    OR (NOT EXISTS (SELECT 1 FROM teams tm WHERE tm.id = ` + leadParam + `)
        AND NOT EXISTS (SELECT 1 FROM teams tm WHERE NOT tm.deleted AND ` + sprintColumn + ` = ANY(tm.sprint_ids))))`
}

// sprintInTeam reports whether a sprint belongs to the team of a lead.
func sprintInTeam(ctx context.Context, q querier, leadID, sprintID string) (bool, error) {
	var in bool
	err := q.QueryRow(ctx, "SELECT "+inTeamOf("$2::text", "$1::text"), leadID, sprintID).Scan(&in)
	return in, err
}

// sprintTeam returns the team of a sprint: the team of a team lead that holds it, or the project
// lead's team.
func sprintTeam(ctx context.Context, q querier, sprintID string) (string, error) {
	var team string
	err := q.QueryRow(ctx, `
SELECT coalesce((SELECT tm.id FROM teams tm WHERE NOT tm.deleted AND $1 = ANY(tm.sprint_ids) LIMIT 1),
    (SELECT p.lead_agent_id FROM sprints s JOIN projects p ON p.id = s.project_id WHERE s.id = $1), '')`,
		sprintID).Scan(&team)
	return team, err
}

// ActiveSprintLead returns the current lead or an empty identifier while the lead is down.
func ActiveSprintLead(ctx context.Context, q querier, sprintID string) (string, error) {
	id, err := sprintTeam(ctx, q, sprintID)
	if err != nil || id == "" {
		return "", err
	}
	lead, err := ReadAgent(ctx, q, id)
	if err != nil || lead.Ended() {
		return "", err
	}
	return id, nil
}

// errOtherTeam is the refusal of a team lead that acts on a sprint of another team.
func errOtherTeam(sprintLabel string) error {
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD,
		"Sprint "+sprintLabel+" belongs to another team. A team lead acts only on the sprints of its team.")
}

// CheckTeamSprint refuses a team lead's tool that names a sprint of another team. It allows every
// call of another agent, and a sprint that the project does not have, which the tool refuses
// itself.
func CheckTeamSprint(ctx context.Context, q querier, callerID, sprintID string) error {
	caller, err := ReadAgent(ctx, q, callerID)
	if err != nil || caller.Role != roleTeamLead {
		return err
	}
	sprint, found, err := readSprint(ctx, q, caller.ProjectID, sprintID)
	if err != nil || !found {
		return err
	}
	return checkTeamSprint(ctx, q, caller, sprint)
}

// CheckTeamTask refuses a team lead's tool that names a task of another team's sprint, as
// CheckTeamSprint does for a sprint.
func CheckTeamTask(ctx context.Context, q querier, callerID, taskID string) error {
	caller, err := ReadAgent(ctx, q, callerID)
	if err != nil || caller.Role != roleTeamLead {
		return err
	}
	task, found, err := readTask(ctx, q, caller.ProjectID, taskID)
	if err != nil || !found {
		return err
	}
	sprint, found, err := readSprint(ctx, q, caller.ProjectID, task.SprintID)
	if err != nil || !found {
		return err
	}
	return checkTeamSprint(ctx, q, caller, sprint)
}

func checkTeamSprint(ctx context.Context, q querier, caller Agent, sprint sprintRow) error {
	in, err := sprintInTeam(ctx, q, caller.ID, sprint.ID)
	if err != nil {
		return err
	}
	if !in {
		return errOtherTeam(sprint.label())
	}
	return nil
}

var errTeamLeadTakesNoTask = invalid("A team lead takes no task. The workers of its team take them.")

// checkAssignTeam refuses a lead's start or assignment on a task of another team's sprint.
func checkAssignTeam(ctx context.Context, q querier, lead Agent, task taskRow) error {
	in, err := sprintInTeam(ctx, q, lead.ID, task.SprintID)
	switch {
	case err != nil:
		return err
	case in:
		return nil
	case lead.Role == roleTeamLead:
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD,
			"The task belongs to a sprint of another team. A team lead acts only on the sprints of its team.")
	default:
		return invalid("The task belongs to the sprint of a team lead, whose workers take it.")
	}
}

// checkClaimTeam refuses a worker's claim of a task of another team's sprint.
func checkClaimTeam(ctx context.Context, q querier, worker Agent, task taskRow) error {
	in, err := sprintInTeam(ctx, q, worker.LeadID, task.SprintID)
	if err != nil {
		return err
	}
	if !in {
		return errTeamTaskElsewhere
	}
	return nil
}

// CheckTeamStart returns the refusal that stops a lead from starting a team lead for a sprint,
// before the team lead exists. Only the project lead starts a team lead. The sprint is a sprint of
// the project that is not done, and that no team lead leads while it works.
func (b *Board) CheckTeamStart(ctx context.Context, tx *store.Tx, leadID, sprintID string) error {
	lead, p, err := b.callerLead(ctx, tx, leadID)
	if err != nil {
		return err
	}
	if lead.ID != p.LeadID {
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD, "Only the project lead starts a team lead.")
	}
	sprint, found, err := readSprint(ctx, tx, p.ID, sprintID)
	if err != nil {
		return err
	}
	if !found {
		return errSprintUnkown
	}
	if sprint.Lane == webv1.SprintLane_SPRINT_LANE_DONE {
		return invalid("Sprint " + sprint.label() + " is done, so it gets no team lead.")
	}
	if p.Import {
		if w, err := workflow.Kept(ctx, tx, sprint.Workflow); err != nil {
			return err
		} else if paused, err := importReviewPause(ctx, tx, sprint.ID, w, ""); err != nil {
			return err
		} else if paused {
			return invalid(importPaused + "Wait for the owner’s review decision.")
		}
		if sprint.PhaseID == "verify" {
			return invalid("This deliverable is awaiting an independent reviewer.")
		}
		if err := checkImportOrder(ctx, tx, sprint); err != nil {
			return err
		}
	}
	var leading string
	err = tx.QueryRow(ctx, `
SELECT tm.name FROM teams tm JOIN agents a ON a.id = tm.id
WHERE NOT tm.deleted AND $1 = ANY(tm.sprint_ids) AND a.state NOT IN ('stopped', 'failed')
    AND NOT `+closingAgent, sprint.ID).Scan(&leading)
	switch {
	case err == nil:
		return invalid(leading + " leads sprint " + sprint.label() + ", and its team lead has not ended.")
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	return nil
}

// TeamBrief composes the first message of a team lead: the sprint that it leads with its goal,
// phase and plan, followed by the project lead's words when it wrote any. The plan is cut so that
// the message stays within 32,768 bytes.
func TeamBrief(ctx context.Context, q querier, sprintID, words string) (string, error) {
	sprint, found, err := readSprint(ctx, q, "", sprintID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errSprintUnkown
	}
	var goal, plan string
	var importing bool
	var planPath *string
	if err := q.QueryRow(ctx, "SELECT s.goal,s.plan,s.plan_path,p.import_request_id IS NOT NULL FROM sprints s JOIN projects p ON p.id=s.project_id WHERE s.id=$1", sprint.ID).Scan(&goal, &plan, &planPath, &importing); err != nil {
		return "", err
	}
	w, err := workflow.Kept(ctx, q, sprint.Workflow)
	if err != nil && !errors.Is(err, workflow.ErrNoCopy) {
		return "", err
	}
	var head strings.Builder
	if importing {
		open, err := importOpenTasks(ctx, q, sprint.ID, "", 4096)
		if err != nil {
			return "", err
		}
		head.WriteString(open)
		targetPhase := "done"
		if workflow.Phase(w, "verify") != nil {
			targetPhase = "verify"
		}
		if sprint.PhaseID == "queued" {
			sprint.PhaseID = importStartPhase(w)
		}
		if importStartPhase(w) == "inventory" {
			history, err := executionBrief(ctx, q, sprint.ID)
			if err != nil {
				return "", err
			}
			head.WriteString("Follow the current phase. Use move_sprint in order: inventory to decompose to execute to collect to verify. Do not skip ahead. A reviewer checks any Solo: justification. Resume unfinished tasks under their original task_id. For a repair after integration, use add_tasks and complete an independent review of the repair task. Never switch to solo work to bypass review. Use the team channel for blockers and Leads for shared records. Reuse verified tasks and retest affected paths on repairs.\n" + workflow.Phase(w, sprint.PhaseID).GetSteps() + "\n" + cut(history, maxInventoryBytes+maxOutputBytes+80) + "\n")
		}
		preview, err := importPreviewInstructions(ctx, q, sprint.ProjectID)
		if err != nil {
			return "", err
		}
		head.WriteString(preview)
		head.WriteString("Omit permission_level for builders. If read-only access blocks a build, pause that assignment and report it to the import lead. Only the owner can change the setting. Only Now cells are assigned during import. As you go defers test proposals until first use and screen capture until before the first edit. Skip excludes the cell. Only the Import lead finishes the import and files the report. For a separate design file, call record_design on the committed file before using openpencil in the same worktree. Sample pages can follow. For [design:path], leave the original unchanged. Ask before every change allows registration and inspection of .fig and .pen files. Omit base_sha256 for inspection. For [design-edit:path], OpenPencil saves only .fig files and checks permission to edit without a prompt on each save. If blocked, pause the edit and report it to the import lead for an owner decision. After editing a separate design file, commit it and register it again. Only the Import lead commits and registers the shared drawing.\n")
		head.WriteString("The Import lead owns the shared interface drawing in the Import lead's checkout. Supply source_path for every component and route at the import's source commit. Each team declares and checks only its assigned components and routes. Share master keys across teams. Use other teams' checked masters for instances. Use your own live preview or the Import lead's preview. For interface cells set to Now, use a running sample preview unless the owner skipped previews. A preview_failure pauses that assignment's interface work until the cause is corrected. Report it and continue independent work. Use record_ui_inventory for each assigned component and route. Give each route the screen_ids of the agreed screens that it shows. Studio accepts a capture only from a preview whose worktree branch contains the import's source commit. After a refresh, merge that commit, declare the items again, then start the preview again. Each declaration replaces the full state list for that symbol or route in this import. Send capture_ui_page one list_id, preview_id and states with key and script for each declared state. Put components before full pages at laptop width with explicit instances. Studio captures and checks each state and sends one completion notice. Reuse the list_id after a timeout. Send just list_id to read the result. Use a new list_id for repairs. Send detail_key alone for placement identifiers. Give each builder its own page keys and your team's preview_id. A builder captures no component. Send all pages in one add_ui_flow call using pages, up to 32 distinct screens and 64 KiB per call. Give each page its screen_key and links. Check each result and retry only refused pages after correction. Name each source by its unique captured layer_name or its placed instance_id. Give a destination_key or set remove=true to remove a click. Send check_ui_item a new list_id and states with key only for builder captures, changed flows and final checks. Put masters and fresh instances before screens. Send detail_key alone for evidence. Follow next_offset. Keep previews running for state and click checks. Use decide_ui_region once per unique discrepancy, with a reason. Revisit uncertain comparisons in a second pass. Describe defects before fixing the script or library and recapturing. Only three changed fix rounds permit an explained override. Placement and interaction failures require correction. Preserve editor changes. Before you submit, resolve any failures of your own states. Never recheck or wait for states of another team. The Import lead checks only the states that still lack a valid pass on the registered drawing. Before any team sprint targeting the shared drawing moves to verify, the Import lead must commit it and register it with record_design.\n")
		head.WriteString("You are the team lead for one approved import deliverable. Import records settings and assets. Never run tests, require test results, request test approvals, fix failing suites or add test checks to the import. The owner can run a separate repository health check under Tests. Do not create a plan, change product code or build architecture. Include source_paths for supporting files and directories when registering a design. Use record_mocks for sample screens and component demos. For [components:standalone] list the assigned component IDs on a Components: line in inventory. Build a separate interactive demo per component and verify each saved demo with desktop clicks. For [components:linked] also compose interactive pages. Record source_path, demo_path, real and every applicable screen_ids link. Send empty screens and screen_ids arrays for a library alone. Preserve earlier screens and components with add_to_record, which adds a part to the saved record. Bundle scripts and styles locally beside each page or inline. No live endpoints, DOM dumps, stripped scripts or screenshot wrappers. For Prepare when needed or Run with existing packages, use start_import_preview in the team checkout without installation steps. Set component to the path of the interface cell on Now that the command runs. Only Prepare when needed permits the installation of project packages, by Studio for a preview and by a builder for the checks of its task, and only for the interface paths on Now. Skip previews forbids launches and installation. Share the running preview_id and route with assigned workers and in submission evidence for independent review. " + importBrowserChecks + " Always verify the integrated record separately through read_design_record kind preview with clicks. Check the commit matches first. A simulated page is not browser evidence. Studio checks their paths at the local commit and opens them without a push. Leave the branch local for the project lead. Respect a decision to skip UI work. Reuse existing approvals. Check saved records with read_design_record (kind design or mockups). For opening a drawing and the missing-path check use kind verify_design. Never ask the owner to share Studio for these checks. Report unresolved blockers or missing permissions to the import lead, who alone asks the owner. Fix issues within scope without asking the owner to do routine work. Verify each assigned check. A loading page with a connection error is a failure. If a saved preview fails to load, check one other saved page. If both fail, stop the batch and report the blocker to the lead now. Never sleep between failed reads, copy results between screens or change a working app to mask a Studio outage. Include desktop and server views with realistic fixtures where requested. Compare fields with the contract and resolve unchecked entries. Only after integration call move_sprint with to_phase_id " + targetPhase + " and output describing checks, scope and local commits. Stay available to fix any review findings.\n")
	} else {
		head.WriteString("You lead a team for one sprint of the project.\n")
	}
	head.WriteString("sprint_id: " + sprint.ID + "\n")
	head.WriteString("Sprint " + sprint.label() + ": " + sprint.Name + "\n")
	head.WriteString("Goal: " + goal + "\n")
	head.WriteString("Phase: " + phaseName(workflow.Phase(w, sprint.PhaseID), sprint.PhaseID) + "\n")
	if planPath != nil {
		head.WriteString("Plan file: " + *planPath + "\n")
	}
	tail := ""
	if words = strings.TrimSpace(words); words != "" {
		tail = "\n\nYour lead adds:\n" + words
	}
	if plan != "" {
		const heading = "Plan:\n"
		if room := maxTeamBriefBytes - head.Len() - len(heading) - len(tail); room > 0 {
			head.WriteString(heading + cut(plan, room))
		}
	}
	return cut(strings.TrimRight(head.String(), "\n")+tail, maxTeamBriefBytes), nil
}

// StartTeam makes the team of a team lead that the project lead has just started for a sprint, in
// the write of the start. A team keeps its short display name across replacements. It holds
// the sprint. A team whose lead ended gives the sprint up. The team lead joins the project's Leads
// channel, and its team gets its channel.
func (b *Board) StartTeam(ctx context.Context, tx *store.Tx, leadID, teamLeadID, sprintID, teamName string) error {
	teamLead, err := ReadAgent(ctx, tx, teamLeadID)
	if err != nil {
		return err
	}
	if teamLead.Role != roleTeamLead || teamLead.LeadID != leadID {
		return invalid("The agent is not a team lead of the project lead.")
	}
	p, found, err := b.lockProject(ctx, tx, teamLead.ProjectID, true)
	if err != nil {
		return err
	}
	if !found {
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The lead's project was not found.")
	}
	sprint, found, err := readSprint(ctx, tx, p.ID, sprintID)
	if err != nil {
		return err
	}
	if !found {
		return errSprintUnkown
	}
	if p.Import && sprint.PhaseID == "queued" {
		w, err := workflow.Kept(ctx, tx, sprint.Workflow)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id=$3, lane=$2, phase_entered_at=transaction_timestamp() WHERE id=$1", sprint.ID, int32(webv1.SprintLane_SPRINT_LANE_IN_PROGRESS), importStartPhase(w)); err != nil {
			return err
		}
		if err := recordSprint(tx, p, sprint.ID); err != nil {
			return err
		}
	}
	var number int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM agents WHERE project_id = $1 AND role = $2",
		p.ID, roleTeamLead).Scan(&number); err != nil {
		return err
	}
	// A replacement takes the name of the team that owned this sprint.
	// The number still distinguishes earlier leads and their branches.
	var priorName string
	var priorNumber int
	err = tx.QueryRow(ctx, "SELECT name, number FROM teams WHERE project_id=$1 AND $2 = ANY(sprint_ids) AND NOT deleted ORDER BY number DESC LIMIT 1", p.ID, sprint.ID).Scan(&priorName, &priorNumber)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if priorName != "" && priorName != "Team "+strconv.Itoa(priorNumber) {
		teamName = priorName
	}
	teamName = titles.FromText(teamName)
	if teamName == "" {
		teamName = titles.FromText(sprint.Name)
	}
	if teamName == "" {
		teamName = "Team " + strconv.Itoa(number)
	}
	rows, err := tx.Query(ctx, `
UPDATE teams SET sprint_ids = array_remove(sprint_ids, $2) WHERE project_id = $1 AND $2 = ANY(sprint_ids) RETURNING id`,
		p.ID, sprint.ID)
	if err != nil {
		return err
	}
	previous, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO teams (id, project_id, number, name, sprint_ids) VALUES ($1, $2, $3, $4, ARRAY[$5::text])`,
		teamLead.ID, p.ID, number, teamName, sprint.ID); err != nil {
		return err
	}
	if p.Import && len(previous) > 0 {
		// The declared states follow the sprint, with their checks, captures and links. They name a team
		// and no sprint, so a team that still holds another sprint keeps all of its states.
		if _, err := tx.Exec(ctx, `
UPDATE ui_items SET inventory_team = $1 WHERE inventory_team = ANY($2) AND inventory_project = $3
    AND NOT EXISTS (SELECT 1 FROM teams t WHERE t.id = ui_items.inventory_team AND cardinality(t.sprint_ids) > 0)`,
			teamLead.ID, previous, p.ID); err != nil {
			return err
		}
	}
	// The new team takes the default need-to-know of the service's settings. Stage 2, part 9.
	if err := b.keepNeedToKnow(ctx, tx, p.ID, teamLead.ID); err != nil {
		return err
	}
	leads, err := leadsChannel(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	if err := recordChannel(tx, p.ID, leads.ID); err != nil {
		return err
	}
	if err := TeamChanged(ctx, tx, teamLead.ID); err != nil {
		return err
	}
	for _, team := range append(previous, teamLead.ID, p.LeadID) {
		if err := recordTeam(tx, p.ID, team); err != nil {
			return err
		}
	}
	return recordSprint(tx, p, sprint.ID)
}

// SprintPlanned records the change of the team that a new sprint joined: the project lead's team.
// The Teams part calls it in the write of plan_sprint.
func SprintPlanned(ctx context.Context, tx *store.Tx, sprintID string) error {
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id FROM sprints WHERE id = $1", sprintID).Scan(&projectID); err != nil {
		return err
	}
	team, err := sprintTeam(ctx, tx, sprintID)
	if err != nil || team == "" {
		return err
	}
	return recordTeam(tx, projectID, team)
}

// tellSprintLead sends the lead of a sprint's team a message from LGTM Studio: the sprint's team
// lead, or the project lead. The write holds the lock of the project's machine, which also runs the
// project's team leads.
func (b *Board) tellSprintLead(ctx context.Context, tx *store.Tx, p project, sprintID, text string) error {
	team, err := sprintTeam(ctx, tx, sprintID)
	if err != nil {
		return err
	}
	if b.tellLead == nil || team == "" || team == p.LeadID {
		return b.tellProjectLead(ctx, tx, p, text)
	}
	return b.tellLead(ctx, tx, p.MachineID, team, text)
}

// fillSprintTeams sets the team of each sprint of a list.
func fillSprintTeams(ctx context.Context, q querier, sprints []*webv1.Sprint) error {
	byID := make(map[string]*webv1.Sprint, len(sprints))
	ids := make([]string, 0, len(sprints))
	for _, s := range sprints {
		byID[s.Id] = s
		ids = append(ids, s.Id)
	}
	rows, err := q.Query(ctx, `
SELECT s.id, coalesce((SELECT tm.id FROM teams tm WHERE NOT tm.deleted AND s.id = ANY(tm.sprint_ids) LIMIT 1), p.lead_agent_id, '')
FROM sprints s LEFT JOIN projects p ON p.id = s.project_id WHERE s.id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, team string
		if err := rows.Scan(&id, &team); err != nil {
			return err
		}
		byID[id].TeamId = team
	}
	return rows.Err()
}

// recordTeam records a change of a team for WatchTeams.
func recordTeam(tx *store.Tx, projectID, teamID string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: topicTeams, Scope: projectID, Key: teamID, Change: store.Saved})
}

// teamSelect reads the teams of a project ($1, or every project when empty) or one team ($2, or
// every team when empty): first the project lead's team, then the teams of team leads in the order
// of their numbers. A deleted team keeps the sprints it held. A team without a stored need-to-know
// shows the default, $3.
const teamSelect = `
SELECT l.id, p.id, p.name, NULL::text, ARRAY(
    SELECT s.id FROM sprints s WHERE s.project_id = p.id
        AND NOT EXISTS (SELECT 1 FROM teams tm WHERE NOT tm.deleted AND s.id = ANY(tm.sprint_ids))
    ORDER BY s.number), false, l.created_at, 0,
    coalesce((SELECT n.need_to_know FROM team_need_to_know n WHERE n.team_id = l.id), $3::boolean)
FROM projects p JOIN agents l ON l.id = p.lead_agent_id
WHERE NOT p.deleted AND ($1 = '' OR p.id = $1) AND ($2 = '' OR l.id = $2)
UNION ALL
SELECT tm.id, tm.project_id, tm.name, a.branch, tm.sprint_ids, tm.deleted, tm.created_at, tm.number,
    coalesce((SELECT n.need_to_know FROM team_need_to_know n WHERE n.team_id = tm.id), $3::boolean)
FROM teams tm JOIN projects p ON p.id = tm.project_id AND NOT p.deleted
LEFT JOIN agents a ON a.id = tm.id
WHERE ($1 = '' OR tm.project_id = $1) AND ($2 = '' OR tm.id = $2)
ORDER BY 8, 1`

func (b *Board) readTeams(ctx context.Context, q querier, projectID, teamID string) ([]*webv1.Team, error) {
	byDefault, err := b.needToKnowDefault(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, teamSelect, projectID, teamID, byDefault)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.Team, error) {
		var team webv1.Team
		var created time.Time
		var number int32
		err := row.Scan(&team.Id, &team.ProjectId, &team.Name, &team.Branch, &team.SprintIds, &team.Deleted, &created, &number,
			&team.NeedToKnow)
		team.LeadAgentId, team.CreatedAt = team.Id, timestamppb.New(created)
		return &team, err
	})
}

// listTeams reads the teams of a project.
func (b *Board) listTeams(ctx context.Context, q querier, projectID string) ([]*webv1.Team, error) {
	return b.readTeams(ctx, q, projectID, "")
}

// loadTeam reads one team.
func (b *Board) loadTeam(ctx context.Context, q querier, id string) (*webv1.Team, bool, error) {
	teams, err := b.readTeams(ctx, q, "", id)
	if err != nil || len(teams) == 0 {
		return nil, false, err
	}
	return teams[0], true, nil
}

// closingAgent holds for an agent a whose work is over and that only files its closing report before
// it stops. It holds no place in its team.
const closingAgent = `(a.state = 'idle' AND EXISTS (SELECT 1 FROM worker_retirements r WHERE r.agent_id = a.id)
        OR EXISTS (SELECT 1 FROM session_closings o WHERE o.agent_id = a.id AND o.ask_turn = a.active_turn AND o.closes)
            AND NOT EXISTS (SELECT 1 FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.active_turn AND i.kind = 'user' AND i.number <> i.turn))`

// ownerDeleteTeam deletes the team of a team lead whose agents have ended and none of whose
// sprints' tasks is queued or claimed. Its channel is archived, and its posts stay readable. Its
// sprints return to the project lead's team. The project lead's team cannot be deleted.
func (b *Board) ownerDeleteTeam(ctx context.Context, tx *store.Tx, teamID string) (string, error) {
	var projectID string
	var deleted bool
	var sprints []string
	err := tx.QueryRow(ctx, "SELECT project_id, deleted, sprint_ids FROM teams WHERE id = $1", teamID).Scan(&projectID, &deleted, &sprints)
	if errors.Is(err, pgx.ErrNoRows) {
		var lead bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM projects WHERE lead_agent_id = $1)", teamID).Scan(&lead); err != nil {
			return "", err
		}
		if lead {
			return "", ownerError{codeFailedPrecondition, "The project lead's team cannot be deleted."}
		}
		return "", ownerError{codeNotFound, "The team was not found."}
	}
	if err != nil {
		return "", err
	}
	p, found, err := b.lockProject(ctx, tx, projectID, false)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{codeNotFound, "The project was not found."}
	}
	if deleted {
		return teamID, nil
	}
	var living, open bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM agents a WHERE (id = $1 OR started_by_agent_id = $1) AND state NOT IN ('stopped', 'failed')
        AND NOT `+closingAgent+`),
    EXISTS (SELECT 1 FROM tasks WHERE sprint_id = ANY($2) AND state IN ('queued', 'claimed'))`,
		teamID, nonNil(sprints)).Scan(&living, &open); err != nil {
		return "", err
	}
	switch {
	case living:
		return "", ownerError{codeFailedPrecondition, "An agent of the team has not ended."}
	case open:
		return "", ownerError{codeFailedPrecondition, "A task of the team's sprints is queued or claimed."}
	}
	if _, err := tx.Exec(ctx, "UPDATE teams SET deleted = true WHERE id = $1", teamID); err != nil {
		return "", err
	}
	rows, err := tx.Query(ctx, "UPDATE channels SET archived = true WHERE kind = 1 AND lead_agent_id = $1 RETURNING id", teamID)
	if err != nil {
		return "", err
	}
	archived, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	for _, channelID := range archived {
		if err := recordChannel(tx, p.ID, channelID); err != nil {
			return "", err
		}
	}
	for _, team := range []string{teamID, p.LeadID} {
		if err := recordTeam(tx, p.ID, team); err != nil {
			return "", err
		}
	}
	for _, sprintID := range sprints {
		if err := recordSprint(tx, p, sprintID); err != nil {
			return "", err
		}
	}
	return teamID, nil
}

// WatchTeams sends every team of a project, then each change.
func (s *Service) WatchTeams(ctx context.Context, req *connect.Request[webv1.WatchTeamsRequest], stream *connect.ServerStream[webv1.WatchTeamsResponse]) error {
	projectID := req.Msg.GetProjectId()
	if !validID(projectID) {
		return errInvalidID
	}
	source := watch.Source[*webv1.Team]{
		Topic: topicTeams, Scope: projectID,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.Team, error) {
			return s.board.listTeams(ctx, tx, projectID)
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.Team, bool, error) {
			return s.board.loadTeam(ctx, tx, id)
		},
	}
	return serveWatch(ctx, s, source, func(m watch.Message[*webv1.Team]) error {
		response := &webv1.WatchTeamsResponse{Position: &webv1.FeedPosition{Value: uint64(m.Position)}}
		switch {
		case m.Snapshot != nil:
			response.Change = &webv1.WatchTeamsResponse_All{All: &webv1.TeamList{Teams: m.Snapshot.Records}}
		case m.Saved != nil:
			response.Change = &webv1.WatchTeamsResponse_Saved{Saved: *m.Saved}
		default:
			response.Change = &webv1.WatchTeamsResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return stream.Send(response)
	})
}

// DeleteTeam deletes a team of a team lead whose agents have ended and none of whose tasks is
// queued or claimed. Another team returns failed_precondition.
func (s *Service) DeleteTeam(ctx context.Context, req *connect.Request[webv1.DeleteTeamRequest]) (*connect.Response[webv1.DeleteTeamResponse], error) {
	if !validID(req.Msg.GetTeamId()) {
		return nil, errInvalidID
	}
	_, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceDeleteTeamProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerDeleteTeam(ctx, tx, req.Msg.GetTeamId())
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.DeleteTeamResponse{}), nil
}
