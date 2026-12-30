package architecture

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// conversationTitle is the title of the dedicated conversation.
const conversationTitle = "Architecture"

// errAgentStart rolls back the part of a write that tried to reach the agent.
var errAgentStart = store.NewDomainError("The Architecture agent could not be reached.")

// planField reads the list and the index of a problem's field, such as `flows[2].steps[0].item`,
// and the pattern of an area, such as `areas[3].paths[0]`.
var planField = regexp.MustCompile(`^(areas|links|flows|tour|descriptions|ignore)\[(\d+)\](?:\.paths\[(\d+)\]$)?`)

// repairPlan fits an earlier plan to a new scan. It leaves out every part that the check refuses:
// a pattern that matches no file any more, an area that lost all its files, and a link, a flow or a
// stop that names something that is gone. It says what it left out in notes for the person. It
// reports false when the plan cannot be fitted, and the boundaries then follow the folders.
func (s *Service) repairPlan(scan *linkv1.ArchitectureScan, earlier *lgtmv1.ArchitecturePlan) (*lgtmv1.ArchitecturePlan, []string, bool) {
	if earlier == nil {
		return nil, nil, false
	}
	plan := proto.Clone(earlier).(*lgtmv1.ArchitecturePlan)
	var notes []string
	lost := 0
	// shrunk holds the areas that lost a pattern or a child. One of them that holds nothing goes.
	shrunk := map[string]bool{}
	for round := 0; round < 8; round++ {
		problems, advice := s.engine.CheckPlan(scan, plan)
		// Earlier boundaries that leave new code outside every area still fit: the graph keeps them
		// and says that it is partial, until the agent places the new folders.
		problems = slices.DeleteFunc(problems, func(p graph.Problem) bool { return p.Field == graph.CoverageField })
		if len(problems) == 0 {
			if lost > 0 {
				notes = append(notes, fmt.Sprintf("%d stated connections, stops or descriptions no longer fit the checkout and were left out.", lost))
			}
			for i, sentence := range advice {
				if i == 3 {
					break
				}
				notes = append(notes, sentence)
			}
			return plan, notes, true
		}
		drop := map[string]map[int]bool{}
		patterns := map[int]map[int]bool{}
		mark := func(set map[int]bool, index int) map[int]bool {
			if set == nil {
				set = map[int]bool{}
			}
			set[index] = true
			return set
		}
		for _, problem := range problems {
			match := planField.FindStringSubmatch(problem.Field)
			if match == nil {
				return nil, nil, false
			}
			index, err := strconv.Atoi(match[2])
			if err != nil {
				return nil, nil, false
			}
			if match[1] == "areas" && match[3] != "" {
				pattern, err := strconv.Atoi(match[3])
				if err != nil {
					return nil, nil, false
				}
				patterns[index] = mark(patterns[index], pattern)
				continue
			}
			drop[match[1]] = mark(drop[match[1]], index)
		}
		dead := make([]bool, len(plan.Areas))
		emptied := make([]bool, len(plan.Areas))
		for index, area := range plan.Areas {
			if drop["areas"][index] {
				dead[index] = true
			} else if len(patterns[index]) > 0 {
				area.Paths = without(area.Paths, patterns[index])
				shrunk[area.GetId()] = true
			}
		}
		// An area that goes takes the areas inside it along. An area that lost its last pattern
		// and has no area inside it holds no file any more, so it goes as well.
		for again := true; again; {
			again = false
			gone, parents := map[string]bool{}, map[string]bool{}
			for index, area := range plan.Areas {
				if dead[index] && area.GetId() != "" {
					gone[area.GetId()] = true
				}
			}
			for index, area := range plan.Areas {
				if !dead[index] && area.GetParent() != "" && !gone[area.GetParent()] {
					parents[area.GetParent()] = true
				}
			}
			for index, area := range plan.Areas {
				switch {
				case dead[index]:
					continue
				case area.GetParent() != "" && gone[area.GetParent()]:
					dead[index] = true
				case shrunk[area.GetId()] && len(area.GetPaths()) == 0 && !parents[area.GetId()]:
					dead[index], emptied[index] = true, true
				default:
					continue
				}
				again = true
				if area.GetParent() != "" {
					shrunk[area.GetParent()] = true
				}
			}
		}
		var areas []*lgtmv1.ArchitecturePlanArea
		for index, area := range plan.Areas {
			name := cleanSentence(area.GetLabel(), 80)
			if name == "" {
				name = cleanSentence(area.GetId(), 80)
			}
			switch {
			case emptied[index]:
				notes = append(notes, fmt.Sprintf("The area %q lost all its files and was left out.", name))
			case dead[index]:
				notes = append(notes, fmt.Sprintf("The area %q no longer fits the checkout and was left out.", name))
			default:
				areas = append(areas, area)
			}
		}
		if len(areas) == 0 {
			return nil, nil, false
		}
		plan.Areas = areas
		var flows []*lgtmv1.ArchitecturePlanFlow
		for index, flow := range plan.Flows {
			if drop["flows"][index] {
				notes = append(notes, fmt.Sprintf("The flow %q no longer fits the checkout and was left out.", cleanSentence(flow.GetTitle(), 80)))
				continue
			}
			flows = append(flows, flow)
		}
		plan.Flows = flows
		before := len(plan.Links) + len(plan.Tour) + len(plan.Descriptions) + len(plan.Ignore)
		plan.Links = without(plan.Links, drop["links"])
		plan.Tour = without(plan.Tour, drop["tour"])
		plan.Descriptions = without(plan.Descriptions, drop["descriptions"])
		plan.Ignore = without(plan.Ignore, drop["ignore"])
		lost += before - (len(plan.Links) + len(plan.Tour) + len(plan.Descriptions) + len(plan.Ignore))
	}
	return nil, nil, false
}

// without returns a list without the elements at the given places.
func without[T any](list []T, drop map[int]bool) []T {
	if len(drop) == 0 {
		return list
	}
	var kept []T
	for index, element := range list {
		if !drop[index] {
			kept = append(kept, element)
		}
	}
	return kept
}

// scanChanges lists the tracked files that differ between two scans.
type scanChanges struct {
	added, changed, deleted []string
}

func (c scanChanges) count() int { return len(c.added) + len(c.changed) + len(c.deleted) }

// compareScans finds the files that were added, changed or deleted between two scans.
func compareScans(previous, current *linkv1.ArchitectureScan) scanChanges {
	var out scanChanges
	if previous == nil || current == nil {
		return out
	}
	before := make(map[string]string, len(previous.GetFiles()))
	for _, file := range previous.GetFiles() {
		before[file.GetPath()] = file.GetHash()
	}
	for _, file := range current.GetFiles() {
		hash, known := before[file.GetPath()]
		switch {
		case !known:
			out.added = append(out.added, file.GetPath())
		case hash != file.GetHash():
			out.changed = append(out.changed, file.GetPath())
		}
		delete(before, file.GetPath())
	}
	for path := range before {
		out.deleted = append(out.deleted, path)
	}
	sort.Strings(out.deleted)
	return out
}

// jobMaterials is what the provisional graph and the saved graph of a job are built from.
type jobMaterials struct {
	scan     *linkv1.ArchitectureScan
	scanData []byte
	// agentPlan is the plan that the agent submitted and the server accepted. It may be nil.
	agentPlan *lgtmv1.ArchitecturePlan
	// basePlan is the plan of the graph that a refresh keeps. It may be nil.
	basePlan     *lgtmv1.ArchitecturePlan
	baseReviewed bool
	previous     *linkv1.ArchitectureScan
	// previousUnread is true when an earlier graph keeps a scan that could not be decoded, so no
	// description may be pruned for want of its items.
	previousUnread bool
	corrections    []*lgtmv1.ArchitectureCorrection
	descriptions   []graph.Description
	work           []graph.Work
	version        int64
}

// gatherJob reads what the graphs of a job are built from, in one read or one write. withData
// also returns the compressed scan, which the saved graph stores.
func (s *Service) gatherJob(ctx context.Context, q querier, job jobRow, withData bool) (*jobMaterials, error) {
	m := &jobMaterials{scan: s.cache.jobScan(job.id)}
	var plan []byte
	if m.scan == nil || withData {
		if err := q.QueryRow(ctx, `SELECT scan, plan FROM architecture_jobs WHERE id = $1`, job.id).Scan(&m.scanData, &plan); err != nil {
			return nil, err
		}
		if len(m.scanData) == 0 {
			return nil, errRead
		}
	} else if err := q.QueryRow(ctx, `SELECT plan FROM architecture_jobs WHERE id = $1`, job.id).Scan(&plan); err != nil {
		return nil, err
	}
	if m.scan == nil {
		scan, err := decodeScan(m.scanData, s.limits.MaxScanBytes)
		if err != nil {
			return nil, errRead
		}
		m.scan = scan
	}
	if job.planAccepted && len(plan) > 0 {
		m.agentPlan = &lgtmv1.ArchitecturePlan{}
		if err := proto.Unmarshal(plan, m.agentPlan); err != nil {
			return nil, errRead
		}
	}
	if job.refresh && job.baseGraphID != "" {
		base, err := readGraph(ctx, q, job.baseGraphID)
		if err == nil && base.repositoryID == job.repositoryID {
			if m.basePlan, err = readGraphPlan(ctx, q, base.id); err != nil {
				return nil, err
			}
			m.baseReviewed = base.agentReviewed
		} else if err != nil && !errors.Is(err, errNoGraph) {
			return nil, err
		}
	}
	// The graph before the new one is the newest saved graph that still has its scan.
	previousID, previousGz, err := previousScanOf(ctx, q, job.repositoryID, 1<<62)
	if err != nil {
		return nil, err
	}
	if previousID != "" {
		if cached := s.cache.stale(previousID); cached != nil {
			m.previous = cached.scan
		} else if previous, err := decodeScan(previousGz, s.limits.MaxScanBytes); err == nil {
			m.previous = previous
		}
		m.previousUnread = m.previous == nil
	}
	if m.work, err = s.teamWorkOf(ctx, q, job.repositoryID); err != nil {
		return nil, err
	}
	if m.corrections, err = listCorrections(ctx, q, job.repositoryID); err != nil {
		return nil, err
	}
	if m.descriptions, err = listDescriptions(ctx, q, job.repositoryID); err != nil {
		return nil, err
	}
	repo, err := readRepo(ctx, q, job.repositoryID)
	if err != nil {
		return nil, err
	}
	m.version = repo.correctionsVersion
	return m, nil
}

// provisional returns the graph that the agent of a job reads before its plan arrives. It is built
// from the scan with the earlier boundaries of a refresh, or with boundaries by folder.
func (s *Service) provisional(ctx context.Context, q querier, job jobRow) (*built, error) {
	key := provisionalKey(job.id)
	if entry := s.cache.get(key, 0); entry != nil {
		return entry, nil
	}
	unlock := s.cache.lock(key)
	defer unlock()
	if entry := s.cache.get(key, 0); entry != nil {
		return entry, nil
	}
	m, err := s.gatherJob(ctx, q, job, false)
	if err != nil {
		return nil, err
	}
	plan, _, fits := s.repairPlan(m.scan, m.basePlan)
	if !fits {
		plan = s.engine.DefaultPlan(m.scan)
	}
	row := graphRow{
		repositoryID: job.repositoryID, jobID: job.id, createdAt: job.startedAt, folderID: job.folderID,
		machineID: job.machineID, machineName: job.machineName, checkoutPath: job.checkoutPath,
	}
	reader, err := s.engine.Build(s.input(row, m.scan, m.previous, plan, m.corrections, m.descriptions, m.work, nil))
	if err != nil || reader == nil {
		return nil, errBuild
	}
	entry := &built{key: key, reader: reader, scan: m.scan, previous: m.previous, row: row}
	s.cache.put(entry)
	return entry, nil
}

// advance moves a job from the agent's step to the build, with a warning when the agent gave no
// plan.
func (s *Service) advance(ctx context.Context, job jobRow, warning string) error {
	_, err := s.mutate(ctx, job.id, holdJob, func(_ context.Context, _ *store.Tx, j *jobRow, _ repoRow) error {
		if warning != "" {
			j.warn(warning)
		}
		j.stage, j.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, activityBuilding
		return nil
	})
	return err
}

// kept chooses the warning of a job whose agent gave no plan: a refresh keeps the earlier
// boundaries, and a first analysis follows the folders.
func kept(job jobRow, first, refresh string) string {
	if job.refresh {
		return refresh
	}
	return first
}

// stepPlan runs the agent's step of a job. It starts the dedicated conversation, or tells a
// living one what changed, and waits for an accepted plan. When a turn of the agent ends without
// one, it reminds the agent once. After that, and after the time limit, the job goes on without
// the agent. The step never fails the job.
func (s *Service) stepPlan(ctx context.Context, job jobRow, d *driver) error {
	chats := s.chats()
	if !job.useAgent {
		return s.advance(ctx, job, "")
	}
	if chats == nil {
		return s.advance(ctx, job, warnNoAgents)
	}
	// The agent's lookups read the provisional graph. Building it here keeps the first tool call
	// fast, also after another process took the job over.
	var entry *built
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		entry, err = s.provisional(ctx, tx, job)
		return err
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return s.advance(ctx, job, warnNotPrepared)
	}
	if job.retry && job.planningStartedAt == nil {
		// A retry plans on the scan that an earlier job kept. It does only while the checkout still
		// holds what that scan read; otherwise, or when the runner cannot say, the checkout is scanned again.
		if again, err := s.rescanIfChanged(ctx, job, entry.scan); err != nil || again {
			return err
		}
	}
	if job.planningStartedAt == nil {
		started := false
		var refused error
		_, err := s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
			if refused = s.reachAgent(ctx, tx, chats, j, repo, entry); refused != nil {
				j.refuseStart(refusalSentence(refused))
				return nil
			}
			now := s.now()
			j.planningStartedAt, j.costOpen, j.turnsEnded, j.nudged = &now, true, 0, false
			j.turnOutcome, j.toolsRefused, j.refusedTool = linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED, 0, ""
			j.activity = activityPlanning
			started = true
			return nil
		})
		if err != nil || !started {
			if err == nil && refused != nil {
				s.logRefusal(ctx, job, refused)
			}
			return err
		}
		job.planningStartedAt = new(time.Time)
		*job.planningStartedAt = time.Now()
	}
	deadline := job.planningStartedAt.Add(s.limits.PlanningLimit)
	for {
		current, err := s.loadJob(ctx, job.id)
		if err != nil {
			return err
		}
		if !current.running() || current.owner != s.instance {
			return errStopped
		}
		if current.stage != lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING {
			return nil
		}
		if current.planningStartedAt != nil {
			deadline = current.planningStartedAt.Add(s.limits.PlanningLimit)
		}
		gone, cause := false, ""
		if current.turnsEnded == 0 {
			gone, cause = s.agentEnded(ctx, chats, current)
		}
		switch {
		case current.planAccepted:
			return s.advance(ctx, current, "")
		case !time.Now().Before(deadline):
			_, err := s.mutate(ctx, current.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
				if j.stage != current.stage {
					return nil
				}
				if !j.planAccepted {
					if err := s.interruptPlanning(ctx, tx, repo); err != nil {
						return err
					}
					j.warn(kept(*j, warnLate, warnKeptPlanLate))
				}
				j.stage, j.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, activityBuilding
				return nil
			})
			return err
		case gone:
			_, err := s.mutate(ctx, current.id, holdJob, func(_ context.Context, _ *store.Tx, j *jobRow, _ repoRow) error {
				j.refuseStart(cause)
				return nil
			})
			if err == nil {
				s.logRefusal(ctx, current, endedBefore(cause))
			}
			return err
		case current.turnsEnded > 0 && failedTurn(current.turnOutcome):
			// A reminder cannot help an agent whose harness refused the turn or whose account cannot answer.
			return s.advance(ctx, current, kept(current, warnTurnFailed, warnKeptTurn))
		case current.turnsEnded > 0 && current.nudged:
			return s.advance(ctx, current, kept(current, warnNoPlan, warnKeptPlan))
		case current.turnsEnded > 0:
			reminded := false
			_, err := s.mutate(ctx, current.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
				if j.planAccepted {
					return nil
				}
				err := tx.Savepoint(ctx, func(child *store.Tx) error {
					if repo.chatID == "" {
						return errAgentStart
					}
					if err := chats.Send(ctx, child, repo.chatID, nudgeMessage()); err != nil {
						return errAgentStart
					}
					return nil
				})
				if err != nil {
					j.warn(kept(*j, warnNoReminder, warnKeptReminder))
					j.stage, j.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, activityBuilding
					return nil
				}
				j.nudged, j.turnsEnded, j.activity = true, 0, activityNudged
				reminded = true
				return nil
			})
			if err != nil {
				return err
			}
			if !reminded {
				return nil
			}
			continue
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

// rescanIfChanged compares the kept scan of a retry with the checkout. When the checkout changed,
// or the runner could not answer, the job goes back to scanning and the kept scan goes.
func (s *Service) rescanIfChanged(ctx context.Context, job jobRow, scan *linkv1.ArchitectureScan) (bool, error) {
	reply, err := s.probe(ctx, job.machineID, job.checkoutPath, scan.GetFingerprint(), scan.GetRevision())
	if err == nil && reply.GetFingerprint() != "" && reply.GetFingerprint() == scan.GetFingerprint() && reply.GetRevision() == scan.GetRevision() {
		return false, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	_, err = s.mutate(ctx, job.id, holdRepository, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET scan = NULL WHERE id = $1`, j.id); err != nil {
			return err
		}
		j.stage, j.scanStarted, j.retry = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_SCANNING, false, false
		j.filesDone, j.filesTotal, j.filesReused = 0, 0, 0
		j.activity = activityRescan
		return nil
	})
	return err == nil, err
}

// refuseStart moves a job whose agent did not start to the build. The job keeps the sentence that
// names the cause, and the build puts it into the saved graph.
func (j *jobRow) refuseStart(cause string) {
	j.warn(kept(*j, warnNoStart, warnKeptPlanStart))
	j.incompleteSentence = cleanSentence(cause, 300)
	j.stage, j.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, activityBuilding
}

// logRefusal records why the agent of a job did not start, with the choice that was refused.
func (s *Service) logRefusal(ctx context.Context, job jobRow, err error) {
	s.log.WarnContext(ctx, "The Architecture agent could not start.", "job", job.id, "repository", job.repositoryID,
		"machine", job.machineID, "harness", job.harness, "model", job.modelID, "effort", job.effortID, "error", err)
}

// endedBefore is the error of an agent that started and ended without a turn.
func endedBefore(cause string) error {
	return errors.New(strings.TrimSpace("The agent ended before its first turn. " + cause))
}

// agentEnded reports whether the agent of a planning job failed or stopped before it ended a turn,
// such as when an older runner refused to start it, and the sentence that names the cause. A read
// that fails says no, and the planning limit still bounds the wait.
func (s *Service) agentEnded(ctx context.Context, chats Conversations, job jobRow) (bool, string) {
	ended, cause := false, ""
	_ = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		repo, err := readRepo(ctx, tx, job.repositoryID)
		if err != nil || repo.chatID == "" {
			return err
		}
		ended, cause, err = chats.Ended(ctx, tx, repo.chatID)
		return err
	})
	return ended, cause
}

// reachAgent gives the agent its task inside the job's write. A refresh tells the living
// conversation what changed. Every other job, and a refresh whose conversation is gone, starts
// the conversation anew with the opening instructions. A failure leaves the write as it was.
func (s *Service) reachAgent(ctx context.Context, tx *store.Tx, chats Conversations, job *jobRow, repo repoRow, entry *built) error {
	choice := AgentChoice{RunnerID: job.machineID, Harness: job.harness, SignInID: job.signInID, ModelID: job.modelID, EffortID: job.effortID}
	changes := compareScans(entry.previous, entry.scan)
	if err := s.checkAvailable(ctx, tx, repo); err != nil {
		return err
	}
	historical, err := repo.historical(ctx, tx)
	if err != nil {
		return err
	}
	if job.refresh && repo.chatID != "" && repo.choice() == choice && !historical {
		err := tx.Savepoint(ctx, func(child *store.Tx) error {
			return domainOnly(chats.Send(ctx, child, repo.chatID, refreshMessage(entry.scan, changes)))
		})
		if err == nil {
			return bindQuestion(ctx, tx, job.repositoryID, "")
		}
	}
	var conversation Conversation
	err = tx.Savepoint(ctx, func(child *store.Tx) error {
		var err error
		conversation, err = chats.Start(ctx, child, job.repositoryID, choice, conversationTitle, planningOpening(entry.scan, job.refresh, changes))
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

// unreached is a refusal of the conversations part. It counts as errAgentStart, and it keeps the
// refusal, so that the job and the log can name the real cause.
type unreached struct{ cause error }

func (e *unreached) Error() string        { return errAgentStart.Error() + " " + e.cause.Error() }
func (e *unreached) Is(target error) bool { return target == errAgentStart }
func (e *unreached) Unwrap() error        { return e.cause }

// domainOnly keeps a refusal of the conversations part inside a savepoint. A refusal has a sentence
// for the person. Every other error, such as one of the database, stays as it is.
func domainOnly(err error) error {
	if err == nil || errors.Is(err, ErrNoConversation) || refusalSentence(err) == "" {
		return err
	}
	return &unreached{cause: err}
}

// refusalSentence returns the sentence that a refusal has for the person, and nothing for an error
// of the database or of the server, whose text can hold data.
func refusalSentence(err error) string {
	var refusal interface{ Refusal() string }
	if errors.As(err, &refusal) {
		return refusal.Refusal()
	}
	var public *connect.Error
	if errors.As(err, &public) {
		return public.Message()
	}
	return store.DomainSentence(err)
}

// withCause adds the cause of a refused start to a sentence.
func withCause(sentence string, err error) string {
	return cleanSentence(sentence+" "+refusalSentence(err), 400)
}

// choosePlan picks the boundaries of a job's graph: the plan that the agent submitted, else the
// earlier plan of a refresh fitted to the new scan, else nil, which follows the folders.
func (s *Service) choosePlan(m *jobMaterials, job *jobRow) (*lgtmv1.ArchitecturePlan, bool) {
	if m.agentPlan != nil {
		return m.agentPlan, true
	}
	if m.basePlan != nil {
		plan, notes, fits := s.repairPlan(m.scan, m.basePlan)
		if fits {
			for _, note := range notes {
				job.warn(note)
			}
			return plan, m.baseReviewed
		}
		job.warn(warnEarlierPlan)
	}
	return nil, false
}

// stepBuild builds the graph of a job from its scan, its plan and the corrections, saves it and
// ends the job.
func (s *Service) stepBuild(ctx context.Context, job jobRow) error {
	var m *jobMaterials
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		m, err = s.gatherJob(ctx, tx, job, true)
		return err
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errRead) {
		return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_OTHER, sentenceUnreadable)
	}
	if err != nil {
		return err
	}
	working := job
	plan, reviewed := s.choosePlan(m, &working)
	// An agent that gave no accepted boundaries leaves the analysis incomplete. The scan stays
	// with the job, so that a retry runs the agent on the same scan.
	agentFailed := job.useAgent && m.agentPlan == nil
	reason := ""
	if agentFailed {
		reason = incompleteReason(working, agentWarning(working))
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	row := graphRow{
		id: id, repositoryID: job.repositoryID, jobID: job.id, revision: clip(m.scan.GetRevision(), 64),
		fingerprint: clip(m.scan.GetFingerprint(), 128), createdAt: s.now(), agentReviewed: reviewed,
		folderID: job.folderID, machineID: job.machineID, machineName: job.machineName, checkoutPath: job.checkoutPath,
		hasPlan: plan != nil, hasScan: true,
	}
	reader, err := s.engine.Build(s.input(row, m.scan, m.previous, plan, m.corrections, m.descriptions, m.work, nil))
	if err != nil || reader == nil {
		return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_OTHER, sentenceNoBuild)
	}
	switch {
	case agentFailed && reviewed:
		row.cause = cleanSentence(reason+" "+incompleteKeptPlan, 400)
	case agentFailed:
		// The mark of a folder map: no agent drew it, although the person asked for one.
		row.analysis, row.cause = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS, reason
	}
	if err := settle(reader, &row, m.scan); err != nil {
		return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_OTHER, sentenceNoBuild)
	}
	completion := reader.Completion()
	done, required := completion.Done, completion.Required
	notesDone, notesNeeded := reader.ChangeNoteProgress()
	imported, err := s.jobOfImport(ctx, job.id)
	if err != nil {
		return err
	}
	// The agent describes what is missing after its boundaries were accepted, while the person
	// already reads the saved graph. It also writes the notes of the cards that changed through a
	// task of a team, except for an import, which never waits for them.
	describe := !agentFailed && job.useAgent && reviewed && (done < required || notesDone < notesNeeded && !imported) && s.chats() != nil
	var encodedPlan []byte
	if plan != nil {
		if encodedPlan, err = proto.Marshal(plan); err != nil {
			return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_OTHER, sentenceNoBuild)
		}
	}
	saved := true
	_, err = s.mutate(ctx, job.id, holdRepository, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		now := s.now()
		j.warnings = working.warnings
		j.descriptionsDone, j.descriptionsNeeded = int64(done), int64(required)
		j.notesDone, j.notesNeeded = int64(notesDone), int64(notesNeeded)
		if agentFailed {
			j.keepScan, j.incompleteSentence = true, reason
		}
		if agentFailed && !reviewed {
			// A folder map never replaces a graph whose boundaries an agent drew.
			newest, has, err := newestGraph(ctx, tx, j.repositoryID)
			if err != nil {
				return err
			}
			if has && newest.agentReviewed {
				saved = false
				j.state = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_FAILED
				j.failure = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_AGENT
				j.failureSentence = cleanSentence(reason+" "+incompleteKeptGraph, 400)
				j.analysis = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS
				j.activity, j.finishedAt = "", &now
				return s.closeJob(ctx, tx, j, repo)
			}
		}
		var err error
		if row.seq, err = nextGraphSeq(ctx, tx, j.repositoryID); err != nil {
			return err
		}
		// Probe the registered checkout after the import worktree is retired.
		if s.importModels != nil {
			head, err := importHead(ctx, tx, j.id)
			if err != nil {
				return err
			}
			if head != "" {
				place, err := readFolder(ctx, tx, j.repositoryID, j.folderID)
				if err != nil {
					return err
				}
				row.checkoutPath = place.path
			}
		}
		if err := insertGraph(ctx, tx, row, encodedPlan, m.scanData); err != nil {
			return err
		}
		if j.keepScan {
			// The graph stores the scan that a retry reuses, so the job keeps no second copy.
			j.keepScan, j.scanGraphID = false, row.id
		}
		if reviewed {
			if err := savePlanDescriptions(ctx, tx, j.repositoryID, j.id, reader, now); err != nil {
				return err
			}
		}
		if err := saveRefusals(ctx, tx, j.repositoryID, j.id, reader, now); err != nil {
			return err
		}
		if err := s.pruneGraphs(ctx, tx, j.repositoryID); err != nil {
			return err
		}
		// The new graph and the one before it keep their scans; a description of an item that
		// neither holds belongs to a deleted file.
		if !m.previousUnread {
			if err := pruneDescriptions(ctx, tx, j.repositoryID, m.scan, m.previous); err != nil {
				return err
			}
		}
		// The graph was scanned a moment ago, so it is known to match its checkout.
		fresh := &lgtmv1.ArchitectureFreshness{
			Checked: true, CheckedAt: timestamppb.New(now), Revision: row.revision, RunnerOnline: true,
		}
		if row.checkoutPath != j.checkoutPath {
			fresh = &lgtmv1.ArchitectureFreshness{}
		}
		if err := saveFreshness(ctx, tx, j.repositoryID, row.id, fresh); err != nil {
			return err
		}
		j.graphID, j.revision = row.id, row.revision
		j.analysis, j.incompleteSentence = row.analysis, row.incompleteSentence
		if describe {
			// The job goes on: the graph holds the scan now, and the agent describes the rest.
			if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET scan = NULL, plan = NULL WHERE id = $1`, j.id); err != nil {
				return err
			}
			j.stage = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING
			j.describingStartedAt, j.describeRounds, j.describeStalls, j.describeDoneAtRound = &now, 0, 0, int64(done+notesDone)
			j.costOpen = true
			j.activity = describeActivity(*j, false)
			return s.makeShares(ctx, tx, j.id, reader, now)
		}
		if reviewed && notesDone < notesNeeded {
			j.warn(fmt.Sprintf(warnNotesMissing, notesDone, notesNeeded))
		}
		j.state = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED
		j.activity, j.finishedAt = "", &now
		return s.closeJob(ctx, tx, j, repo)
	})
	if err != nil {
		return err
	}
	if saved {
		s.cache.put(&built{key: row.id, version: m.version, reader: reader, scan: m.scan, previous: m.previous, row: row})
		s.noteProbe(job.repositoryID)
	}
	return nil
}

// saveFreshness stores the last comparison of a graph with its checkout. The caller holds the
// repository's lock, or made the repository's row.
func saveFreshness(ctx context.Context, tx *store.Tx, repositoryID, graphID string, fresh *lgtmv1.ArchitectureFreshness) error {
	encoded, err := proto.Marshal(fresh)
	if err != nil {
		return errInvalid
	}
	_, err = tx.Exec(ctx, `
UPDATE architecture_repositories SET freshness = $2, freshness_graph_id = $3 WHERE repository_id = $1`,
		repositoryID, blobArg(encoded), graphID)
	return err
}
