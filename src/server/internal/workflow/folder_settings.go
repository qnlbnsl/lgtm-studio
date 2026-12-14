package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	errFolderChanged  = store.NewDomainError("The settings changed since you opened them.")
	errFolderUnusable = store.NewDomainError(sentenceFolderReadOnly)
)

// libraryAt reads the folder choice in the same transaction as the project's workflow.
func (s *Service) libraryAt(ctx context.Context, q Querier) (*Library, string, error) {
	var folder, initial string
	err := q.QueryRow(ctx, "SELECT folder, initial_folder FROM workflow_folder WHERE id").Scan(&folder, &initial)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.library, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	if folder == initial {
		return New(folder, s.library.log), "", nil
	}
	key := sha256.Sum256([]byte(folder))
	return New(folder, s.library.log), hex.EncodeToString(key[:]), nil
}

// folderPlace binds a service operation to the active folder while the caller holds saves.
func (w *Workflows) folderPlace(ctx context.Context, p place, expected *string) (place, error) {
	if p.scope == webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		return p, p.checkFolder(expected)
	}
	err := w.service.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		p, err = w.service.activePlace(ctx, tx, p)
		return err
	})
	if err != nil {
		return place{}, storeError(err)
	}
	return p, p.checkFolder(expected)
}

// activePlace binds a service override to the active folder in the caller's transaction.
func (s *Service) activePlace(ctx context.Context, q Querier, p place) (place, error) {
	if p.scope != webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		library, key, err := s.libraryAt(ctx, q)
		if err != nil {
			return place{}, err
		}
		p.folder, p.repositoryID = library.folder, key
	}
	return p, nil
}

func (p place) checkFolder(expected *string) error {
	if expected != nil && p.scope == webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		return refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	if expected != nil && *expected != p.folder {
		return refuse(connect.CodeAborted, errFolderChanged.Error())
	}
	return nil
}

// SetWorkflowFolder validates the directory and replaces the previous choice in a keyed write.
func (w *Workflows) SetWorkflowFolder(ctx context.Context, req *connect.Request[webv1.SetWorkflowFolderRequest]) (*connect.Response[webv1.SetWorkflowFolderResponse], error) {
	folder := req.Msg.GetFolder()
	if len(folder) > 4096 || !utf8.ValidString(folder) || strings.ContainsFunc(folder, unicode.IsControl) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	if relative, ok := strings.CutPrefix(folder, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsLocal(relative) {
			return nil, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
		}
		folder = filepath.Join(home, relative)
	}
	if !filepath.IsAbs(folder) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	folder = filepath.Clean(folder)
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	const version = 1
	w.saves.Lock()
	defer w.saves.Unlock()
	reply, err := w.service.db.WriteOnce(ctx, store.Request{
		Key: keys[0], Caller: "owner", Procedure: lgtmv1connect.WorkflowServiceSetWorkflowFolderProcedure,
		ReceiptSafe: true, FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if _, err := tx.Exec(ctx, "LOCK TABLE workflow_folder IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return nil, err
		}
		current, _, err := w.service.libraryAt(ctx, tx)
		if err != nil {
			return nil, err
		}
		if current.folder != req.Msg.GetBaseFolder() {
			return nil, errFolderChanged
		}
		if err := checkWorkflowFolder(folder); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO workflow_folder (id, folder, initial_folder) VALUES (true, $1, $2)
ON CONFLICT (id) DO UPDATE SET folder = excluded.folder`, folder, current.folder); err != nil {
			return nil, err
		}
		return []byte(folder), nil
	})
	switch {
	case errors.Is(err, errFolderChanged):
		return nil, connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, errFolderUnusable):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	case err != nil:
		return nil, workflowReceiptError(err)
	}
	return connect.NewResponse(&webv1.SetWorkflowFolderResponse{Folder: string(reply)}), nil
}

func workflowReceiptError(err error) error {
	switch {
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	default:
		return storeError(err)
	}
}

func checkWorkflowFolder(folder string) error {
	info, err := os.Stat(folder)
	if errors.Is(err, fs.ErrNotExist) {
		// The default and a newly chosen folder may not have been created yet.
		if err = os.MkdirAll(folder, 0o755); err == nil {
			info, err = os.Stat(folder)
		}
	}
	if err != nil || !info.IsDir() {
		return errFolderUnusable
	}
	probe, err := os.CreateTemp(folder, ".lgtm-folder-check-*")
	if err != nil {
		return errFolderUnusable
	}
	closeErr := probe.Close()
	if err := os.Remove(probe.Name()); err != nil || closeErr != nil {
		return errFolderUnusable
	}
	return nil
}
