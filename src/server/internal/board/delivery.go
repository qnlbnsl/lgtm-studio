package board

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// PendingDelivery verifies the durable decision again when a queue releases
// work. Old linked comments and channel broadcasts have no wake authority.
func PendingDelivery(ctx context.Context, q querier, post, agent string) (bool, error) {
	p, found, err := readPost(ctx, q, "", post)
	if err != nil || !found || p.Purged || len(p.ToAgents) != 1 || p.ToAgents[0] != agent || p.ToOwner {
		return false, err
	}
	if id, ok := strings.CutPrefix(deref(p.EventKey), "permission/"); ok {
		var open bool
		err := q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM requests WHERE id=$1 AND open)", id).Scan(&open)
		return open, err
	}
	switch linkv1.PostKind(p.Kind) {
	case linkv1.PostKind_POST_KIND_ANSWER:
		var won bool
		err = q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM posts WHERE id=$1 AND answered_by=$2 AND status=3 AND NOT purged)", p.ReplyTo, p.ID).Scan(&won)
		return won, err
	case linkv1.PostKind_POST_KIND_QUESTION, linkv1.PostKind_POST_KIND_REQUEST, linkv1.PostKind_POST_KIND_BLOCKED, linkv1.PostKind_POST_KIND_HANDOFF:
		if p.ActionRequired {
			return pendingWorkflowDelivery(ctx, q, p)
		}
		return p.openRequest(), nil
	}
	return false, nil
}

// Repository conversations live in one private channel on the target
// project. A repository agent gains no access to its other channels.
func (b *Board) projectPost(ctx context.Context, tx *store.Tx, caller Agent, home project, req *linkv1.PostRequest) (*linkv1.PostResult, error) {
	canonical := caller.Role == "lead" && home.LeadID == caller.ID
	chat := caller.Role == "repository_chat" && home.LeadID == caller.LeadID
	if (!canonical && !chat) || req.ToTeam || req.ToLead || req.ToOwner || len(req.ToAgentIds) != 0 {
		return nil, unreachable("Only the repository agent can address a project lead directly.")
	}
	var target string
	err := tx.QueryRow(ctx, `SELECT p.lead_agent_id FROM projects p JOIN projects r ON r.repository_id=p.repository_id
 WHERE r.id=$1 AND r.kind='repository' AND NOT r.archived AND NOT r.deleted
 AND p.id=$2 AND p.kind IS DISTINCT FROM 'repository' AND NOT p.deleted AND NOT p.archived`, home.ID, req.GetToProjectId()).Scan(&target)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, unreachable("The target must be an active work or import project of this repository.")
	}
	if err != nil {
		return nil, err
	}
	lead, err := ReadAgent(ctx, tx, target)
	if err != nil {
		return nil, err
	}
	if lead.Ended() {
		return nil, unreachable("The project lead has ended.")
	}
	p, ok, err := readProject(ctx, tx, lead.ProjectID)
	if err != nil || !ok {
		return nil, err
	}
	return b.directPost(ctx, tx, p, caller, lead, req)
}

func (b *Board) directPost(ctx context.Context, tx *store.Tx, p project, caller, target Agent, req *linkv1.PostRequest) (*linkv1.PostResult, error) {
	t, err := checkPostFields(ctx, tx, p.ID, int32(req.Kind), req.Text, nil, req.TaskId)
	if err != nil {
		return nil, err
	}
	c, saved, err := findDirectChannel(ctx, tx, p.ID, caller, &target)
	if err != nil {
		return nil, err
	}
	d := draft{project: p, author: &caller, channel: c, toAgents: []string{target.ID}, kind: int32(req.Kind), text: req.Text, task: t, needsReply: req.NeedsReply, actionRequired: req.ActionRequired, continuations: req.Continuations, authorBinding: req.AuthorContinuation}
	if req.ReplyToPostId != nil {
		r, ok, err := readPost(ctx, tx, p.ID, req.GetReplyToPostId())
		if err != nil {
			return nil, err
		}
		if !ok || r.ChannelID != c.ID {
			return nil, errPostReplyTo
		}
		d.replyTo = &r
	}
	return b.submit(ctx, tx, d, saved)
}

// WorkerEvent is called by lifecycle observers, never with an agent's
// free-form final. One event key identifies a single recovery or result.
func (b *Board) WorkerEvent(ctx context.Context, tx *store.Tx, worker, lead, task, key, text string, kind linkv1.PostKind) error {
	a, err := ReadAgent(ctx, tx, worker)
	if err != nil {
		return err
	}
	target, err := ReadAgent(ctx, tx, lead)
	if err != nil {
		return err
	}
	p, ok, err := readProject(ctx, tx, a.ProjectID)
	if err != nil || !ok {
		return err
	}
	if target.ProjectID != p.ID && a.LeadID != lead {
		var related bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE id=$1 AND repository_id=$2 AND kind='repository' AND lead_agent_id=$3 AND NOT archived AND NOT deleted)", target.ProjectID, p.RepositoryID, target.ID).Scan(&related); err != nil {
			return err
		}
		if !related || p.LeadID != a.ID {
			return errPostAddressed
		}
	}
	var t *taskRow
	if task != "" {
		row, found, err := readTask(ctx, tx, p.ID, task)
		if err != nil {
			return err
		}
		if found {
			t = &row
		}
	}
	return b.transition(ctx, tx, p, a, target, t, key, text, kind)
}

func (b *Board) transition(ctx context.Context, tx *store.Tx, p project, a, target Agent, t *taskRow, key, text string, kind linkv1.PostKind) error {
	if b.modelPolicy != nil {
		if err := modelpolicy.Lock(ctx, tx); err != nil {
			return err
		}
	}
	if key != "" {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM posts WHERE project_id=$1 AND event_key=$2)", p.ID, key).Scan(&exists); err != nil || exists {
			return err
		}
	}
	c, err := directChannel(ctx, tx, p.ID, a, &target)
	if err != nil {
		return err
	}
	d := draft{project: p, channel: c, author: &a, toAgents: []string{target.ID}, kind: int32(kind), text: cut(text, maxPostBytes), task: t, eventKey: key, actionRequired: !strings.HasPrefix(key, "launch/")}
	_, _, err = b.writePost(ctx, tx, d)
	return err
}

// Opening records the one delivery made by StartAgent. The launch owns its
// model validation and receipt. A second prompt would repeat the assignment.
// Only the caller's brief belongs here, never the assembled harness context.
func (b *Board) Opening(ctx context.Context, tx *store.Tx, author, recipient, task, brief string) error {
	a, err := ReadAgent(ctx, tx, author)
	if err != nil {
		return err
	}
	target, err := ReadAgent(ctx, tx, recipient)
	if err != nil {
		return err
	}
	if a.Role == "repository_chat" {
		var permitted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects p JOIN projects r ON r.repository_id=p.repository_id
 WHERE p.id=$1 AND p.started_by_agent_id=$2 AND r.id=$3 AND r.lead_agent_id=$4 AND r.kind='repository' AND p.lead_agent_id=$5)`, target.ProjectID, a.ID, a.ProjectID, target.LeadID, target.ID).Scan(&permitted); err != nil {
			return err
		}
		if !permitted {
			return errPostAddressed
		}
		brief = "Project launched from repository chat. Read the assigned goal in the opening turn."
	} else if target.LeadID != a.ID || a.isChat() {
		return errPostAddressed
	}
	p, ok, err := readProject(ctx, tx, target.ProjectID)
	if err != nil {
		return err
	}
	if !ok {
		return errPostAddressed
	}
	var start string
	if err = tx.QueryRow(ctx, "SELECT start_id FROM agents WHERE id=$1", recipient).Scan(&start); err != nil {
		return err
	}
	// A repair may reopen the same reviewer, including for the same
	// submission. Identify the actual launch, never the agent alone.
	if p.Import && target.Role == "reviewer" && task == "" {
		var number, submission int
		err := tx.QueryRow(ctx, `SELECT s.number,r.submission FROM import_reviews r
            JOIN sprints s ON s.id=r.sprint_id WHERE r.worker_id=$1 AND s.project_id=$2`, recipient, p.ID).Scan(&number, &submission)
		if err == nil {
			title, err := importTitle(ctx, tx, p.ID, number)
			if err != nil {
				return err
			}
			brief = fmt.Sprintf("Verify deliverable %d. %s, submission %d. Review start %s.", number, title, submission, start)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	var row *taskRow
	if task != "" {
		r, found, err := readTask(ctx, tx, p.ID, task)
		if err != nil {
			return err
		}
		if !found {
			return errPostAddressed
		}
		row = &r
	}
	if strings.TrimSpace(brief) == "" {
		brief = "Start the assigned work. Read the assignment in the opening turn."
	}
	return b.transition(ctx, tx, p, a, target, row, "launch/"+start, brief, linkv1.PostKind_POST_KIND_HANDOFF)
}

// ArchitectureReady tells the lead about the architecture map of an import. In Define the map can be
// the last part of the discovery, and the owner's import choices follow the discovery.
func (b *Board) ArchitectureReady(ctx context.Context, tx *store.Tx, projectID string) error {
	p, ok, err := readProject(ctx, tx, projectID)
	if err != nil || !ok {
		return err
	}
	stage, ok, err := readStage(ctx, tx, projectID)
	if err != nil || !ok {
		return err
	}
	var state string
	var busy bool
	if err = tx.QueryRow(ctx, `SELECT coalesce((SELECT state FROM import_discovery WHERE project_id=$1 AND part='architecture'),''),
 EXISTS(SELECT 1 FROM import_discovery WHERE project_id=$1 AND state IN ('pending','working')) OR
 EXISTS(SELECT 1 FROM requests r WHERE r.project_id=$1 AND r.open AND NOT EXISTS(SELECT 1 FROM work_recoveries n WHERE n.request_id=r.id)) OR
 EXISTS(SELECT 1 FROM agent_waiting_notices WHERE lead_id=$2)`, projectID, p.LeadID).Scan(&state, &busy); err != nil {
		return err
	}
	if stage.PhaseID != "define" {
		if busy {
			return nil
		}
		if _, waiting, err := pendingImportRefresh(ctx, tx, projectID); err != nil {
			return err
		} else if waiting {
			return b.tellProjectLead(ctx, tx, p, "The refreshed architecture map did not complete. The owner tries it again or goes on without it. Continue the other outstanding import work. Delivery waits for that decision.")
		}
		return b.tellProjectLead(ctx, tx, p, "Studio finished checking the architecture map. Report its recorded result and continue only the outstanding import work. The owner decides when the import ends.")
	}
	text := "The architecture map did not complete."
	if state == "mapped" || state == "reused" {
		text = "The architecture map is ready."
	}
	return b.tellDiscovery(ctx, tx, p, text)
}

// DiscoveryDecided tells the lead that the owner wants another try of a part of the discovery, or
// goes on without it. Studio repeats the map itself.
func (b *Board) DiscoveryDecided(ctx context.Context, tx *store.Tx, projectID, part string, retry bool) error {
	p, ok, err := readProject(ctx, tx, projectID)
	if err != nil || !ok {
		return err
	}
	if retry {
		text := "The owner asks for another try of the " + part + " discovery. Start its explorer again with discovery_part " + part + "."
		// A second click adds no second message while the lead still has to act on the first.
		var told bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_waiting_notices WHERE lead_id=$1 AND text LIKE $2)
 OR EXISTS(SELECT 1 FROM thread_items i JOIN agents a ON a.id=i.agent_id AND a.active_turn=i.turn WHERE a.id=$1 AND i.text LIKE $2)`, p.LeadID, "%"+text+"%").Scan(&told); err != nil || told {
			return err
		}
		return b.tellProjectLead(ctx, tx, p, text)
	}
	name := "the " + part + " report"
	if part == "architecture" {
		name = "the architecture map"
	}
	text := "The owner goes on without " + name + ". Record it as a gap."
	if stage, ok, err := readStage(ctx, tx, projectID); err != nil {
		return err
	} else if ok && stage.PhaseID != "define" {
		return b.tellProjectLead(ctx, tx, p, text)
	}
	return b.tellDiscovery(ctx, tx, p, text)
}

// tellDiscovery adds what the lead can do now to a sentence about the discovery.
func (b *Board) tellDiscovery(ctx context.Context, tx *store.Tx, p project, text string) error {
	d, err := importscope.ReadDiscovery(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	var asked bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM requests WHERE project_id=$1 AND open)", p.ID).Scan(&asked); err != nil {
		return err
	}
	switch {
	case !d.Settled:
		text += " The import choices wait for the remaining discovery."
	case asked:
		text += " The open question stays with the owner."
	default:
		text += " The discovery is settled. Review the recorded evidence, resolve the import choices and complete the definition."
	}
	return b.tellProjectLead(ctx, tx, p, text)
}
