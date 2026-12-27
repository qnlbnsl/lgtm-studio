package actions

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (p *Part) TaskCompleted(ctx context.Context, tx *store.Tx, task, commit string) error {
	var project string
	var number int
	if err := tx.QueryRow(ctx, "SELECT project_id,last_event_number FROM tasks WHERE id=$1", task).Scan(&project, &number); err != nil {
		return err
	}
	return p.studioEvent(ctx, tx, project, studioevents.TaskCompleted, task+":"+strconv.Itoa(number), commit)
}

func (p *Part) ReviewFinished(ctx context.Context, tx *store.Tx, project, series string, round int) error {
	// A review task may name the verified checkout it reviewed. Plan
	// reviews without a commit use the current main head at delivery.
	var commit string
	if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT commit FROM tasks WHERE series_id=$1 AND round=$2 AND state='done' AND commit IS NOT NULL ORDER BY number DESC LIMIT 1),'')`, series, round).Scan(&commit); err != nil {
		return err
	}
	return p.studioEvent(ctx, tx, project, studioevents.ReviewFinished, series+":"+strconv.Itoa(round), commit)
}

func (p *Part) MergeFinished(ctx context.Context, tx *store.Tx, project, commit string) error {
	return p.studioEvent(ctx, tx, project, studioevents.MergeFinished, commit, commit)
}

// Record the delivery and its approved subscriptions in the transaction that produced the
// event. Nothing scans old history on startup, approval or recovery. A YAML
// repository_dispatch listener by itself grants no local authorization.
func (p *Part) studioEvent(ctx context.Context, tx *store.Tx, project, event, identity, commit string) error {
	key := event + ":" + project + ":" + identity
	tag, err := tx.Exec(ctx, `INSERT INTO action_triggers(key,event_commit,handled_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, key, commit, p.limits.Now())
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	var repo string
	if err := tx.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id=$1", project).Scan(&repo); err != nil {
		return err
	}
	if err := lockStudio(ctx, tx, repo); err != nil {
		return err
	}
	tag, err = tx.Exec(ctx, `INSERT INTO studio_deliveries(event_key,subscription_id,project_id)
 SELECT $1,t.id,p.id FROM studio_action_triggers t
 JOIN projects p ON p.repository_id=t.repository_id
 JOIN repositories r ON r.id=t.repository_id AND r.main_branch=t.branch
 WHERE p.id=$2 AND t.event=$3`, key, project, event)
	if err == nil && tag.RowsAffected() > 0 {
		return p.trimStudio(ctx, tx, repo)
	}
	return err
}

type studioDelivery struct {
	Key, Subscription, Commit, Event, Repo, Branch, Setup, Path, Digest string
	SourceFolder, Machine, Checkout, ProjectFolder, ProjectBranch       string
	LeadMachine, LeadPath                                               string
	Attempts                                                            int
	At                                                                  time.Time
}

type studioFolder struct{ ID, Machine, Checkout string }

const (
	studioCapacity = 64
	studioBatch    = 8
	studioLifetime = "The Studio event expired after 24 hours."
	studioOverflow = "The repository reached its limit of 64 waiting Studio deliveries."
)

// Both stages count against the same limit. Read the original event even
// when a project, folder or branch has disappeared.
const waitingStudio = `
 SELECT t.repository_id,d.event_key,d.subscription_id,'' AS run_id,e.handled_at
 FROM studio_deliveries d JOIN studio_action_triggers t ON t.id=d.subscription_id
 JOIN action_triggers e ON e.key=d.event_key
 UNION ALL
 SELECT r.repository_id,r.studio_event_key,r.subscription_id,r.id,e.handled_at
 FROM action_runs r JOIN action_triggers e ON e.key=r.studio_event_key
 WHERE r.state=1 AND NOT r.sent AND r.subscription_id<>''`

// Serialize transitions between the two stages with the repository limit.
func lockStudio(ctx context.Context, tx *store.Tx, repo string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-studio-delivery:' || $1::text, 0))", repo)
	return err
}

func (p *Part) trimStudio(ctx context.Context, tx *store.Tx, repo string) error {
	rows, err := tx.Query(ctx, `SELECT event_key,subscription_id,run_id FROM (`+waitingStudio+`) w
 WHERE repository_id=$1 ORDER BY handled_at DESC,event_key DESC,subscription_id DESC LIMIT $2 OFFSET $2`, repo, studioCapacity)
	if err != nil {
		return err
	}
	return p.skipWaiting(ctx, tx, rows, studioOverflow)
}

func (p *Part) expireStudio(ctx context.Context) error {
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, `SELECT event_key,subscription_id,run_id FROM (`+waitingStudio+`) w
 WHERE handled_at <= $1 ORDER BY handled_at LIMIT $2`, p.limits.Now().Add(-triggerHorizon), studioCapacity)
		if err != nil {
			return err
		}
		return p.skipWaiting(ctx, tx, rows, studioLifetime)
	})
}

func (p *Part) skipWaiting(ctx context.Context, tx *store.Tx, rows pgx.Rows, reason string) error {
	type pair struct{ Key, Sub, Run string }
	pairs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pair])
	if err != nil {
		return err
	}
	for _, d := range pairs {
		if d.Run != "" {
			var waiting bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM action_runs WHERE id=$1 AND state=1 AND NOT sent FOR UPDATE)", d.Run).Scan(&waiting); err != nil {
				return err
			}
			if waiting {
				if err := p.endRun(ctx, tx, d.Run, web.RunState_RUN_STATE_SKIPPED, reason, nil); err != nil {
					return err
				}
			}
			continue
		}
		tag, err := tx.Exec(ctx, "DELETE FROM studio_deliveries WHERE event_key=$1 AND subscription_id=$2", d.Key, d.Sub)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		id, err := store.NewID()
		if err != nil {
			return err
		}
		var repo string
		err = tx.QueryRow(ctx, `INSERT INTO action_runs
 (id,repository_id,path,name,commit,branch,machine_id,checkout_path,starter,trigger,state,reason,ended_at,studio_event_key)
 SELECT $1,t.repository_id,t.path,t.path,e.event_commit,t.branch,coalesce(f.machine_id,t.folder_id),coalesce(f.resolved_path,t.folder_id),
 'trigger','repository_dispatch',7,$2,clock_timestamp(),e.key
 FROM studio_action_triggers t JOIN action_triggers e ON e.key=$3
 LEFT JOIN repository_folders f ON f.id=t.folder_id WHERE t.id=$4 RETURNING repository_id`, id, reason, d.Key, d.Sub).Scan(&repo)
		if err != nil {
			return err
		}
		pl := place{repositoryID: repo}
		if err := recordRun(tx, pl, id); err != nil {
			return err
		}
		if err := pruneRuns(ctx, tx, pl); err != nil {
			return err
		}
	}
	return nil
}

// Never hold a transaction across a runner call. Cache even failed reads
// so an unavailable approval folder costs at most one call per pass.
type studioSource struct {
	folder studioFolder
	branch string
}
type studioPass struct {
	*Part
	sources   map[studioSource]*web.RepositoryInventory
	remaining int
}

func (p *Part) studioPass() *studioPass {
	return &studioPass{p, make(map[studioSource]*web.RepositoryInventory), 3 * studioBatch}
}

func (s *studioPass) online(f studioFolder) bool {
	return s.machines != nil && s.machines.Online(f.Machine)
}

func (s *studioPass) probe(ctx context.Context, f studioFolder, branch, commit string) *web.RepositoryInventory {
	if s.remaining == 0 || !s.online(f) {
		return nil
	}
	s.remaining--
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	inv, err := s.triggerSnapshot(ctx, f, branch, commit)
	if err != nil {
		return nil
	}
	return inv
}

func (s *studioPass) main(ctx context.Context, f studioFolder, branch string) *web.RepositoryInventory {
	key := studioSource{f, branch}
	if inv, ok := s.sources[key]; ok {
		return inv
	}
	inv := s.probe(ctx, f, branch, "")
	read := inv.GetSetupRead()
	verified := read == web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING ||
		(read == web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID && validCommit(inv.GetSetupObject()))
	if !verified || !validCommit(inv.GetHead()) || inv.Branch != branch || inv.Invalid {
		inv = nil
	}
	s.sources[key] = inv
	return inv
}

func (p *Part) fireStudio(ctx context.Context) error {
	if err := p.expireStudio(ctx); err != nil {
		return err
	}
	s := p.studioPass()
	if err := s.dispatchStudio(ctx); err != nil {
		return err
	}
	return s.deliverPending(ctx)
}

func (p *studioPass) deliverPending(ctx context.Context) error {
	var pending []studioDelivery
	err := p.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, `SELECT d.event_key,t.id,e.event_commit,t.event,t.repository_id,t.branch,t.setup_object,t.path,t.workflow_sha256,
 f.id,f.machine_id,f.resolved_path,coalesce(p.folder_id,''),coalesce(a.branch,''),coalesce(a.machine_id,''),coalesce(a.worktree_path,''),d.attempts,e.handled_at
 FROM studio_deliveries d JOIN studio_action_triggers t ON t.id=d.subscription_id
 JOIN action_triggers e ON e.key=d.event_key JOIN projects p ON p.id=d.project_id
 JOIN repositories r ON r.id=t.repository_id AND r.main_branch=t.branch
 JOIN repository_folders f ON f.id=t.folder_id AND f.repository_id=t.repository_id
 LEFT JOIN agents a ON a.id=p.lead_agent_id
 WHERE d.retry_at<=$1 AND e.handled_at>$2
 ORDER BY d.retry_at,e.handled_at,d.event_key,t.id LIMIT $3`, p.limits.Now().UnixMilli(), p.limits.Now().Add(-triggerHorizon), studioBatch)
		if err != nil {
			return err
		}
		pending, err = pgx.CollectRows(rows, pgx.RowToStructByPos[studioDelivery])
		return err
	})
	if err != nil {
		return err
	}
	for _, d := range pending {
		if p.remaining == 0 {
			break
		}
		if err := p.deliverStudio(ctx, d); err != nil {
			return err
		}
	}
	return nil
}

func (p *Part) triggerSnapshot(ctx context.Context, folder studioFolder, branch, commit string) (*web.RepositoryInventory, error) {
	result, err := p.call(ctx, folder.Machine, machinecalls.Request{Call: &link.MachineCall{CheckoutPath: folder.Checkout,
		Kind: &link.MachineCall_RepositoryScan{RepositoryScan: &link.RepositoryScan{TriggerBranch: branch, TriggerCommit: commit}}}})
	if err != nil {
		return nil, err
	}
	inv := result.Reply.GetRepositoryScan()
	if inv == nil {
		return nil, errMachineCall
	}
	return inv, nil
}

// A missing workflow digest does not prove that the approved mapping
// disappeared. Only a verified change to the setup retires the approval.
func mappingPresent(main *web.RepositoryInventory, setup, event, path string) bool {
	return main.SetupObject == setup && studioevents.Contains(main.ActionTriggers, &web.StudioActionTrigger{Event: event, Workflow: path})
}

func (p *studioPass) deliverStudio(ctx context.Context, d studioDelivery) error {
	source := studioFolder{d.SourceFolder, d.Machine, d.Checkout}
	main := p.main(ctx, source, d.Branch)
	if main == nil {
		return p.pause(ctx, d, p.online(source))
	}
	if !studioevents.Matches(main, d.Setup, d.Event, d.Path, d.Digest) {
		if mappingPresent(main, d.Setup, d.Event, d.Path) {
			return p.pause(ctx, d, true)
		}
		return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "DELETE FROM studio_action_triggers WHERE id=$1 AND setup_object=$2", d.Subscription, d.Setup)
			return err
		})
	}
	var folders []studioFolder
	err := p.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, `SELECT id,machine_id,resolved_path FROM repository_folders
 WHERE repository_id=$1 ORDER BY (id=$2) DESC,(id=$3) DESC,id`, d.Repo, d.ProjectFolder, d.SourceFolder)
		if err != nil {
			return err
		}
		folders, err = pgx.CollectRows(rows, pgx.RowToStructByPos[studioFolder])
		return err
	})
	if err != nil {
		return err
	}
	// Some projects only have a lead worktree registered on the
	// machine that produced the commit.
	if d.LeadPath != "" && d.LeadMachine != "" && (d.ProjectFolder == "" || len(folders) == 0 || folders[0].Machine != d.LeadMachine) {
		folders = append([]studioFolder{{ID: d.ProjectFolder, Machine: d.LeadMachine, Checkout: d.LeadPath}}, folders...)
	}
	commit := d.Commit
	if commit == "" && d.Event == studioevents.ReviewFinished {
		commit = main.Head
	}
	remaining := p.remaining
	offline := false
	for _, f := range folders {
		branch := ""
		if commit == "" {
			if f.ID != d.ProjectFolder {
				continue
			}
			branch = d.ProjectBranch
			if branch == "" {
				branch = d.Branch
			}
		}
		if !p.online(f) {
			offline = true
			continue
		}
		probe := p.probe(ctx, f, branch, commit)
		if !validCommit(probe.GetHead()) || (commit != "" && probe.Head != commit) {
			continue
		}
		return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if err := lockStudio(ctx, tx, d.Repo); err != nil {
				return err
			}
			if !p.limits.Now().Before(d.At.Add(triggerHorizon)) {
				return nil
			}
			// Claim the pending pair and create its run atomically. Concurrent
			// deliveries, withdrawal and a restart cannot revive a consumed pair.
			tag, err := tx.Exec(ctx, "DELETE FROM studio_deliveries WHERE event_key=$1 AND subscription_id=$2", d.Key, d.Subscription)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			where := target{place: place{repositoryID: d.Repo}, repositoryID: d.Repo, branch: d.Branch, machineID: f.Machine, checkoutPath: f.Checkout}
			_, err = createRun(ctx, tx, newRun{where: where, path: d.Path, commit: probe.Head, starter: starterTrigger, trigger: "repository_dispatch", studioEvent: d.Event, subscriptionID: d.Subscription, studioDigest: d.Digest, studioEventKey: d.Key})
			return err
		})
	}
	if commit == "" && offline {
		// The stream of machine calls can come back without a new admission,
		// so this wait stays near a minute.
		d.Attempts = min(d.Attempts, 5)
	}
	return p.pause(ctx, d, commit == "" || !offline || p.remaining < remaining)
}

// A task without a commit already read the approved branch. Back off
// even when its own machine is offline. Admission resets this delay.
// Rotate offline deliveries to the back of the queue without charging
// an attempt. Failed Git probes still get exponential backoff.
func (p *studioPass) pause(ctx context.Context, d studioDelivery, attempted bool) error {
	delay := p.limits.Tick
	attempts := d.Attempts
	if attempted {
		attempts++
		delay = time.Second << min(attempts, 9)
	}
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE studio_deliveries SET attempts=$4,retry_at=$3 WHERE event_key=$1 AND subscription_id=$2", d.Key, d.Subscription, p.limits.Now().Add(delay).UnixMilli(), attempts)
		return err
	})
}
