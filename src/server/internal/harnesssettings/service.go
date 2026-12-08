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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

type ModelPolicy interface {
	SaveModelRow(context.Context, *connect.Request[webv1.SaveModelRowRequest]) (*connect.Response[webv1.SaveModelRowResponse], error)
	WatchModels(context.Context, *connect.Request[webv1.WatchModelsRequest], *connect.ServerStream[webv1.WatchModelsResponse]) error
}
type Options struct {
	ModelPolicy ModelPolicy
	Store       *store.Store
	Sessions    *auth.Sessions
	Follower    *store.Follower
	Shutdown    context.Context
	Install     func(context.Context, *store.Tx, string, string) (string, error)
	Machines    interface {
		Call(context.Context, string, machinecalls.Request) (machinecalls.Result, error)
	}
	ImportDocuments ImportDocuments
}

type Service struct {
	options Options
}

var _ lgtmv1connect.HarnessSettingsServiceHandler = (*Service)(nil)

func New(options Options) *Service { return &Service{options: options} }

func changeError(err error) error {
	var ce *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, selection.ErrModelProject), errors.Is(err, selection.ErrNoModelProposal):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, selection.ErrModelTableChanged):
		return connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, selection.ErrModelRow), errors.Is(err, store.ErrInvalidRequestKey), errors.Is(err, store.ErrInvalidRequest), errors.Is(err, errMigratedModels):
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

func projectID(project *string) (string, error) {
	if project == nil {
		return "", nil
	}
	if *project == "" || len(*project) > 128 {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("The project identifier is invalid."))
	}
	return *project, nil
}

func (s *Service) SaveModelRow(ctx context.Context, req *connect.Request[webv1.SaveModelRowRequest]) (*connect.Response[webv1.SaveModelRowResponse], error) {
	if s.options.ModelPolicy != nil {
		return s.options.ModelPolicy.SaveModelRow(ctx, req)
	}
	project, err := projectID(req.Msg.ProjectId)
	if err != nil {
		return nil, err
	}
	response := &webv1.SaveModelRowResponse{}
	err = s.write(ctx, req.Header(), lgtmv1connect.HarnessSettingsServiceSaveModelRowProcedure, req.Msg, response,
		func(ctx context.Context, tx *store.Tx) error {
			return selection.SaveModelRow(ctx, tx, project, req.Msg.GetBaseRevision(), req.Msg.GetRow())
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

type modelDecision interface {
	proto.Message
	GetProjectId() string
	GetHarness() string
	GetRole() string
	GetComplexity() string
}

func (s *Service) decide(ctx context.Context, header http.Header, procedure string, req modelDecision, response proto.Message, approve bool) error {
	if s.options.ModelPolicy != nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("Use Models settings to save an explicit choice. Agent proposals cannot become defaults."))
	}
	project := req.GetProjectId()
	if _, err := projectID(&project); err != nil {
		return err
	}
	return s.write(ctx, header, procedure, req, response, func(ctx context.Context, tx *store.Tx) error {
		key := selection.RowKey{Harness: req.GetHarness(), Role: req.GetRole(), Complexity: req.GetComplexity()}
		lead, err := selection.DecideModelRow(ctx, tx, project, key, approve)
		if err != nil {
			return err
		}
		outcome := "refused"
		if approve {
			outcome = "approved"
		}
		message := "The owner " + outcome + " your " + key.Harness + " model proposal for " + key.Role + " (" + key.Complexity + ")."
		// The agent's notice queue delivers this as soon as the lead can receive it, including after
		// a reconnect or resume. The decision and the notice commit in the same write.
		_, err = tx.Exec(ctx, `
INSERT INTO agent_waiting_notices (machine_id, lead_id, origin, text)
SELECT machine_id, id, 'lgtm_studio', $2 FROM agents WHERE id = $1`, lead, message)
		return err
	})
}

func (s *Service) ApproveModelRow(ctx context.Context, req *connect.Request[webv1.ApproveModelRowRequest]) (*connect.Response[webv1.ApproveModelRowResponse], error) {
	response := &webv1.ApproveModelRowResponse{}
	if err := s.decide(ctx, req.Header(), lgtmv1connect.HarnessSettingsServiceApproveModelRowProcedure, req.Msg, response, true); err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) RefuseModelRow(ctx context.Context, req *connect.Request[webv1.RefuseModelRowRequest]) (*connect.Response[webv1.RefuseModelRowResponse], error) {
	response := &webv1.RefuseModelRowResponse{}
	if err := s.decide(ctx, req.Header(), lgtmv1connect.HarnessSettingsServiceRefuseModelRowProcedure, req.Msg, response, false); err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) InstallHarness(ctx context.Context, req *connect.Request[webv1.InstallHarnessRequest]) (*connect.Response[webv1.InstallHarnessResponse], error) {
	if s.options.Install == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("Harness installation is unavailable."))
	}
	response := &webv1.InstallHarnessResponse{}
	err := s.write(ctx, req.Header(), lgtmv1connect.HarnessSettingsServiceInstallHarnessProcedure, req.Msg, response,
		func(ctx context.Context, tx *store.Tx) error {
			machine, harness := req.Msg.GetClientId(), req.Msg.GetHarness()
			id, err := s.options.Install(ctx, tx, machine, harness)
			if err != nil {
				return err
			}
			response.InstallId = id
			_, err = tx.Exec(ctx, "INSERT INTO harness_installs (id, machine_id, harness) VALUES ($1, $2, $3)", id, machine, harness)
			return err
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}
