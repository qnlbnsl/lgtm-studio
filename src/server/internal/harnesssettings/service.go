package harnesssettings

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/localmodel"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type Options struct {
	SetLocalKey  func(context.Context, string, string, string) error
	Store        *store.Store
	Sessions     *auth.Sessions
	Follower     *store.Follower
	Shutdown     context.Context
	CheckInstall func(context.Context, *store.Tx, string, string, bool) error
	Install      func(context.Context, *store.Tx, string, string, string) (string, error)
	Machines     interface {
		Call(context.Context, string, machinecalls.Request) (machinecalls.Result, error)
	}
	ImportDocuments ImportDocuments
}

type Service struct {
	options Options
}

var _ lgtmv1connect.HarnessSettingsServiceHandler = (*Service)(nil)

func New(options Options) *Service { return &Service{options: options} }

var errInstallRefused = store.NewDomainError("Harness installation refused.")

func changeError(err error) error {
	var ce *connect.Error
	switch {
	case errors.Is(err, errNoUpdate), errors.Is(err, errNoRetry):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errInstallRefused):
		return err
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, store.ErrInvalidRequestKey), errors.Is(err, store.ErrInvalidRequest):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	default:
		return publicerr.OrUnreachable(err)
	}
}

func (s *Service) write(ctx context.Context, header http.Header, procedure string, request, response proto.Message,
	change func(context.Context, *store.Tx) error) error {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return changeError(store.ErrInvalidRequestKey)
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("The request could not be read."))
	}
	fingerprint := sha256.Sum256(data)
	const version = 1
	reply, err := s.options.Store.WriteOnce(ctx, store.Request{
		Caller: "owner", Key: keys[0], Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint[:]},
	}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := change(ctx, tx); err != nil {
			return nil, err
		}
		return proto.Marshal(response)
	})
	if err != nil {
		return changeError(err)
	}
	return changeError(proto.Unmarshal(reply, response))
}

func (s *Service) SetHarnessSettings(ctx context.Context, req *connect.Request[webv1.SetHarnessSettingsRequest]) (*connect.Response[webv1.SetHarnessSettingsResponse], error) {
	settings, err := checkSettings(req.Msg.GetSettings())
	if err != nil {
		return nil, err
	}
	response := &webv1.SetHarnessSettingsResponse{Settings: settings}
	err = s.write(ctx, req.Header(), lgtmv1connect.HarnessSettingsServiceSetHarnessSettingsProcedure, req.Msg, response,
		func(ctx context.Context, tx *store.Tx) error {
			if err := saveSettings(ctx, tx, settings); err != nil {
				return err
			}
			return showSupport(ctx, tx, settings)
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) InstallHarness(ctx context.Context, req *connect.Request[webv1.InstallHarnessRequest]) (*connect.Response[webv1.InstallHarnessResponse], error) {
	if s.options.Install == nil || s.options.CheckInstall == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("Harness installation is unavailable."))
	}
	if req.Msg.Harness == "opencode" && !localmodel.ValidURL(req.Msg.LocalModelUrl) || req.Msg.Harness != "opencode" && (req.Msg.LocalModelUrl != "" || req.Msg.LocalModelKey != "") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("OpenCode needs a local server name or private address and a port."))
	}
	for _, c := range req.Msg.LocalModelKey {
		if c < 33 || c > 126 || len(req.Msg.LocalModelKey) > 4096 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The local model key is invalid."))
		}
	}
	response := &webv1.InstallHarnessResponse{}
	// Only a store domain error survives a transaction rollback. Preserve the
	// public refusal separately, without exposing arbitrary database errors.
	var refusal *connect.Error
	err := s.write(ctx, req.Header(), lgtmv1connect.HarnessSettingsServiceInstallHarnessProcedure, req.Msg, response,
		func(ctx context.Context, tx *store.Tx) error {
			machine, harness := req.Msg.GetRunnerId(), req.Msg.GetHarness()
			if req.Msg.Update && harness != "opencode" {
				refusal = connect.NewError(connect.CodeFailedPrecondition, errors.New("This harness updates on all connected machines."))
				return errInstallRefused
			}
			err := s.options.CheckInstall(ctx, tx, machine, harness, req.Msg.Update)
			var id string
			if err == nil {
				id, err = s.options.Install(ctx, tx, machine, harness, req.Msg.LocalModelUrl)
			}
			if errors.As(err, &refusal) && refusal.Code() == connect.CodeFailedPrecondition {
				return errInstallRefused
			}
			if err != nil {
				return err
			}
			if harness == "opencode" {
				if s.options.SetLocalKey == nil {
					return errInstallRefused
				}
				if err = s.options.SetLocalKey(ctx, machine, req.Msg.LocalModelUrl, req.Msg.LocalModelKey); err != nil {
					return err
				}
			}
			response.InstallId = id
			_, err = tx.Exec(ctx, "INSERT INTO harness_installs (id, machine_id, harness) VALUES ($1, $2, $3)", id, machine, harness)
			return err
		})
	if errors.Is(err, errInstallRefused) {
		return nil, refusal
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}
