package architecture

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The descriptions of single files and routes, in bounded batches. The owner's brief of 2026-12-18
// separates the checked boundaries from resumable batches of explanations: one whole plan was
// limited to 60 KiB and 400 descriptions, and a thin plan could pass. After the boundaries are
// accepted, the server saves the graph so that the person can read it at once, and the agent
// describes the mapped source files and routes with architecture_describe, 40 at a time. The server
// checks each description, saves it apart from the plan, and keeps the job open until every item
// has one, the agent stops making progress, or the time runs out. The modes do not differ: the
// agent runs on the client that holds the checkout, and the server saves the descriptions.

const (
	// describeBatch is the most descriptions of one call, and describeShown the most items that
	// one answer lists as still missing.
	describeBatch = 40
	describeShown = 40
	// maxDescribeRounds bounds the messages that ask the agent to continue, and describeStalls the
	// ends of turns in a row without a new description, after which the job ends incomplete.
	maxDescribeRounds = 80
	describeStalls    = 2
	// sharedSummaryLimit is how many other items may carry the same sentence.
	sharedSummaryLimit = 2
)

const (
	activityDescribing  = "The agent describes the files and routes: %d of %d."
	activityDescribeAsk = "The agent was asked to continue the descriptions: %d of %d."
	toolDescribeLater   = "The server is still saving the graph with your boundaries. Call architecture_describe again in a moment with the same batch."
	toolDescribeNoPlan  = "No graph with accepted boundaries exists yet. Submit the boundaries with architecture_submit_plan first."
	toolDescribeTooMany = "The batch holds more than 40 descriptions. Send at most 40 per call."
)

// The sentences of an analysis that ended incomplete.
const (
	incompleteNoStart     = "The agent could not start on the chosen client and account."
	incompleteNoAgents    = "This server runs no agents."
	incompleteNotPrepared = "The scan could not be prepared for the agent."
	incompleteLate        = "The agent did not submit boundaries within the time limit."
	incompleteNoPlan      = "The agent ended its turn twice without submitting boundaries."
	incompleteRefused     = "The server refused the agent's boundaries %d times. The last problems: %s"
	incompleteDescribe    = "%d of %d files and routes still have no accepted description."
	incompleteStopped     = "The agent stopped describing before it finished."
	incompleteOutOfTime   = "The time for the descriptions ran out."
	incompleteUnreachable = "The agent could not be reached to continue the descriptions."
	incompleteCancelled   = "The person stopped the analysis while the agent described the files and routes."
	incompleteKeptPlan    = "The earlier boundaries were kept for the new scan."
	incompleteKeptGraph   = "The earlier map stays, and Retry runs the agent again on the same scan."
)

// missingCount is the sentence of incompleteDescribe, with any counts.
var missingCount = regexp.MustCompile(`\d+ of \d+ files and routes still have no accepted description\.$`)

// recount replaces the count of missing descriptions at the end of an incomplete sentence.
func recount(sentence string, done, required int) string {
	now := fmt.Sprintf(incompleteDescribe, required-done, required)
	if missingCount.MatchString(sentence) {
		return cleanSentence(missingCount.ReplaceAllString(sentence, now), 400)
	}
	return cleanSentence(strings.TrimSpace(sentence+" "+now), 400)
}

// describeLimit bounds the describing step of a job.
func (s *Service) describeLimit() time.Duration {
	return max(s.limits.PlanningLimit*3, time.Minute)
}

// toolDescribe checks and saves one batch of descriptions, and answers with the progress and the
// next items that still need one.
func (s *Service) toolDescribe(ctx context.Context, tx *store.Tx, repo repoRow, batch *linkv1.ArchitectureDescriptionBatch) (*linkv1.CallToolResponse, error) {
	if len(batch.GetDescriptions()) > describeBatch {
		return toolText(toolDescribeTooMany, false)
	}
	// The repository lock orders this batch with the end of the job and with a Cancel, which take
	// the same lock first, so the batch never writes over the analysis that the end stored.
	if _, err := lockRepo(ctx, tx, repo.repositoryID); err != nil {
		return nil, err
	}
	job, running, err := runningJob(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	var row graphRow
	switch {
	case running && job.describing() && job.graphID != "":
		if row, err = readGraph(ctx, tx, job.graphID); err != nil {
			return nil, err
		}
	case running && job.useAgent && (job.planAccepted || job.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING):
		return toolText(toolDescribeLater, false)
	case running:
		// The running job has no accepted boundaries yet, so nothing can be described.
		return toolText(toolDescribeNoPlan, false)
	default:
		newest, has, err := newestGraph(ctx, tx, repo.repositoryID)
		if err != nil {
			return nil, err
		}
		if !has || !newest.hasPlan || !newest.agentReviewed {
			return toolText(toolDescribeNoPlan, false)
		}
		row = newest
	}
	entry, err := s.graphFor(ctx, tx, row)
	if isDomain(err) {
		return toolText(toolSummaryOnly, false)
	}
	if err != nil {
		return nil, err
	}
	var refused []string
	saved := 0
	inBatch := map[string]int{}
	for _, d := range batch.GetDescriptions() {
		inBatch[strings.ToLower(cleanSentence(d.GetSummary(), 400))]++
	}
	now := s.now()
	for index, d := range batch.GetDescriptions() {
		place := fmt.Sprintf("descriptions[%d] (%s)", index+1, cleanSentence(d.GetItem(), 200))
		target, ok := entry.reader.DescriptionTarget(d.GetItem())
		if !ok {
			refused = append(refused, place+": names no file or route of the graph. Use a path or an identifier that another tool returned.")
			continue
		}
		label, summary := cleanSentence(d.GetLabel(), 120), cleanSentence(d.GetSummary(), 400)
		reason := graph.CheckDescription(target, label, summary)
		if reason == "" && inBatch[strings.ToLower(summary)] > sharedSummaryLimit {
			reason = "Several items of this batch share the same sentence. Say what each one does on its own."
		}
		if reason == "" {
			shared, err := sharedSummaries(ctx, tx, repo.repositoryID, target.Item, summary)
			if err != nil {
				return nil, err
			}
			if shared >= sharedSummaryLimit {
				reason = "Other items already carry the same sentence. Say what this one does on its own."
			}
		}
		if reason != "" {
			refused = append(refused, place+": "+reason)
			continue
		}
		if err := saveDescription(ctx, tx, repo.repositoryID, job.id, graph.Description{
			Item: target.Item, Fingerprint: target.Fingerprint, Signature: target.Signature, Label: label, Summary: summary,
		}, now); err != nil {
			return nil, err
		}
		saved++
	}
	if saved > 0 {
		// The saved descriptions change what the graph shows, as a correction does.
		if err := bumpCorrections(ctx, tx, repo.repositoryID); err != nil {
			return nil, err
		}
		if entry, err = s.graphFor(ctx, tx, row); err != nil {
			if isDomain(err) {
				return toolText(toolSummaryOnly, false)
			}
			return nil, err
		}
		info, err := proto.Marshal(infoOf(entry.reader, row, entry.scan))
		if err != nil {
			return nil, errBuild
		}
		row.info = info
		if d, r, _ := entry.reader.DescriptionProgress(); row.analysis == lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL &&
			!strings.Contains(row.incompleteSentence, incompleteKeptPlan) {
			switch {
			case !running && d >= r:
				// Descriptions that arrive after the job complete the graph.
				row.analysis, row.incompleteSentence = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE, ""
			case d < r:
				// The sentence counts what is still missing.
				row.incompleteSentence = recount(row.incompleteSentence, d, r)
			}
			graphInfo := infoOf(entry.reader, row, entry.scan)
			if row.info, err = proto.Marshal(graphInfo); err != nil {
				return nil, errBuild
			}
		}
		if err := updateGraphAnalysis(ctx, tx, row); err != nil {
			return nil, err
		}
	}
	done, required, review := entry.reader.DescriptionProgress()
	if running {
		if job, err = readJob(ctx, tx, job.id, true); err != nil {
			return nil, err
		}
		job.descriptionsDone, job.descriptionsNeeded = int64(done), int64(required)
		job.activity, job.updatedAt = fmt.Sprintf(activityDescribing, done, required), now
		if err := saveJob(ctx, tx, job); err != nil {
			return nil, err
		}
		if done >= required {
			jobID := job.id
			tx.AfterCommit(func() { s.wake(jobID) })
		}
	}
	if saved > 0 || running {
		if err := changed(tx, repo.repositoryID); err != nil {
			return nil, err
		}
	}
	pending, total := entry.reader.PendingDescriptions(describeShown)
	return toolText(describeAnswer(saved, refused, done, required, review, pending, total), len(refused) == 0)
}

// describeAnswer writes what the agent reads after a batch: what was saved, what was refused and
// why, the progress, and the next items with their facts.
func describeAnswer(saved int, refused []string, done, required, review int, pending []graph.PendingItem, total int) string {
	var out strings.Builder
	if saved > 0 || len(refused) > 0 {
		fmt.Fprintf(&out, "Saved %d descriptions.", saved)
		if len(refused) > 0 {
			fmt.Fprintf(&out, " Refused %d. Correct these and send them again:\n", len(refused))
			for _, line := range refused {
				out.WriteString("- " + line + "\n")
			}
		} else {
			out.WriteString("\n")
		}
	}
	fmt.Fprintf(&out, "Progress: %d of %d files and routes have an accepted description.", done, required)
	if review > 0 {
		fmt.Fprintf(&out, " %d of the missing ones changed since their description was written.", review)
	}
	out.WriteString("\n")
	if total == 0 {
		out.WriteString("Nothing is missing. The descriptions are complete. Answer in one short paragraph what you found.")
		return out.String()
	}
	fmt.Fprintf(&out, "\nThe next %d of %d items that need a description. Name each in two to six plain words and say in one sentence what it does for the product. Read source only when the facts do not settle it.\n", len(pending), total)
	for _, p := range pending {
		head := "- " + p.Item
		if p.Area != "" {
			head += " (area " + p.Area + ")"
		}
		if p.Review {
			head += " (changed since its description)"
		}
		out.WriteString(head + "\n")
		for _, fact := range p.Facts {
			out.WriteString("  " + fact + "\n")
		}
	}
	return strings.TrimRight(out.String(), "\n")
}

// describeMessage asks the agent to describe, or to continue describing, the missing items.
func describeMessage(done, required int, first bool) string {
	lead := "The person's graph is saved with your boundaries."
	if !first {
		lead = "Your turn ended before the descriptions were complete."
	}
	return fit(fmt.Sprintf(`%s %d of %d mapped source files and routes have an accepted description.
Call architecture_describe with no descriptions to read the next items and their facts. Then describe them in batches of up to 40: a plain name of two to six words and one sentence on what each does for the product today. Keep going until the answer says that nothing is missing. Each accepted description is saved at once, so nothing is lost when your turn ends.`, lead, done, required))
}

// incompleteReason says in one sentence why the agent gave no accepted boundaries.
func incompleteReason(job jobRow, warning string) string {
	switch {
	case job.planRefusals > 0:
		return cleanSentence(fmt.Sprintf(incompleteRefused, job.planRefusals, job.lastRefusal), 400)
	case warning == warnNoAgents:
		return incompleteNoAgents
	case warning == warnNotPrepared:
		return incompleteNotPrepared
	case warning == warnNoStart || warning == warnKeptPlanStart:
		return incompleteNoStart
	case warning == warnLate || warning == warnKeptPlanLate:
		return incompleteLate
	default:
		return incompleteNoPlan
	}
}

// refusalLine sums up the first problems of a refused plan in one line.
func refusalLine(problems []graph.Problem) string {
	var parts []string
	for _, problem := range problems[:min(len(problems), 3)] {
		parts = append(parts, cleanSentence(problem.Field, 80)+": "+cleanSentence(problem.Message, 160))
	}
	return cleanSentence(strings.Join(parts, "; "), 400)
}

// agentWarning returns the last warning of a job that says why its agent gave no plan.
func agentWarning(job jobRow) string {
	for i := len(job.warnings) - 1; i >= 0; i-- {
		switch job.warnings[i] {
		case warnNoAgents, warnNoStart, warnNoPlan, warnLate, warnNotPrepared, warnKeptPlan, warnKeptPlanLate, warnKeptPlanStart:
			return job.warnings[i]
		}
	}
	return ""
}

// stepDescribe drives the describing step of a job: it reaches the agent when the job starts
// here, asks it to continue when a turn ends with items missing and progress made, and ends the
// job when everything is described, the agent stalls, the agent is gone or the time runs out.
func (s *Service) stepDescribe(ctx context.Context, job jobRow, d *driver) error {
	chats := s.chats()
	if chats == nil {
		return s.finishDescribing(ctx, job, incompleteNoAgents)
	}
	if job.describingStartedAt == nil {
		// A retry that starts here, on a saved graph, reaches the agent first.
		var outcome string
		_, err := s.mutate(ctx, job.id, true, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
			now := s.now()
			row, err := readGraph(ctx, tx, j.graphID)
			if err != nil {
				return err
			}
			entry, err := s.graphFor(ctx, tx, row)
			if err != nil {
				if isDomain(err) {
					outcome = incompleteUnreachable
					return nil
				}
				return err
			}
			done, required, _ := entry.reader.DescriptionProgress()
			j.descriptionsDone, j.descriptionsNeeded = int64(done), int64(required)
			j.describingStartedAt, j.planningStartedAt, j.costOpen = &now, &now, true
			if done >= required {
				return nil
			}
			j.describeDoneAtRound, j.turnsEnded = j.descriptionsDone, 0
			if err := s.reachDescriber(ctx, tx, chats, j, repo); err != nil {
				outcome = incompleteNoStart
				return nil
			}
			j.describeRounds = 1
			j.activity = fmt.Sprintf(activityDescribing, j.descriptionsDone, j.descriptionsNeeded)
			return nil
		})
		if err != nil {
			return err
		}
		if outcome != "" {
			current, err := s.loadJob(ctx, job.id)
			if err != nil {
				return err
			}
			return s.finishDescribing(ctx, current, outcome)
		}
	}
	for {
		current, err := s.loadJob(ctx, job.id)
		if err != nil {
			return err
		}
		if !current.running() || current.owner != s.instance {
			return errStopped
		}
		if !current.describing() {
			return nil
		}
		deadline := current.describingStartedAt.Add(s.describeLimit())
		switch {
		case current.descriptionsDone >= current.descriptionsNeeded:
			// Also a retry on a graph that has nothing left to describe ends at once.
			return s.finishDescribing(ctx, current, "")
		case !time.Now().Before(deadline):
			return s.finishDescribing(ctx, current, incompleteOutOfTime)
		case current.turnsEnded > 0:
			progress := current.descriptionsDone > current.describeDoneAtRound
			stalls := current.describeStalls + 1
			if progress {
				stalls = 0
			}
			if current.describeRounds == 0 {
				// The agent's turn ended before the step began, so the first message starts the work.
				stalls = 0
			}
			if stalls >= describeStalls || current.describeRounds >= maxDescribeRounds {
				return s.finishDescribing(ctx, current, incompleteStopped)
			}
			var unreachable bool
			_, err := s.mutate(ctx, current.id, true, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
				if !j.describing() || j.turnsEnded == 0 {
					return nil
				}
				err := tx.Savepoint(ctx, func(child *store.Tx) error {
					if repo.chatID == "" {
						return errAgentStart
					}
					return domainOnly(chats.Send(ctx, child, repo.chatID, describeMessage(int(j.descriptionsDone), int(j.descriptionsNeeded), j.describeRounds == 0)))
				})
				if err != nil {
					unreachable = true
					return nil
				}
				j.describeStalls, j.describeRounds, j.turnsEnded = stalls, j.describeRounds+1, 0
				j.describeDoneAtRound = j.descriptionsDone
				j.activity = fmt.Sprintf(activityDescribeAsk, j.descriptionsDone, j.descriptionsNeeded)
				return nil
			})
			if err != nil {
				return err
			}
			if unreachable {
				return s.finishDescribing(ctx, current, incompleteUnreachable)
			}
			continue
		case current.describeRounds > 0 && s.agentEnded(ctx, chats, current):
			return s.finishDescribing(ctx, current, incompleteStopped)
		}
		wait := min(s.limits.PollMax, max(time.Until(deadline), time.Millisecond))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-d.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// reachDescriber gives the agent of a retry its task: a living conversation of the same account
// gets a message, and otherwise a new conversation starts.
func (s *Service) reachDescriber(ctx context.Context, tx *store.Tx, chats Conversations, job *jobRow, repo repoRow) error {
	choice := AgentChoice{ClientID: job.machineID, Harness: job.harness, SignInID: job.signInID, ModelID: job.modelID, EffortID: job.effortID}
	if err := s.checkAvailable(ctx, tx, repo); err != nil {
		return err
	}
	message := describeMessage(int(job.descriptionsDone), int(job.descriptionsNeeded), true)
	if repo.chatID != "" && repo.choice() == choice {
		err := tx.Savepoint(ctx, func(child *store.Tx) error {
			return domainOnly(chats.Send(ctx, child, repo.chatID, message))
		})
		if err == nil {
			return bindQuestion(ctx, tx, job.repositoryID, "")
		}
	}
	var conversation Conversation
	err := tx.Savepoint(ctx, func(child *store.Tx) error {
		var err error
		conversation, err = chats.Start(ctx, child, job.repositoryID, choice, conversationTitle, fit(roleText+"\n\n"+message+"\n\n"+answerText))
		return domainOnly(err)
	})
	if err != nil {
		return err
	}
	if conversation.ChatID == "" || conversation.AgentID == "" {
		return errAgentStart
	}
	return saveConversation(ctx, tx, job.repositoryID, conversation, choice, "")
}

// finishDescribing ends a describing job. The graph keeps everything that was saved, and says
// whether it is complete and, when it is not, why.
func (s *Service) finishDescribing(ctx context.Context, job jobRow, reason string) error {
	_, err := s.mutate(ctx, job.id, true, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		return s.closeDescribing(ctx, tx, j, repo, reason, lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED)
	})
	return err
}

// closeDescribing stores how far a describing job got on its graph and closes the job in the
// caller's write.
func (s *Service) closeDescribing(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow, reason string, state lgtmv1.ArchitectureJobState) error {
	row, err := readGraph(ctx, tx, j.graphID)
	if err != nil {
		return err
	}
	done, required := j.descriptionsDone, j.descriptionsNeeded
	if entry, err := s.graphFor(ctx, tx, row); err == nil {
		d, r, _ := entry.reader.DescriptionProgress()
		done, required = int64(d), int64(r)
		if row.info, err = proto.Marshal(infoOf(entry.reader, row, entry.scan)); err != nil {
			return errBuild
		}
	} else if !isDomain(err) {
		return err
	}
	analysis := lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE
	sentence := ""
	if done < required {
		analysis = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL
		sentence = fmt.Sprintf(incompleteDescribe, required-done, required)
		if reason != "" {
			sentence = reason + " " + sentence
		}
	}
	if strings.Contains(row.incompleteSentence, incompleteKeptPlan) {
		// Boundaries kept from an earlier graph stay incomplete until the agent plans again.
		analysis, sentence = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL, row.incompleteSentence
	}
	row.analysis, row.incompleteSentence = analysis, cleanSentence(sentence, 400)
	// The info carries the analysis too, so that the watch shows it without a build.
	info := &lgtmv1.ArchitectureGraphInfo{}
	if proto.Unmarshal(row.info, info) == nil {
		info.Analysis, info.IncompleteSentence = row.analysis, row.incompleteSentence
		if encoded, err := proto.Marshal(info); err == nil {
			row.info = encoded
		}
	}
	if err := updateGraphAnalysis(ctx, tx, row); err != nil {
		return err
	}
	now := s.now()
	j.state, j.analysis, j.incompleteSentence = state, analysis, row.incompleteSentence
	j.descriptionsDone, j.descriptionsNeeded = done, required
	j.activity, j.finishedAt = "", &now
	if state == lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED {
		j.activity = activityCancelled
	}
	return s.closeJob(ctx, tx, j, repo)
}

// errNoRetry refuses a retry when nothing is kept to run the agent on again.
var errNoRetry = store.NewDomainError("Nothing is kept to retry. Start a new analysis.")

// retrySource is what a retry runs the agent on again: the scan that an ended job kept, or the
// saved graph whose descriptions are incomplete.
type retrySource struct {
	scanJob jobRow
	graph   graphRow
}

// findRetry chooses what a retry runs on. A kept scan of the same checkout comes first, because
// its agent gave no boundaries. Otherwise a newest graph with accepted boundaries and missing
// descriptions is described further.
func findRetry(ctx context.Context, tx *store.Tx, repositoryID, folderID string, newest graphRow, hasGraph bool) (retrySource, error) {
	var jobID string
	err := tx.QueryRow(ctx, `
SELECT id FROM architecture_jobs WHERE repository_id = $1 AND folder_id = $2 AND state <> 1 AND scan IS NOT NULL
ORDER BY started_at DESC, id DESC LIMIT 1`, repositoryID, folderID).Scan(&jobID)
	switch {
	case err == nil:
		job, err := readJob(ctx, tx, jobID, false)
		return retrySource{scanJob: job}, err
	case !errors.Is(err, pgx.ErrNoRows):
		return retrySource{}, err
	}
	if hasGraph && newest.agentReviewed && newest.hasScan && newest.folderID == folderID &&
		newest.analysis == lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL {
		return retrySource{graph: newest}, nil
	}
	return retrySource{}, errNoRetry
}

// apply starts the new job where the retry begins: at the agent's step on the kept scan, or at the
// describing step on the saved graph.
func (r retrySource) apply(job *jobRow) {
	job.retry = true
	switch {
	case r.scanJob.id != "":
		job.stage, job.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING, activityPreparing
		job.revision, job.scanStarted = r.scanJob.revision, true
		job.filesDone, job.filesTotal, job.filesReused = r.scanJob.filesTotal, r.scanJob.filesTotal, r.scanJob.filesReused
		if r.scanJob.baseGraphID != "" {
			job.refresh, job.baseGraphID = true, r.scanJob.baseGraphID
		}
	case r.graph.id != "":
		job.stage = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING
		job.graphID, job.revision, job.planAccepted = r.graph.id, r.graph.revision, true
		job.refresh, job.baseGraphID = false, ""
		job.activity = "Asking the agent to continue the descriptions."
	}
}

// moveScan gives the kept scan to the new job, so that one scan is stored once.
func (r retrySource) moveScan(ctx context.Context, tx *store.Tx, jobID string) error {
	if r.scanJob.id == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET scan = (SELECT scan FROM architecture_jobs WHERE id = $2) WHERE id = $1`, jobID, r.scanJob.id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE architecture_jobs SET scan = NULL WHERE id = $1`, r.scanJob.id)
	return err
}
