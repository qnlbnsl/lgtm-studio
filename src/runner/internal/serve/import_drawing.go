package serve

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
	"google.golang.org/protobuf/proto"
)

var errImportDrawing = errors.New("The assigned drawing is unavailable or changed.")

func (s *Server) importDrawing(ctx context.Context, repo *checkout.Checkout, op *link.ImportOperation, data []byte, complete bool) ([]byte, error) {
	var in link.ImportDrawing
	if proto.Unmarshal(data, &in) != nil || len(in.ProtoReflect().GetUnknown()) > 0 || !strings.HasSuffix(in.Path, ".fig") || !importpaths.Deliverable(in.Path) || checkout.ValidPath(in.Path) != nil || len(in.BaseSha256) != 0 && len(in.BaseSha256) != sha256.Size {
		return nil, errImportDrawing
	}
	if err := repo.ImportSources(ctx, op.SourceCommit, nil, nil); err != nil {
		return nil, err
	}
	if s.opts.ImportEditor == nil {
		return nil, &checkout.Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: designsession.ErrImportSetup.Error()}
	}
	// The staged bytes are private and scoped to one exact checkout generation.
	// Two preparations from the same base must never overwrite each other.
	key := repo.Path + "\x00" + in.Path
	stage := filepath.Join(s.opts.ImportStateDir, fmt.Sprintf("%x", sha256.Sum256([]byte(op.ProjectId))), fmt.Sprintf("drawing-%x", sha256.Sum256([]byte(key))))
	var out link.ImportDrawingResult
	if op.Apply {
		if len(in.StagedSha256) != sha256.Size || len(in.Arguments) != 0 || in.CanSave {
			return nil, errImportDrawing
		}
		info, err := repo.StatFile(ctx, &link.StatFile{Path: in.Path})
		if err != nil && checkout.AsCallError(err).Kind != link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			return nil, err
		}
		if !bytes.Equal(info.GetSha256(), in.StagedSha256) {
			if complete || !bytes.Equal(info.GetSha256(), in.BaseSha256) {
				return nil, designChanged()
			}
			path := stagePath(stage, op, in.BaseSha256, in.StagedSha256)
			b, err := os.ReadFile(path)
			if err != nil || len(b) > checkout.MaxDesignFileBytes || len(b) == 0 {
				return nil, errImportDrawing
			}
			sum := sha256.Sum256(b)
			if !bytes.Equal(sum[:], in.StagedSha256) {
				return nil, errImportDrawing
			}
			req := &link.WriteFile{Path: in.Path, BaseSha256: in.BaseSha256, DesignFile: true, Size: uint64(len(b))}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if s.opts.Designs == nil {
				return nil, designsession.ErrUnsupported
			}
			saved, err := s.opts.Designs.WriteFile(ctx, repo, req, b)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(saved.GetSha256(), sum[:]) {
				return nil, errImportDrawing
			}
			_ = os.Remove(path)
		}
		out.StagedSha256 = in.StagedSha256
	} else {
		if len(in.StagedSha256) != 0 || !json.Valid(in.Arguments) || len(in.Arguments) > 16<<20 {
			return nil, errImportDrawing
		}
		var doc []byte
		if len(in.BaseSha256) != 0 {
			read, err := repo.ReadDesign(in.Path)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(read.Info.Sha256, in.BaseSha256) {
				return nil, designChanged()
			}
			doc = read.Data
		} else if _, err := repo.StatFile(ctx, &link.StatFile{Path: in.Path}); err == nil || checkout.AsCallError(err).Kind != link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			return nil, designChanged()
		}
		args, err := repositoryimport.LabelDrawing(in.Arguments)
		if err != nil || len(args) > 16<<20 {
			return nil, errImportDrawing
		}
		raw, edited, err := s.opts.ImportEditor.Import(ctx, key, doc, args, in.CanSave)
		if err != nil {
			// Only a structured tool refusal describes the drawing. A lost
			// worker provides no evidence about the validity of any layer.
			var refusal designsession.ToolError
			if errors.As(err, &refusal) || ctx.Err() != nil {
				return nil, err
			}
			if errors.Is(err, designsession.ErrImportSetup) || errors.Is(err, designsession.ErrUnsupported) {
				return nil, &checkout.Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: designsession.ErrImportSetup.Error()}
			}
			if errors.Is(err, designsession.ErrImportWait) {
				return nil, &checkout.Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_BUSY, Detail: err.Error()}
			}
			return nil, &checkout.Error{Kind: link.CallErrorKind_CALL_ERROR_KIND_WORKER_LOST, Detail: "The drawing worker is unavailable. Retry the operation."}
		}
		out.Result = raw
		if len(edited) > 0 {
			if !in.CanSave {
				return nil, errImportDrawing
			}
			sum := sha256.Sum256(edited)
			if err := repositoryimport.StageDrawing(stagePath(stage, op, in.BaseSha256, sum[:]), edited); err != nil {
				return nil, err
			}
			out.StagedSha256 = sum[:]
		}
	}
	return proto.Marshal(&out)
}

func stagePath(prefix string, op *link.ImportOperation, base, proposal []byte) string {
	return fmt.Sprintf("%s-%d-%x-%x", prefix, op.CheckoutGeneration, sha256.Sum256(append([]byte(op.ScopeRevision), base...)), proposal)
}
