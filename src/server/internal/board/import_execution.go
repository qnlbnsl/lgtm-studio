package board

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

// A project's pinned workflow decides which transitions apply. Never require
// a new phase of a team already working under the earlier import workflow.
func importStartPhase(w *webv1.Workflow) string {
	if workflow.Phase(w, "inventory") != nil {
		return "inventory"
	}
	return "collect"
}

func importStageOutput(ctx context.Context, q querier, id, phase string) (string, error) {
	var text string
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=$1 AND phase_id=$2 AND NOT by_owner ORDER BY number DESC LIMIT 1),'')`, id, phase).Scan(&text)
	return text, err
}

// Some saved inventories answer with "none" followed by an explanation.
// Match only a complete answer so a list such as "none, settings" stays intact.
var emptyScreenInventory = regexp.MustCompile(`(?i)^none(\s+\([^()]*\))?\.?$`)

// Match the screen identifiers accepted by record_mocks. In particular,
// '*' and '#N' are path references and can never be screen identifiers.
var inventoryScreenID = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

const screenIDProblem = "Screen identifiers allow 1 to 64 lowercase letters, digits or hyphens."

func inventoryScreens(text string) []string {
	var ids []string
	for line := range strings.SplitSeq(text, "\n") {
		if list, ok := strings.CutPrefix(strings.TrimSpace(line), "Screens:"); ok {
			if emptyScreenInventory.MatchString(strings.TrimSpace(list)) {
				continue
			}
			ids = append(ids, strings.Fields(strings.ReplaceAll(list, ",", " "))...)
		}
	}
	return ids
}

func checkInventory(goal, text string) error {
	if strings.TrimSpace(text) == "" {
		return invalid("List the assets, sources and boundaries of this deliverable in output.")
	}
	seen := map[string]bool{}
	for _, id := range inventoryScreens(text) {
		if !inventoryScreenID.MatchString(id) {
			return invalid(screenIDProblem)
		}
		if seen[id] {
			return invalid("Use each inventory screen identifier only once.")
		}
		seen[id] = true
		if len(seen) > importlimits.Screens {
			return invalid(capacityProblem)
		}
	}
	for _, tag := range registrationTargets(goal) {
		key, value, _ := strings.Cut(strings.Trim(tag, "[]"), ":")
		n, _ := strconv.Atoi(value)
		if key == "components" && value == "standalone" {
			components := map[string]bool{}
			for _, id := range acceptance.InventoryComponents(text) {
				if !validID(id) || components[id] {
					return invalid("Use a distinct valid identifier for each standalone component.")
				}
				components[id] = true
			}
			if len(components) == 0 {
				return invalid("List the standalone component identifiers on a Components: line, separated by commas.")
			}
			if len(components) > importlimits.Components {
				return invalid(capacityProblem)
			}
			continue
		}
		if key == "screens" && len(seen) < n || key == "screen" && !seen[value] || key == "components" && len(seen) == 0 {
			return invalid("Add a line beginning Screens: with the comma-separated identifiers of all agreed screens, including any retained screens in a combined record.")
		}
	}
	return nil
}

func importMockupRecord(ctx context.Context, q querier, project string) ([]byte, error) {
	var raw []byte
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1),''::bytea)`, "project:"+project).Scan(&raw)
	return raw, err
}

// A count alone would let a different page or component replace an agreed one.
func inventoryGap(ctx context.Context, q querier, project, id string, checks []*acceptance.Check) (string, error) {
	text, err := importStageOutput(ctx, q, id, "inventory")
	if err != nil {
		return "", err
	}
	ids := inventoryScreens(text)
	var components []string
	if _, standalone := acceptance.ComponentChecks(checks); standalone {
		components = acceptance.InventoryComponents(text)
		if len(components) == 0 {
			return "The standalone component inventory is missing.", nil
		}
	}
	if len(ids) == 0 && len(components) == 0 {
		return "", nil
	}
	raw, err := importMockupRecord(ctx, q, project)
	if err != nil {
		return "", err
	}
	var m linkv1.RecordMocksRequest
	if err := proto.Unmarshal(raw, &m); err != nil {
		return "Restore the saved mockup record.", nil
	}
	recorded := map[string]bool{}
	for _, c := range m.Components {
		recorded[c.Id] = true
	}
	for _, id := range components {
		if !recorded[id] {
			return "The integrated record is missing inventory component " + id + ".", nil
		}
	}
	seen := map[string]bool{}
	for _, s := range m.Screens {
		seen[s.Id] = true
	}
	assigned, err := assignedScreens(ctx, q, project, id, text, checks)
	if err != nil {
		return "", err
	}
	for _, key := range ids {
		// The review of the sprint that names a screen misses it there.
		if !seen[key] && assigned[key] {
			return "The integrated record is missing inventory screen " + key + ". Restore it and verify its states.", nil
		}
	}
	return "", nil
}

func checkImportStage(ctx context.Context, tx *store.Tx, s sprintRow, next string, out output) error {
	var goal string
	if err := tx.QueryRow(ctx, "SELECT goal FROM sprints WHERE id=$1", s.ID).Scan(&goal); err != nil {
		return err
	}
	switch next {
	case "decompose":
		if s.PhaseID == "execute" {
			if strings.TrimSpace(out.text) == "" {
				return invalid("Explain why the original division of work needs to change.")
			}
			return nil
		}
		if err := checkInventory(goal, out.text); err != nil {
			return err
		}
		return checkScreenPaths(ctx, tx, s.ProjectID, out.text)
	case "execute", "collect", "done":
		if next == "execute" && s.PhaseID != "decompose" {
			return nil
		}
	default:
		return nil
	}
	if strings.TrimSpace(out.text) == "" {
		return invalid("Record the division of work or the verified results of this phase in output.")
	}
	var total, verified, open, missing int
	err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind<>$2 AND state<>'dropped' AND trim(done_when)<>''),
 count(*) FILTER (WHERE kind<>$2 AND state='done' AND completed_by_agent_id IS NOT NULL AND trim(summary)<>'' AND trim(done_when)<>''),
 count(*) FILTER (WHERE state NOT IN ('done','dropped')),
 count(*) FILTER (WHERE kind<>$2 AND state<>'dropped' AND trim(done_when)='') FROM tasks WHERE sprint_id=$1`, s.ID, int32(linkv1.TaskKind_TASK_KIND_REVIEW)).Scan(&total, &verified, &open, &missing)
	if err != nil {
		return err
	}
	if missing != 0 {
		return invalid("Give each import task an observable done_when check before assigning it.")
	}
	if next != "execute" && open != 0 {
		remaining, err := importOpenTasks(ctx, tx, s.ID, "", 900)
		if err != nil {
			return err
		}
		return invalid("Complete the outstanding tasks before integration. " + remaining)
	}
	if next != "execute" && verified != total {
		return invalid("Each worker task needs completion evidence.")
	}
	return nil
}

// executionBrief keeps the inventory and team evidence on resume.
func executionBrief(ctx context.Context, q querier, id string) (string, error) {
	var text strings.Builder
	for _, entry := range []struct{ phase, label string }{
		{"inventory", "Original inventory"},
		{"decompose", "Division of work"},
		{"execute", "Integrated task evidence"},
		{"collect", "Team submission"},
	} {
		value, err := importStageOutput(ctx, q, id, entry.phase)
		if err != nil {
			return "", err
		}
		if entry.phase == "inventory" && value == "" {
			return "", nil
		}
		if value != "" {
			fmt.Fprintf(&text, "\n%s:\n%s\n", entry.label, value)
		}
	}
	// Keep each builder's own observations with its commit.
	rows, err := q.Query(ctx, `SELECT number,title,coalesce(commit,''),id,summary FROM tasks WHERE sprint_id=$1 AND state='done' ORDER BY number`, id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var task int
		var title, commit, taskID, summary string
		if err := rows.Scan(&task, &title, &commit, &taskID, &summary); err != nil {
			return "", err
		}
		fmt.Fprintf(&text, "Task %d, %s (%s): %s\n", task, title, commit, excerpt(summary, 320, taskID))
		if text.Len() > 16384 {
			text.WriteString("Read remaining evidence with read_task.\n")
			break
		}
	}
	return text.String(), rows.Err()
}

// Team activity stays visible. Need-to-know work stays in a direct channel.
// Only an actual transition with a next actor enters delivery. An ordinary project has no other posts
// than those, unless the text is for the lead to read. Such a post wakes nobody.
func (b *Board) taskPost(ctx context.Context, tx *store.Tx, t taskRow, a Agent, kind linkv1.PostKind, forLead bool, text string) error {
	p, found, err := readProject(ctx, tx, t.ProjectID)
	if err != nil || !found {
		return err
	}
	action := kind == linkv1.PostKind_POST_KIND_HANDOFF || kind == linkv1.PostKind_POST_KIND_BLOCKED
	if !p.Import && !action && !forLead {
		return nil
	}
	lead, err := sprintTeam(ctx, tx, t.SprintID)
	if err != nil {
		return err
	}
	target, err := ReadAgent(ctx, tx, lead)
	if err != nil {
		return err
	}
	private, err := b.teamNeedToKnow(ctx, tx, teamOf(a))
	if err != nil {
		return err
	}
	var channel channelRow
	if private || lead != teamOf(a) {
		channel, err = directChannel(ctx, tx, p.ID, a, &target)
	} else {
		channel, err = teamChannel(ctx, tx, p.ID, lead)
	}
	if err != nil {
		return err
	}
	d := draft{project: p, channel: channel, author: &a, kind: int32(kind), task: &t, text: excerpt(t.Title+" — "+text, maxPostBytes, t.ID), actionRequired: action}
	if action {
		d.eventKey, err = taskEventKey(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		d.toAgents = []string{lead}
	}
	_, _, err = b.writePost(ctx, tx, d)
	return err
}

const importBrowserChecks = "For runtime checks use read_design_record kind preview with the team's preview_id and root-relative route. If a live check returns preview_failure, pause the affected interface work and report its reason and the checked route to the lead. Choose viewport desktop or phone and optional clicks or screenshot. For computed values request up to 16 style_properties on one style_selector (default :root). Use color_scheme and up to four root data-* string overrides in style_attributes for agreed variants. Read browser.computedStyles. Never use browser_tab, ask for a shared tab, install a browser or rely on curl for rendering."
