package previews

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/commandrole"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Leave room for the launch in the same change feed transaction.
const maxCandidates = store.MaxWriteChanges - 1

// FindPreviews prefers saved repository definitions. Never hold a transaction
// open while the runner reads the checkout.
func (s *Service) FindPreviews(ctx context.Context, req *connect.Request[web.FindPreviewsRequest]) (*connect.Response[web.FindPreviewsResponse], error) {
	where := place{projectID: req.Msg.ProjectId, repositoryID: req.Msg.RepositoryId}
	if !where.valid() {
		return nil, publicError(errInvalid)
	}
	reply := connect.NewResponse(&web.FindPreviewsResponse{})
	var machine string
	var call *link.MachineCall
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		current, err := readList(ctx, tx, where)
		if err != nil || len(current) > 0 || s.machines == nil {
			return err
		}
		machine, err = defaultMachine(ctx, tx, where)
		if err != nil || !s.options.Commands.SupportsFoundPreviews(machine) {
			return err
		}
		if where.projectID != "" {
			var repo string
			if err := tx.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id=$1 AND NOT archived AND NOT deleted", where.projectID).Scan(&repo); err != nil {
				return err
			}
			definitions, err := orderedList(ctx, tx, place{repositoryID: repo}, "CASE WHEN v.name = 'Preview site' THEN 0 ELSE 1 END, v.save_order, v.created_at, v.id")
			if err != nil {
				return err
			}
			for _, p := range definitions {
				if len(reply.Msg.Candidates) == maxCandidates {
					break
				}
				host := machine
				if p.UseRunningSite {
					host = p.RunnerId
				}
				if !s.options.Commands.SupportsFoundPreviews(host) {
					continue
				}
				if err := checkRoles(ctx, tx, host, !p.UseRunningSite); err != nil {
					if errors.Is(err, errPreviewRole) || errors.Is(err, pgx.ErrNoRows) {
						continue
					}
					return err
				}
				reply.Msg.Candidates = append(reply.Msg.Candidates, &web.PreviewCandidate{Name: p.Name, Command: p.Command, Port: p.Port, RunnerId: host, UseRunningSite: p.UseRunningSite})
			}
			if len(reply.Msg.Candidates) > 0 {
				return nil
			}
		}
		if err := checkRoles(ctx, tx, machine, true); err != nil {
			return err
		}
		path, err := checkoutPath(ctx, tx, record{place: where, machineID: machine})
		if err != nil {
			return err
		}
		target, err := foldertarget.ForPath(ctx, tx, machine, path)
		if err != nil || target == nil {
			return err
		}
		call = &link.MachineCall{CheckoutPath: path, Kind: &link.MachineCall_FindPreviews{FindPreviews: &link.FindPreviews{FolderTarget: target}}}
		return nil
	})
	if errors.Is(err, errNoCheckout) || errors.Is(err, errPreviewRole) || errors.Is(err, pgx.ErrNoRows) {
		return reply, nil
	}
	if err != nil {
		return nil, publicError(err)
	}
	if call != nil {
		result, err := s.machines.Call(ctx, machine, machinecalls.Request{Call: call})
		if err != nil {
			return nil, err
		}
		if failure := result.Reply.GetError(); failure != nil {
			switch failure.Kind {
			case link.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED:
				return reply, nil
			case link.CallErrorKind_CALL_ERROR_KIND_BUSY:
				return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("The machine is busy."))
			default:
				return nil, machinecalls.NotConnected()
			}
		}
		seen := map[string]bool{}
		for _, c := range result.Reply.GetFindPreviews().GetCandidates() {
			if c == nil || c.UseRunningSite || c.ScriptDigest == "" || seen[c.Name] {
				continue
			}
			c.RunnerId = machine
			if !validCandidate(c) {
				continue
			}
			seen[c.Name] = true
			reply.Msg.Candidates = append(reply.Msg.Candidates, c)
			if len(reply.Msg.Candidates) == maxCandidates {
				break
			}
		}
	}
	return reply, nil
}

func validCandidate(c *web.PreviewCandidate) bool {
	if c == nil || !validIdentifier(c.RunnerId) || validateDefinition(&web.SavePreviewRequest{Name: c.Name, Command: c.Command, UseRunningSite: c.UseRunningSite, Port: c.Port}) != nil {
		return false
	}
	if c.UseRunningSite {
		return c.ScriptDigest == ""
	}
	return commandrole.ValidPreviewScope(&link.RunPreview{FoundScript: &c.ScriptDigest})
}

// StartFoundPreviews uses the definitions in the owner's request, even if
// repository settings have changed since the offer. One write owns both the
// definitions and the first launch. A second click may have a different key.
func (s *Service) StartFoundPreviews(ctx context.Context, req *connect.Request[web.StartFoundPreviewsRequest]) (*connect.Response[web.StartFoundPreviewsResponse], error) {
	msg := req.Msg
	where := place{projectID: msg.ProjectId, repositoryID: msg.RepositoryId}
	if !where.valid() || len(msg.Candidates) == 0 || len(msg.Candidates) > maxCandidates {
		return nil, publicError(errInvalid)
	}
	for _, c := range msg.Candidates {
		if !validCandidate(c) {
			return nil, publicError(errInvalid)
		}
	}
	// Check before saving, outside the transaction, so a stale offer leaves
	// the page empty and able to show the new command. The runner checks
	// again at execution. A copied repository command has no script digest.
	firstOffer := msg.Candidates[0]
	stale := false
	if firstOffer.ScriptDigest != "" {
		latest, err := s.FindPreviews(ctx, connect.NewRequest(&web.FindPreviewsRequest{ProjectId: where.projectID, RepositoryId: where.repositoryID}))
		if err != nil {
			return nil, err
		}
		stale = !slices.ContainsFunc(latest.Msg.Candidates, func(c *web.PreviewCandidate) bool {
			return c.Command == firstOffer.Command && c.ScriptDigest == firstOffer.ScriptDigest && c.Port == firstOffer.Port && c.RunnerId == firstOffer.RunnerId
		})
	}
	_, err := s.write(ctx, req.Header(), lgtmv1connect.PreviewServiceStartFoundPreviewsProcedure, msg, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		query, id := "SELECT archived OR deleted FROM projects WHERE id=$1 FOR UPDATE", where.projectID
		if where.repositoryID != "" {
			query, id = "SELECT false FROM repositories WHERE id=$1 FOR UPDATE", where.repositoryID
		}
		var ended bool
		err := tx.QueryRow(ctx, query, id).Scan(&ended)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNoPlace
		}
		if err != nil {
			return nil, err
		}
		if ended {
			return nil, errNoCheckout
		}
		current, err := readList(ctx, tx, where)
		if err != nil || len(current) > 0 {
			return []byte{}, err
		}
		machine, err := defaultMachine(ctx, tx, where)
		if err != nil {
			return nil, err
		}
		var first record
		for i, c := range msg.Candidates {
			r := record{place: where, name: c.Name, command: c.Command, port: int(c.Port), machineID: c.RunnerId}
			if !c.UseRunningSite {
				if c.RunnerId != machine {
					return nil, errNoCheckout
				}
				if !s.options.Commands.SupportsFoundPreviews(machine) {
					return nil, errNotConnected
				}
				if i == 0 {
					r.foundScript = &c.ScriptDigest
				}
			}
			if err := s.requireConnected(ctx, tx, r.machineID, !c.UseRunningSite); err != nil {
				return nil, err
			}
			if stale {
				return nil, errOfferChanged
			}
			if r.id, err = store.NewID(); err != nil {
				return nil, err
			}
			if err := insertRecord(ctx, tx, r); err != nil {
				return nil, err
			}
			if i == 0 {
				first = r
			} else if err := saved(tx, r); err != nil {
				return nil, err
			}
		}
		var path string
		var target *link.FolderTarget
		if first.command != "" {
			if path, err = checkoutPath(ctx, tx, first); err != nil {
				return nil, err
			}
			if target, err = foldertarget.ForPath(ctx, tx, first.machineID, path); err != nil {
				return nil, err
			}
		}
		return []byte{}, s.enqueuePreview(ctx, tx, first, path, target, "", importscope.PreviewScope{})
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&web.StartFoundPreviewsResponse{}), nil
}
