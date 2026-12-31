package architecture

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The descriptions of single files and routes, in bounded batches. After the boundaries are
// accepted, the server saves the graph so that the person can read it at once. Agents then describe
// the important files and routes, which graph/importance.go chooses, with architecture_describe, at
// most 40 at a time. The dedicated agent writes them when they fit one batch, and otherwise several
// agents write a share each (shares.go). The server checks each description, saves it apart from
// the plan, and keeps the job open until every item has one or was left out, the agents stop making
// progress, or the time runs out. The modes do not differ: the agents run on the runner that holds
// the checkout, and the server saves the descriptions.
//
// An agent that cannot describe an item sends it without a name and a sentence. The map then shows
// the comment of the code, and no agent is asked for the item again until its content changes or the
// person retries. A map with more than one in ten such items is not complete.

const (
	// describeBatch is the most descriptions of one call, and describeShown the most items that
	// one answer lists as still missing.
	describeBatch = 40
	describeShown = 40
	// maxNoteRounds bounds the messages that ask for the notes of the changed cards once the
	// descriptions are complete and fewer than graph.MinChangeNotes cards carry one. An agent that
	// sends no notes, such as one whose tool has no field for them, ends the job after these rounds,
	// and its cards show no note. A turn that ends without a new note ends the job at once.
	maxNoteRounds = 2
	// notesShown is the most changed cards without a note that one answer lists: every candidate.
	notesShown = 40
	// maxDescribeRounds bounds the messages that ask the agent to continue, and describeStalls the
	// ends of turns in a row without a new description, after which the job ends incomplete.
	maxDescribeRounds = 80
	describeStalls    = 2
)

const (
	activityDescribing  = "The agent describes the important files and routes: %d of %d."
	activityDescribeAsk = "The agent was asked to continue the descriptions: %d of %d."
	activityNoting      = "The agent writes the notes of the changed cards: %d, of at least %d."
	activityNoteAsk     = "The agent was asked for more notes of the changed cards: %d, of at least %d."
	toolDescribeLater   = "The server is still saving the graph with your boundaries. Call architecture_describe again in a moment with the same batch."
	toolDescribeNoPlan  = "No graph with accepted boundaries exists yet. Submit the boundaries with architecture_submit_plan first."
	toolNotNeeded       = "needs no description. The map shows the comment of its code. Describe only the items that the answer lists."
	toolTwice           = "is in this batch twice. The earlier entry counts."
	toolSettled         = "is settled already, so an entry without a name and a sentence changes nothing."
	toolCommonNames     = "These are saved, but many items carry the same words in their names. Send each again with a name of its own: "
	toolLeftPackage     = "is a package. Send it with the name of the service, or leave it out of the batch."
	toolDescribeTooMany = "The batch holds more than 40 descriptions. Send at most 40 per call."
	toolNotesTooMany    = "The batch holds more than 15 notes, the most that a graph carries. Send at most 15 notes, for the files and routes whose behaviour changed most for the task."
	toolNotesFull       = "The graph already carries 15 notes, the most. Keep the notes for the files and routes whose behaviour changed most for the task."
)

// The sentences of an analysis that ended incomplete.
const (
	incompleteNoStart     = "The agent could not start on the chosen runner and account."
	incompleteNoAgents    = "This server runs no agents."
	incompleteNotPrepared = "The scan could not be prepared for the agent."
	incompleteLate        = "The agent did not submit boundaries within the time limit."
	incompleteNoPlan      = "The agent ended two turns without submitting boundaries, also after a reminder."
	incompleteNoReminder  = "The agent ended its turn without boundaries, and the reminder could not reach it."
	incompleteToolRefused = "The runner refused %d of the agent's tool calls, the last one %q."
	incompleteRefused     = "The server refused the agent's boundaries %d times. The last problems: %s"
	incompleteDescribe    = "%d of %d important files and routes still have no accepted description."
	incompleteStopped     = "The agent stopped describing before it finished."
	incompleteOutOfTime   = "The time for the descriptions ran out."
	incompleteUnreachable = "The agent could not be reached to continue the descriptions."
	incompleteCancelled   = "The person stopped the analysis while the agent described the files and routes."
	incompleteKeptPlan    = "The earlier boundaries were kept for the new scan."
	incompleteKeptGraph   = "The earlier map stays, and Retry runs the agent again on the same scan."
)

// describeLimit is how long the describing step of a job waits for the next description.
func (s *Service) describeLimit() time.Duration {
	return max(s.limits.PlanningLimit*3, time.Minute)
}

// describeDeadline is when the describing step ends unless another description arrives. An agent that
// sends the same descriptions for ever is bounded too: each agentItems items add one limit at most.
func (s *Service) describeDeadline(ctx context.Context, job jobRow) (time.Time, error) {
	from := *job.describingStartedAt
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		last, err := lastDescription(ctx, tx, job)
		if err == nil && last != nil && last.After(from) {
			from = *last
		}
		return err
	})
	deadline := from.Add(s.describeLimit())
	if last := job.describingStartedAt.Add(s.describeLimit() * time.Duration(2+job.descriptionsNeeded/agentItems)); last.Before(deadline) {
		deadline = last
	}
	return deadline, err
}

// toolDescribe checks and saves one batch of descriptions, and answers with the progress and the
// next items that still need one. A share limits a describing agent to its own items. While shares
// are open, the dedicated agent may only mark packages.
func (s *Service) toolDescribe(ctx context.Context, tx *store.Tx, repo repoRow, batch *linkv1.ArchitectureDescriptionBatch, share *shareRow) (*linkv1.CallToolResponse, error) {
	if len(batch.GetDescriptions()) > describeBatch {
		return toolText(toolDescribeTooMany, false)
	}
	if len(batch.GetNotes()) > graph.MaxChangeNotes {
		return toolText(toolNotesTooMany, false)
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
	if share != nil {
		// Another call of the agent, or the driver, may have moved it since the caller read it.
		fresh, _, known, err := shareOfAgent(ctx, tx, share.agentID)
		if err != nil {
			return nil, err
		}
		if !known || !fresh.holdsAgent() {
			return toolText(toolShareDone, false)
		}
		*share = fresh
	}
	var row graphRow
	switch {
	case running && job.describing() && job.graphID != "":
		if row, err = readGraph(ctx, tx, job.graphID); err != nil {
			return nil, err
		}
	case running && job.useAgent && (job.planAccepted || job.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING):
		return toolText(toolDescribeLater, false)
	case share != nil:
		return toolText(toolShareDone, false)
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
	sharing := false
	if running && share == nil {
		shares, err := listShares(ctx, tx, job.id)
		if err != nil {
			return nil, err
		}
		if sharing = slices.ContainsFunc(shares, shareRow.open); sharing && len(batch.GetNotes()) > 0 {
			return toolText(toolSharesRunning, false)
		}
	}
	if share != nil && len(batch.GetNotes()) > 0 {
		return toolText(toolShareOnly, false)
	}
	// The sentences that the graph's items carry, folded by Unicode: the newest saved description of
	// each item that the graph still has, so a deleted file counts for nothing.
	stored, err := listDescriptions(ctx, tx, repo.repositoryID)
	if err != nil {
		return nil, err
	}
	carriers := map[string]map[string]bool{}
	carry := func(item, summary string) {
		key := strings.ToLower(summary)
		if carriers[key] == nil {
			carriers[key] = map[string]bool{}
		}
		carriers[key][item] = true
	}
	for i, d := range stored {
		if i > 0 && stored[i-1].Item == d.Item {
			continue
		}
		if _, known := entry.reader.DescriptionTarget(d.Item); known {
			carry(d.Item, d.Summary)
		}
	}
	var refused, renames []string
	// skipped counts the items that a describing agent has.
	saved, leftOut, skipped := 0, 0, 0
	now := s.now()
	place := func(index int) string {
		return fmt.Sprintf("descriptions[%d] (%s)", index+1, cleanSentence(batch.GetDescriptions()[index].GetItem(), 200))
	}
	// A description that passes the checks of its own item is ready to be compared with the others.
	type ready struct {
		index  int
		target graph.DescriptionTarget
		text   graph.Description
	}
	var texts []ready
	inBatch, seen := map[string]int{}, map[string]bool{}
	for index, d := range batch.GetDescriptions() {
		target, ok := entry.reader.DescriptionTarget(d.GetItem())
		if !ok {
			refused = append(refused, place(index)+": names no file, route or package that the scan of this repository recorded. Use a path or an identifier that another tool returned.")
			continue
		}
		text := graph.Description{Item: target.Item, Fingerprint: target.Fingerprint, Signature: target.Signature,
			Label: cleanSentence(d.GetLabel(), 120), Summary: cleanSentence(d.GetSummary(), 400), Technical: cleanSentence(d.GetTechnical(), 600)}
		empty := text.Label == "" && text.Summary == ""
		reason := ""
		switch isPackage := target.Kind == "package"; {
		case seen[target.Item]:
			reason = toolTwice
		case isPackage && share != nil:
			reason = toolSharePackage
		case isPackage && empty:
			reason = toolLeftPackage
		case isPackage:
		case sharing:
			skipped++
			continue
		case !target.Required:
			reason = toolNotNeeded
		case share != nil && !share.holds(target.Item):
			reason = toolNotYourShare
		case empty:
			if _, missing := entry.reader.PendingDescriptions(0, []string{target.Item}); missing == 0 {
				reason = toolSettled
			}
		}
		if reason != "" {
			refused = append(refused, place(index)+" "+reason)
			continue
		}
		if empty {
			// The agent leaves the item without a description.
			if err := saveDescription(ctx, tx, repo.repositoryID, job.id, text, now); err != nil {
				return nil, err
			}
			seen[target.Item] = true
			leftOut++
			continue
		}
		inBatch[strings.ToLower(text.Summary)]++
		if target.Kind == "package" {
			// A description of a package marks it as an outside service of this repository only.
			reason = graph.CheckServiceMark(text.Label, text.Summary+" "+text.Technical)
		}
		if reason == "" {
			reason = graph.CheckDescription(target, text.Label, text.Summary)
		}
		if reason == "" {
			reason = graph.CheckTechnical(text.Summary, text.Technical)
		}
		for _, d := range stored {
			if reason == "" && d.Item == target.Item && d.RefusedAgain(text.Summary, text.Technical) {
				reason = d.Refused
			}
		}
		if reason != "" {
			refused = append(refused, place(index)+": "+reason)
			continue
		}
		seen[target.Item] = true
		texts = append(texts, ready{index, target, text})
	}
	// The shapes of all descriptions of the map with those of this batch, so that a batch that a
	// generator wrote is refused as a whole.
	wording := entry.reader.Wording()
	for _, d := range texts {
		if d.target.Kind != "package" {
			wording.Put(d.target, d.text.Label, d.text.Summary, d.text.Technical)
		}
	}
	for _, d := range texts {
		key, reason := strings.ToLower(d.text.Summary), ""
		others := 0
		for item := range carriers[key] {
			if item != d.target.Item {
				others++
			}
		}
		switch {
		case inBatch[key] > graph.SharedSummaryLimit:
			reason = "Several items of this batch share the same sentence. Say what each one does on its own."
		case others >= graph.SharedSummaryLimit:
			reason = "Other items already carry the same sentence. Say what this one does on its own."
		default:
			reason = wording.Refuse(d.target.Item)
		}
		if reason != "" {
			refused = append(refused, place(d.index)+": "+reason)
			continue
		}
		if err := saveDescription(ctx, tx, repo.repositoryID, job.id, d.text, now); err != nil {
			return nil, err
		}
		for _, items := range carriers {
			delete(items, d.target.Item)
		}
		carry(d.target.Item, d.text.Summary)
		if wording.CommonName(d.target.Item) != "" {
			renames = append(renames, place(d.index))
		}
		saved++
	}
	notesSaved := 0
	if len(batch.GetNotes()) > 0 {
		// A note belongs to a card that changed through a task in this graph and is no test, no
		// other card carries the same words, and the graph carries at most graph.MaxChangeNotes.
		taken := map[string]string{}
		noted := entry.reader.ChangeNotes()
		for item, note := range noted {
			taken[graph.NoteKey(note)] = item
		}
		count := len(noted)
		for index, n := range batch.GetNotes() {
			place := fmt.Sprintf("notes[%d] (%s)", index+1, cleanSentence(n.GetItem(), 200))
			target, why := entry.reader.ChangeNoteTarget(n.GetItem())
			if why != "" {
				refused = append(refused, place+": "+why)
				continue
			}
			if _, has := noted[target.Item]; !has && count >= graph.MaxChangeNotes {
				refused = append(refused, place+": "+toolNotesFull)
				continue
			}
			note := cleanSentence(n.GetNote(), 4096)
			reason := graph.CheckChangeNote(target, note)
			key := graph.NoteKey(note)
			if other, ok := taken[key]; reason == "" && ok && other != target.Item {
				reason = "Another card carries the same note. Say what changed on this card in particular."
			}
			if reason != "" {
				refused = append(refused, place+": "+reason)
				continue
			}
			if err := saveChangeNote(ctx, tx, repo.repositoryID, row.id, job.id, graph.ChangeNote{
				Item: target.Item, TaskID: target.TaskID, Note: note,
			}, now); err != nil {
				return nil, err
			}
			for k, item := range taken {
				if item == target.Item {
					delete(taken, k)
				}
			}
			taken[key] = target.Item
			if _, has := noted[target.Item]; !has {
				noted[target.Item] = note
				count++
			}
			notesSaved++
		}
	}
	if saved > 0 || leftOut > 0 || notesSaved > 0 {
		// The saved descriptions and notes change what the graph shows, as a correction does.
		if err := bumpCorrections(ctx, tx, repo.repositoryID); err != nil {
			return nil, err
		}
		if entry, err = s.graphFor(ctx, tx, row); err != nil {
			if isDomain(err) {
				return toolText(toolSummaryOnly, false)
			}
			return nil, err
		}
		if err := saveRefusals(ctx, tx, repo.repositoryID, job.id, entry.reader, now); err != nil {
			return nil, err
		}
		// The same rule judges the graph after each batch: descriptions that arrive after the job can
		// complete it, and the sentence counts what is still missing.
		if err := settle(entry.reader, &row, entry.scan); err != nil {
			return nil, err
		}
		if err := updateGraphAnalysis(ctx, tx, row); err != nil {
			return nil, err
		}
		s.keepJudged(tx, entry, row)
	}
	done, required, review := entry.reader.DescriptionProgress()
	notesDone, notesNeeded := entry.reader.ChangeNoteProgress()
	if running {
		if job, err = readJob(ctx, tx, job.id, true); err != nil {
			return nil, err
		}
		job.descriptionsDone, job.descriptionsNeeded = int64(done), int64(required)
		job.notesDone, job.notesNeeded = int64(notesDone), int64(notesNeeded)
		job.activity, job.updatedAt = describeActivity(job, false), now
		if share != nil || sharing {
			job.activity = fmt.Sprintf(activitySharing, done, required)
		}
		if err := saveJob(ctx, tx, job); err != nil {
			return nil, err
		}
		if done >= required || share != nil {
			// The step decides whether the notes still hold it.
			jobID := job.id
			tx.AfterCommit(func() { s.wake(jobID) })
		}
	}
	if saved > 0 || leftOut > 0 || notesSaved > 0 || running {
		if err := changed(tx, repo.repositoryID); err != nil {
			return nil, err
		}
	}
	if sharing {
		answer := toolSharesRunning
		if saved > 0 || len(refused) > 0 {
			answer = savedLines(saved, leftOut, refused, renames) + answer
		}
		return toolText(answer, len(refused) == 0 && skipped == 0)
	}
	if share != nil {
		// The progress of a describing agent is that of its batch.
		pending, total := entry.reader.PendingDescriptions(describeShown, share.items)
		next := ""
		if total == 0 {
			taken, more, err := takeNext(ctx, tx, *share, entry.reader, now)
			if err != nil {
				return nil, err
			}
			if !more {
				return toolText(savedLines(saved, leftOut, refused, renames)+toolShareDone, len(refused) == 0)
			}
			*share, next = taken, fmt.Sprintf(toolNextBatch, taken.area)
			pending, total = entry.reader.PendingDescriptions(describeShown, share.items)
		}
		return toolText(next+describeAnswer(saved, leftOut, refused, renames, len(share.items)-total, len(share.items), 0, pending, total, 0, 0), len(refused) == 0)
	}
	pending, total := entry.reader.PendingDescriptions(describeShown, nil)
	answer := describeAnswer(saved, leftOut, refused, renames, done, required, review, pending, total, notesDone, notesNeeded)
	if notesNeeded > 0 {
		answer += noteAnswer(notesSaved, notesDone, notesNeeded, entry.reader)
	}
	return toolText(answer, len(refused) == 0)
}

// describeActivity says what a describing job does: the descriptions while some are missing, and
// then the notes of the changed cards.
func describeActivity(j jobRow, asked bool) string {
	switch {
	case j.descriptionsDone < j.descriptionsNeeded && asked:
		return fmt.Sprintf(activityDescribeAsk, j.descriptionsDone, j.descriptionsNeeded)
	case j.descriptionsDone < j.descriptionsNeeded || j.notesDone >= j.notesNeeded:
		return fmt.Sprintf(activityDescribing, j.descriptionsDone, j.descriptionsNeeded)
	case asked:
		return fmt.Sprintf(activityNoteAsk, j.notesDone, j.notesNeeded)
	}
	return fmt.Sprintf(activityNoting, j.notesDone, j.notesNeeded)
}

// noteAnswer writes the part of the answer about the notes of the changed cards: what was saved,
// the progress, and the next cards without a note with the evidence of their task.
func noteAnswer(saved, done, required int, reader graph.Reader) string {
	var out strings.Builder
	out.WriteString("\n\n")
	if saved > 0 {
		fmt.Fprintf(&out, "Saved %d notes of changed cards. ", saved)
	}
	fmt.Fprintf(&out, "Notes: %d changed cards carry an accepted note, of at most %d.", done, graph.MaxChangeNotes)
	pending, total := reader.PendingChangeNotes(notesShown)
	if total == 0 || done >= graph.MaxChangeNotes {
		return out.String()
	}
	fmt.Fprintf(&out, "\nThe %d of %d changed files and routes without a note that you may choose from. Choose the ones whose behaviour changed for the task, usually 3 to 15, and skip tests and drive-by edits. Write each its own note of one or two plain sentences on how this card relates to what the task asked for: what changed on it and why the task needed it. Copy no words of the task, name no other file, and quote no source. Read the changed source with architecture_read_source when the evidence does not settle it. Send the notes in the field notes. An area that holds changed cards may get a note too, but needs none.\n", len(pending), total)
	for _, p := range pending {
		fmt.Fprintf(&out, "- %s (%s, %s)\n", p.Item, nonEmpty(p.Label, p.Path), p.Change)
		fmt.Fprintf(&out, "  task: %s\n", clip(p.Task, 300))
		if p.Done != "" {
			fmt.Fprintf(&out, "  the task's record says: %s\n", clip(p.Done, 400))
		}
		if len(p.Commits) > 0 {
			fmt.Fprintf(&out, "  its commits that touched this file: %s\n", strings.Join(p.Commits, ", "))
		}
		if len(p.Touched) > 0 {
			fmt.Fprintf(&out, "  the other paths of those commits: %s\n", clip(strings.Join(p.Touched, ", "), 600))
		}
	}
	return strings.TrimRight(out.String(), "\n")
}

// nonEmpty returns text, or fallback when text is blank.
func nonEmpty(text, fallback string) string {
	if strings.TrimSpace(text) == "" {
		return fallback
	}
	return text
}

// savedLines says what a batch saved, what it left out and what was refused, with the reasons.
func savedLines(saved, leftOut int, refused, renames []string) string {
	if saved == 0 && leftOut == 0 && len(refused) == 0 {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Saved %d descriptions.", saved)
	if leftOut > 0 {
		fmt.Fprintf(&out, " Left %d items without one.", leftOut)
	}
	if len(refused) > 0 {
		fmt.Fprintf(&out, " Refused %d. Correct these and send them again:\n", len(refused))
		for _, line := range refused {
			out.WriteString("- " + line + "\n")
		}
	} else {
		out.WriteString("\n")
	}
	if len(renames) > 0 {
		out.WriteString(toolCommonNames + strings.Join(renames, ", ") + ".\n")
	}
	return out.String()
}

// describeAnswer writes what the agent reads after a batch: what was saved, what was refused and
// why, the progress, and the next items with their facts.
func describeAnswer(saved, leftOut int, refused, renames []string, done, required, review int, pending []graph.PendingItem, total, notesDone, notesNeeded int) string {
	var out strings.Builder
	out.WriteString(savedLines(saved, leftOut, refused, renames))
	fmt.Fprintf(&out, "Progress: %d of %d important files and routes are settled.", done, required)
	if review > 0 {
		fmt.Fprintf(&out, " %d of the missing ones changed since their description was written.", review)
	}
	out.WriteString("\n")
	if total == 0 && notesDone < notesNeeded {
		out.WriteString("The descriptions are complete. The notes of the changed cards follow.")
		return out.String()
	}
	if total == 0 {
		out.WriteString("Nothing is missing. The descriptions are complete. Answer in one short paragraph what you found.")
		return out.String()
	}
	fmt.Fprintf(&out, "\nThe next %d of %d items that need a description. Name each in two to six plain words and say in one sentence what only this item does for the product. Read the source when the facts do not settle it. Send an item that you cannot describe without label and summary, and the map shows the comment of its code.\n", len(pending), total)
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

// describeMessage asks the agent to describe, or to continue describing, the missing items, and
// to write the notes of the changed cards.
func describeMessage(j jobRow, first bool) string {
	done, required := int(j.descriptionsDone), int(j.descriptionsNeeded)
	lead := "The person's graph is saved with your boundaries."
	if !first {
		lead = "Your turn ended before the descriptions were complete."
		if done >= required {
			lead = "Your turn ended before the notes of the changed cards were complete."
		}
	}
	text := fmt.Sprintf(`%s %d of %d important files and routes have an accepted description.
Call architecture_describe with no descriptions to read the next items and their facts. Then describe them in batches of up to 40: a plain name of two to six words and one sentence on what each does for the product today. Read the source of an item whose facts do not say it, and leave out an item that you cannot describe. Keep going until the answer says that nothing is missing. Each accepted description is saved at once, so nothing is lost when your turn ends.`, lead, done, required)
	if j.notesDone < j.notesNeeded {
		text += fmt.Sprintf(`
%d changed cards carry a note. The answer of architecture_describe lists the files and routes that changed through a task of a team, with the task and its commits that touched each. Choose the ones whose behaviour changed for the task, usually 3 to 15 and at least %d, and skip tests and drive-by edits. Give each chosen card its own note in the field notes: one or two plain sentences on how the card relates to what the task asked for.`, j.notesDone, j.notesNeeded)
	}
	return fit(text)
}

// incompleteReason says in one sentence why the agent gave no accepted boundaries.
func incompleteReason(job jobRow, warning string) string {
	var reason string
	switch {
	case job.planRefusals > 0:
		reason = fmt.Sprintf(incompleteRefused, job.planRefusals, job.lastRefusal)
	case warning == warnNoAgents:
		reason = incompleteNoAgents
	case warning == warnNotPrepared:
		reason = incompleteNotPrepared
	case warning == warnNoStart || warning == warnKeptPlanStart:
		reason = strings.TrimSpace(incompleteNoStart + " " + job.incompleteSentence)
	case warning == warnLate || warning == warnKeptPlanLate:
		reason = incompleteLate
	case warning == warnNoReminder || warning == warnKeptReminder:
		reason = incompleteNoReminder
	case warning == warnTurnFailed || warning == warnKeptTurn:
		reason = turnSentence(job.turnOutcome)
	default:
		reason = incompleteNoPlan
	}
	return cleanSentence(reason+toolSentence(job), 400)
}

// failedTurn reports whether a turn's outcome leaves the agent unable to go on by itself, so that
// a reminder cannot help.
func failedTurn(outcome linkv1.TurnOutcome) bool {
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_REFUSED, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT,
		linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT, linkv1.TurnOutcome_TURN_OUTCOME_FAILED:
		return true
	}
	return false
}

// turnSentence says how a turn of the agent did not finish.
func turnSentence(outcome linkv1.TurnOutcome) string {
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_REFUSED:
		return "The harness refused the agent's turn."
	case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
		return "The agent's account has no usage left."
	case linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT:
		return "The agent's account is signed out of its harness."
	default:
		return "The agent's turn errored."
	}
}

// toolSentence says, after a space, how many tool calls of the agent the runner refused, or nothing.
func toolSentence(job jobRow) string {
	if job.toolsRefused == 0 {
		return ""
	}
	name := job.refusedTool
	if name == "" {
		name = "unnamed"
	}
	return " " + fmt.Sprintf(incompleteToolRefused, job.toolsRefused, name)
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
		case warnNoAgents, warnNoStart, warnNoPlan, warnLate, warnNotPrepared, warnKeptPlan, warnKeptPlanLate, warnKeptPlanStart,
			warnNoReminder, warnKeptReminder, warnTurnFailed, warnKeptTurn:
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
		var refused error
		_, err := s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
			now := s.now()
			row, err := readGraph(ctx, tx, j.graphID)
			if err != nil {
				return err
			}
			// The person asks again, so the items that an agent left out get another try.
			if err := dropLeftOut(ctx, tx, j.repositoryID); err != nil {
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
			notesDone, notesNeeded := entry.reader.ChangeNoteProgress()
			j.descriptionsDone, j.descriptionsNeeded = int64(done), int64(required)
			j.notesDone, j.notesNeeded = int64(notesDone), int64(notesNeeded)
			j.describingStartedAt, j.planningStartedAt, j.costOpen = &now, &now, true
			if done >= required && notesDone >= notesNeeded {
				return nil
			}
			if done >= required {
				j.noteRounds = 1
			}
			j.describeDoneAtRound, j.turnsEnded, j.turnOutcome = j.descriptionsDone+j.notesDone, 0, linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED
			if err := s.makeShares(ctx, tx, j.id, entry.reader, now); err != nil {
				return err
			}
			if shares, err := listShares(ctx, tx, j.id); err != nil {
				return err
			} else if len(shares) > 0 {
				j.activity = fmt.Sprintf(activitySharing, done, required)
				return nil
			}
			if err := s.reachDescriber(ctx, tx, chats, j, repo); err != nil {
				outcome, refused = withCause(incompleteNoStart, err), err
				return nil
			}
			j.describeRounds = 1
			j.activity = describeActivity(*j, false)
			return nil
		})
		if err != nil {
			return err
		}
		if refused != nil {
			s.logRefusal(ctx, job, refused)
		}
		if outcome != "" {
			current, err := s.loadJob(ctx, job.id)
			if err != nil {
				return err
			}
			return s.finishDescribing(ctx, current, outcome)
		}
	}
	// An import's analysis never waits for notes: they explain history, and the import needs only
	// the map.
	imported, err := s.jobOfImport(ctx, job.id)
	if err != nil {
		return err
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
		deadline, err := s.describeDeadline(ctx, current)
		if err != nil {
			return err
		}
		// Once every important file and route has a description, the map is complete, and only the
		// notes of the changed cards may still be missing. They never make the map look incomplete,
		// so whatever ends the step then ends it without a cause.
		described := current.descriptionsDone >= current.descriptionsNeeded
		removed, err := s.machineRemoved(ctx, current.machineID)
		if err != nil {
			return err
		}
		if removed {
			// It never comes back, so no agent of the job can go on.
			reason := MachineRemoved
			if described {
				reason = ""
			}
			return s.finishDescribing(ctx, current, reason)
		}
		open, left, shared, why := false, 0, 0, ""
		if time.Now().Before(deadline) {
			if open, left, shared, why, err = s.driveShares(ctx, chats, current, d); isDomain(err) {
				return s.finishDescribing(ctx, current, incompleteUnreachable)
			} else if err != nil {
				return err
			}
			if shared > 0 && !open {
				// The last batch may have come after the job was read.
				if current, err = s.loadJob(ctx, job.id); err != nil {
					return err
				}
				described = current.descriptionsDone >= current.descriptionsNeeded
			}
		}
		if !open && left > 0 && !described {
			return s.finishDescribing(ctx, current, strings.TrimSpace(fmt.Sprintf(incompleteShares, left, shared)+" "+why))
		}
		gone := false
		if !open {
			gone, why = s.agentEnded(ctx, chats, current)
		}
		cause := func(reason string) string {
			if described {
				return ""
			}
			return reason
		}
		switch {
		case !open && described && (current.notesDone >= current.notesNeeded || imported):
			// Also a retry on a graph that has nothing left to describe ends at once.
			return s.finishDescribing(ctx, current, "")
		case !time.Now().Before(deadline):
			return s.finishDescribing(ctx, current, cause(incompleteOutOfTime))
		case open:
			// The describing agents work, and the dedicated agent waits for them.
		case shared > 0 && current.describeRounds == 0:
			// The shares are done. The dedicated agent writes what no share held and the notes.
			outcome, waiting, err := s.reachAfterShares(ctx, chats, current)
			if err != nil {
				return err
			}
			if outcome != nil {
				s.logRefusal(ctx, current, outcome)
				return s.finishDescribing(ctx, current, cause(withCause(incompleteUnreachable, outcome)))
			}
			if !waiting {
				continue
			}
		case current.turnsEnded > 0 && failedTurn(current.turnOutcome):
			return s.finishDescribing(ctx, current, cause(turnSentence(current.turnOutcome)+toolSentence(current)))
		case current.turnsEnded > 0:
			progress := current.descriptionsDone+current.notesDone > current.describeDoneAtRound
			stalls := current.describeStalls + 1
			if progress {
				stalls = 0
			}
			if current.describeRounds == 0 {
				// The agent's turn ended before the step began, so the first message starts the work.
				stalls = 0
			}
			if described && (current.noteRounds >= maxNoteRounds || current.noteRounds > 0 && !progress) {
				// The notes had their rounds, or the last one brought none: the cards without a note
				// show none.
				return s.finishDescribing(ctx, current, "")
			}
			if stalls >= describeStalls || current.describeRounds >= maxDescribeRounds {
				return s.finishDescribing(ctx, current, cause(incompleteStopped+toolSentence(current)))
			}
			var unreachable error
			_, err := s.mutate(ctx, current.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
				if !j.describing() || j.turnsEnded == 0 {
					return nil
				}
				err := tx.Savepoint(ctx, func(child *store.Tx) error {
					if repo.chatID == "" {
						return errAgentStart
					}
					return domainOnly(chats.Send(ctx, child, repo.chatID, describeMessage(*j, j.describeRounds == 0)))
				})
				if unreachable = err; err != nil {
					return nil
				}
				j.describeStalls, j.describeRounds, j.turnsEnded = stalls, j.describeRounds+1, 0
				j.describeDoneAtRound = j.descriptionsDone + j.notesDone
				if j.descriptionsDone >= j.descriptionsNeeded {
					j.noteRounds++
				}
				j.activity = describeActivity(*j, true)
				return nil
			})
			if err != nil {
				return err
			}
			if unreachable != nil {
				s.logRefusal(ctx, current, unreachable)
				return s.finishDescribing(ctx, current, cause(withCause(incompleteUnreachable, unreachable)))
			}
			continue
		case gone:
			// Also before the first round: an agent that is gone cannot finish its turn.
			return s.finishDescribing(ctx, current, cause(strings.TrimSpace(incompleteStopped+" "+why)+toolSentence(current)))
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
	choice := AgentChoice{RunnerID: job.machineID, Harness: job.harness, SignInID: job.signInID, ModelID: job.modelID, EffortID: job.effortID}
	if err := s.checkAvailable(ctx, tx, repo); err != nil {
		return err
	}
	message := describeMessage(*job, true)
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

// reachAfterShares gives the dedicated agent what is left once the shares are done. It waits while
// that agent still answers, such as when its planning turn goes on. A refusal is returned apart from
// an error of the server.
func (s *Service) reachAfterShares(ctx context.Context, chats Conversations, job jobRow) (refused error, waiting bool, err error) {
	_, err = s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		if !j.describing() || j.describeRounds > 0 {
			return nil
		}
		if repo.chatID != "" {
			var err error
			if waiting, err = chats.Busy(ctx, tx, repo.chatID); err != nil || waiting {
				return err
			}
		}
		j.describeDoneAtRound, j.turnsEnded, j.turnOutcome = j.descriptionsDone+j.notesDone, 0, linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED
		if refused = s.reachDescriber(ctx, tx, chats, j, repo); refused != nil {
			return nil
		}
		j.describeRounds = 1
		if j.descriptionsDone >= j.descriptionsNeeded {
			j.noteRounds = 1
		}
		j.activity = describeActivity(*j, false)
		return nil
	})
	return refused, waiting, err
}

// finishDescribing ends a describing job. The graph keeps everything that was saved, and says
// whether it is complete and, when it is not, why.
func (s *Service) finishDescribing(ctx context.Context, job jobRow, reason string) error {
	_, err := s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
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
	// Boundaries kept from an earlier graph keep their cause. Any other cause is what stopped this step.
	if !strings.Contains(row.cause, incompleteKeptPlan) {
		row.cause = reason
	}
	entry, err := s.graphFor(ctx, tx, row)
	switch {
	case err == nil:
		completion := entry.reader.Completion()
		done, required = int64(completion.Done), int64(completion.Required)
		notesDone, notesNeeded := entry.reader.ChangeNoteProgress()
		j.notesDone, j.notesNeeded = int64(notesDone), int64(notesNeeded)
		if notesDone < notesNeeded {
			// The missing notes are reported apart from the coverage, which only the descriptions decide.
			j.warn(fmt.Sprintf(warnNotesMissing, notesDone, notesNeeded))
		}
		if err := settle(entry.reader, &row, entry.scan); err != nil {
			return err
		}
		s.keepJudged(tx, entry, row)
	case isDomain(err):
		// The graph cannot be built now, so it stays partial with the counts that the job knows.
		row.analysis = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL
		row.incompleteSentence = cleanSentence(strings.TrimSpace(row.cause+" "+fmt.Sprintf(incompleteDescribe, required-done, required)), 600)
	default:
		return err
	}
	if err := updateGraphAnalysis(ctx, tx, row); err != nil {
		return err
	}
	now := s.now()
	j.state, j.analysis, j.incompleteSentence = state, row.analysis, row.incompleteSentence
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
SELECT id FROM architecture_jobs WHERE repository_id = $1 AND folder_id = $2 AND state <> 1 AND `+keptScanTest+`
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
	if r.scanJob.scanGraphID != "" {
		// The scan is the graph's: the retry takes a copy, and the graph keeps its own.
		_, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET scan = (SELECT scan FROM architecture_graphs WHERE id = $2) WHERE id = $1`, jobID, r.scanJob.scanGraphID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE architecture_jobs SET scan_graph_id = '' WHERE id = $1`, r.scanJob.id)
		return err
	}
	_, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET scan = (SELECT scan FROM architecture_jobs WHERE id = $2) WHERE id = $1`, jobID, r.scanJob.id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE architecture_jobs SET scan = NULL WHERE id = $1`, r.scanJob.id)
	return err
}
