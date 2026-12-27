// Package chats manages independent conversations over the existing agent threads.
package chats

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Migrations() store.Migrations {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "chats", Files: files}
}

// Runtime starts the session in the same transaction as the chat. CloseIdleChat
// must recheck the idle cutoff after locking the machine, before queuing a stop.
type Runtime interface {
	StartChat(context.Context, *store.Tx, string, *webv1.CreateChatRequest, string) (string, error)
	LockChatMachine(context.Context, *store.Tx, string) error
	CloseIdleChat(context.Context, *store.Tx, string, time.Time) error
}

// Only StageChatPromotion talks to the runner. The other two methods run
// inside separate writes and check the source and the launch policy each time.
type Promoter interface {
	PrepareChatPromotion(context.Context, *store.Tx, *webv1.Chat, string, *projects.PromotionStage) error
	StageChatPromotion(context.Context, string, *projects.PromotionStage) error
	PromoteChat(context.Context, *store.Tx, *webv1.Chat, string, *projects.PromotionStage) (string, string, error)
}

type Service struct {
	db       *store.Store
	runtime  Runtime
	promoter Promoter
}

var _ rpc.ChatServiceHandler = (*Service)(nil)

func New(db *store.Store, runtime Runtime, promoter Promoter) *Service {
	return &Service{db: db, runtime: runtime, promoter: promoter}
}

var (
	errMissing       = store.NewDomainError("The chat or its parent was not found.")
	errInvalid       = store.NewDomainError("The chat scope, identifier or text is invalid.")
	errNotRepository = store.NewDomainError("Only a repository chat can become a project.")
	errPending       = store.NewDomainError("This chat already has a promotion request.")
	errStale         = store.NewDomainError("This promotion request is no longer waiting.")
	errUnavailable   = store.NewDomainError("The chat operation is unavailable on this server.")
)

func publicError(err error) error {
	switch err {
	case nil:
		return nil
	case errInvalid, store.ErrInvalidRequestKey:
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errMissing, pgx.ErrNoRows:
		return connect.NewError(connect.CodeNotFound, errMissing)
	case store.ErrRequestKeyConflict:
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errUnavailable:
		return connect.NewError(connect.CodeUnavailable, err)
	}
	var public *connect.Error
	if errors.As(err, &public) {
		return public
	}
	if mapped := publicerr.Of(err); mapped != nil {
		return mapped
	}
	// The store sanitizes transaction failures and preserves fixed domain errors.
	return connect.NewError(connect.CodeFailedPrecondition, err)
}

// The website's session gate authenticates all methods. The same owner and key
// namespace as AgentService prevents replay through a different procedure.
func (s *Service) write(ctx context.Context, header http.Header, procedure string, req, res proto.Message, apply func(context.Context, *store.Tx) error) error {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return publicError(store.ErrInvalidRequestKey)
	}
	fingerprint, err := (proto.MarshalOptions{Deterministic: true}).Marshal(req)
	if err != nil {
		return publicError(errInvalid)
	}
	receipt := store.Request{Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: fingerprint}}
	var refusal *connect.Error
	reply, err := s.db.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := apply(ctx, tx); err != nil {
			// A collaborator may return a public refusal with a more specific code.
			// Keep that code across the store's sanitization of the rollback.
			if errors.As(err, &refusal) {
				return nil, errUnavailable
			}
			if refusal = workflow.Public(err); refusal != nil {
				return nil, errUnavailable
			}
			return nil, err
		}
		return proto.Marshal(res)
	})
	if err != nil {
		if refusal != nil && errors.Is(err, errUnavailable) {
			return refusal
		}
		return publicError(err)
	}
	if err := proto.Unmarshal(reply, res); err != nil {
		return connect.NewError(connect.CodeInternal, errors.New("The saved chat reply is invalid."))
	}
	return nil
}
