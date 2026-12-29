package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A project has at most one stall notice, which lists each piece of work that stands still. Only the sweep
// changes it, and the sweep checks one machine after the other. The notice is announced once: work that
// joins it later changes it in place.

// stallItem is one line of the notice.
type stallItem struct {
	Key           string
	Kind          webv1.StalledWorkKind
	Title, Text   string
	Task, Sprint  string
	Agent, Runner string
	State         stallState
}

// listStall puts a piece of work on the notice of its project. A new notice gets the identifier.
func listStall(ctx context.Context, tx *store.Tx, id, project string, item stallItem, now time.Time) error {
	if _, err := tx.Exec(ctx, "INSERT INTO project_stalls (project_id, id, announced_at) VALUES ($1, $2, $3) ON CONFLICT (project_id) DO NOTHING", project, id, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO stalled_work (project_id, work_key, kind, title, body, task_id, sprint_id, agent_id, machine_id, since, cause, action, action_agent_id, revision)
VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, ''), $10, $11, $12, NULLIF($13, ''), $14)
ON CONFLICT (project_id, work_key) DO UPDATE SET title = excluded.title, body = excluded.body, agent_id = excluded.agent_id,
    cause = excluded.cause, action = excluded.action, action_agent_id = excluded.action_agent_id, revision = excluded.revision`,
		project, item.Key, int32(item.Kind), item.Title, item.Text, item.Task, item.Sprint, item.Agent, item.Runner, now,
		int32(item.State.Cause), int32(item.State.Action), item.State.ActionAgent, item.State.Revision); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// unlistStalls takes work off the notices. A notice without work ends.
func unlistStalls(ctx context.Context, tx *store.Tx, keys ...string) error {
	rows, err := tx.Query(ctx, "DELETE FROM stalled_work WHERE work_key = ANY($1) RETURNING project_id", keys)
	if err != nil {
		return err
	}
	changed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	slices.Sort(changed)
	for _, project := range slices.Compact(changed) {
		if _, err := tx.Exec(ctx, "DELETE FROM project_stalls WHERE project_id = $1 AND NOT EXISTS (SELECT 1 FROM stalled_work WHERE project_id = $1)", project); err != nil {
			return err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved}); err != nil {
			return err
		}
	}
	return nil
}

// listWork puts stalled work on the notice, with what brings it back.
func (s *Service) listWork(ctx context.Context, tx *store.Tx, w stalledWork, worker, text string, now time.Time) error {
	item := stallItem{Key: w.id(), Title: w.Title, Task: w.Task, Sprint: w.Sprint}
	var err error
	if item.State, _, err = s.stallStateOf(ctx, tx, item.Key, now); err != nil {
		return err
	}
	item.Agent = item.State.Agent
	var project, lead, state string
	if err := tx.QueryRow(ctx, "SELECT p.id, a.name, a.state FROM projects p JOIN agents a ON a.id = p.lead_agent_id WHERE a.id = $1", w.ProjectLead).Scan(&project, &lead, &state); err != nil {
		return err
	}
	way := "A message to " + lead + " starts the work again."
	if state == "failed" || state == "stopped" {
		way = "Resume starts " + lead + " and the work again."
	}
	switch w.Kind {
	case "task":
		item.Kind = webv1.StalledWorkKind_STALLED_WORK_KIND_TASK
	case "lead":
		item.Kind = webv1.StalledWorkKind_STALLED_WORK_KIND_SPRINT
	case "review":
		item.Kind = webv1.StalledWorkKind_STALLED_WORK_KIND_REVIEW
	case "import":
		item.Kind = webv1.StalledWorkKind_STALLED_WORK_KIND_PROJECT
	case "start":
		item.Kind = webv1.StalledWorkKind_STALLED_WORK_KIND_START
		way = "Resume starts " + worker + " again."
	}
	item.Text = text + " " + way
	id, err := store.NewID()
	if err != nil {
		return err
	}
	return listStall(ctx, tx, id, project, item, now)
}

// waitsOnPurpose reports whether a lead recorded that the work waits, and the awaited work can still move or
// is itself reported. A sprint whose tasks all wait waits with them. Awaited work that nobody has left on
// its way holds nothing back, and neither does work that needs the waiting work first.
func (s *Service) waitsOnPurpose(ctx context.Context, tx *store.Tx, w stalledWork, now time.Time) (bool, error) {
	if w.Sprint == "" {
		return false, nil
	}
	rows, err := tx.Query(ctx, `SELECT ww.for_sprint_id, ww.for_task_id, ww.task_id FROM work_waits ww WHERE ww.sprint_id = $1 AND `+board.OpenWait+`
 AND (ww.task_id = '' OR ww.task_id = $2 OR $3 AND EXISTS (SELECT 1 FROM tasks t WHERE t.id = ww.task_id AND t.state NOT IN ('done', 'dropped'))
  AND NOT EXISTS (SELECT 1 FROM tasks x WHERE x.sprint_id = $1 AND x.state = 'queued' AND x.kind <> 3 AND `+board.StartableTask+`
   AND NOT EXISTS (SELECT 1 FROM work_waits o WHERE o.sprint_id = x.sprint_id AND o.task_id = x.id)))
 ORDER BY ww.for_sprint_id, ww.for_task_id, ww.task_id`, w.Sprint, w.Task, w.Kind == "lead")
	if err != nil {
		return false, err
	}
	type place struct{ Sprint, Task, Waiting string }
	awaited, err := pgx.CollectRows(rows, pgx.RowToStructByPos[place])
	if err != nil {
		return false, err
	}
	for _, at := range awaited {
		if circle, err := board.WaitsFor(ctx, tx, board.WorkPlace{Sprint: at.Sprint, Task: at.Task}, board.WorkPlace{Sprint: w.Sprint, Task: at.Waiting}); err != nil {
			return false, err
		} else if circle {
			continue
		}
		if held, err := board.ReviewOnHold(ctx, tx, at.Sprint); err != nil || held {
			return held, err
		}
		var goes bool
		if err := tx.QueryRow(ctx, `SELECT s.phase_id = 'paused'
 OR EXISTS (SELECT 1 FROM work_waits o WHERE o.sprint_id = s.id AND (o.task_id = '' OR $3 = '' OR o.task_id = $3))
 OR EXISTS (SELECT 1 FROM sprints d WHERE d.id = ANY(s.depends_on) AND d.phase_id <> 'done')
 OR EXISTS (SELECT 1 FROM requests r WHERE r.open AND r.sprint_id = s.id)
 OR EXISTS (SELECT 1 FROM review_series r WHERE r.sprint_id = s.id AND r.state IN (3, 4))
 OR EXISTS (SELECT 1 FROM import_browser_waits b WHERE b.sprint_id = s.id AND b.waiting > 0 AND s.phase_id = 'verify')
 OR EXISTS (SELECT 1 FROM agents a WHERE a.project_id = s.project_id
  AND (`+movingAgent("a")+` OR a.resume_mark IS NOT NULL OR a.holds_folder AND a.state IN ('failed', 'stopped'))
  AND (a.id = team.id OR a.started_by_agent_id = team.id AND a.role <> 'team_lead' OR EXISTS (SELECT 1 FROM tasks t WHERE t.sprint_id = s.id AND t.holder_agent_id = a.id)
   OR EXISTS (SELECT 1 FROM import_reviews i WHERE i.sprint_id = s.id AND i.worker_id = a.id)))
 OR EXISTS (SELECT 1 FROM (`+recoveryWork+`) c WHERE c.sprint = s.id AND ($3 = '' OR c.task IN ('', $3)))
 FROM sprints s JOIN projects p ON p.id = s.project_id
 JOIN agents team ON team.id = coalesce((SELECT tm.id FROM teams tm WHERE NOT tm.deleted AND s.id = ANY(tm.sprint_ids) LIMIT 1), p.lead_agent_id)
 WHERE s.id = $2`, now, at.Sprint, at.Task).Scan(&goes); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if goes {
			return true, nil
		}
	}
	return false, nil
}

// awayMachines returns the machines of the project's agents that are not connected.
func (s *Service) awayMachines(ctx context.Context, tx *store.Tx, lead string) ([]string, error) {
	rows, err := tx.Query(ctx, "SELECT DISTINCT a.machine_id FROM agents a JOIN projects p ON p.id = a.project_id WHERE p.lead_agent_id = $1 ORDER BY a.machine_id", lead)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return s.notConnected(ctx, tx, ids)
}

func (s *Service) notConnected(ctx context.Context, q machines.Querier, ids []string) ([]string, error) {
	if s.commands == nil {
		return []string{}, nil
	}
	presence, err := s.commands.Presence(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return presence[id].Held }), nil
}

// longWait is something outside the work of a project that the project waits for.
type longWait struct {
	Project, Lead, Machine string
	Kind                   webv1.StalledWorkKind
	Title, Sprint, Agent   string
	Task                   string
	Stopped                bool
}

func (w longWait) key() string {
	switch w.Kind {
	case webv1.StalledWorkKind_STALLED_WORK_KIND_REVIEW_BROWSER:
		return "browser/" + w.Sprint
	case webv1.StalledWorkKind_STALLED_WORK_KIND_MACHINE:
		return "machine/" + w.Project + "/" + w.Machine
	}
	return "folder/" + w.Agent
}

func (w longWait) item() stallItem {
	item := stallItem{Key: w.key(), Kind: w.Kind, Title: w.Title, Task: w.Task, Sprint: w.Sprint, Agent: w.Agent,
		State: stallState{Cause: webv1.StalledWorkCause_STALLED_WORK_CAUSE_REVIEW_BROWSER_OFFLINE, Action: webv1.StalledWorkAction_STALLED_WORK_ACTION_NONE}}
	switch w.Kind {
	case webv1.StalledWorkKind_STALLED_WORK_KIND_REVIEW_BROWSER:
		item.Text = fmt.Sprintf("The review of sprint %s waits for the review browser. The review starts when the browser answers.", w.Title)
	case webv1.StalledWorkKind_STALLED_WORK_KIND_MACHINE:
		item.Runner = w.Machine
		item.State = stallState{Cause: webv1.StalledWorkCause_STALLED_WORK_CAUSE_MACHINE_OFFLINE, Action: webv1.StalledWorkAction_STALLED_WORK_ACTION_OPEN_MACHINES}
		item.Text = fmt.Sprintf("The runner of the machine %s is not connected. The work goes on when it connects.", w.Title)
	case webv1.StalledWorkKind_STALLED_WORK_KIND_HELD_FOLDER:
		item.State.Cause = webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_HOLDS_FOLDER
		if w.Stopped {
			item.State.Cause = webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_STOPPED
		}
		item.Text = fmt.Sprintf("%s ended and still holds its folder. Studio takes no folder away. The work goes on when the agent's program releases the folder.", w.Title)
	}
	return item
}

// longWaits finds the reviews that wait for the browser, and the agents with work that ended with their
// folder or whose machine can be away. An idle lead needs its machine only in an import, which goes on by itself.
var longWaits = `
SELECT p.id, p.lead_agent_id, '', 6, s.name, s.id, '', '', false FROM import_browser_waits w JOIN sprints s ON s.id = w.sprint_id JOIN projects p ON p.id = s.project_id
WHERE w.waiting > 0 AND s.phase_id = 'verify' AND NOT ` + pausedSprint + ` AND ` + goesOn + `
UNION ALL
SELECT DISTINCT p.id, p.lead_agent_id, a.machine_id, 7, coalesce(NULLIF(m.name, ''), m.host_name), '', '', '', false
FROM agents a JOIN projects p ON p.id = a.project_id JOIN machines m ON m.id = a.machine_id
WHERE (a.state IN ('starting', 'working') OR a.resume_mark IS NOT NULL OR ` + hasWork + ` OR a.id = p.lead_agent_id AND p.import_request_id IS NOT NULL) AND NOT ` + projects.PausedAgent("a") + ` AND ` + goesOn + `
UNION ALL
SELECT p.id, p.lead_agent_id, a.machine_id, 8, a.name, coalesce(held.sprint_id, (SELECT i.sprint_id FROM import_reviews i JOIN sprints s ON s.id = i.sprint_id WHERE i.worker_id = a.id AND s.phase_id = 'verify' ORDER BY i.sprint_id LIMIT 1), ''),
    a.id, coalesce(held.id, ''), a.state = 'stopped' FROM agents a JOIN projects p ON p.id = a.project_id
LEFT JOIN tasks held ON held.id = (SELECT t.id FROM tasks t WHERE t.holder_agent_id = a.id AND t.state = 'claimed' ORDER BY t.number, t.id LIMIT 1)
WHERE a.state IN ('failed', 'stopped') AND a.holds_folder AND a.chat_id IS NULL AND NOT ` + projects.PausedAgent("a") + ` AND (` + hasWork + ` OR a.role = 'lead' AND (p.import_request_id IS NOT NULL
    OR EXISTS (SELECT 1 FROM sprints s WHERE s.project_id = p.id AND s.phase_id NOT IN ('paused', 'done')))) AND ` + goesOn

// pausedSprint holds while a pause covers the sprint s of the project p.
const pausedSprint = `EXISTS (SELECT 1 FROM project_pauses u WHERE u.project_id = p.id
    AND (u.team_id = '' OR EXISTS (SELECT 1 FROM teams tm WHERE tm.id = u.team_id AND s.id = ANY(tm.sprint_ids))))`

const goesOn = `NOT p.deleted AND NOT p.archived AND (p.import_request_id IS NULL OR p.import_status = 1 AND NOT p.import_end_requested)
    AND NOT EXISTS (SELECT 1 FROM project_pauses u WHERE u.project_id = p.id AND u.team_id = '')`

const hasWork = `EXISTS (SELECT 1 FROM tasks t WHERE t.holder_agent_id = a.id AND t.state = 'claimed')
    OR EXISTS (SELECT 1 FROM import_reviews i JOIN sprints s ON s.id = i.sprint_id WHERE i.worker_id = a.id AND s.phase_id = 'verify')
    OR EXISTS (SELECT 1 FROM teams tm JOIN sprints s ON s.id = ANY(tm.sprint_ids) WHERE tm.id = a.id AND NOT tm.deleted AND s.phase_id NOT IN ('paused', 'done'))`

// watchProjects ends the waits on purpose whose awaited work is done, and lists what a project waited for
// longer than the time of a stall: the review browser, a machine, or the folder of an ended agent. It
// needs no machine, so it also sees a project whose runner stays away.
func (s *Service) watchProjects(ctx context.Context, now time.Time) error {
	var ended []endedWait
	var found []longWait
	known := map[string]savedWait{}
	listed := map[string]bool{}
	var orphans []string
	changed := map[string]stallState{}
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT ww.sprint_id, ww.task_id, ww.project_id, coalesce(NULLIF(ww.task_id, ''), ww.sprint_id), p.lead_agent_id,
    coalesce((SELECT t.title FROM tasks t WHERE t.id = ww.task_id), s.name), coalesce((SELECT t.title FROM tasks t WHERE t.id = ww.for_task_id), f.name, ''),
    s.phase_id = 'done' OR EXISTS (SELECT 1 FROM tasks t WHERE t.id = ww.task_id AND t.state IN ('done', 'dropped')) OR p.deleted OR p.archived
FROM work_waits ww JOIN sprints s ON s.id = ww.sprint_id JOIN projects p ON p.id = ww.project_id LEFT JOIN sprints f ON f.id = ww.for_sprint_id
WHERE (NOT (`+board.OpenWait+`) AND NOT `+pausedSprint+`)
    OR s.phase_id = 'done' OR EXISTS (SELECT 1 FROM tasks t WHERE t.id = ww.task_id AND t.state IN ('done', 'dropped')) OR p.deleted OR p.archived
ORDER BY ww.sprint_id, ww.task_id`)
		if err != nil {
			return err
		}
		if ended, err = pgx.CollectRows(rows, pgx.RowToStructByPos[endedWait]); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, longWaits); err != nil {
			return err
		}
		if found, err = pgx.CollectRows(rows, pgx.RowToStructByPos[longWait]); err != nil {
			return err
		}
		var ids []string
		for _, w := range found {
			if w.Machine != "" && !slices.Contains(ids, w.Machine) {
				ids = append(ids, w.Machine)
			}
		}
		away, err := s.notConnected(ctx, tx, ids)
		if err != nil {
			return err
		}
		// An agent on a machine that is away can release nothing, so the machine is what the project waits for.
		found = slices.DeleteFunc(found, func(w longWait) bool {
			return w.Machine != "" && slices.Contains(away, w.Machine) != (w.Kind == webv1.StalledWorkKind_STALLED_WORK_KIND_MACHINE)
		})
		if rows, err = tx.Query(ctx, `SELECT w.wait_key, w.since, w.stall_id, w.progress, p.id IS NULL OR p.deleted OR p.archived
FROM project_long_waits w LEFT JOIN projects p ON p.id = w.project_id`); err != nil {
			return err
		}
		waits, err := pgx.CollectRows(rows, pgx.RowToStructByPos[savedWait])
		if err != nil {
			return err
		}
		for _, w := range waits {
			known[w.Key] = w
		}
		if rows, err = tx.Query(ctx, `SELECT w.work_key, w.kind < 6 AND (p.deleted OR p.archived OR NOT EXISTS (SELECT 1 FROM work_recoveries r JOIN machines m ON m.id = r.machine_id WHERE r.work_key = w.work_key)), w.kind < 6,
    w.cause, w.action, coalesce(w.agent_id, ''), coalesce(w.action_agent_id, ''), w.revision
FROM stalled_work w JOIN projects p ON p.id = w.project_id ORDER BY w.work_key`); err != nil {
			return err
		}
		type item struct {
			Key          string
			Orphan, Work bool
			stallState
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
		for _, i := range items {
			listed[i.Key] = true
			if i.Work && !i.Orphan {
				open, err := stallOpen(ctx, tx, i.Key)
				if err != nil {
					return err
				}
				i.Orphan = !open
			}
			if i.Orphan {
				orphans = append(orphans, i.Key)
				continue
			}
			if !i.Work {
				continue
			}
			state, _, err := s.stallStateOf(ctx, tx, i.Key, now)
			if err != nil {
				return err
			}
			if state != i.stallState {
				changed[i.Key] = state
			}
		}
		return err
	}); err != nil {
		return err
	}
	var result error
	write := func(part string, do func(context.Context, *store.Tx) error) {
		if err := s.sweepWrites(ctx, do); err != nil {
			sweepFailed(ctx, "project waits", part, err)
			result = errAgentSweep
		}
	}
	for _, w := range ended {
		write(w.ID, func(ctx context.Context, tx *store.Tx) error { return s.endWait(ctx, tx, w) })
	}
	for _, w := range found {
		key := w.key()
		last := known[key]
		delete(known, key)
		switch {
		case last.Since == nil:
			write(key, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "INSERT INTO project_long_waits (project_id, wait_key, since) VALUES ($1, $2, $3) ON CONFLICT (project_id, wait_key) DO UPDATE SET since = excluded.since", w.Project, key, now)
				return err
			})
		case !listed[key] && !now.Before(last.Since.Add(ownerNoticeWait)):
			write(key, func(ctx context.Context, tx *store.Tx) error {
				if from, err := s.noticeFrom(ctx, tx, w.Lead, now); err != nil || from.After(now) {
					return err
				}
				return s.listLongWait(ctx, tx, w, last, now)
			})
		}
	}
	for key, state := range changed {
		write(key, func(ctx context.Context, tx *store.Tx) error { return saveStallState(ctx, tx, key, state) })
	}
	gone := orphans
	for key, last := range known {
		switch {
		case last.Over || last.Since != nil && last.Stall == "":
			gone = append(gone, key)
		case last.Since != nil:
			write(key, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "UPDATE project_long_waits SET since = NULL WHERE wait_key = $1", key); err != nil {
					return err
				}
				if id, folder := strings.CutPrefix(key, "folder/"); folder && listed[key] {
					if err := s.listReleased(ctx, tx, id, now); err != nil {
						return err
					}
				}
				return unlistStalls(ctx, tx, key)
			})
		}
	}
	if len(gone) > 0 {
		slices.Sort(gone)
		write("ended", func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "DELETE FROM project_long_waits WHERE wait_key = ANY($1)", gone); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "DELETE FROM work_recoveries WHERE work_key = ANY($1)", gone); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "DELETE FROM work_recovery_budgets WHERE work_id = ANY($1)", gone); err != nil {
				return err
			}
			return unlistStalls(ctx, tx, gone...)
		})
	}
	return result
}

// savedWait is a long wait of an earlier sweep. One without a time ended after a notice announced it.
type savedWait struct {
	Key             string
	Since           *time.Time
	Stall, Progress string
	Over            bool
}

// listLongWait lists a long wait. A wait that comes back before the work progressed is known already, so it
// opens the same notice again.
func (s *Service) listLongWait(ctx context.Context, tx *store.Tx, w longWait, last savedWait, now time.Time) error {
	var progress string
	var err error
	if w.Kind == webv1.StalledWorkKind_STALLED_WORK_KIND_REVIEW_BROWSER {
		// Another failure of the same submission is no progress.
		progress, err = stalledWork{Kind: "review", Sprint: w.Sprint}.progress(ctx, tx)
		progress, _, _ = strings.Cut(progress, "|")
	} else {
		err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM task_events e JOIN tasks t ON t.id = e.task_id WHERE t.project_id = $1 AND e.kind = 5 AND e.outcome = 1)::text
 || '/' || (SELECT count(*) FROM sprints s WHERE s.project_id = $1 AND s.phase_id = 'done')::text
 || '/' || coalesce((SELECT ps.phase_id FROM project_stages ps WHERE ps.project_id = $1), '')`, w.Project).Scan(&progress)
	}
	if err != nil {
		return err
	}
	id := last.Stall
	if id == "" || progress != last.Progress {
		if id, err = store.NewID(); err != nil {
			return err
		}
	}
	if err := listStall(ctx, tx, id, w.Project, w.item(), now); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE project_long_waits SET stall_id = (SELECT id FROM project_stalls WHERE project_id = $1), progress = $3 WHERE project_id = $1 AND wait_key = $2", w.Project, w.key(), progress)
	return err
}

// listReleased keeps the work of an ended agent on the notice after its folder is free. The leads hear of
// the work as of any other, and the owner heard of it already.
func (s *Service) listReleased(ctx context.Context, tx *store.Tx, agent string, now time.Time) error {
	var machine string
	if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agent).Scan(&machine); err != nil {
		return err
	}
	if _, err := s.registry.Lock(ctx, tx, machine); err != nil && !errors.Is(err, machines.ErrNoMachine) {
		return err
	}
	rows, err := tx.Query(ctx, "SELECT * FROM ("+recoveryWork+") c WHERE c.worker = $2 ORDER BY c.sprint, c.task", now, agent)
	if err != nil {
		return err
	}
	work, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stalledWork])
	if err != nil {
		return err
	}
	for _, w := range work {
		if waits, err := s.waitsOnPurpose(ctx, tx, w, now); err != nil {
			return err
		} else if waits {
			continue
		}
		if wait, err := s.recoveryWait(ctx, tx, w, now); err != nil {
			return err
		} else if wait {
			continue
		}
		if err := s.loadBudget(ctx, tx, w, new(recovery)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE work_recovery_budgets SET reported = true WHERE work_id = $1", w.id()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO work_recoveries (work_key, machine_id, step, due_at, revision) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (work_key) DO NOTHING",
			w.id(), w.Machine, tryReplacement, now.Add(time.Minute), w.Revision); err != nil {
			return err
		}
		var state, reason, name string
		if err := tx.QueryRow(ctx, "SELECT state, coalesce(failure_reason, ''), name FROM agents WHERE id = $1", agent).Scan(&state, &reason, &name); err != nil {
			return err
		}
		if err := s.listWork(ctx, tx, w, name, w.description()+w.cause(reason, "", state), now); err != nil {
			return err
		}
	}
	return nil
}

// endedWait is a wait on purpose that has nothing left to wait for, or whose own work is done.
type endedWait struct {
	Sprint, Task, Project, ID, ProjectLead string
	Title, Awaited                         string
	Over                                   bool
}

// endWait forgets the wait. The lead of the work hears that the work can go on.
func (s *Service) endWait(ctx context.Context, tx *store.Tx, w endedWait) error {
	lead := w.ProjectLead
	if team, err := board.ActiveSprintLead(ctx, tx, w.Sprint); err != nil {
		return err
	} else if team != "" {
		lead = team
	}
	var machine string
	if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", lead).Scan(&machine); err != nil {
		return err
	}
	if _, err := s.registry.Lock(ctx, tx, machine); err != nil && !errors.Is(err, machines.ErrNoMachine) {
		return err
	}
	tag, err := tx.Exec(ctx, "DELETE FROM work_waits AS ww WHERE ww.sprint_id = $1 AND ww.task_id = $2 AND ($3 OR NOT ("+board.OpenWait+"))", w.Sprint, w.Task, w.Over)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: w.Project, Change: store.Saved}); err != nil || w.Over {
		return err
	}
	return s.SendNotice(ctx, tx, machine, lead, lead, fmt.Sprintf("The wait of %s (%s) ended, because %s is no longer open. The work can go on.", w.Title, w.ID, w.Awaited))
}
