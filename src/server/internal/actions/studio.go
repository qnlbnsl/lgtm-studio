package actions

import (
	"context"
	"strconv"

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
	tag, err := tx.Exec(ctx, `INSERT INTO action_triggers(key,event_commit) VALUES($1,$2) ON CONFLICT DO NOTHING`, key, commit)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	tag, err = tx.Exec(ctx, `INSERT INTO studio_deliveries(event_key,subscription_id,project_id)
 SELECT $1,t.id,p.id FROM studio_action_triggers t
 JOIN projects p ON p.repository_id=t.repository_id
 JOIN repositories r ON r.id=t.repository_id AND r.main_branch=t.branch
 WHERE p.id=$2 AND t.event=$3`, key, project, event)
	if err == nil && tag.RowsAffected() > 0 {
		tx.AfterCommit(p.kick)
	}
	return err
}

type studioDelivery struct {
	Key, Subscription, Commit, Event, Repo, Branch, Setup, Path, Digest string
	SourceFolder, Machine, Checkout, ProjectFolder, ProjectBranch       string
	LeadMachine, LeadPath                                               string
}

type studioFolder struct{ ID, Machine, Checkout string }

// A link report holds the machine lock. Resolve Git objects only after
// commit, without holding a database transaction across a runner call.
func (p *Part) fireStudio(ctx context.Context) error {
	var pending []studioDelivery
	err := p.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, `SELECT d.event_key,t.id,e.event_commit,t.event,t.repository_id,t.branch,t.setup_object,t.path,t.workflow_sha256,
 f.id,f.machine_id,f.resolved_path,coalesce(p.folder_id,''),coalesce(a.branch,''),coalesce(a.machine_id,''),coalesce(a.worktree_path,'')
 FROM studio_deliveries d JOIN studio_action_triggers t ON t.id=d.subscription_id
 JOIN action_triggers e ON e.key=d.event_key JOIN projects p ON p.id=d.project_id
 JOIN repositories r ON r.id=t.repository_id AND r.main_branch=t.branch
 JOIN repository_folders f ON f.id=t.folder_id AND f.repository_id=t.repository_id
 LEFT JOIN agents a ON a.id=p.lead_agent_id
 ORDER BY e.handled_at,d.event_key,t.id`)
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

func (p *Part) deliverStudio(ctx context.Context, d studioDelivery) error {
	source := studioFolder{d.SourceFolder, d.Machine, d.Checkout}
	main, err := p.triggerSnapshot(ctx, source, d.Branch, "")
	if err != nil {
		// Leave the delivery pending until the source reconnects.
		return ctx.Err()
	}
	if !studioevents.Matches(main, d.Setup, d.Event, d.Path, d.Digest) {
		return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "DELETE FROM studio_action_triggers WHERE id=$1 AND setup_object=$2", d.Subscription, d.Setup)
			return err
		})
	}
	var folders []studioFolder
	err = p.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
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
		probe, err := p.triggerSnapshot(ctx, f, branch, commit)
		if err != nil || !validCommit(probe.Head) || (commit != "" && probe.Head != commit) {
			continue
		}
		return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			// Claim the pending pair and create its run atomically. Concurrent
			// deliveries, withdrawal and a restart cannot revive a consumed pair.
			tag, err := tx.Exec(ctx, "DELETE FROM studio_deliveries WHERE event_key=$1 AND subscription_id=$2", d.Key, d.Subscription)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			where := target{place: place{repositoryID: d.Repo}, repositoryID: d.Repo, branch: d.Branch, machineID: f.Machine, checkoutPath: f.Checkout}
			_, err = createRun(ctx, tx, newRun{where: where, path: d.Path, commit: probe.Head, starter: starterTrigger, trigger: "repository_dispatch", studioEvent: d.Event, subscriptionID: d.Subscription, studioDigest: d.Digest})
			return err
		})
	}
	return ctx.Err()
}
