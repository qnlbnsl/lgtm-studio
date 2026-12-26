package settings

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

var errWatchStopping = errors.New("The server is stopping.")

// Options are what the service knows of the server around it.
type ModelDefaultsHandler interface {
	WatchModelDefaults(context.Context, *connect.Request[lgtmv1.WatchModelDefaultsRequest], *connect.ServerStream[lgtmv1.WatchModelDefaultsResponse]) error
	SetModelDefaults(context.Context, *connect.Request[lgtmv1.SetModelDefaultsRequest]) (*connect.Response[lgtmv1.SetModelDefaultsResponse], error)
}

type Options struct {
	ReviewText    func(context.Context, string, string, string) (string, error)
	ModelDefaults ModelDefaultsHandler
	// FallbackAddress is LGTM_PUBLIC_URL, which an empty public address leaves in use.
	FallbackAddress  string
	WebsiteAddress   string
	WebsiteHTTPSPort uint32
	DisplayPorts     []int
	// ReleaseURL is LGTM_RELEASE_URL, the JSON document of the newest release. Empty for none.
	ReleaseURL string
	// DataFolder is LGTM_DATA_FOLDER, the folder of the stack's volumes on the host.
	DataFolder string
	// StartedAt is when the server started.
	StartedAt time.Time
	// LocalStorage describes the server profile even when remote runners are connected.
	LocalStorage bool
	// Vault reports the state of the active secret store. Nil reports it unreachable.
	Vault func(context.Context) lgtmv1.VaultState
	// Online reports whether a machine is connected. Nil counts none.
	Online func(machineID string) bool
	// Restart ends the server for a restart. Nil refuses RestartServer.
	Restart func()
	// HTTP reads the release source. Nil uses a client of its own.
	HTTP *http.Client
}

// Service answers SettingsService.
type Service struct {
	lgtmv1connect.UnimplementedSettingsServiceHandler
	store         *store.Store
	sessions      *auth.Sessions
	follower      *store.Follower
	watchShutdown context.Context
	options       Options
	website       websiteRuntime
	reviewWake    chan struct{}
	// EndClosings ends the turns of cancelled requests for closing reports.
	EndClosings func(ctx context.Context, now time.Time) error
}

// NewService creates the Settings part. The follower serves the watch, and the watch ends when
// shutdown ends.
func NewService(s *store.Store, sessions *auth.Sessions, follower *store.Follower, shutdown context.Context, options Options) *Service {
	if options.HTTP == nil {
		options.HTTP = &http.Client{Timeout: updateCheckLimit}
	}
	return &Service{reviewWake: make(chan struct{}, 1), store: s, sessions: sessions, follower: follower, watchShutdown: shutdown, options: options}
}

// view is the record as the watch sends it: the settings and the public address in effect.
func (s *Service) view(settings *lgtmv1.ServiceSettings, access WebsiteAccess) *lgtmv1.ServiceSettingsView {
	effective := settings.GetPublicAddress()
	if effective == "" {
		effective = moveLoopbackAddress(s.options.FallbackAddress, access.EffectivePort)
	}
	settings.SiteEnabled = proto.Bool(access.Enabled)
	if access.Port != 0 {
		settings.SitePort = proto.Uint32(access.Port)
	}
	if settings.SiteCheckIntervalSeconds == nil {
		settings.SiteCheckIntervalSeconds = proto.Uint32(websiteCheckSeconds)
	}
	return &lgtmv1.ServiceSettingsView{
		Settings: settings, EffectivePublicAddress: effective, EffectiveSiteEnabled: access.EffectiveEnabled,
		EffectiveSitePort: access.EffectivePort, SiteApplyState: access.State, EffectiveSiteAddress: s.options.WebsiteAddress,
	}
}

// WatchServiceSettings sends the record on open and after each change.
func (s *Service) WatchServiceSettings(ctx context.Context, _ *connect.Request[lgtmv1.WatchServiceSettingsRequest], stream *connect.ServerStream[lgtmv1.WatchServiceSettingsResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)

	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if s.watchShutdown != nil {
		if s.watchShutdown.Err() != nil {
			return watchError(errWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.watchShutdown, func() { cancel(errWatchStopping) })
		defer stop()
	}
	if s.follower == nil || s.sessions == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	load := func(ctx context.Context, tx *store.ReadTx) (*lgtmv1.ServiceSettingsView, error) {
		settings, err := Read(ctx, tx)
		if err != nil {
			return nil, err
		}
		access, err := s.websiteAccess(ctx, tx, settings)
		if err != nil {
			return nil, err
		}
		return s.view(settings, access), nil
	}
	source := watch.Source[*lgtmv1.ServiceSettingsView]{
		Topic: topic,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.ServiceSettingsView, error) {
			view, err := load(ctx, tx)
			if err != nil {
				return nil, err
			}
			return []*lgtmv1.ServiceSettingsView{view}, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, key string) (*lgtmv1.ServiceSettingsView, bool, error) {
			if key != recordKey {
				return nil, false, nil
			}
			view, err := load(ctx, tx)
			return view, err == nil, err
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.ServiceSettingsView]) error {
		response := &lgtmv1.WatchServiceSettingsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchServiceSettingsResponse_All{All: &lgtmv1.ServiceSettingsViewList{Views: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchServiceSettingsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchServiceSettingsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		err := transport.Send(ctx, func() error { return stream.Send(response) })
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return watchError(err, sentSnapshot)
}

// SetServiceSettings replaces the settings when the request names the latest revision. The
// revision inside the settings is ignored.
func (s *Service) SetServiceSettings(ctx context.Context, req *connect.Request[lgtmv1.SetServiceSettingsRequest]) (*connect.Response[lgtmv1.SetServiceSettingsResponse], error) {
	next, err := check(req.Msg.GetSettings())
	if err != nil {
		return nil, settingsError(err)
	}
	if err := s.validateWebsiteSettings(next); err != nil {
		return nil, settingsError(err)
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil {
		return nil, settingsError(errInvalid)
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.SettingsServiceSetServiceSettingsProcedure, encoded)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := LockGitHubMode(ctx, tx); err != nil {
			return nil, err
		}
		candidate := proto.CloneOf(next)
		if err := validateGitHubMode(ctx, tx, candidate); err != nil {
			return nil, err
		}
		saved, err := save(ctx, tx, req.Msg.GetBaseRevision(), candidate)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&lgtmv1.SetServiceSettingsResponse{Settings: saved})
	})
	if err != nil {
		return nil, settingsError(err)
	}
	var response lgtmv1.SetServiceSettingsResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("The settings could not be read back."))
	}
	return connect.NewResponse(&response), nil
}

// ownerReceipt builds the owner's keyed receipt of a call. Each changing call needs a request key.
func ownerReceipt(header http.Header, procedure string, fields ...[]byte) (store.Request, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return store.Request{}, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	// The procedure opens the fingerprint, so that a call without fields has one too.
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(procedure)))
	fingerprint = append(fingerprint, procedure...)
	for _, field := range fields {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(field)))
		fingerprint = append(fingerprint, field...)
	}
	const version = 1
	return store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, nil
}

func settingsError(err error) error {
	var ce *connect.Error
	switch {
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errChanged):
		return connect.NewError(connect.CodeAborted, errChanged)
	case errors.Is(err, errInvalid), errors.Is(err, errPublicAddress), errors.Is(err, errGitHubModeUnavailable),
		errors.Is(err, errWebsitePort), errors.Is(err, errWebsiteInterval),
		errors.Is(err, store.ErrInvalidRequestKey), errors.Is(err, store.ErrInvalidRequest):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return publicerr.OrUnreachable(err)
}

func watchError(err error, sentSnapshot bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		if !sentSnapshot {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
		}
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errWatchStopping):
		return connect.NewError(connect.CodeUnavailable, errWatchStopping)
	default:
		return publicerr.OrUnreachable(err)
	}
}

func (s *Service) WatchModelDefaults(ctx context.Context, r *connect.Request[lgtmv1.WatchModelDefaultsRequest], stream *connect.ServerStream[lgtmv1.WatchModelDefaultsResponse]) error {
	if s.options.ModelDefaults == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("Model settings are unavailable."))
	}
	return s.options.ModelDefaults.WatchModelDefaults(ctx, r, stream)
}
func (s *Service) SetModelDefaults(ctx context.Context, r *connect.Request[lgtmv1.SetModelDefaultsRequest]) (*connect.Response[lgtmv1.SetModelDefaultsResponse], error) {
	if s.options.ModelDefaults == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("Model settings are unavailable."))
	}
	return s.options.ModelDefaults.SetModelDefaults(ctx, r)
}
