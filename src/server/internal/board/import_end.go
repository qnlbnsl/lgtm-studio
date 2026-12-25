package board

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// EndImport uses the website's keyed owner write for both steps. Retrying
// either request returns its own receipt, even after the next session starts.
func (s *Service) EndImport(ctx context.Context, req *connect.Request[web.EndImportRequest]) (*connect.Response[web.EndImportResponse], error) {
	if !validID(req.Msg.GetProjectId()) {
		return nil, errInvalidID
	}
	data, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceEndImportProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) (string, error) {
		reply, err := s.board.endImport(ctx, tx, req.Msg)
		if err != nil {
			return "", err
		}
		encoded, err := proto.Marshal(reply)
		return string(encoded), err
	})
	if err != nil {
		return nil, err
	}
	out := new(web.EndImportResponse)
	if err := proto.Unmarshal([]byte(data), out); err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(out), nil
}

func (end importEnd) preview(ctx context.Context, tx *store.Tx, id string) (*web.EndImportResponse, error) {
	out := &web.EndImportResponse{Architecture: end.left.Architecture, Delivery: end.left.Delivery}
	for _, cell := range end.left.Cells {
		if cell.Part == web.ImportPart_IMPORT_PART_TESTS {
			out.Tests = append(out.Tests, cell.Component)
		} else {
			out.Interfaces = append(out.Interfaces, cell.Component)
		}
	}
	rows, err := tx.Query(ctx, `SELECT name FROM sprints WHERE project_id=$1 AND (phase_id<>'done' OR accepted_sha256 IS NULL) ORDER BY number`, id)
	if err != nil {
		return nil, err
	}
	out.Assignments, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(out)
	if err != nil {
		return nil, err
	}
	out.Confirmation = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s/%d/%t/%s", id, end.number, end.requested, data)))
	return out, nil
}

func (b *Board) endImport(ctx context.Context, tx *store.Tx, req *web.EndImportRequest) (*web.EndImportResponse, error) {
	p, found, err := b.lockProject(ctx, tx, req.ProjectId, false)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, importProblem("The import project was not found.")
	}
	// The map comes first, because its writes lock the repository before the project. A refusal below
	// takes this back.
	if req.Confirmation != "" && b.CancelImportMap != nil {
		if err := b.CancelImportMap(ctx, tx, p.ID); err != nil {
			return nil, err
		}
	}
	end, err := inspectImportEnd(ctx, tx, p.ID)
	var refused *Refusal
	if errors.As(err, &refused) {
		return nil, importProblem(refused.Sentence)
	}
	if err != nil {
		return nil, err
	}
	preview, err := end.preview(ctx, tx, p.ID)
	if err != nil {
		return nil, err
	}
	if req.Confirmation == "" {
		return preview, nil
	}
	if req.Confirmation != preview.Confirmation {
		return nil, importProblem("The import changed. Check the remaining work again.")
	}
	// If the lead never answered, a second confirmed end can still settle
	// the session. The original confirmation cannot be spent twice.
	if !end.requested && (end.leadState == "working" || end.leadState == "idle") && b.tellLead != nil && (b.ImportOnline == nil || b.ImportOnline(p.MachineID)) {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_end_requested=true WHERE id=$1", p.ID); err != nil {
			return nil, err
		}
		if err := b.tellProjectLead(ctx, tx, p, "The owner ended this import. Call finish_import now with the session report and any required retrospective. Leave unfinished work for a later session."); err != nil {
			return nil, err
		}
		return &web.EndImportResponse{}, tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: p.ID, Change: store.Saved})
	}
	return &web.EndImportResponse{}, b.finishWithoutLead(ctx, tx, p.ID, p.LeadID, end)
}

// FinishPendingImport runs in the write that records a stopped or failed
// lead, so a lost lead cannot take the owner's decision with it.
func (b *Board) FinishPendingImport(ctx context.Context, tx *store.Tx, lead string) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM projects WHERE lead_agent_id=$1 AND kind='import' AND import_end_requested
 AND import_status=1 AND NOT archived AND NOT deleted FOR UPDATE`, lead).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	end, err := inspectImportEnd(ctx, tx, id)
	if err != nil {
		return err
	}
	return b.finishWithoutLead(ctx, tx, id, lead, end)
}

func (b *Board) finishWithoutLead(ctx context.Context, tx *store.Tx, id, lead string, end importEnd) error {
	report := "The owner ended the import. Studio verified all selected work."
	if end.status == web.ImportStatus_IMPORT_STATUS_PARTIAL {
		var left []string
		if end.left.Architecture {
			left = append(left, "Architecture")
		}
		if end.left.Delivery {
			left = append(left, "verification or delivery")
		}
		if len(end.left.Cells) > 0 {
			left = append(left, fmt.Sprintf("%d selected extras", len(end.left.Cells)))
		}
		report = "The owner ended the import. Studio could not confirm " + strings.Join(left, ", ") + "."
	}
	if err := end.archive(ctx, tx, id, lead, report); err != nil {
		return err
	}
	if b.StopImport != nil {
		return b.StopImport(ctx, tx, id)
	}
	return nil
}

func checkImportActive(ctx context.Context, tx *store.Tx, p project) error {
	if !p.Import {
		return nil
	}
	var active bool
	if err := tx.QueryRow(ctx, "SELECT import_status=1 AND NOT import_end_requested FROM projects WHERE id=$1 FOR UPDATE", p.ID).Scan(&active); err != nil {
		return err
	}
	if !active {
		return importProblem("Resume the import before changing its scope or delivery.")
	}
	return nil
}
