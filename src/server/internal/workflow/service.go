package workflow

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// maxProjectIDBytes bounds a project identifier that GetWorkflow looks up.
const maxProjectIDBytes = 128

var (
	errProjectID  = refuse(connect.CodeInvalidArgument, "The project identifier is not valid.")
	errNoProject  = refuse(connect.CodeNotFound, sentenceNoProject)
	errNoWorkflow = refuse(connect.CodeNotFound, sentenceNoWorkflow)
)

// Service holds the definitions, the runs and the assignments. The other parts call it inside their
// own writes.
type Service struct {
	db *store.Store
	// Now is the clock.
	Now func() time.Time
	// Replaced hears that a project got another workflow, in the write of the choice. The Board part
	// sets it.
	Replaced func(ctx context.Context, tx *store.Tx, projectID string) error
	// Revoked stops the agents that work under a revoked version, in the write of the owner's decision.
	// The Agents part sets it.
	Revoked func(ctx context.Context, tx *store.Tx) error
	// LockMachine locks a machine before a write that ends a waiting start on it. The Agents part sets it.
	LockMachine func(ctx context.Context, tx *store.Tx, machineID string) error
	// SendNotice tells a lead when the owner cancels its queued worker.
	SendNotice func(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, text string) error
	// FirstCancelled ends the lead of a project whose first start waited and will not come. failure is the
	// failure reason of a start that was refused for a cause of its own, or empty. The write holds the lock
	// of the machine. The Agents part sets it.
	FirstCancelled func(ctx context.Context, tx *store.Tx, agentID, failure, reason string) error
	// ApplySuggestion approves a suggestion of the session reports in the write that saves it into a
	// profile, and returns the reports that support it. The app sets it.
	ApplySuggestion func(ctx context.Context, tx *store.Tx, id, text string) ([]string, error)
	// SharesMap reports whether a project shares its architecture map with agents now. The app sets it.
	SharesMap func(ctx context.Context, q Querier, projectID string) (bool, error)
}

func (s *Service) lockMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	if s.LockMachine == nil {
		return nil
	}
	return s.LockMachine(ctx, tx, machineID)
}

func (s *Service) sharesMap(ctx context.Context, q Querier, projectID string) (bool, error) {
	if s.SharesMap == nil {
		return false, nil
	}
	return s.SharesMap(ctx, q, projectID)
}

// NewService returns the service of the Workflow part.
func NewService(db *store.Store) *Service { return &Service{db: db, Now: time.Now} }

func (s *Service) now() time.Time { return s.Now().UTC() }

// GetWorkflow returns the workflow of a project.
func (s *Service) GetWorkflow(ctx context.Context, req *connect.Request[webv1.GetWorkflowRequest]) (*connect.Response[webv1.GetWorkflowResponse], error) {
	var effective Effective
	if err := s.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		effective, err = s.ForProject(ctx, tx, req.Msg.GetProjectId())
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(effective.Response()), nil
}

// read runs a read and returns the error that the caller of the website sees. The store removes the
// details of a foreign error, so the part's own refusal is kept beside it.
func (s *Service) read(ctx context.Context, read func(context.Context, *store.ReadTx) error) error {
	var own error
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		err := read(ctx, tx)
		own = ownRefusal(err)
		return err
	})
	return outcome(own, err)
}

func (s *Service) write(ctx context.Context, write func(context.Context, *store.Tx) error) error {
	var own error
	err := s.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		err := write(ctx, tx)
		own = ownRefusal(err)
		return err
	})
	return outcome(own, err)
}

func ownRefusal(err error) error {
	var public *connect.Error
	var refusal *Refusal
	switch {
	case errors.As(err, &public):
		return public
	case errors.As(err, &refusal) && refusal.Kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STEP_NOT_CURRENT:
		return refuse(connect.CodeAborted, refusal.Sentence)
	case errors.As(err, &refusal):
		return refuse(connect.CodeFailedPrecondition, refusal.Sentence)
	}
	return nil
}

func outcome(own, err error) error {
	if own != nil {
		return own
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	}
	return publicerr.OrUnreachable(err)
}

// once runs one of the owner's changes in a keyed write. A retry with the same key and request
// changes nothing and returns the same reply.
func (s *Service) once(ctx context.Context, req connect.AnyRequest, message proto.Message, apply func(context.Context, *store.Tx) ([]byte, error)) ([]byte, error) {
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequest)
	}
	const version = 1
	var own error
	reply, err := s.db.WriteOnce(ctx, store.Request{
		Key: keys[0], Caller: "owner", Procedure: req.Spec().Procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: append([]byte{1}, fingerprint...)},
	}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		reply, err := apply(ctx, tx)
		own = ownRefusal(err)
		return reply, err
	})
	return reply, outcome(own, err)
}
