package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/titles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func importProposal(ctx context.Context, tx querier, projectID string) ([]string, error) {
	var raw string
	if err := tx.QueryRow(ctx, "SELECT import_deliverables FROM projects WHERE id=$1", projectID).Scan(&raw); err != nil {
		return nil, err
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, err
	}
	return items, nil
}

// The original proposal and requirement share a permanent statement number.
// Define expands the goal, while the proposal supplies the display name.
// A later addition has no proposal, so use its own short opening instead.
func importTaskTitle(proposal []string, number int, goal string) string {
	subject := goal
	if number > 0 && number <= len(proposal) {
		subject = proposal[number-1]
	}
	// Older agents often appended a description or file list to the title.
	heading, _, _ := strings.Cut(subject, ": ")
	if title := titles.FromText(heading); title != "" {
		return title
	}
	return titles.FromText(goal)
}

// A requirement that the lead added often opens with a full sentence, and its first words name nothing.
// Its assignment has a name that the lead chose. A proposal or a heading of its own comes first.
func deliverableTitle(proposal []string, number int, goal, assignment string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(goal), "\n")
	if assignment == "" || number <= len(proposal) || strings.Contains(first, ": ") {
		return importTaskTitle(proposal, number, goal)
	}
	return assignment
}

// Keep Studio's verification target when the lead expands the draft in
// prose. The owner can still agree to an explicit exclusion during Define.
func registrationTargets(text string) []string {
	var tags []string
	for _, check := range acceptance.Checks("draft", text, "") {
		for _, kind := range []string{"design", "design-edit", "screens", "screen", "components"} {
			if target := acceptance.Tag(check, kind); target != "" {
				tags = append(tags, "["+kind+":"+target+"]")
			}
		}
	}
	return tags
}

// Both kinds of drawing work require evidence for the registered file.
func designTarget(check *acceptance.Check) string {
	if file := acceptance.Tag(check, "design-edit"); file != "" {
		return file
	}
	return acceptance.Tag(check, "design")
}

func designPath(tag string) string {
	kind, file, _ := strings.Cut(strings.Trim(tag, "[]"), ":")
	if kind == "design" || kind == "design-edit" {
		return file
	}
	return ""
}

func preserveRegistration(old, updated string) string {
	replacements := registrationTargets(updated)
	// Only the original placeholder can become a library-only deliverable.
	// Keep concrete screen commitments and combined inventories intact.
	if old == importStatement(importscope.Screens) && slices.Contains(replacements, "[components:standalone]") &&
		!slices.ContainsFunc(replacements, func(tag string) bool {
			return strings.HasPrefix(tag, "[screen:") || strings.HasPrefix(tag, "[screens:") || tag == "[components:linked]"
		}) {
		return updated
	}
	for _, tag := range registrationTargets(old) {
		if slices.Contains(replacements, tag) {
			continue
		}
		// During Define the lead can explicitly change whether the same
		// file needs edits. Prose alone must retain the existing target.
		file := designPath(tag)
		if slices.ContainsFunc(replacements, func(newTag string) bool {
			if next := designPath(newTag); next != "" {
				return file == "*" || file == next
			}
			return tag == "[screens:1]" && (strings.HasPrefix(newTag, "[screens:") || strings.HasPrefix(newTag, "[screen:"))
		}) {
			continue
		}
		outcome := "Studio lists the agreed screens with realistic sample data."
		switch {
		case strings.HasPrefix(tag, "[design-edit:"):
			outcome = "Studio lists the drawing with the agreed changes."
		case strings.HasPrefix(tag, "[design:"):
			outcome = "Studio lists the agreed design source."
		case tag == "[components:standalone]":
			outcome = "Each standalone component has a source and a working interactive demo."
		case strings.HasPrefix(tag, "[components:"):
			outcome = "Each component links to its source, interactive demo and screens."
		}
		updated += "\n- " + tag + " " + outcome
	}
	return updated
}

func importStatement(item string) string {
	switch item {
	case importscope.Design:
		return "Studio records the design sources.\n- [design:*] The design record includes the existing file and its supporting sources."
	case importscope.Screens:
		return "The mockups use realistic sample data.\n- [screens:1] The inventory covers the actual screens and states. Each agreed sample page opens in Studio with realistic data.\n- [components:linked] Each component follows the approved strategy and links to its source, interactive demo and screens. The controls work with sample data."
	}
	return item
}

// A direct import starts with the guide alone. The other seeded items name no component, so the lead declares them.
func seededScope(item string) *linkv1.StatementScope {
	switch item {
	case importscope.Guide, importscope.GuideUpdate:
		return &linkv1.StatementScope{Guide: true}
	case importscope.Design:
		return &linkv1.StatementScope{OriginalDesign: true}
	}
	return nil
}

// The approved proposal is a draft. A separate owner action agrees the exact
// revision before any deliverable leads can be started.
func seedImport(ctx context.Context, tx *store.Tx, projectID string) error {
	items, err := importProposal(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE project_stages SET end_result_revision=1, next_steps=$2 WHERE project_id=$1`, projectID, "Approval starts work on the agreed deliverables."); err != nil {
		return err
	}
	for n, item := range items {
		scope, err := importscope.EncodeScope(seededScope(item))
		if err != nil {
			return err
		}
		item = importStatement(item)
		if _, err := tx.Exec(ctx, `INSERT INTO end_result_statements (project_id, number, text, exclusion, revision, scope)
		VALUES($1,$2,$3,false,1,$4)`, projectID, n+1, item, scope); err != nil {
			return err
		}
	}
	return nil
}

func checkImportOrder(ctx context.Context, tx *store.Tx, sprint sprintRow) error {
	var allowed bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS(SELECT 1 FROM project_stages WHERE project_id=$1 AND end_result_agreed AND phase_id='import')
AND NOT EXISTS (SELECT 1 FROM sprints s JOIN sprints d ON d.id=ANY(s.depends_on)
 WHERE s.id=$2 AND d.phase_id<>'done')`, sprint.ProjectID, sprint.ID).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return invalid("Agree the requirements and finish the dependencies for this deliverable first.")
	}
	return nil
}

func importProblem(message string) error {
	return ownerError{code: codeFailedPrecondition, sentence: message}
}

// Each approved statement gets one team slot. The existing board and start_worker
// machinery can then enforce assignment, permissions and retries with no plan.
// Reopening the requirements cannot duplicate a slot or silently change a running job.
func (b *Board) prepareImportAssignments(ctx context.Context, tx *store.Tx, p project, stage stageRow) (string, error) {
	if stage.PhaseID != "define" && stage.PhaseID != "import" {
		return "", importProblem("This import is already complete.")
	}
	items, err := readStatements(ctx, tx, p.ID)
	if err != nil {
		return "", err
	}
	links, err := importItems(items)
	if err != nil {
		return "", err
	}
	budget, err := projectInventoryBudget(ctx, tx, p.ID, items)
	if err != nil {
		return "", err
	}
	if err := checkImportCapacity(items, budget); err != nil {
		return "", importProblem(err.Error())
	}
	var numbers []int
	for n, item := range items {
		if !item.Removed && !item.Exclusion && !item.Pending && !item.Dropped {
			numbers = append(numbers, n)
		}
	}
	if len(numbers) == 0 || len(numbers) > maxStatementsPerWrite {
		return "", importProblem("An import needs between 1 and 128 deliverables.")
	}
	sort.Ints(numbers)
	deliverables, err := ImportDeliverables(ctx, tx, p.ID)
	if err != nil {
		return "", err
	}
	rows, err := tx.Query(ctx, "SELECT number,id,goal,phase_id FROM sprints WHERE project_id=$1", p.ID)
	if err != nil {
		return "", err
	}
	type slot struct {
		Number          int
		ID, Goal, Phase string
	}
	existing, err := pgx.CollectRows(rows, pgx.RowToStructByPos[slot])
	if err != nil {
		return "", err
	}
	slots := make(map[int]slot, len(existing))
	for _, old := range existing {
		item, exists := items[old.Number]
		if !exists || item.Removed || item.Exclusion || item.Pending || item.Dropped {
			return "", importProblem("A previously approved deliverable cannot be removed. Restore its requirement before continuing.")
		}
		if old.Phase != "queued" && item.Text != old.Goal && len(links[old.Number]) == 0 {
			return "", importProblem("A started deliverable cannot be replaced. Propose a replacement using Amend statement N: and the revised requirement.")
		}
		slots[old.Number] = old
	}
	var summary strings.Builder
	summary.WriteString("Start independent import deliverables concurrently. Respect dependencies and serialize shared changes. Use the sprint_id for start_worker:")
	for _, n := range numbers {
		item := items[n]
		current, found := slots[n]
		name := deliverables[uint32(n)].Title
		refs := links[n]
		if len(refs) == 0 {
			refs = []int32{int32(n)}
		}
		if !found {
			id, err := store.NewID()
			if err != nil {
				return "", err
			}
			current = slot{Number: n, ID: id, Phase: "queued"}
			_, err = tx.Exec(ctx, `INSERT INTO sprints
(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256,statements)
VALUES($1,$2,$3,$4,$5,$6,$7,'queued',$8,$9,$10,'',$11,$12)`,
				id, p.ID, p.RepositoryID, n, name, item.Text, int32(linkv1.SprintPriority_SPRINT_PRIORITY_NORMAL), int32(webv1.SprintLane_SPRINT_LANE_PLANNED), int64(n)*rankStep, []string{}, stage.Workflow, refs)
			if err != nil {
				return "", err
			}
		} else if current.Goal != item.Text {
			// A lead may already have renamed the task with update_sprint.
			if len(links[n]) > 0 {
				// Reset only the amended assignment. Keep its prior submissions for audit.
				if _, err := tx.Exec(ctx, `INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner)
     SELECT $1,coalesce(max(number),0)+1,$2,$3,true FROM sprint_outputs WHERE sprint_id=$1`, current.ID, current.Phase, item.Text); err != nil {
					return "", err
				}
				if current.Phase != "queued" {
					current.Phase = "inventory"
					if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id=$3,lane=$2,phase_entered_at=transaction_timestamp() WHERE id=$1", current.ID, int32(webv1.SprintLane_SPRINT_LANE_IN_PROGRESS), current.Phase); err != nil {
						return "", err
					}
				}
				fmt.Fprintf(&summary, "\n%s Resume the assigned team under this decision. Do not ask again.", item.Text)
			}
			if _, err = tx.Exec(ctx, "UPDATE sprints SET goal=$2,statements=$3,accepted_sha256=NULL WHERE id=$1", current.ID, item.Text, refs); err != nil {
				return "", err
			}
		}
		if !found || current.Goal != item.Text {
			if err := recordSprint(tx, p, current.ID); err != nil {
				return "", err
			}
		}
		fmt.Fprintf(&summary, "\n%d. %s (%s, sprint_id=%s)", n, name, current.Phase, current.ID)
	}
	return summary.String(), nil
}

// SetImportDelivery connects the board to the runner's committed setup check
// and to the existing owner-controlled GitHub review queue.
func (b *Board) SetImportDelivery(check func(context.Context, *store.Tx, string, bool) (string, string, error), publish func(context.Context, *store.Tx, string, string) error) {
	b.checkImport = check
	b.publishImport = publish
}

func (b *Board) SetImportSettings(f func(context.Context, *store.Tx, string) error) {
	b.importSettings = f
}

func (b *Board) promoteSettings(ctx context.Context, tx *store.Tx, id string) error {
	if b.importSettings == nil {
		return nil
	}
	return b.importSettings(ctx, tx, id)
}

func (b *Board) SetLocalImportDelivery(deliver func(context.Context, *store.Tx, string, string) (bool, error)) {
	b.deliverLocal = deliver
}

// Both the first fast-forward and an owner retry confirm the exact checkout
// and commit.
func (b *Board) finishLocalImport(ctx context.Context, tx *store.Tx, p project, head string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state,commit_id)
SELECT repository_id,folder_id,'ready',$2 FROM projects WHERE id=$1
ON CONFLICT(repository_id) DO UPDATE SET state='ready',folder_id=excluded.folder_id,commit_id=excluded.commit_id
WHERE repository_imports.commit_id='' OR repository_imports.folder_id=excluded.folder_id`, p.ID, head); err != nil {
		return err
	}
	return b.promoteSettings(ctx, tx, p.ID)
}

func localImport(ctx context.Context, tx *store.Tx, id string) (bool, error) {
	var local bool
	err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_local_delivery WHERE project_id=$1)", id).Scan(&local)
	return local, err
}

// A refresh needs an explicit delivery move once the new map is settled, by the same rule as the
// discovery: it has its result, or the owner goes on without it.
func pendingImportRefresh(ctx context.Context, q querier, id string) (base string, waiting bool, err error) {
	err = q.QueryRow(ctx, "SELECT refresh_base FROM import_options WHERE project_id=$1 AND refresh_base<>''", id).Scan(&base)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	d, err := importscope.ReadDiscovery(ctx, q, id)
	return base, !d.Mapped, err
}

// mergedImportBase returns the merge commit on GitHub from which the next delivery starts. The reason
// is present while the machine does not have the commit yet.
func mergedImportBase(ctx context.Context, q querier, id string) (commit, waiting string, err error) {
	var phase, problem string
	err = q.QueryRow(ctx, `SELECT m.github_merge_commit,m.delivery_phase,m.delivery_error FROM project_merges m JOIN import_github_delivery d ON d.project_id=m.project_id
 WHERE m.project_id=$1 AND m.state='merged' AND m.github_merge_commit<>'' AND m.github_merge_commit=d.base_commit`, id).Scan(&commit, &phase, &problem)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if phase != "" {
		waiting = strings.TrimSpace("Studio is fetching the merge commit " + commit + " from GitHub. " + problem)
	}
	return commit, waiting, err
}

// ImportMergeFetched tells the lead to integrate the merge commit of the last delivery.
func (b *Board) ImportMergeFetched(ctx context.Context, tx *store.Tx, id string) error {
	p, found, err := readProject(ctx, tx, id)
	if err != nil || !found || !p.Import {
		return err
	}
	commit, waiting, err := mergedImportBase(ctx, tx, id)
	if err != nil || commit == "" || waiting != "" {
		return err
	}
	return b.tellProjectLead(ctx, tx, p, "GitHub merged the last delivery. The next one starts from its merge commit, which is now in this repository. In the import worktree, "+integrateMerge(commit)+" Keep the work of both sides.")
}

func integrateMerge(commit string) string {
	return "merge the commit " + commit + " into the import branch."
}

const (
	ImportReviewStoppedWait  = "The owner stopped an independent reviewer. Only the owner can retry delivery to replace stopped reviewers."
	ImportReviewCapacityWait = "The independent review is waiting for a free reviewer place. Studio will resume it automatically."
)

type explicitImportDelivery struct{}

// ExplicitImportDelivery distinguishes an owner or lead move from a
// continuation after a turn. Only explicit moves can retry exhausted work.
func ExplicitImportDelivery(ctx context.Context) bool {
	_, explicit := ctx.Value(explicitImportDelivery{}).(bool)
	return explicit
}

// OwnerImportDelivery permits the owner alone to restart a stopped review.
func OwnerImportDelivery(ctx context.Context) bool {
	owner, _ := ctx.Value(explicitImportDelivery{}).(bool)
	return owner
}

func (b *Board) checkDelivery(ctx context.Context, tx *store.Tx, p project, stage stageRow, next string, out *output) error {
	refuse := func(reason string) error {
		if out.byOwner {
			return importProblem(reason)
		}
		return invalid(reason)
	}
	if next == "handover" && stage.PhaseID == "publishing" {
		if !out.confirmed {
			return refuse("Wait for GitHub to confirm the pull request.")
		}
		return nil
	}
	if next != "delivery" && (!out.byOwner || stage.PhaseID != "delivery") {
		return refuse("The owner chooses how to deliver the verified import.")
	}
	if next == "delivery" {
		base, waiting, err := pendingImportRefresh(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if base != "" {
			if _, problem, err := mergedImportBase(ctx, tx, p.ID); err != nil {
				return err
			} else if problem != "" {
				return refuse(problem)
			}
		}
		if waiting {
			return refuse("The refreshed Architecture map has no result yet. The owner can try it again or go on without it in Discover.")
		}
		_, problem, err := staleImport(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if problem != "" {
			return refuse(problem)
		}
	}
	if b.checkImport == nil {
		return refuse("Studio cannot check the import on this machine.")
	}
	if next == "delivery" && (out.byOwner || out.actor == p.LeadID && p.LeadID != "") {
		ctx = context.WithValue(ctx, explicitImportDelivery{}, out.byOwner)
	}
	head, problem, err := b.checkImport(ctx, tx, p.ID, next == "delivery")
	if errors.Is(err, projects.ErrImportReviewPending) {
		out.reviewPending = true
		// Review has resumed. A previous delivery interruption must not
		// obscure the current assignment status or invite another retry.
		if _, e := tx.Exec(ctx, "UPDATE project_stages SET delivery_problem='' WHERE project_id=$1 AND phase_id='import' AND delivery_problem<>''", p.ID); e != nil {
			return e
		}
		var wait *projects.ReviewWait
		if errors.As(err, &wait) {
			// A lead ending a turn can re-enter delivery immediately. An unchanged
			// refusal must not schedule an unbounded series of paid turns.
			// Scope the notice to the frozen candidate and retry. The same
			// explanation can be relevant again after a repair or explicit retry.
			changed, err := tx.Exec(ctx, `UPDATE import_candidate_reviews SET last_wait=$2 WHERE project_id=$1 AND last_wait<>$2`, p.ID, wait.Message)
			if err != nil || changed.RowsAffected() == 0 {
				return err
			}
			if wait.Message == ImportReviewCapacityWait {
				// The queue owns this request. No paid lead turn can make space.
				return nil
			}
			return b.tellProjectLead(ctx, tx, p, importNotice(wait.Message))
		}
		return nil
	}
	if err != nil {
		return err
	}
	if problem != "" {
		return refuse(problem)
	}
	local, err := localImport(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	if next == "delivery" {
		// Record verification for every direct import, including a branch
		// the owner keeps and merges later without a Studio merge request.
		if _, err := tx.Exec(ctx, `INSERT INTO studio_history(repository_id,commit_id,delivery_base)
 SELECT p.repository_id,$2,`+importDeliveryBase+`
 FROM projects p LEFT JOIN import_options o ON o.project_id=p.id
 WHERE p.id=$1 AND p.import_start_commit IS NOT NULL
 ON CONFLICT(repository_id,commit_id) DO NOTHING`, p.ID, head); err != nil {
			return err
		}
		if local && b.deliverLocal != nil {
			out.localMerged, err = b.deliverLocal(ctx, tx, p.ID, head)
			if err == nil && out.localMerged {
				err = b.finishLocalImport(ctx, tx, p, head)
			}
			if err != nil {
				return err
			}
		}
		if !local {
			pinned, err := tx.Exec(ctx, "UPDATE import_github_delivery SET verified_commit=$2 WHERE project_id=$1", p.ID, head)
			if err != nil {
				return err
			}
			if pinned.RowsAffected() == 1 {
				// Missing credentials must not undo verification or start a
				// fresh review round. Roll back the delivery request alone.
				if b.publishImport != nil {
					err = tx.Savepoint(ctx, func(inner *store.Tx) error { return b.publishImport(ctx, inner, p.RepositoryID, p.ID) })
					out.githubQueued = err == nil
				}
				out.githubBlocked = !out.githubQueued
				out.githubProblem = publishProblem(err)
			}
		}
		// The verified history above retains the base. Later resumes can
		// use automatic verification again, even if publication is pending.
		if _, err := tx.Exec(ctx, "UPDATE import_options SET refresh_base='' WHERE project_id=$1 AND refresh_base<>''", p.ID); err != nil {
			return err
		}
		out.text = "Verified setup commit " + head
		return nil
	}
	var previous string
	if err = tx.QueryRow(ctx, "SELECT text FROM project_outputs WHERE project_id=$1 AND phase_id='import' ORDER BY number DESC LIMIT 1", p.ID).Scan(&previous); err != nil {
		return err
	}
	if previous != "Verified setup commit "+head {
		return refuse("The import branch has changed since verification. Delivery is paused.")
	}
	if local {
		if next != "handover" || b.deliverLocal == nil {
			return refuse("This import was started for a local merge. Its destination has not changed.")
		}
		merged, err := b.deliverLocal(ctx, tx, p.ID, head)
		if err != nil {
			return err
		}
		if !merged {
			return refuse("The verified import is safe on its branch. Local delivery requires the original machine and a clean, unchanged base without a remote.")
		}
		out.text = "Merged the verified local import at " + head
		return b.finishLocalImport(ctx, tx, p, head)
	}
	if next == "publishing" {
		if b.publishImport == nil {
			return refuse("The GitHub publishing service is unavailable.")
		}
		if err = b.publishImport(ctx, tx, p.RepositoryID, p.ID); err != nil {
			reason := publishProblem(err)
			if reason == "" {
				reason = "Studio could not queue a pull request. The verified import is still on its branch."
			}
			return importProblem(reason)
		}
		out.text = "The owner requested a pull request for " + head
	} else {
		out.text = "The owner kept the verified import local at " + head
	}
	return nil
}

// publishProblem is the reason that the publisher gives the owner, or empty for a failure of the server.
func publishProblem(err error) string {
	var known interface{ OwnerSentence() string }
	if errors.As(err, &known) {
		return known.OwnerSentence()
	}
	return ""
}

// ImportBlocked preserves the verified branch and exposes an owner retry.
// Publication failures do not invalidate the approved candidate.
func (b *Board) ImportBlocked(ctx context.Context, tx *store.Tx, id string) error {
	changed, err := tx.Exec(ctx, `UPDATE project_stages SET phase_id='delivery',phase_entered_at=transaction_timestamp(),
        delivery_problem=coalesce((SELECT nullif(m.delivery_error,'') FROM project_merges m WHERE m.project_id=$1),'Studio could not publish the verified import. It is still on its branch.')
        WHERE project_id=$1 AND phase_id='publishing' AND EXISTS(SELECT 1 FROM projects WHERE id=$1 AND import_request_id IS NOT NULL)`, id)
	if err != nil || changed.RowsAffected() == 0 {
		return err
	}
	return recordStage(tx, id)
}

// ImportPublished receives the GitHub merge commit for automatic imports.
// Older imports only requested opening a pull request.
func (b *Board) ImportPublished(ctx context.Context, tx *store.Tx, id, commit string) error {
	p, found, err := readProject(ctx, tx, id)
	if err != nil || !found || !p.Import {
		return err
	}
	stage, found, err := readStage(ctx, tx, id)
	if err != nil || !found || stage.PhaseID != "publishing" {
		return err
	}
	w, err := workflow.Kept(ctx, tx, stage.Workflow)
	if err != nil {
		return err
	}
	var auto bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM import_github_delivery WHERE project_id=$1)", id).Scan(&auto); err != nil {
		return err
	}
	if auto {
		if err := b.promoteSettings(ctx, tx, id); err != nil {
			return err
		}
		return b.moveProject(ctx, tx, p, stage, w, workflow.Phase(w, "handover"), output{confirmed: true, text: "GitHub merged the import at " + commit}, "GitHub merged the verified import. The original checkout was left alone.")
	}
	return b.moveProject(ctx, tx, p, stage, w, workflow.Phase(w, "handover"), output{confirmed: true, text: "Pull request opened for " + commit}, "Studio opened the import pull request. Merge approval remains separate.")
}

var capacityProblem = fmt.Sprintf("A combined mockup record holds at most %d screens, %d components, %d fields and 16 states per screen. Splitting assignments cannot raise these limits. Agree a smaller scope or explicitly defer overflow before starting work.",
	importlimits.Screens, importlimits.Components, importlimits.Fields)

// Each count describes the final combined record. Named screens from
// different assignments all have to survive the last registration.
func checkImportCapacity(items map[int]statementRow, budget inventoryBudget) error {
	names := map[string]bool{}
	for _, item := range items {
		if item.Exclusion || item.Removed || item.Dropped {
			continue
		}
		required := map[string]bool{}
		count := 0
		for _, tag := range registrationTargets(item.Text) {
			key, value, _ := strings.Cut(strings.Trim(tag, "[]"), ":")
			switch key {
			case "screen":
				if !inventoryScreenID.MatchString(value) {
					return invalid(screenIDProblem)
				}
				names[value] = true
				required[value] = true
			case "screens":
				n, err := strconv.Atoi(value)
				if err != nil || n < 1 || n > importlimits.Screens {
					return invalid(capacityProblem)
				}
				count = max(count, n)
			case "components":
				if value != "standalone" {
					count = max(count, 1)
				}
			}
		}
		if budget.screenBytes(required, max(count, len(required))) > maxInventoryBytes {
			return invalid("The screen list and selected interface paths exceed the 8,192-byte inventory budget for this assignment. Divide the screens over several assignments.")
		}
	}
	if len(names) > importlimits.Screens {
		return invalid(capacityProblem)
	}
	return nil
}

// ImportDeliverables indexes the same identities for chat, owner decisions
// and the lead. Keep removed statements addressable by old chat references.
// A proposed amendment has its own decision but targets the original sprint.
func ImportDeliverables(ctx context.Context, q querier, project string) (map[uint32]*linkv1.ImportDeliverable, error) {
	var importing bool
	if err := q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE id=$1 AND import_request_id IS NOT NULL)", project).Scan(&importing); err != nil || !importing {
		return nil, err
	}
	proposal, err := importProposal(ctx, q, project)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT e.number,coalesce((SELECT w.text FROM end_result_wordings w
 WHERE w.project_id=e.project_id AND w.number=e.number ORDER BY w.revision LIMIT 1),e.text),
 coalesce((SELECT s.name FROM sprints s WHERE s.project_id=e.project_id AND s.number=e.number),'')
 FROM end_result_statements e
 WHERE e.project_id=$1 AND (NOT e.exclusion OR e.dropped_by_owner) ORDER BY e.number`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := map[uint32]*linkv1.ImportDeliverable{}
	for rows.Next() {
		var n int
		var text, assignment, name string
		if err := rows.Scan(&n, &text, &assignment); err != nil {
			return nil, err
		}
		target := n
		if original := items[uint32(amendmentTarget(text))]; original != nil {
			target, name = int(original.Number), original.Title
		} else {
			name = deliverableTitle(proposal, n, text, assignment)
		}
		items[uint32(n)] = &linkv1.ImportDeliverable{Statement: uint32(n), Number: uint32(target), Title: name}
	}
	return items, rows.Err()
}

// The sprint can be renamed independently of its deliverable.
func importTitle(ctx context.Context, q querier, project string, number int) (string, error) {
	items, err := ImportDeliverables(ctx, q, project)
	if err != nil {
		return "", err
	}
	return items[uint32(number)].GetTitle(), nil
}

func importNotice(text string) string {
	if len(text) <= 32768 {
		return text
	}
	return strings.ToValidUTF8(text[:32600], "") + "\nAdditional findings are saved in the candidate review."
}
