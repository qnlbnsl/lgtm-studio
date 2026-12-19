package architecture

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// maxNameBytes is the longest name that a correction may give an item.
const maxNameBytes = 120

// checkCorrection checks one correction of the person against the newest graph and returns the
// correction that the server stores: only the fields of its kind, with its items resolved.
func checkCorrection(reader graph.Reader, in *lgtmv1.ArchitectureCorrection) (*lgtmv1.ArchitectureCorrection, error) {
	if in == nil || len(in.GetText()) > maxNoteBytes || !validText(in.GetText()) ||
		(in.GetId() != "" && !validOwnID(in.GetId())) {
		return nil, errCorrection
	}
	out := &lgtmv1.ArchitectureCorrection{Id: in.GetId(), Kind: in.GetKind()}
	resolve := func(reference string) (string, error) {
		if !validItem(reference) {
			return "", errCorrection
		}
		id, known := reader.Resolve(reference)
		if !known || !validItem(id) {
			return "", errUnknownItem
		}
		return id, nil
	}
	var err error
	if out.ItemId, err = resolve(in.GetItemId()); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(in.GetText())
	twoItems := func() error {
		if out.ToItemId, err = resolve(in.GetToItemId()); err != nil {
			return err
		}
		if out.ToItemId == out.ItemId {
			return refuse(connect.CodeInvalidArgument, "A correction needs two different items.")
		}
		return nil
	}
	switch in.GetKind() {
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_RENAME:
		out.Text = cleanSentence(text, maxNameBytes)
		if out.Text == "" || len(text) > maxNameBytes {
			return nil, refuse(connect.CodeInvalidArgument, "A name is one line of at most 120 bytes.")
		}
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_DESCRIBE,
		lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_NOTE:
		if text == "" {
			return nil, refuse(connect.CodeInvalidArgument, "Write the text of the correction.")
		}
		out.Text = text
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_MOVE:
		if err := twoItems(); err != nil {
			return nil, err
		}
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_STATUS:
		if _, known := lgtmv1.ArchitectureStatus_name[int32(in.GetStatus())]; !known || in.GetStatus() == 0 {
			return nil, refuse(connect.CodeInvalidArgument, "Choose a status for the item.")
		}
		out.Status = in.GetStatus()
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_ADD_LINK:
		if err := twoItems(); err != nil {
			return nil, err
		}
		if _, known := lgtmv1.ArchitectureLinkKind_name[int32(in.GetLinkKind())]; !known {
			return nil, errCorrection
		}
		out.LinkKind = in.GetLinkKind()
		if out.LinkKind == lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_UNSPECIFIED {
			out.LinkKind = lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_OTHER
		}
		out.Text = text
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_HIDE_LINK:
		if err := twoItems(); err != nil {
			return nil, err
		}
		// An unspecified kind hides every connection between the two items.
		if _, known := lgtmv1.ArchitectureLinkKind_name[int32(in.GetLinkKind())]; !known {
			return nil, errCorrection
		}
		out.LinkKind, out.Text = in.GetLinkKind(), text
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_DISMISS:
		// The text names a finding of the newest graph that names the item. The server keeps the
		// finding's key, so that the finding returns when the check finds something new about it.
		var found *lgtmv1.ArchitectureFinding
		for _, f := range reader.Summary().GetFindings() {
			if f.GetId() == text && slices.Contains(f.GetItemIds(), out.ItemId) {
				found = f
				break
			}
		}
		if found == nil {
			return nil, refuse(connect.CodeNotFound, "The newest graph has no such finding about this item.")
		}
		out.Text = graph.FindingKey(found)
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_SAVE_FLOW:
		out.Text = cleanSentence(text, maxNameBytes)
		if out.Text == "" || len(text) > maxNameBytes {
			return nil, refuse(connect.CodeInvalidArgument, "A saved flow needs a title of one line of at most 120 bytes.")
		}
		steps := in.GetSteps()
		if len(steps) < 2 || len(steps) > graph.MaxSavedSteps {
			return nil, refuse(connect.CodeInvalidArgument, "A saved flow holds 2 to 24 steps.")
		}
		for _, step := range steps {
			id, err := resolve(step.GetItemId())
			if err != nil {
				return nil, err
			}
			note := strings.TrimSpace(step.GetNote())
			if len(note) > maxStepNoteBytes || !validText(note) {
				return nil, refuse(connect.CodeInvalidArgument, "The note of a step is text of at most 400 bytes.")
			}
			out.Steps = append(out.Steps, &lgtmv1.ArchitectureSavedStep{ItemId: id, Note: note})
		}
		// The first step is the item of the correction, so the corrections of an item list it.
		out.ItemId = out.Steps[0].GetItemId()
	default:
		return nil, errCorrection
	}
	// A rename, a description or a note of a file or a route remembers what the item offered, so
	// that a later graph can say when the item changed under the person's words.
	switch out.GetKind() {
	case lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_RENAME,
		lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_DESCRIBE,
		lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_NOTE:
		if target, ok := reader.DescriptionTarget(out.GetItemId()); ok {
			out.Signature = target.Signature
		}
	}
	return out, nil
}

// maxStepNoteBytes is the longest note of a step of a saved flow.
const maxStepNoteBytes = 400

// redraw builds the newest graph again after its corrections changed, stores its new description
// and tells the watch. The corrections are already saved, so a failure here loses nothing.
func (s *Service) redraw(ctx context.Context, repositoryID string) (*built, error) {
	entry, err := s.selectedGraph(ctx, repositoryID, "")
	if err != nil {
		return nil, err
	}
	// A correction can move files into areas or out of them, so the analysis is judged again.
	row := entry.row
	if err := settle(entry.reader, &row, entry.scan); err != nil {
		return nil, err
	}
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := updateGraphAnalysis(ctx, tx, row); err != nil {
			return err
		}
		return changed(tx, repositoryID)
	})
	entry.row = row
	return entry, err
}

// SaveArchitectureCorrection records a correction of the person, builds the newest graph again and
// tells the watch. A correction belongs to the repository and outlives every refresh.
func (s *Service) SaveArchitectureCorrection(ctx context.Context, req *connect.Request[lgtmv1.SaveArchitectureCorrectionRequest]) (*connect.Response[lgtmv1.SaveArchitectureCorrectionResponse], error) {
	repositoryID := req.Msg.GetRepositoryId()
	if !validIdentifier(repositoryID) {
		return nil, publicError(errInvalid)
	}
	entry, err := s.selectedGraph(ctx, repositoryID, "")
	if err != nil {
		return nil, publicError(err)
	}
	correction, err := checkCorrection(entry.reader, req.Msg.GetCorrection())
	if err != nil {
		return nil, publicError(err)
	}
	reply, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceSaveArchitectureCorrectionProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			if _, err := lockRepo(ctx, tx, repositoryID); err != nil {
				return nil, err
			}
			saved := proto.Clone(correction).(*lgtmv1.ArchitectureCorrection)
			if saved.GetId() == "" {
				var count int64
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM architecture_corrections WHERE repository_id = $1`, repositoryID).Scan(&count); err != nil {
					return nil, err
				}
				if count >= maxCorrections {
					return nil, errCorrections
				}
				id, err := store.NewID()
				if err != nil {
					return nil, err
				}
				saved.Id, saved.CreatedAt = id, timestamppb.New(s.now())
				body, err := proto.Marshal(saved)
				if err != nil {
					return nil, errCorrection
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO architecture_corrections (id, repository_id, created_at, body) VALUES ($1, $2, $3, $4)`,
					saved.GetId(), repositoryID, saved.GetCreatedAt().AsTime(), body); err != nil {
					return nil, err
				}
			} else {
				// A known identifier replaces the correction and keeps its place among the others.
				earlier, err := readCorrection(ctx, tx, repositoryID, saved.GetId())
				if err != nil {
					return nil, err
				}
				saved.CreatedAt = earlier.GetCreatedAt()
				body, err := proto.Marshal(saved)
				if err != nil {
					return nil, errCorrection
				}
				if _, err := tx.Exec(ctx, `UPDATE architecture_corrections SET body = $3 WHERE id = $1 AND repository_id = $2`,
					saved.GetId(), repositoryID, body); err != nil {
					return nil, err
				}
			}
			if err := bumpCorrections(ctx, tx, repositoryID); err != nil {
				return nil, err
			}
			if err := changed(tx, repositoryID); err != nil {
				return nil, err
			}
			return proto.Marshal(saved)
		})
	if err != nil {
		return nil, publicError(err)
	}
	saved := &lgtmv1.ArchitectureCorrection{}
	if err := proto.Unmarshal(reply, saved); err != nil {
		return nil, publicError(errCorrection)
	}
	// The stored correction is the truth. Whether the graph applies it is known after the build.
	saved.Applied = false
	if rebuilt, err := s.redraw(ctx, repositoryID); err == nil {
		if summary := rebuilt.reader.Summary(); summary != nil {
			for _, applied := range summary.GetCorrections() {
				if applied.GetId() == saved.GetId() {
					saved.Applied = applied.GetApplied()
				}
			}
		}
	}
	return connect.NewResponse(&lgtmv1.SaveArchitectureCorrectionResponse{Correction: saved}), nil
}

// RemoveArchitectureCorrection removes a correction of the person, builds the newest graph again
// and tells the watch.
func (s *Service) RemoveArchitectureCorrection(ctx context.Context, req *connect.Request[lgtmv1.RemoveArchitectureCorrectionRequest]) (*connect.Response[lgtmv1.RemoveArchitectureCorrectionResponse], error) {
	repositoryID, id := req.Msg.GetRepositoryId(), req.Msg.GetCorrectionId()
	if !validIdentifier(repositoryID) || !validOwnID(id) {
		return nil, publicError(errInvalid)
	}
	_, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceRemoveArchitectureCorrectionProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			exists, err := repositoryExists(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, errNoRepository
			}
			if _, err := lockRepo(ctx, tx, repositoryID); err != nil {
				return nil, err
			}
			tag, err := tx.Exec(ctx, `DELETE FROM architecture_corrections WHERE id = $1 AND repository_id = $2`, id, repositoryID)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() == 0 {
				return nil, errNoCorrection
			}
			if err := bumpCorrections(ctx, tx, repositoryID); err != nil {
				return nil, err
			}
			return []byte{}, changed(tx, repositoryID)
		})
	if err != nil {
		return nil, publicError(err)
	}
	// A repository whose graphs are gone has nothing to build again.
	_, _ = s.redraw(ctx, repositoryID)
	return connect.NewResponse(&lgtmv1.RemoveArchitectureCorrectionResponse{}), nil
}
