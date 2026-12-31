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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The describing agents. The owner decided on 2026-12-26 that several agents describe a large map,
// because one agent that had to describe a whole repository stopped reading it, and on 2026-12-31
// that they take the descriptions from one queue.
//
// When a map needs more than Limits.SplitAbove descriptions, 40 in production, the server puts them
// into a queue in the write that starts the describing step. A row of architecture_shares is one
// batch of the queue: at most batchSize items of one area, or of a few small areas that lie beside
// each other. At most shareAgents agents work at one time. Each runs with the harness, the account,
// the model and the read-only tools of the job, and it can describe the items of its own batch only.
// The answer to the call that completes a batch gives the agent the next one, from the same area
// when it has one, until the queue is empty or the agent described agentItems items. A fresh agent
// then goes on, because one agent of the measured map described its first 120 items with care and
// repeated itself afterwards.
//
// The dedicated Architecture agent stays the one that the person talks to: it waits, describes what
// no batch holds, and writes the notes of the changed cards. A map that needs fewer descriptions,
// such as after most refreshes, is described by the dedicated agent alone.
//
// A batch moves through its states in the database, and the driver of the job makes each move but
// the one from an agent's batch to its next one, which the call of the agent makes:
//
//	waiting   no agent has it. It is taken when an agent asks for its next batch, or when a place is
//	          free and the runner is connected, once its pause is over.
//	working   its agent describes. The end of a turn with items missing brings a message, and
//	          describeStalls ends of turns without progress end the attempt. So does an agent that
//	          calls no tool for Limits.Quiet, 15 minutes in production, while the runner is connected.
//	finishing nothing of it is missing, its agent takes no further batch, and it ends its turn, so
//	          that the usage is counted.
//	stopping  its agent was told to stop. It gets the state in result when the end of the agent is
//	          confirmed, or after Limits.StopGrace, 5 minutes in production, so that an agent that
//	          does not stop holds up neither its batch nor its place.
//	done      its descriptions are complete.
//	given     the dedicated agent describes it, because the machine has no place for another agent
//	          while no describing agent runs.
//	left      shareAttempts agents did not complete it, or no further agent can. The map says so.
//
// A server that restarts continues from the same rows. The end of a job, a cancel included, stops
// its agents in the same write. The modes do not differ: the agents run on the runner that holds the
// checkout.

const (
	// batchSize is the most items of one batch.
	batchSize = 10
	// agentItems is how many items one agent describes before a fresh one takes its place.
	agentItems = 60
	// shareAgents is how many describing agents run at one time.
	shareAgents = 4
	// shareAttempts is how many agents may try one batch.
	shareAttempts = 3
)

const (
	shareWaiting   = "waiting"
	shareWorking   = "working"
	shareFinishing = "finishing"
	shareStopping  = "stopping"
	shareDone      = "done"
	shareLeft      = "left"
	shareGiven     = "given"
)

const (
	describerTitle       = "Architecture descriptions"
	activitySharing      = "Several agents describe the important files and routes: %d of %d."
	incompleteShares     = "%d of %d batches of the descriptions were not finished."
	toolSharesRunning    = "Other agents describe the files and routes of this map, batch by batch. Leave the descriptions to them and end your turn with one short sentence. You get a message when something is left for you. A package that you mark as an outside service is still taken."
	toolShareOnly        = "You describe batches of the map. Use architecture_describe for your items, and architecture_show, architecture_find and architecture_read_source to understand them."
	toolNotYourShare     = "belongs to no item of your batch. Describe only the items that the answer lists."
	toolShareDone        = "Your batches are complete. End your turn now with one short sentence."
	toolSharePackage     = "is a package. Leave the packages to the Architecture agent."
	shareStoppedSentence = "The agent stopped before its batch was complete."
	shareQuietSentence   = "The agent went quiet before its batch was complete."
	toolNextBatch        = "That batch is complete. Your next batch is in: %s.\n"
)

// shareRow is one batch of the descriptions of a job. Since is when a waiting one may start, when the
// agent of a working one last showed a sign of work, and since when any other one waits.
type shareRow struct {
	jobID                  string
	number                 int
	area                   string
	items                  []string
	state, result          string
	attempts               int
	chatID, agentID        string
	earlier                []string
	turnsEnded             int
	outcome                linkv1.TurnOutcome
	stalls, missingAtRound int
	since                  time.Time
	cause                  string
}

// holdsAgent reports whether an agent of the share may still run.
func (r shareRow) holdsAgent() bool {
	return r.state == shareWorking || r.state == shareFinishing || r.state == shareStopping
}

// open reports whether the job still waits for the share. An agent that stops after its share was
// done or left keeps a place, and the job does not wait for it.
func (r shareRow) open() bool {
	switch r.state {
	case shareWaiting, shareWorking, shareFinishing:
		return true
	}
	return r.state == shareStopping && r.result == shareWaiting
}

// left reports whether no agent completes the share.
func (r shareRow) left() bool {
	return r.state == shareLeft || r.state == shareStopping && r.result == shareLeft
}

// describedBy counts the items of the batches that an agent completed.
func describedBy(shares []shareRow, agentID string) int {
	items := 0
	for _, share := range shares {
		if share.state == shareDone && slices.Contains(share.earlier, agentID) {
			items += len(share.items)
		}
	}
	return items
}

// nextBatch picks the waiting batch that an agent takes, or -1: one of its area, else the first one
// of an area that no other agent works in, else the first one.
func nextBatch(shares []shareRow, area string, now time.Time) int {
	best, rank := -1, 0
	for i, share := range shares {
		if share.state != shareWaiting || now.Before(share.since) {
			continue
		}
		points := 1
		if share.area == area {
			points = 3
		} else if !slices.ContainsFunc(shares, func(r shareRow) bool { return r.state == shareWorking && r.area == share.area }) {
			points = 2
		}
		if points > rank {
			best, rank = i, points
		}
	}
	return best
}

// give hands a batch to an agent.
func (r *shareRow) give(chatID, agentID string, missing int, now time.Time) {
	r.state, r.attempts, r.since = shareWorking, r.attempts+1, now
	r.chatID, r.agentID = chatID, agentID
	r.turnsEnded, r.stalls, r.missingAtRound = 0, 0, missing
	r.outcome = linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED
}

// release takes the agent of a batch away and remembers it for the usage.
func (r *shareRow) release(state string, now time.Time) {
	if r.agentID != "" {
		r.earlier = append(r.earlier, r.agentID)
	}
	r.state, r.result, r.chatID, r.agentID = state, "", "", ""
	r.turnsEnded, r.outcome, r.stalls, r.since = 0, linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED, 0, now
}

// takeNext completes the batch of an agent and gives it the next one of the queue. It reports none
// when the agent takes no further batch. The caller holds the lock of the job.
func takeNext(ctx context.Context, tx *store.Tx, share shareRow, reader graph.Reader, now time.Time) (shareRow, bool, error) {
	if share.state != shareWorking {
		return shareRow{}, false, nil
	}
	shares, err := listShares(ctx, tx, share.jobID)
	if err != nil {
		return shareRow{}, false, err
	}
	described := describedBy(shares, share.agentID) + len(share.items)
	for {
		at := nextBatch(shares, share.area, now)
		if at < 0 || described+len(shares[at].items) > agentItems {
			return shareRow{}, false, nil
		}
		next := &shares[at]
		_, missing := reader.PendingDescriptions(0, next.items)
		if missing == 0 {
			next.state = shareDone
			if err := saveShare(ctx, tx, *next); err != nil {
				return shareRow{}, false, err
			}
			continue
		}
		next.give(share.chatID, share.agentID, missing, now)
		share.release(shareDone, now)
		if err := saveShare(ctx, tx, share); err != nil {
			return shareRow{}, false, err
		}
		return *next, true, saveShare(ctx, tx, *next)
	}
}

// heard notes that the agent of a batch works, which its next look at the quiet agents reads.
func heard(ctx context.Context, tx *store.Tx, share shareRow, now time.Time) error {
	_, err := tx.Exec(ctx, `UPDATE architecture_shares SET since = $4 WHERE job_id = $1 AND number = $2 AND agent_id = $3 AND state = 'working'`,
		share.jobID, share.number, share.agentID, now)
	return err
}

func (r shareRow) holds(item string) bool { return slices.Contains(r.items, item) }

// stop moves a share to stopping. The caller interrupts its agent.
func (r *shareRow) stop(result string, now time.Time) {
	r.state, r.result, r.since = shareStopping, result, now
}

const shareColumns = `job_id, number, area, items, state, result, attempts, chat_id, agent_id, earlier_agents, turns_ended,
    turn_outcome, stalls, missing_at_round, since, cause`

func scanShare(row pgx.Row) (shareRow, error) {
	var r shareRow
	var items, earlier string
	var outcome int32
	err := row.Scan(&r.jobID, &r.number, &r.area, &items, &r.state, &r.result, &r.attempts, &r.chatID, &r.agentID, &earlier,
		&r.turnsEnded, &outcome, &r.stalls, &r.missingAtRound, &r.since, &r.cause)
	r.items, r.outcome = strings.Split(items, "\n"), linkv1.TurnOutcome(outcome)
	if earlier != "" {
		r.earlier = strings.Split(earlier, "\n")
	}
	return r, err
}

// listShares reads the shares of a job in their order.
func listShares(ctx context.Context, q querier, jobID string) ([]shareRow, error) {
	rows, err := q.Query(ctx, `SELECT `+shareColumns+` FROM architecture_shares WHERE job_id = $1 ORDER BY number`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []shareRow
	for rows.Next() {
		r, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func saveShare(ctx context.Context, tx *store.Tx, r shareRow) error {
	_, err := tx.Exec(ctx, `
UPDATE architecture_shares SET state = $3, result = $4, attempts = $5, chat_id = $6, agent_id = $7, earlier_agents = $8,
    turns_ended = $9, turn_outcome = $10, stalls = $11, missing_at_round = $12, since = $13, cause = $14
WHERE job_id = $1 AND number = $2`, r.jobID, r.number, r.state, r.result, r.attempts, r.chatID, r.agentID,
		strings.Join(r.earlier, "\n"), r.turnsEnded, int32(r.outcome), r.stalls, r.missingAtRound, r.since, r.cause)
	return err
}

// shareOfAgent finds the share that an agent describes for a running job, with that job.
func shareOfAgent(ctx context.Context, q querier, agentID string) (shareRow, jobRow, bool, error) {
	if agentID == "" {
		return shareRow{}, jobRow{}, false, nil
	}
	share, err := scanShare(q.QueryRow(ctx, `SELECT `+shareColumns+` FROM architecture_shares WHERE agent_id = $1 LIMIT 1`, agentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return shareRow{}, jobRow{}, false, nil
	}
	if err != nil {
		return shareRow{}, jobRow{}, false, err
	}
	job, err := readJob(ctx, q, share.jobID, false)
	return share, job, err == nil, err
}

// agentsOfEarlierJobs counts the describing agents of earlier jobs that were told to stop after a
// time and did not end yet.
func agentsOfEarlierJobs(ctx context.Context, tx *store.ReadTx, chats Conversations, job jobRow, after time.Time) (int, error) {
	rows, err := tx.Query(ctx, `
SELECT s.chat_id FROM architecture_shares s JOIN architecture_jobs j ON j.id = s.job_id
WHERE j.repository_id = $1 AND s.job_id <> $2 AND s.state = $3 AND s.since > $4`, job.repositoryID, job.id, shareStopping, after)
	if err != nil {
		return 0, err
	}
	stopping, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	count := 0
	for _, chatID := range stopping {
		if ended, _, err := chats.Ended(ctx, tx, chatID); err != nil {
			return 0, err
		} else if !ended {
			count++
		}
	}
	return count, nil
}

// makeShares puts the missing descriptions of a job's graph into the queue, when they are more than
// the dedicated agent writes by itself. It runs in the write that starts the describing step.
func (s *Service) makeShares(ctx context.Context, tx *store.Tx, jobID string, reader graph.Reader, now time.Time) error {
	pending, total := reader.PendingDescriptions(1<<20, nil)
	if total <= s.limits.SplitAbove {
		return nil
	}
	for i, share := range splitShares(pending) {
		if _, err := tx.Exec(ctx, `
INSERT INTO architecture_shares (job_id, number, area, items, since) VALUES ($1, $2, $3, $4, $5)`,
			jobID, i+1, share.area, strings.Join(share.items, "\n"), now); err != nil {
			return err
		}
	}
	return nil
}

// splitShares groups items, which come in the order of the tree, into batches of whole areas. An
// area that is larger than one batch is cut into parts of about the same size.
func splitShares(pending []graph.PendingItem) []shareRow {
	var out []shareRow
	open := false
	for from := 0; from < len(pending); {
		to := from
		for to < len(pending) && pending[to].Area == pending[from].Area {
			to++
		}
		area, items := nonEmpty(pending[from].Area, "Files outside every area"), make([]string, 0, to-from)
		for _, p := range pending[from:to] {
			items = append(items, p.Item)
		}
		from = to
		if len(items) > batchSize {
			parts := (len(items) + batchSize - 1) / batchSize
			for part := range parts {
				out = append(out, shareRow{area: area, items: items[part*len(items)/parts : (part+1)*len(items)/parts]})
			}
			open = false
			continue
		}
		if last := len(out) - 1; open && len(out[last].items)+len(items) <= batchSize {
			out[last].area += ", " + area
			out[last].items = append(out[last].items, items...)
			continue
		}
		out = append(out, shareRow{area: area, items: items})
		open = true
	}
	return out
}

// describerOpening is the first message of a describing agent.
func describerOpening(share shareRow, missing int) string {
	return fit(fmt.Sprintf(describerText, share.area, missing))
}

// describerMessage asks a describing agent to go on after its turn ended.
func describerMessage(missing int) string {
	return fmt.Sprintf("Your turn ended and %d items of your batch still have no accepted description. Call architecture_describe with no descriptions to read them, and continue. Leave out an item that you cannot describe.", missing)
}

// stopShares stops every agent that still works on a share of a job that ends. The caller holds the
// machines of those agents.
func (s *Service) stopShares(ctx context.Context, tx *store.Tx, jobID string) error {
	shares, err := listShares(ctx, tx, jobID)
	if err != nil {
		return err
	}
	for _, share := range shares {
		if !share.open() && !share.holdsAgent() {
			continue
		}
		if share.state == shareWorking || share.state == shareFinishing {
			if err := s.interruptShare(ctx, tx, share); err != nil {
				return err
			}
		}
		if share.result != shareDone {
			share.result = shareLeft
		}
		if share.holdsAgent() {
			// The agent keeps its place, also for the next job, until its end is confirmed.
			if share.state != shareStopping {
				share.since = s.now()
			}
			share.state = shareStopping
		} else {
			share.state, share.result = share.result, ""
		}
		if err := saveShare(ctx, tx, share); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) interruptShare(ctx context.Context, tx *store.Tx, share shareRow) error {
	chats := s.chats()
	if chats == nil || share.chatID == "" {
		return nil
	}
	if err := chats.Interrupt(ctx, tx, share.chatID); err != nil && !errors.Is(err, ErrNoConversation) {
		return err
	}
	return nil
}

// shareLook is what the driver saw of one share before it changes anything.
type shareLook struct {
	agentID string
	ended   bool
	cause   string
	missing int
}

// lookAtShares reads the shares of a job, how many items of each are missing, and whether their
// agents are gone. Others counts the agents of earlier jobs of the repository that did not end yet.
func (s *Service) lookAtShares(ctx context.Context, chats Conversations, job jobRow) (shares []shareRow, looks map[int]shareLook, others int, err error) {
	looks = map[int]shareLook{}
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if shares, err = listShares(ctx, tx, job.id); err != nil || !slices.ContainsFunc(shares, func(r shareRow) bool { return r.open() || r.holdsAgent() }) {
			return err
		}
		row, err := readGraph(ctx, tx, job.graphID)
		if err != nil {
			return err
		}
		entry, err := s.graphFor(ctx, tx, row)
		if err != nil {
			return err
		}
		for _, share := range shares {
			if !share.open() && !share.holdsAgent() {
				continue
			}
			look := shareLook{agentID: share.agentID}
			_, look.missing = entry.reader.PendingDescriptions(0, share.items)
			if share.holdsAgent() {
				if look.ended, look.cause, err = chats.Ended(ctx, tx, share.chatID); err != nil {
					return err
				}
			}
			looks[share.number] = look
		}
		others, err = agentsOfEarlierJobs(ctx, tx, chats, job, s.now().Add(-s.limits.StopGrace))
		return err
	})
	return shares, looks, others, err
}

// move is the next step of a share, or false when it waits. Online says that the runner is connected,
// and free that a place for another agent is free. A share whose runner is away keeps its agent and
// waits, because the agent goes on or is reported gone when the runner is back.
// Present is since when the server watches the job with its runner connected: an agent is quiet only
// for the time in which its calls could arrive.
func (s *Service) move(share *shareRow, look shareLook, now, present time.Time, online, free bool) (action string, moves bool) {
	const interrupt, start, ask, save = "interrupt", "start", "ask", "save"
	failed := func(cause string, hopeless bool) (string, bool) {
		share.cause = cleanSentence(nonEmpty(cause, shareStoppedSentence), 300)
		result := shareWaiting
		if hopeless || share.attempts >= shareAttempts {
			result = shareLeft
		}
		share.stop(result, now)
		return interrupt, true
	}
	switch share.state {
	case shareWaiting:
		if look.missing == 0 {
			share.state = shareDone
			return save, true
		}
		return start, online && free && !now.Before(share.since)
	case shareWorking:
		switch {
		case look.missing == 0 && (share.turnsEnded > 0 || look.ended):
			share.stop(shareDone, now)
			return interrupt, true
		case look.missing == 0:
			share.state, share.since = shareFinishing, now
			return save, true
		case share.turnsEnded > 0 && failedTurn(share.outcome):
			// The account of every share is the same, so a limit or a lost sign-in ends them all.
			return failed(turnSentence(share.outcome), noAccount(share.outcome))
		case look.ended:
			return failed(look.cause, look.cause == HarnessSignedOut)
		case share.turnsEnded > 0 && online:
			share.stalls++
			if look.missing < share.missingAtRound {
				share.stalls = 0
			}
			if share.stalls >= describeStalls {
				return failed("", false)
			}
			return ask, true
		case online && now.Sub(share.since) >= s.limits.Quiet && now.Sub(present) >= s.limits.Quiet:
			return failed(shareQuietSentence, false)
		}
	case shareFinishing:
		if share.turnsEnded > 0 || look.ended || now.Sub(share.since) >= s.limits.OfflineGrace {
			share.stop(shareDone, now)
			return interrupt, true
		}
	case shareStopping:
		if look.ended || now.Sub(share.since) >= s.limits.StopGrace {
			share.release(share.result, now)
			if share.state == shareWaiting {
				share.since = now.Add(s.limits.OfflineGrace)
			}
			return save, true
		}
	}
	return "", false
}

// machineRemoved reports whether the person removed a machine from Studio. A machine that is only
// away stays in the table.
func (s *Service) machineRemoved(ctx context.Context, machineID string) (bool, error) {
	var kept bool
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM machines WHERE id = $1)`, machineID).Scan(&kept)
	})
	return err == nil && !kept, err
}

// noAccount reports whether a turn ended because the account cannot answer, so that no other agent
// of the account can.
func noAccount(outcome linkv1.TurnOutcome) bool {
	return outcome == linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT || outcome == linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT
}

// driveShares makes the moves of the shares of a describing job that are due. It reports whether a
// share is still open, and how many were left.
func (s *Service) driveShares(ctx context.Context, chats Conversations, job jobRow, d *driver) (open bool, left, total int, cause string, err error) {
	shares, looks, others, err := s.lookAtShares(ctx, chats, job)
	if err != nil {
		return false, 0, 0, "", err
	}
	online := s.online(job.machineID)
	if !online || d.present.IsZero() {
		d.present = s.now()
	}
	present := d.present
	due := func(shares []shareRow) bool {
		running := others
		for _, share := range shares {
			if share.holdsAgent() {
				running++
			}
		}
		for _, share := range shares {
			if _, moves := s.move(&share, looks[share.number], s.now(), present, online, running < shareAgents); moves {
				return true
			}
		}
		return false
	}
	if due(shares) {
		_, err = s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
			if !j.describing() {
				return nil
			}
			var err error
			if shares, err = listShares(ctx, tx, j.id); err != nil {
				return err
			}
			return s.moveShares(ctx, tx, chats, j, repo, shares, looks, others, present, online)
		})
		if err != nil {
			return false, 0, 0, "", err
		}
	}
	for _, share := range shares {
		// The end of a stopped agent brings its last usage, so the job waits for it a while.
		open = open || share.open() || share.state == shareStopping && s.now().Sub(share.since) < s.limits.OfflineGrace
		if share.left() {
			left++
			cause = share.cause
		}
	}
	if slices.ContainsFunc(shares, func(r shareRow) bool { return r.state == shareGiven }) {
		// The dedicated agent describes everything that is missing.
		left = 0
	}
	return open, left, len(shares), cause, nil
}

// moveShares makes the due moves in one write. The shares were read again under the lock, and the
// missing items are counted again here, so a batch and an end of a turn that arrived meanwhile count
// together. An agent that changed meanwhile waits for the next look.
func (s *Service) moveShares(ctx context.Context, tx *store.Tx, chats Conversations, j *jobRow, repo repoRow, shares []shareRow,
	looks map[int]shareLook, others int, present time.Time, online bool) error {
	row, err := readGraph(ctx, tx, j.graphID)
	if err != nil {
		return err
	}
	entry, err := s.graphFor(ctx, tx, row)
	if err != nil {
		return err
	}
	now := s.now()
	running, full, closed := others, false, false
	hopeless := ""
	for _, share := range shares {
		if share.holdsAgent() {
			running++
		}
	}
	step := func(share *shareRow) error {
		look, seen := looks[share.number]
		if !seen || look.agentID != share.agentID {
			return nil
		}
		_, look.missing = entry.reader.PendingDescriptions(0, share.items)
		before := *share
		action, moves := s.move(share, look, now, present, online, running < shareAgents)
		if !moves {
			return nil
		}
		switch action {
		case "interrupt":
			if err := s.interruptShare(ctx, tx, *share); err != nil {
				return err
			}
			if share.result == shareLeft && (noAccount(share.outcome) || look.cause == HarnessSignedOut) {
				hopeless = share.cause
			}
		case "ask":
			err := tx.Savepoint(ctx, func(child *store.Tx) error {
				return domainOnly(chats.Send(ctx, child, share.chatID, describerMessage(look.missing)))
			})
			if err != nil {
				if !errors.Is(err, ErrNoConversation) {
					// The refusal passes, so the next look asks again.
					*share = before
					return nil
				}
				share.cause = shareStoppedSentence
				share.stop(shareWaiting, now)
				if share.attempts >= shareAttempts {
					share.result = shareLeft
				}
				break
			}
			share.turnsEnded, share.missingAtRound, share.since = 0, look.missing, now
		case "start":
			err := s.startShare(ctx, tx, chats, *j, repo, share, look.missing, now)
			switch {
			case errors.Is(err, machines.ErrAgentLimitReached):
				full = true
			case errors.Is(err, machines.ErrNotReady):
				closed = true
			case errors.Is(err, machines.ErrAccountRefused):
				hopeless = share.cause
			case err != nil:
				return err
			}
		}
		switch {
		case before.holdsAgent() && !share.holdsAgent():
			running--
		case !before.holdsAgent() && share.holdsAgent():
			running++
		}
		return saveShare(ctx, tx, *share)
	}
	// The account of an ended agent decides before another agent of it starts.
	for i := range shares {
		if shares[i].state != shareWaiting {
			if err := step(&shares[i]); err != nil {
				return err
			}
		}
	}
	// end gives every waiting share a final state.
	end := func(state, cause string) error {
		for i := range shares {
			if share := &shares[i]; share.state == shareWaiting || share.state == shareStopping && share.result == shareWaiting {
				if share.state == shareWaiting {
					share.state = state
				} else {
					share.result = state
				}
				share.cause = cause
				if err := saveShare(ctx, tx, *share); err != nil {
					return err
				}
			}
		}
		return nil
	}
	// A cause that every agent meets must not start one for every batch. The agents that still work go
	// on, and those that complete a batch let further ones start.
	cause, spent := agentsSpent(shares)
	if spent && running == 0 && hopeless == "" {
		hopeless = cause
	}
	for range shares {
		at := nextBatch(shares, "", now)
		if at < 0 || full || closed || spent || hopeless != "" {
			break
		}
		if err := step(&shares[at]); err != nil {
			return err
		}
		if shares[at].state == shareWaiting && !now.Before(shares[at].since) {
			// No place is free.
			break
		}
	}
	if hopeless != "" {
		// No other agent of the account can work either. The running ones find out by themselves.
		if err := end(shareLeft, hopeless); err != nil {
			return err
		}
	} else if full && running == 0 {
		// Only other agents hold the places, and the dedicated agent of this job may be one of them.
		if err := end(shareGiven, ""); err != nil {
			return err
		}
	}
	if slices.ContainsFunc(shares, shareRow.open) {
		j.activity = fmt.Sprintf(activitySharing, j.descriptionsDone, j.descriptionsNeeded)
	}
	return nil
}

// agentsSpent reports whether too many agents ended without a complete batch: shareAttempts for every
// place, and as many more for every agent that completed one. It returns the last cause.
func agentsSpent(shares []shareRow) (cause string, spent bool) {
	useful, useless := map[string]bool{}, map[string]bool{}
	for _, share := range shares {
		cause = nonEmpty(share.cause, cause)
		if share.state == shareDone && len(share.earlier) > 0 {
			useful[share.earlier[len(share.earlier)-1]] = true
		}
	}
	for _, share := range shares {
		for _, agent := range share.earlier {
			if !useful[agent] {
				useless[agent] = true
			}
		}
	}
	return nonEmpty(cause, shareStoppedSentence), len(useless) >= shareAttempts*(shareAgents+len(useful))
}

// startShare starts an agent for a batch. A machine that runs its most agents costs no attempt, and
// neither does one that connected again and still checks its agents. An account that cannot answer ends
// the share. The error names these three. Every other refusal
// costs an attempt.
func (s *Service) startShare(ctx context.Context, tx *store.Tx, chats Conversations, j jobRow, repo repoRow, share *shareRow, missing int, now time.Time) error {
	var conversation Conversation
	err := tx.Savepoint(ctx, func(child *store.Tx) error {
		choice := AgentChoice{RunnerID: j.machineID, Harness: j.harness, SignInID: j.signInID, ModelID: j.modelID, EffortID: j.effortID}
		var err error
		conversation, err = chats.StartDescriber(ctx, child, repo.repositoryID, choice, describerTitle, describerOpening(*share, missing))
		if err == nil && (conversation.ChatID == "" || conversation.AgentID == "") {
			return errAgentStart
		}
		return domainOnly(err)
	})
	switch {
	case err == nil:
		share.give(conversation.ChatID, conversation.AgentID, missing, now)
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case !errors.Is(err, machines.ErrAgentLimitReached) && !errors.Is(err, machines.ErrNotReady):
		share.attempts++
		share.cause = cleanSentence(refusalSentence(err), 300)
		if share.attempts >= shareAttempts || errors.Is(err, machines.ErrAccountRefused) {
			share.state = shareLeft
		}
	}
	share.since = now.Add(s.limits.OfflineGrace)
	s.log.WarnContext(ctx, "An agent for a share of the descriptions could not start.", "job", j.id, "share", share.number, "error", err)
	for _, known := range []error{machines.ErrAgentLimitReached, machines.ErrNotReady, machines.ErrAccountRefused} {
		if errors.Is(err, known) {
			return known
		}
	}
	return nil
}

// describerJob finds the job of a describing agent that ends a turn, or that the server hears of
// otherwise, when the agent runs on the machine of the job.
func (s *Service) describerJob(ctx context.Context, tx *store.Tx, machineID, agentID string) (shareRow, jobRow, bool, error) {
	share, job, known, err := shareOfAgent(ctx, tx, agentID)
	if err != nil || !known || job.machineID != machineID {
		return shareRow{}, jobRow{}, false, err
	}
	if job, err = readJob(ctx, tx, job.id, true); err != nil {
		return shareRow{}, jobRow{}, false, err
	}
	// The share is read again under the lock of its job.
	if share, _, known, err = shareOfAgent(ctx, tx, agentID); err != nil || !known {
		return shareRow{}, jobRow{}, false, err
	}
	return share, job, true, nil
}

// describerTurnEnded records the end of a turn of a describing agent and counts its usage on the job.
func (s *Service) describerTurnEnded(ctx context.Context, tx *store.Tx, machineID string, ended *linkv1.TurnEnded) error {
	share, job, known, err := s.describerJob(ctx, tx, machineID, ended.GetAgentId())
	if err != nil || !known {
		return err
	}
	share.turnsEnded++
	if share.state == shareWorking {
		share.since = s.now()
	}
	share.outcome = linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED
	if failedTurn(ended.GetOutcome()) {
		share.outcome = ended.GetOutcome()
	}
	if err := saveShare(ctx, tx, share); err != nil {
		return err
	}
	repo, err := readRepo(ctx, tx, job.repositoryID)
	if err != nil {
		return err
	}
	if err := s.readCost(ctx, tx, &job, repo); err != nil {
		return err
	}
	if err := saveJob(ctx, tx, job); err != nil {
		return err
	}
	tx.AfterCommit(func() { s.wake(job.id) })
	return changed(tx, job.repositoryID)
}

// callShareTool answers an Architecture tool of a describing agent. It reads the graph of its job and
// describes the items of its own batch. Every other caller is refused.
func (s *Service) callShareTool(ctx context.Context, tx *store.Tx, machineID, agentID string, request *linkv1.ArchitectureToolRequest) (*linkv1.CallToolResponse, error) {
	share, job, known, err := shareOfAgent(ctx, tx, agentID)
	if err != nil {
		return nil, err
	}
	if !known || job.machineID != machineID {
		return toolRefusal(toolNotYours)
	}
	if !job.describing() || !share.holdsAgent() {
		return toolText(toolShareDone, false)
	}
	repo, err := readRepo(ctx, tx, job.repositoryID)
	if err != nil {
		return nil, err
	}
	// The tools read the graph that the job describes, whatever the person's conversation reads.
	repo.questionGraphID = job.graphID
	var response *linkv1.CallToolResponse
	switch action := request.GetAction().(type) {
	case *linkv1.ArchitectureToolRequest_Lookup:
		response, err = s.toolLookup(ctx, tx, repo, action.Lookup)
	case *linkv1.ArchitectureToolRequest_ReadSource:
		response, err = s.toolReadSource(ctx, tx, repo, machineID, action.ReadSource)
	case *linkv1.ArchitectureToolRequest_Describe:
		response, err = s.toolDescribe(ctx, tx, repo, action.Describe, &share)
	default:
		return toolText(toolShareOnly, false)
	}
	if err != nil {
		return nil, err
	}
	return response, heard(ctx, tx, share, s.now())
}
