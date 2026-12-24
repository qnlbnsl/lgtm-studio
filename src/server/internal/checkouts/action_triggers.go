package checkouts

import (
	"context"

	"connectrpc.com/connect"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func committedWorkflow(inv *web.RepositoryInventory, path string) *web.StudioWorkflow {
	for _, f := range inv.StudioWorkflows {
		if f.Path == path {
			return f
		}
	}
	return nil
}

func (s *fileService) triggerStatus(ctx context.Context, repo, folder string, out *web.RepositorySetupResponse) error {
	inv := out.Inventory
	if !out.MainCheckout || inv.Invalid || inv.SetupObject == "" {
		return nil
	}
	return s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, `SELECT event,path,workflow_sha256,revision FROM studio_action_triggers
   WHERE repository_id=$1 AND folder_id=$2 AND branch=$3 AND setup_object=$4 ORDER BY event,path`, repo, folder, inv.Branch, inv.SetupObject)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			item := new(web.StudioActionTrigger)
			var digest, revision string
			if err := rows.Scan(&item.Event, &item.Workflow, &digest, &revision); err != nil {
				return err
			}
			if committedWorkflow(inv, item.Workflow).GetWorkflowSha256() == digest && studioevents.Contains(inv.ActionTriggers, item) {
				out.ApprovedTriggers = append(out.ApprovedTriggers, &web.StudioTriggerApproval{Trigger: item, Revision: revision})
			}
		}
		return rows.Err()
	})
}

func (s *fileService) updateTriggers(ctx context.Context, req *connect.Request[web.RepositorySetupRequest], c checkout, repo string, out *web.RepositorySetupResponse) (*connect.Response[web.RepositorySetupResponse], error) {
	m, inv := req.Msg, out.Inventory
	folder := m.Checkout.GetFolderId()
	if !out.MainCheckout || m.GetExpectedBranch() != inv.Branch || inv.Changed || inv.Summary == "" || !objectName.MatchString(inv.SetupObject) || out.ActiveImportProjectId != "" || out.ResumableImportProjectId != "" {
		return nil, refuse(connect.CodeFailedPrecondition, "Studio triggers require the clean main branch and a committed setup.")
	}
	if m.Action == "save_triggers" {
		git, err := s.gitChoice(ctx, c.projectID)
		if err != nil {
			return nil, err
		}
		reply, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.FileServiceRepositorySetupProcedure, request: m}, func(call *link.MachineCall) {
			call.Kind = &link.MachineCall_CommitSetup{CommitSetup: &link.CommitSetup{Head: inv.Head, TriggerBranch: inv.Branch, ActionTriggers: m.ActionTriggers, Identity: git.Identity}}
		})
		if err != nil {
			return nil, err
		}
		out.Commit = reply.Reply.GetCommitSetup().GetCommit()
		if !objectName.MatchString(out.Commit) {
			return nil, wrongReply()
		}
	} else if len(m.ActionTriggers) != 1 || !studioevents.Contains(inv.ActionTriggers, m.ActionTriggers[0]) {
		return nil, setupChanged()
	}
	err := s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-action-approval:' || $1::text, 0))", repo); err != nil {
			return err
		}
		if m.Action == "save_triggers" {
			_, err := tx.Exec(ctx, "DELETE FROM studio_action_triggers WHERE repository_id=$1", repo)
			return err
		}
		item := m.ActionTriggers[0]
		if m.Action == "withdraw_trigger" {
			_, err := tx.Exec(ctx, `DELETE FROM studio_action_triggers WHERE repository_id=$1 AND folder_id=$2 AND event=$3 AND path=$4 AND setup_object=$5`, repo, folder, item.Event, item.Workflow, inv.SetupObject)
			return err
		}
		digest := committedWorkflow(inv, item.Workflow).GetWorkflowSha256()
		if len(digest) != 64 {
			return missingWorkflow()
		}
		id, err := store.NewID()
		if err != nil {
			return err
		}
		// Switching the reviewed setup or checkout never transfers approval.
		if _, err = tx.Exec(ctx, `DELETE FROM studio_action_triggers WHERE repository_id=$1 AND (folder_id<>$2 OR setup_object<>$3 OR branch<>$4)`, repo, folder, inv.SetupObject, inv.Branch); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO studio_action_triggers(id,repository_id,folder_id,branch,revision,setup_object,event,path,workflow_sha256)
   SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9 FROM action_approvals a
   WHERE a.repository_id=$2 AND a.path=$8 AND a.workflow_sha256=$9
   ON CONFLICT(repository_id,event,path) DO UPDATE SET revision=excluded.revision,workflow_sha256=excluded.workflow_sha256`, id, repo, folder, inv.Branch, inv.Head, inv.SetupObject, item.Event, item.Workflow, digest)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return refuse(connect.CodeFailedPrecondition, "The committed workflow needs approval in Actions.")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}

func missingWorkflow() error {
	return refuse(connect.CodeFailedPrecondition, "A mapped workflow is missing, renamed or unreadable.")
}

func validateTriggers(m *web.RepositorySetupRequest, inv *web.RepositoryInventory) error {
	if !studioevents.Valid(m.ActionTriggers) || !studioevents.Valid(inv.ActionTriggers) {
		return refuse(connect.CodeInvalidArgument, "Invalid or duplicate Studio trigger.")
	}
	for _, item := range m.ActionTriggers {
		if committedWorkflow(inv, item.Workflow) == nil && !studioevents.Contains(inv.ActionTriggers, item) {
			return missingWorkflow()
		}
	}
	return nil
}
