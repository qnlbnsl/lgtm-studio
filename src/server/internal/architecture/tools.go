package architecture

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of what a tool call may carry and return.
const (
	maxToolText    = 48 << 10
	maxLookupQuery = 400
	maxSourceLines = 400
	sourceLines    = 200
	maxPlanBytes   = 512 << 10
	maxAnswerBytes = 6000
	maxAnswerItems = 24
	maxAnswerNote  = 600
	// An answer shows 3 to 14 items of the graph, as Floorplan's answers do, under a short title,
	// with 2 or 3 questions that the person may ask next.
	minAnswerShown  = 3
	maxAnswerShown  = 14
	maxAnswerTitle  = 80
	maxFollowUp     = 200
	minFollowUps    = 2
	maxFollowUps    = 3
	maxPlanProblems = 40
	// maxPlanAttempts bounds the repairs of a plan in one job, as Floorplan gives the model four
	// attempts at its boundaries.
	maxPlanAttempts = 4
)

// The sentences that a tool answers when it cannot do what the agent asked.
const (
	toolNotYours     = "Only the Architecture agent of a repository may use the Architecture tools, from the runner that holds the checkout."
	toolNoGraph      = "The repository has no Architecture graph yet. The tools work once an analysis has scanned the checkout."
	toolNoTool       = "The call names no Architecture tool."
	toolBadLookup    = "The lookup is not valid. Give a kind, a query of at most 400 bytes, and item references of at most 1,024 bytes."
	toolBadPath      = "The path is not valid. Give a path relative to the root of the checkout, with forward slashes."
	toolNotAllowed   = "This file cannot be read. It is not a tracked file of the scan, or the scan marked it as private or as an asset. Use architecture_files to see the files that can be read."
	toolHistorical   = "This is an earlier graph. Live source and changes to the current graph are unavailable."
	toolOtherRunner  = "The checkout of this graph is on another runner, so its source cannot be read from here."
	toolNoCheckout   = "The checkout of this graph is no longer a saved folder of the repository, so its source cannot be read."
	toolBadPlan      = "The plan is empty or larger than 512 KiB. Submit the areas, the tour, the flows and the descriptions in one plan."
	toolCancelled    = "The analysis was cancelled or timed out. This conversation can no longer submit plans."
	toolJobBusy      = "An analysis is running and does not wait for a plan now. Submit the plan after it ends."
	toolPlanTaken    = "The plan of this analysis was already accepted. The graph is being saved."
	toolSummaryOnly  = "The newest graph no longer holds its scan, so it cannot be drawn again. Ask the person to refresh the graph."
	toolBadAnswer    = "The answer is not valid. Give a text of at most 6,000 bytes and at most 24 items, each with a reference and a note of at most 600 bytes."
	toolAnswerNoSave = "The graph is not saved yet, so an answer cannot be shown on it. Answer after the analysis ends."
	toolAnswerShape  = "The answer was not shown. Give it a short title of at most 80 bytes, 2 or 3 questions that the person may ask next, each at most 200 bytes, and 3 to 14 items that the graph holds, the most important first."
)

// toolRefusal refuses a tool call that the caller may not make.
func toolRefusal(sentence string) (*linkv1.CallToolResponse, error) {
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
		Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: sentence,
	}}}, nil
}

// toolText answers a tool call with text for the agent.
func toolText(text string, accepted bool) (*linkv1.CallToolResponse, error) {
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Architecture{Architecture: &linkv1.ArchitectureToolResult{
		Text: clip(strings.ToValidUTF8(text, ""), maxToolText), Accepted: accepted,
	}}}, nil
}

// CallTool answers one Architecture tool of the dedicated agent inside the link's write. The
// caller must be the agent of a repository's Architecture conversation, and the call must come
// from the runner on which that agent runs. Every other caller is refused. A tool reads the scan
// and the graph that the server stores, and it never starts an analysis.
func (s *Service) CallTool(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	request := req.GetArchitecture()
	if request == nil {
		return toolRefusal(toolNoTool)
	}
	agentID := req.GetAgentId()
	if !validIdentifier(agentID) || !validIdentifier(machineID) {
		return toolRefusal(toolNotYours)
	}
	repo, known, err := repoOfAgent(ctx, tx, agentID)
	if err != nil {
		return nil, err
	}
	if !known {
		return s.callShareTool(ctx, tx, machineID, agentID, request)
	}
	if repo.runnerID != machineID {
		return toolRefusal(toolNotYours)
	}
	if repo.chatID == "" {
		if request.GetSubmitPlan() != nil || request.GetSubmitReview() != nil {
			return toolText(toolCancelled, false)
		}
		return toolText(toolNoGraph, false)
	}
	if request.GetSubmitPlan() != nil || request.GetAnswer() != nil || request.GetSubmitReview() != nil {
		repo, err = lockRepo(ctx, tx, repo.repositoryID)
		if err != nil {
			return nil, err
		}
		if repo.agentID != agentID || repo.chatID == "" {
			return toolRefusal(toolNotYours)
		}
	}
	// The agent of a blueprint reads the specification only, so it may submit its plan and nothing
	// else. The agent of a review reads the blueprint and its specification only, so it may submit
	// its review and nothing else. Neither ever reads the checkout.
	if job, running, err := runningJob(ctx, tx, repo.repositoryID); err != nil {
		return nil, err
	} else if running && job.review {
		draft := request.GetSubmitReview()
		if draft == nil {
			return toolText(toolReviewOnly, false)
		}
		if proto.Size(draft) > maxPlanBytes {
			return toolText(toolBadPlan, false)
		}
		if repo.discardPlans {
			return toolText(toolCancelled, false)
		}
		if job, err = readJob(ctx, tx, job.id, true); err != nil {
			return nil, err
		}
		return s.toolSubmitReview(ctx, tx, repo, job, draft)
	} else if running && job.blueprint {
		if request.GetSubmitPlan() == nil {
			return toolText(toolBlueprintOnly, false)
		}
		plan := request.GetSubmitPlan()
		if proto.Size(plan) == 0 || proto.Size(plan) > maxPlanBytes {
			return toolText(toolBadPlan, false)
		}
		if repo.discardPlans {
			return toolText(toolCancelled, false)
		}
		if job, err = readJob(ctx, tx, job.id, true); err != nil {
			return nil, err
		}
		return s.toolSubmitBlueprint(ctx, tx, repo, job, plan)
	}
	if request.GetReadSource() != nil || request.GetSubmitPlan() != nil || request.GetDescribe() != nil {
		if historical, err := repo.historical(ctx, tx); err != nil {
			return nil, err
		} else if historical {
			return toolText(toolHistorical, false)
		}
	}
	switch action := request.GetAction().(type) {
	case *linkv1.ArchitectureToolRequest_Lookup:
		return s.toolLookup(ctx, tx, repo, action.Lookup)
	case *linkv1.ArchitectureToolRequest_ReadSource:
		return s.toolReadSource(ctx, tx, repo, machineID, action.ReadSource)
	case *linkv1.ArchitectureToolRequest_SubmitPlan:
		return s.toolSubmitPlan(ctx, tx, repo, action.SubmitPlan)
	case *linkv1.ArchitectureToolRequest_Answer:
		return s.toolAnswer(ctx, tx, repo, action.Answer)
	case *linkv1.ArchitectureToolRequest_Describe:
		return s.toolDescribe(ctx, tx, repo, action.Describe, nil)
	case *linkv1.ArchitectureToolRequest_SubmitReview:
		return toolText(toolNoReview, false)
	}
	return toolRefusal(toolNoTool)
}

// toolGraph returns the graph that the agent's tools read: the provisional graph of the running
// job once its scan arrived, and the newest saved graph otherwise. It returns nil without a graph.
func (s *Service) toolGraph(ctx context.Context, tx *store.Tx, repo repoRow) (*built, error) {
	if repo.questionGraphID != "" {
		return s.savedGraph(ctx, tx, repo)
	}
	job, running, err := runningJob(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	if running && job.useAgent && job.hasScan && job.planningStartedAt != nil {
		entry, err := s.provisional(ctx, tx, job)
		if err == nil || !isDomain(err) {
			return entry, err
		}
	}
	return s.savedGraph(ctx, tx, repo)
}

// savedGraph never substitutes a newer graph after a selected scan expires.
func (s *Service) savedGraph(ctx context.Context, tx *store.Tx, repo repoRow) (*built, error) {
	var row graphRow
	var err error
	if repo.questionGraphID != "" {
		row, err = readGraph(ctx, tx, repo.questionGraphID)
		if errors.Is(err, errNoGraph) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if row.repositoryID != repo.repositoryID || !row.hasScan {
			return nil, nil
		}
	} else {
		var has bool
		row, has, err = newestGraph(ctx, tx, repo.repositoryID)
		if err != nil || !has {
			return nil, err
		}
	}
	entry, err := s.graphFor(ctx, tx, row)
	if isDomain(err) {
		return nil, nil
	}
	return entry, err
}

// isDomain reports whether an error is a refusal of this part and not a failure of the database.
func isDomain(err error) bool {
	return errors.Is(err, errBuild) || errors.Is(err, errRead) || errors.Is(err, errSummaryOnly) || errors.Is(err, errNoGraph)
}

func (s *Service) toolLookup(ctx context.Context, tx *store.Tx, repo repoRow, lookup *linkv1.ArchitectureLookup) (*linkv1.CallToolResponse, error) {
	if _, known := linkv1.ArchitectureLookupKind_name[int32(lookup.GetKind())]; !known || lookup.GetKind() == 0 ||
		len(lookup.GetQuery()) > maxLookupQuery || len(lookup.GetItem()) > maxItemBytes || len(lookup.GetTo()) > maxItemBytes ||
		!validText(lookup.GetQuery()) || !validText(lookup.GetItem()) || !validText(lookup.GetTo()) || lookup.GetPage() > maxPage {
		return toolText(toolBadLookup, false)
	}
	entry, err := s.toolGraph(ctx, tx, repo)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return toolText(toolNoGraph, false)
	}
	text := entry.reader.Lookup(lookup)
	if strings.TrimSpace(text) == "" {
		text = "Nothing was found."
	}
	return toolText(text, false)
}

func (s *Service) toolReadSource(ctx context.Context, tx *store.Tx, repo repoRow, machineID string, read *linkv1.ArchitectureSourceRead) (*linkv1.CallToolResponse, error) {
	path := strings.TrimPrefix(read.GetPath(), "./")
	if !validSourcePath(path) {
		return toolText(toolBadPath, false)
	}
	entry, err := s.toolGraph(ctx, tx, repo)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return toolText(toolNoGraph, false)
	}
	if !entry.reader.SourceAllowed(path) {
		return toolText(toolNotAllowed, false)
	}
	// The runner reads the lines from its own disk, so the checkout must be on the caller.
	if entry.row.machineID != machineID {
		return toolText(toolOtherRunner, false)
	}
	place, err := readFolder(ctx, tx, repo.repositoryID, entry.row.folderID)
	if errors.Is(err, errNoCheckout) {
		return toolText(toolNoCheckout, false)
	}
	if err != nil {
		return nil, err
	}
	if place.machineID != machineID || place.path == "" {
		return toolText(toolOtherRunner, false)
	}
	// While a job works on the graph, the agent reads the checkout that the job scanned. That of an
	// import is a worktree of its own. A saved graph is read from the folder of the repository.
	checkoutPath := place.path
	job, running, err := runningJob(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	if running && job.checkoutPath != "" && (entry.row.jobID == job.id || entry.row.id == job.graphID) {
		checkoutPath = job.checkoutPath
	}
	start, count := max(read.GetStartLine(), 1), read.GetLineCount()
	if count == 0 {
		count = sourceLines
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Architecture{Architecture: &linkv1.ArchitectureToolResult{
		Source: &linkv1.ArchitectureSourceGrant{
			CheckoutPath: checkoutPath, Path: path, StartLine: start, LineCount: min(count, maxSourceLines),
		},
	}}}, nil
}

// planProblems writes the problems of a refused plan for the agent, each with its field.
func planProblems(problems []graph.Problem) string {
	var out strings.Builder
	fmt.Fprintf(&out, "The plan was not accepted. It has %d problems. Repair these fields and submit the whole plan again.\n", len(problems))
	for index, problem := range problems {
		if index == maxPlanProblems {
			fmt.Fprintf(&out, "- and %d more.\n", len(problems)-index)
			break
		}
		out.WriteString("- " + cleanSentence(problem.Field, 200) + ": " + cleanSentence(problem.Message, 600) + "\n")
	}
	return out.String()
}

// planAccepted writes the answer to an accepted plan, with the advice of the check.
func planAccepted(first string, advice []string) string {
	var out strings.Builder
	out.WriteString(first)
	for index, sentence := range advice {
		if index == 0 {
			out.WriteString("\nAdvice for a later plan:")
		}
		if index == 12 {
			break
		}
		out.WriteString("\n- " + cleanSentence(sentence, 600))
	}
	return out.String()
}

func (s *Service) toolSubmitPlan(ctx context.Context, tx *store.Tx, repo repoRow, plan *lgtmv1.ArchitecturePlan) (*linkv1.CallToolResponse, error) {
	if plan == nil || proto.Size(plan) == 0 || proto.Size(plan) > maxPlanBytes {
		return toolText(toolBadPlan, false)
	}
	if repo.discardPlans {
		return toolText(toolCancelled, false)
	}
	job, running, err := runningJob(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	if running {
		if job, err = readJob(ctx, tx, job.id, true); err != nil {
			return nil, err
		}
		switch {
		case job.planAccepted:
			return toolText(toolPlanTaken, false)
		case !job.planning() || !job.hasScan || repo.questionGraphID != "":
			return toolText(toolJobBusy, false)
		case !s.now().Before(job.planningStartedAt.Add(s.limits.PlanningLimit)):
			return toolText(toolCancelled, false)
		}
		entry, err := s.provisional(ctx, tx, job)
		if isDomain(err) {
			return toolText(toolJobBusy, false)
		}
		if err != nil {
			return nil, err
		}
		problems, advice := s.engine.CheckPlan(entry.scan, plan)
		if len(problems) > 0 {
			// The count and the first problems say why a job ended without boundaries.
			job.planRefusals++
			job.lastRefusal = refusalLine(problems)
			text := planProblems(problems)
			if job.planRefusals >= maxPlanAttempts {
				// The last attempt ends the planning. The job keeps its scan, and the person sees why.
				if err := s.interruptPlanning(ctx, tx, repo); err != nil {
					return nil, err
				}
				job.warn(kept(job, warnRefused, warnKeptRefused))
				job.stage, job.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, activityBuilding
				text = fmt.Sprintf("%s\nThis was attempt %d of %d, so the analysis ends without your boundaries. Stop here; the person sees why.", text, job.planRefusals, maxPlanAttempts)
				jobID := job.id
				tx.AfterCommit(func() { s.wake(jobID) })
			} else {
				text = fmt.Sprintf("%s\nThis was attempt %d of %d.", text, job.planRefusals, maxPlanAttempts)
			}
			if err := saveJob(ctx, tx, job); err != nil {
				return nil, err
			}
			return toolText(text, false)
		}
		encoded, err := proto.Marshal(plan)
		if err != nil {
			return toolText(toolBadPlan, false)
		}
		if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET plan = $2 WHERE id = $1`, job.id, encoded); err != nil {
			return nil, err
		}
		job.planAccepted, job.activity, job.updatedAt = true, "The agent submitted its boundaries.", s.now()
		if err := saveJob(ctx, tx, job); err != nil {
			return nil, err
		}
		if err := changed(tx, repo.repositoryID); err != nil {
			return nil, err
		}
		jobID := job.id
		tx.AfterCommit(func() { s.wake(jobID) })
		return toolText(planAccepted("The plan was accepted. The server is saving the graph with your boundaries. Next, call architecture_describe with no descriptions. The answer lists the important files and routes that need a plain name and a description, or says that other agents describe them.", advice), true)
	}
	return s.redrawWithPlan(ctx, tx, repo, plan)
}

// redrawWithPlan draws the newest scan again with a plan that the agent submitted outside a job,
// for example after the person asked it to change the boundaries. The new graph takes the scan of
// the graph before it, so that one scan is stored once.
func (s *Service) redrawWithPlan(ctx context.Context, tx *store.Tx, repo repoRow, plan *lgtmv1.ArchitecturePlan) (*linkv1.CallToolResponse, error) {
	old, has, err := newestGraph(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	if !has {
		return toolText(toolNoGraph, false)
	}
	entry, err := s.graphFor(ctx, tx, old)
	if isDomain(err) {
		return toolText(toolSummaryOnly, false)
	}
	if err != nil {
		return nil, err
	}
	problems, advice := s.engine.CheckPlan(entry.scan, plan)
	if len(problems) > 0 {
		return toolText(planProblems(problems), false)
	}
	encoded, err := proto.Marshal(plan)
	if err != nil {
		return toolText(toolBadPlan, false)
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	row := old
	row.id, row.createdAt, row.agentReviewed, row.hasPlan, row.hasScan = id, s.now(), true, true, true
	if row.seq, err = nextGraphSeq(ctx, tx, repo.repositoryID); err != nil {
		return nil, err
	}
	corrections, err := listCorrections(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	descriptions, err := listDescriptions(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	work, err := s.teamWorkOf(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	// The new graph draws the same scan, so the notes of its changed cards carry over.
	notes, err := listChangeNotes(ctx, tx, old.id)
	if err != nil {
		return nil, err
	}
	reader, err := s.engine.Build(s.input(row, entry.scan, entry.previous, plan, corrections, descriptions, work, notes))
	if err != nil || reader == nil {
		return toolText("The plan was checked, but the graph could not be built from it. The earlier graph stays.", false)
	}
	// The analysis belongs to the new graph: the agent drew its boundaries, and the descriptions say
	// whether it is complete.
	row.analysis, row.cause = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_UNSPECIFIED, ""
	if err := settle(reader, &row, entry.scan); err != nil {
		return nil, err
	}
	if err := insertGraph(ctx, tx, row, encoded, nil); err != nil {
		return nil, err
	}
	if err := savePlanDescriptions(ctx, tx, repo.repositoryID, "", reader, s.now()); err != nil {
		return nil, err
	}
	if err := saveRefusals(ctx, tx, repo.repositoryID, "", reader, s.now()); err != nil {
		return nil, err
	}
	for _, note := range notes {
		if err := saveChangeNote(ctx, tx, repo.repositoryID, row.id, "", note, s.now()); err != nil {
			return nil, err
		}
	}
	// A scan that an ended job kept for Retry would draw the map again without these boundaries.
	if _, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET scan = NULL WHERE repository_id = $1 AND state <> 1 AND scan IS NOT NULL`, repo.repositoryID); err != nil {
		return nil, err
	}
	if err := moveScan(ctx, tx, old.id, row.id); err != nil {
		return nil, err
	}
	if err := s.pruneGraphs(ctx, tx, repo.repositoryID); err != nil {
		return nil, err
	}
	if repo.questionGraphID != "" {
		if err := bindQuestion(ctx, tx, repo.repositoryID, row.id); err != nil {
			return nil, err
		}
	}
	// The new graph describes the same scan, so what is known about its checkout stays true.
	if _, err := tx.Exec(ctx, `
UPDATE architecture_repositories SET freshness_graph_id = $3 WHERE repository_id = $1 AND freshness_graph_id = $2`,
		repo.repositoryID, old.id, row.id); err != nil {
		return nil, err
	}
	if err := changed(tx, repo.repositoryID); err != nil {
		return nil, err
	}
	fresh := &built{key: row.id, version: repo.correctionsVersion, reader: reader, scan: entry.scan, previous: entry.previous, row: row}
	tx.AfterCommit(func() {
		s.cache.drop(old.id)
		s.cache.put(fresh)
	})
	return toolText(planAccepted("The plan was accepted. The graph is drawn again with your boundaries.", advice), true)
}

func (s *Service) toolAnswer(ctx context.Context, tx *store.Tx, repo repoRow, draft *linkv1.ArchitectureAnswerDraft) (*linkv1.CallToolResponse, error) {
	text := strings.TrimSpace(draft.GetText())
	if text == "" || len(text) > maxAnswerBytes || !validText(text) || len(draft.GetItems()) > maxAnswerItems {
		return toolText(toolBadAnswer, false)
	}
	for _, item := range draft.GetItems() {
		if !validItem(item.GetItemId()) || len(item.GetNote()) > maxAnswerNote || !validText(item.GetNote()) {
			return toolText(toolBadAnswer, false)
		}
	}
	title := strings.TrimSpace(draft.GetTitle())
	followUps := make([]string, 0, len(draft.GetFollowUps()))
	for _, question := range draft.GetFollowUps() {
		if question = strings.TrimSpace(question); question != "" && len(question) <= maxFollowUp && validText(question) {
			followUps = append(followUps, question)
		}
	}
	if title == "" || len(title) > maxAnswerTitle || !validText(title) || len(followUps) < minFollowUps || len(followUps) > maxFollowUps ||
		len(draft.GetItems()) < minAnswerShown {
		return toolText(toolAnswerShape, false)
	}
	// An answer is shown on a saved graph, because that is the graph that the person sees.
	entry, err := s.savedGraph(ctx, tx, repo)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return toolText(toolAnswerNoSave, false)
	}
	items, unknown := entry.reader.Answer(draft)
	known := 0
	for _, item := range items {
		if item.GetItemId() != "" {
			known++
		}
	}
	if known < minAnswerShown {
		reply := toolAnswerShape
		if len(unknown) > 0 {
			reply += " These references matched nothing on the graph: " + cleanSentence(strings.Join(unknown, ", "), 600) + ". Use architecture_find to get the identifiers."
		}
		return toolText(reply, false)
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	answer := &lgtmv1.ArchitectureAnswer{
		Id: id, ChatId: repo.chatID, GraphId: entry.row.id, Text: text, Title: title, FollowUps: followUps,
		Walkthrough: draft.GetWalkthrough() && len(items) > 1, CreatedAt: timestamppb.New(s.now()),
	}
	for _, item := range items {
		if len(answer.Items) == maxAnswerShown {
			break
		}
		if item.GetItemId() != "" {
			answer.Items = append(answer.Items, &lgtmv1.ArchitectureAnswerItem{
				ItemId: clip(item.GetItemId(), maxItemBytes), Note: clip(strings.TrimSpace(item.GetNote()), maxAnswerNote),
			})
		}
	}
	for _, reference := range unknown {
		if len(answer.UnknownItems) == maxAnswerItems {
			break
		}
		if reference = cleanSentence(reference, 200); reference != "" {
			answer.UnknownItems = append(answer.UnknownItems, reference)
		}
	}
	if err := insertAnswer(ctx, tx, repo.repositoryID, answer); err != nil {
		return nil, err
	}
	if err := changed(tx, repo.repositoryID); err != nil {
		return nil, err
	}
	reply := fmt.Sprintf("The answer is shown on the graph with %d items.", len(answer.Items))
	if len(answer.UnknownItems) > 0 {
		reply += " These references matched nothing on the graph and are not drawn: " + strings.Join(answer.UnknownItems, ", ") +
			". Use architecture_find to get the identifiers, and answer again when the items matter."
	}
	return toolText(reply, true)
}

// ThreadOutput hears the notes of the dedicated agent's output, inside the link's write. A call of
// a tool that the runner refused by itself counts for the running job, so that the job can say why
// the agent stopped. Every other output returns before it reads anything.
func (s *Service) ThreadOutput(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	out := event.GetThreadOutput()
	if out.GetNote().GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED || !validIdentifier(out.GetAgentId()) {
		return nil
	}
	repo, known, err := repoOfAgent(ctx, tx, out.GetAgentId())
	if err == nil && !known {
		// An agent that describes a share counts for its job in the same way.
		_, job, describes, err := s.describerJob(ctx, tx, machineID, out.GetAgentId())
		if err != nil || !describes || !job.describing() {
			return err
		}
		job.toolsRefused++
		job.refusedTool = cleanSentence(out.GetNote().GetSubject(), 160)
		return saveJob(ctx, tx, job)
	}
	if err != nil || repo.runnerID != machineID {
		return err
	}
	var jobID string
	err = tx.QueryRow(ctx, `
SELECT id FROM architecture_jobs WHERE repository_id = $1 AND cost_open ORDER BY started_at DESC, id DESC LIMIT 1`,
		repo.repositoryID).Scan(&jobID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	job, err := readJob(ctx, tx, jobID, true)
	if err != nil || !job.planning() && !job.describing() {
		return err
	}
	job.toolsRefused++
	job.refusedTool = cleanSentence(out.GetNote().GetSubject(), 160)
	return saveJob(ctx, tx, job)
}

// TurnEnded hears the end of each turn of every agent, inside the link's write. For the dedicated
// agent of a repository it does three things. It tells a job that waits for a plan that the agent
// stopped. It copies the cost of the agent since the job started to the job. It clears the cancellation
// marker once the stopped agent finishes. For an agent that describes a share it records the end of
// the turn on the share. For every other agent it reads two rows and does nothing.
func (s *Service) TurnEnded(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	agentID := event.GetTurnEnded().GetAgentId()
	if !validIdentifier(agentID) {
		return nil
	}
	repo, known, err := repoOfAgent(ctx, tx, agentID)
	if err == nil && !known {
		return s.describerTurnEnded(ctx, tx, machineID, event.GetTurnEnded())
	}
	if err != nil || repo.runnerID != machineID {
		return err
	}
	var jobID string
	err = tx.QueryRow(ctx, `
SELECT id FROM architecture_jobs WHERE repository_id = $1 AND cost_open ORDER BY started_at DESC, id DESC LIMIT 1`,
		repo.repositoryID).Scan(&jobID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		job, err := readJob(ctx, tx, jobID, true)
		if err != nil {
			return err
		}
		before := jobView(job)
		if err := s.readCost(ctx, tx, &job, repo); err != nil {
			return err
		}
		switch {
		case job.planning() || job.describing() || job.running() && job.planAccepted:
			// A describing job asks for more after a turn ends, and a turn that ends while the
			// graph is saved counts for the describing step that follows. A turn that did not
			// finish says why; a finished turn clears it.
			job.turnsEnded++
			job.turnOutcome = linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED
			if outcome := event.GetTurnEnded().GetOutcome(); failedTurn(outcome) {
				job.turnOutcome = outcome
			}
			tx.AfterCommit(func() { s.wake(jobID) })
		default:
			// A plan may already be accepted while the graph is still building.
			// This turn closes the cost window in either order.
			job.costOpen = false
		}
		if err := saveJob(ctx, tx, job); err != nil {
			return err
		}
		if !proto.Equal(before, jobView(job)) {
			if err := changed(tx, repo.repositoryID); err != nil {
				return err
			}
		}
	}
	if repo.discardPlans {
		_, err := tx.Exec(ctx, "UPDATE architecture_repositories SET discard_plans = false WHERE repository_id = $1 AND agent_id = $2", repo.repositoryID, agentID)
		return err
	}
	return nil
}
