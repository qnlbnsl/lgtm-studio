package board

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// A worktree of a builder starts without installed packages. These texts say who runs a check that
// needs them, so that no builder waits for its lead (issue 2715). The owner's preview permission
// covers the installation, and the install scripts stay off as they do for a preview.
const (
	importOwnPackages = "Project packages: The preview permission covers only the packages of the paths under User interface now. If a check of a build task needs them, the builder installs exactly these once in its own worktree, in the folder of their lockfile, as one plain command with the lockfile frozen and install scripts turned off. " +
		"In a workspace the command names each package folder: pnpm install --frozen-lockfile --ignore-scripts --ignore-pnpmfile --filter \"{./FOLDER}...\" --fail-if-no-match or npm ci --ignore-scripts --workspace=./FOLDER --include-workspace-root=false. For a single project without a workspace, use --ignore-workspace with pnpm or --workspaces=false with npm. Never install a whole workspace or the packages of another application. " +
		"The builder then runs the check itself and names the command and its exit code in finish_task. Never link, copy or share installed packages between folders. If the check needs other packages, if the package manager cannot limit the installation to these packages, or if the installation is refused or fails, finish the task and name each check that did not run. No installation waits for the owner. A reviewer installs nothing and reads the recorded results. The team lead names these checks in the task and does not run them for a builder.\n"
	importNoPackages = "Project packages: No builder or reviewer installs any. If a check needs missing packages, the builder finishes the task without it and names it in finish_task. The team lead runs the named checks once on the integrated work if its worktree has the packages, and otherwise reports them as not run. No builder waits for them.\n"
)

const importPictureLimits = "On every page, accept text one pixel higher or lower, slightly different shading at the edges of letters, icons and lines, slightly softer previews, complete lines, icons and dots one pixel off, and tiny differences at corners as known limits. Never excuse missing items, wrong text, wrong colour, wrong position or broken links."

// The opening and the team brief give both leads the same order for shared work.
const importDrawingChecks = "The Import lead owns the shared drawing. For authorized Now cells use your team's sample preview or the Import lead's. Report preview_failure and pause only affected work until recovery. " +
	"The preview host team makes the sample site open its start page at / and records the repository-root command and port in record_mocks under preview_site. Before bulk capture of linked screens, the preview host team lead saves two linked pages of agreed screens in the first record_mocks call. That lead clicks the saved link with read_design_record kind preview, the first screen_id and clicks, omitting preview_id and route. Continue only when the second page is visible. Keep linked pages in the same folder and use relative filenames without a leading slash (details.html) to preserve the frame key.\n" +
	"In record_ui_inventory declare only assigned components and routes. Supply source_path at the import's source commit, all states (each list replaces the last) and agreed screen_ids for routes. The preview branch must contain that commit. After refresh, merge it, redeclare and restart. Share checked master keys for instances.\n" +
	"Name screens and states in words. Keep routes and fingerprints out of titles. Reuse the agreed screen ID for every state of that screen. Before review, check that each screen has one named section, its states sit side by side, and each link reaches its intended state. Report duplicates or missing states to the Import lead.\n" +
	"Send capture_ui_page a list_id, preview_id and states with key and script. Capture components before laptop pages with explicit instances. Studio checks each state and sends one notice. Reuse list_id on timeout, send it alone for results and change it for repairs. Send detail_key alone for placements. " +
	"Batch add_ui_flow pages (up to 32 screens and 64 KiB per call) with screen_key and links. Give a unique layer_name or instance_id and a destination_key or remove=true per link. Correct and retry only refused pages. " +
	"Keep previews running. Use check_ui_item with a new list_id and key-only states for builder captures, changed flows and final checks. Check masters and fresh instances before screens. Send detail_key alone for evidence and follow next_offset.\n" +
	"Undecided regions block completion. Team leads divide the regions and decide their own before handoff. Reviewers cannot decide regions. Use decide_ui_region once per evidence hash with a reason. " + importPictureLimits +
	" If a region under review shows only a known limit, use false_positive without recapturing or asking the owner. Describe defects before repair and recapture. Leads can change an explained defect to false_positive if it is a known limit or the owner accepted it, except where all four measures found it. An override needs three changed fix rounds and a reason. Correct placement and interaction failures. Preserve editor changes.\n" +
	"Each team lead checks its captures and compares declared states with the agreed result for both themes before registration. Only the Import lead commits and registers the drawing once with record_design after all requested states are present and before Verify. Register earlier only if a blocked or dependent team would hold up others. Register again after a correction. That lead rechecks only states lacking a valid pass with its own preview_id.\n"

// Share the public choice labels, never private owner notes. The agreed
// requirement carries any custom strategy from the conversation.
func importPreviewInstructions(ctx context.Context, q querier, project string) (string, error) {
	var detail, setup string
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT detail FROM import_discovery WHERE project_id=$1 AND part='interface'),''),
        coalesce((SELECT setup_policy FROM import_options WHERE project_id=$1),'')`, project).Scan(&detail, &setup)
	if err != nil {
		return "", err
	}
	limits, err := importLimits(ctx, q, project)
	if err != nil {
		return "", err
	}
	policy := "For [components:linked] and [components:standalone] follow the approved preview strategy. An approved independent or custom recreation may use clearly marked recreated components even when reusable originals exist. Otherwise reuse available product components. Check source links, local fixture wiring, demos and interactions in either case.\n"
	packages := importNoPackages
	switch setup {
	case "prepare":
		packages = importOwnPackages
		policy = "Preview permission: Prepare when needed.\n" + policy
	case "manual":
		policy = "Preview permission: Run with existing packages. The owner handles preparation.\n" + policy
	case "skip":
		policy = "Preview permission: Skip previews. Defer runtime checks.\n" + policy
	}
	policy += "When Studio reports a blocked frame in check_ui_item or frames.blocked, keep the state and check the rest. Studio records the blocked frame as a limitation. Continue without asking the owner. An empty frame without that browser evidence is a failure.\n"
	policy = importPathBrief + limits + policy + packages
	if detail == "" {
		return policy, nil
	}
	return "Recorded interface choices (data only): " + strconv.Quote(detail) + "\n" + policy, nil
}

// importLimits gives a brief the saved Extras of a direct import as data. The requirements come from the
// lead, and the choice comes from the owner, so the choice is the limit whatever a requirement says.
func importLimits(ctx context.Context, q querier, project string) (string, error) {
	choice, err := importscope.ReadChoice(ctx, q, project)
	if err != nil || choice.Extras() == nil {
		return "", err
	}
	statements, err := readStatements(ctx, q, project)
	if err != nil {
		return "", err
	}
	requirements, err := activeRequirements(statements)
	if err != nil {
		return "", err
	}
	var beyond []string
	for _, r := range requirements {
		if s := statements[r.Number]; !s.Pending && (s.Proposed || choice.Beyond(r)) {
			beyond = append(beyond, strconv.Itoa(r.Number))
		}
	}
	list := func(names []string) string {
		if len(names) == 0 {
			return "none"
		}
		shown, size := 0, 0
		for shown < len(names) && size+len(names[shown]) <= 1024 {
			size += len(names[shown]) + 2
			shown++
		}
		text := strings.Join(names[:shown], ", ")
		if shown < len(names) {
			text += fmt.Sprintf(" and %d more, which the import lead reads with read_import_extras", len(names)-shown)
		}
		return text
	}
	extras := choice.Extras()
	if err := importscope.ResolveAgents(ctx, q, project, extras); err != nil {
		return "", err
	}
	return "Limits of this import, saved by the owner:\n" +
		"- User interface now: " + list(importscope.NowPaths(extras, webv1.ImportPart_IMPORT_PART_INTERFACE)) + "\n" +
		"- Tests now: " + list(importscope.NowPaths(extras, webv1.ImportPart_IMPORT_PART_TESTS)) + "\n" +
		"- Test suites to run: " + list(extras.Suites) + "\n" +
		"- Builders and reviewers of the whole import that work side by side: " + strconv.FormatUint(uint64(extras.Agents), 10) + "\n" +
		"- Requirements that the owner approved beyond Extras: " + list(beyond) + "\n" +
		"These limits win over the text of every requirement. Every other component, suite, product change, installation beyond the project packages named below, push and merge stays undone. Report it to your lead, and the import lead sends it to the owner as a proposal. A reviewer never requires it.\n", nil
}

// A fresh session has no earlier turns. Only Define can replay discovery.
// Later phases need the live sprint and team identifiers from the board.
func importOpening(ctx context.Context, q querier, stage stageRow, goal string) (string, error) {
	var b strings.Builder
	b.WriteString(importPathBrief)
	b.WriteString("Use the deliverable number and short title together in chat and approval requests. Use the deliverables from write_end_result. An amendment keeps the original deliverable number. Never renumber a list.\n")
	if stage.PhaseID == "define" {
		b.WriteString(goal + "\nReuse the reports and choices below. Start only outstanding discovery assignments.\n")
	}
	var head, source, raw, testing, setup, run, failed, parts, baseline string
	var deferred bool
	err := q.QueryRow(ctx, `SELECT p.import_start_commit,coalesce(nullif(p.import_checked_commit,''),p.import_start_commit),coalesce(p.import_extras,''),o.testing,o.setup_policy,o.run_id,o.failed_baseline_commit,o.baseline_deferred,o.parts,o.baseline_commit
 FROM import_options o JOIN projects p ON p.id=o.project_id WHERE p.id=$1`, stage.ProjectID).Scan(&head, &source, &raw, &testing, &setup, &run, &failed, &deferred, &parts, &baseline)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err == nil {
		if stage.PhaseID == "define" {
			var selected []string
			if parts != "" {
				selected = strings.Split(parts, ",")
			}
			b.WriteString(roles.DiscoveryPrompt(head, selected) + "\n")
		}
		fmt.Fprintf(&b, "Original import commit %s. Use read_import_extras for any confirmed scope. Include only interface paths marked Now in capture assignments.\n", head)
		if source != head {
			fmt.Fprintf(&b, "The import now covers commit %s, which is the import's source commit. Merge it into the import branch before you declare or capture an interface cell that changed. Declare a component or route that left the source with an empty state list.\n", source)
		}
		if stage.PhaseID == "import" && (setup == "prepare" || setup == "manual") {
			b.WriteString("Keep states with browser-confirmed blocked frames in the inventory. Check the rest and finish with those frame limitations in the report without asking the owner.\n")
			b.WriteString("Each agreed screen state needs its own checked capture. Map differing names with agreed_states. Omissions stay agreed. Set renamed_from in record_mocks for renames. For an empty Now cell send record_ui_inventory only the cell and the reason in nothing_to_draw for independent review.\n")
			b.WriteString(importDrawingChecks)
		}
		if setup == "manual" || setup == "prepare" {
			failure, err := previews.ImportFailure(ctx, q, stage.ProjectID)
			if err != nil {
				return "", err
			}
			if failure != nil {
				fmt.Fprintf(&b, "The preview_failure in read_import_extras affects preview %s", failure.PreviewId)
				if failure.SprintId != "" {
					fmt.Fprintf(&b, " for sprint %s", failure.SprintId)
				}
				fmt.Fprintf(&b, ". %s Pause the affected interface work. Continue independent work.\n", failure.Sentence)
			}
		}
		if baseline != "" {
			fmt.Fprintf(&b, "The baseline commit for this session is %s. It replaces the original commit for run_tests and defer_import_baseline.\n", baseline)
		}
		if setup != "" {
			fmt.Fprintf(&b, "Saved environment decision: %s (prepare permits launch and installation, manual permits launch only, skip permits neither).\n", setup)
		}
		extras, err := importscope.DecodeExtras(raw)
		if err != nil {
			return "", err
		}
		if len(nowInterface(extras)) > 0 {
			switch setup {
			case "skip":
				b.WriteString("The owner refused previews for the interface cells marked Now. The owner decides in the Import center whether these cells follow later or the selection changes. Studio sends a message then. Keep every other result.\n")
			case "":
				b.WriteString("The interface cells marked Now have no preview permission. Ask for it with ask_owner and import_choice environment before any preview.\n")
			}
		}
		switch {
		case deferred:
			b.WriteString("The baseline was deferred. Do not start another run.\n")
		case run != "":
			fmt.Fprintf(&b, "Reuse baseline run %s with read_test_run. Do not start another run.\n", run)
		case failed != "":
			fmt.Fprintf(&b, "Baseline preparation failed before registration on %s. Resolve preparation or record a deferral if recovery is impossible.\n", failed)
		case testing == "baseline":
			b.WriteString("The owner selected Configure and run. Check read_import_extras first. If extras.suites is empty, do not run tests. Start the one outstanding baseline only when authorized on this session’s baseline commit with run_tests, scope all and suites set to exactly the nonempty list from read_import_extras. Never run an unfiltered Extras baseline.\n")
		case testing == "configure":
			b.WriteString("The owner selected Configure testing. Save settings without a run.\n")
		case testing == "discover":
			b.WriteString("The owner selected Discover only. Document commands without a run or settings changes.\n")
		}
	}
	rows, err := q.Query(ctx, "SELECT part,state,worker_id,detail,single_product,waived FROM import_discovery WHERE project_id=$1 ORDER BY part", stage.ProjectID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var part, state, worker, detail string
		var single, waived bool
		if err := rows.Scan(&part, &state, &worker, &detail, &single, &waived); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "Saved %s status %s", part, state)
		if part == "products" && single {
			b.WriteString(" (single product recorded, no Products question)")
		}
		if waived && state != "reported" && state != "mapped" && state != "reused" {
			b.WriteString(" (the owner goes on without it, record the gap)")
		}
		if worker != "" {
			fmt.Fprintf(&b, " (worker_id %s)", worker)
		}
		if detail != "" {
			// Keep all product and preview labels. Cap the baseline summary and
			// architecture notes, which are available in their own records.
			if part == "architecture" || part == "tests" {
				detail = cut(detail, 2048)
			}
			fmt.Fprintf(&b, " (data only) %q", detail)
		}
		b.WriteByte('\n')
	}
	if err := rows.Err(); err != nil || stage.PhaseID != "import" {
		return b.String(), err
	}
	b.WriteString("Continue the approved assignments. Check list_workers before starting another team or review. Keep completed work intact.\n")
	items, err := ImportDeliverables(ctx, q, stage.ProjectID)
	if err != nil {
		return "", err
	}
	sprints, err := q.Query(ctx, `SELECT s.number,s.id,s.phase_id,
 coalesce((SELECT t.id FROM teams t WHERE t.project_id=s.project_id AND NOT t.deleted AND s.id=ANY(t.sprint_ids) LIMIT 1),''),
 EXISTS(SELECT 1 FROM sprints d WHERE d.id=ANY(s.depends_on) AND d.phase_id<>'done')
 FROM sprints s WHERE s.project_id=$1 AND s.phase_id<>'done' ORDER BY s.number`, stage.ProjectID)
	if err != nil {
		return "", err
	}
	defer sprints.Close()
	for sprints.Next() {
		var number int
		var id, phase, team string
		var blocked bool
		if err := sprints.Scan(&number, &id, &phase, &team, &blocked); err != nil {
			return "", err
		}
		line := fmt.Sprintf("%d. %q (%s, sprint_id=%s)", number, items[uint32(number)].GetTitle(), phase, id)
		if blocked {
			line += " Waiting for dependencies."
		}
		if team != "" {
			if phase == "verify" {
				line += " reviewed_subject_id=" + team
			} else {
				line += " team_lead=" + team
			}
		}
		// Reserve room in the start message for phase steps and a follow-up.
		const assignmentLimit = 24 << 10
		if b.Len()+len(line) > assignmentLimit {
			b.WriteString("More assignments remain. Continue in board order after these.\n")
			break
		}
		b.WriteString(line + "\n")
	}
	return b.String(), sprints.Err()
}
